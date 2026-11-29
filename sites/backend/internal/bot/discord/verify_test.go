// ports: sites/discord-bot/src/discord/verify.test.ts
package discord_test

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

var (
	signer = testsupport.NewSigner()
	// The Ed25519 group order.
	groupOrder, _ = new(big.Int).SetString("1000000000000000000000000000000014def9dea2f79cd65812631a5cf5d3ed", 16)
)

const timestamp = testsupport.SignedAt

var body = []byte(`{"type":1}`)

func valid(signature string, signedBody []byte, signedAt string) bool {
	return discord.HasValidSignature(discord.SignedRequest{Body: signedBody, Signature: signature, Timestamp: signedAt}, signer.PublicKeyHex)
}

func TestHasValidSignature(t *testing.T) {
	t.Run("accepts a signature over the timestamp and the body, in either case", func(t *testing.T) {
		signature := signer.Sign(timestamp, body)
		if !valid(signature, body, timestamp) {
			t.Error("a good signature was refused")
		}
		if !valid(strings.ToUpper(signature), body, timestamp) {
			t.Error("an upper case signature was refused")
		}
	})

	t.Run("refuses a changed body or timestamp, or another key", func(t *testing.T) {
		signature := signer.Sign(timestamp, body)
		other := testsupport.NewSigner().Sign(timestamp, body)
		if valid(signature, []byte(`{"type": 1}`), timestamp) {
			t.Error("a changed body was accepted")
		}
		if valid(signature, body, "1700000001") {
			t.Error("a changed timestamp was accepted")
		}
		if valid(other, body, timestamp) {
			t.Error("another key's signature was accepted")
		}
	})

	t.Run("refuses a malleated signature with the group order added to S", func(t *testing.T) {
		signature, err := hex.DecodeString(signer.Sign(timestamp, body))
		if err != nil {
			t.Fatal(err)
		}
		r := signature[:32]
		s := make([]byte, 32)
		for i := range s {
			s[i] = signature[63-i]
		}

		// S is little-endian. Adding zero shows the re-encoding itself is sound.
		withSRaisedBy := func(amount *big.Int) string {
			raised := new(big.Int).Add(new(big.Int).SetBytes(s), amount)
			encoded := raised.FillBytes(make([]byte, 32))
			for i, j := 0, len(encoded)-1; i < j; i, j = i+1, j-1 {
				encoded[i], encoded[j] = encoded[j], encoded[i]
			}
			return hex.EncodeToString(append(append([]byte{}, r...), encoded...))
		}

		if !valid(withSRaisedBy(big.NewInt(0)), body, timestamp) {
			t.Error("re-encoding S unchanged broke the signature")
		}
		if valid(withSRaisedBy(groupOrder), body, timestamp) {
			t.Error("a signature with the group order added to S was accepted")
		}
	})

	t.Run("still verifies when bytes cross the timestamp and body boundary, so freshness must refuse it", func(t *testing.T) {
		signature := signer.Sign(timestamp, body)
		shifted := append([]byte(timestamp[len(timestamp)-1:]), body...)
		short := timestamp[:len(timestamp)-1]

		if !valid(signature, shifted, short) {
			t.Error("the shifted bytes did not verify")
		}
		now, _ := strconv.ParseInt(timestamp, 10, 64)
		if discord.IsFreshTimestamp(short, now*1000) {
			t.Error("the shortened timestamp counted as fresh")
		}
	})

	// A decoder that stops at the first character that is not hex would decode
	// this to the real signature.
	t.Run("refuses malformed headers, including a good signature followed by non-hex", func(t *testing.T) {
		trailing := signer.Sign(timestamp, body) + "zz"

		if !discord.HasWellFormedSignatureHeaders(strings.Repeat("ab", 64), timestamp) {
			t.Error("well formed headers were refused")
		}
		if discord.HasWellFormedSignatureHeaders(trailing, timestamp) {
			t.Error("a signature with trailing non-hex was well formed")
		}
		if discord.HasWellFormedSignatureHeaders(strings.Repeat("ab", 64), "soon") {
			t.Error("a text timestamp was well formed")
		}
		if discord.HasWellFormedSignatureHeaders(strings.Repeat("ab", 64), timestamp+"{") {
			t.Error("a timestamp with a brace was well formed")
		}
		for _, signature := range []string{trailing, "", strings.Repeat("ab", 63), strings.Repeat("zz", 64)} {
			if valid(signature, body, timestamp) {
				t.Errorf("%q was accepted", signature)
			}
		}
	})

	t.Run("refuses a public key that is not 32 bytes of hex", func(t *testing.T) {
		signature := signer.Sign(timestamp, body)
		for _, key := range []string{"", "zz", signer.PublicKeyHex[2:], signer.PublicKeyHex + "00"} {
			request := discord.SignedRequest{Body: body, Signature: signature, Timestamp: timestamp}
			if discord.HasValidSignature(request, key) {
				t.Errorf("key %q was accepted", key)
			}
		}
	})
}

func TestIsFreshTimestamp(t *testing.T) {
	const nowSeconds = 1_700_000_000
	const nowMs = nowSeconds * 1000

	for _, tc := range []struct {
		value    string
		expected bool
	}{
		{strconv.Itoa(nowSeconds - 300), true},
		{strconv.Itoa(nowSeconds - 301), false},
		{strconv.Itoa(nowSeconds + 301), false},
		{"1700000000.5", false},
		{"-1700000000", false},
		{" 1700000000", false},
	} {
		t.Run(fmt.Sprintf("reads %q as %t, allowing 5 minutes either way", tc.value, tc.expected), func(t *testing.T) {
			if got := discord.IsFreshTimestamp(tc.value, nowMs); got != tc.expected {
				t.Errorf("IsFreshTimestamp = %t, want %t", got, tc.expected)
			}
		})
	}
}

func TestVerifySignedRequest(t *testing.T) {
	nowMs := int64(1_700_000_000) * 1000

	t.Run("returns the payload when the signature passes and it is fresh", func(t *testing.T) {
		request := discord.SignedRequest{Body: body, Signature: signer.Sign(timestamp, body), Timestamp: timestamp}

		signed, ok := discord.VerifySignedRequest(request, signer.PublicKeyHex, nowMs)

		if !ok {
			t.Fatal("a good request was refused")
		}
		if got, _ := json.Marshal(signed.Payload()); string(got) != `{"type":1}` {
			t.Errorf("payload = %s", got)
		}
	})

	t.Run("refuses a bad signature, and a stale timestamp with a good one", func(t *testing.T) {
		bad := signer.Sign(timestamp, []byte("{}"))
		good := signer.Sign(timestamp, body)

		if _, ok := discord.VerifySignedRequest(discord.SignedRequest{Body: body, Signature: bad, Timestamp: timestamp}, signer.PublicKeyHex, nowMs); ok {
			t.Error("a bad signature was accepted")
		}
		if _, ok := discord.VerifySignedRequest(discord.SignedRequest{Body: body, Signature: good, Timestamp: timestamp}, signer.PublicKeyHex, nowMs+301_000); ok {
			t.Error("a stale timestamp was accepted")
		}
	})

	t.Run("reads a body that is not UTF-8 JSON as no payload", func(t *testing.T) {
		for _, raw := range [][]byte{[]byte("{"), []byte("\xff\xfe"), []byte("")} {
			signed, ok := discord.VerifySignedRequest(
				discord.SignedRequest{Body: raw, Signature: signer.Sign(timestamp, raw), Timestamp: timestamp},
				signer.PublicKeyHex, nowMs)
			if !ok || signed.Payload() != nil {
				t.Errorf("body %q: ok = %t, payload = %v", raw, ok, signed.Payload())
			}
		}
	})

	t.Run("reads a body with a byte order mark like the decoder it ports", func(t *testing.T) {
		raw := append([]byte("\xef\xbb\xbf"), body...)
		signed, ok := discord.VerifySignedRequest(
			discord.SignedRequest{Body: raw, Signature: signer.Sign(timestamp, raw), Timestamp: timestamp},
			signer.PublicKeyHex, nowMs)
		if !ok || !discord.IsPingInteraction(signed.Payload()) {
			t.Errorf("ok = %t, payload = %v", ok, signed.Payload())
		}
	})
}

func TestVerifiedInteractionFrom(t *testing.T) {
	nowMs := int64(1_700_000_000) * 1000
	const token = "unit-test-interaction-token"
	id := func(n uint64) string { return testsupport.NumberedID(n) }
	payload := func(change func(map[string]any)) map[string]any {
		p := map[string]any{
			"id":       id(1),
			"token":    token,
			"guild_id": id(2),
			"channel":  map[string]any{"id": id(3), "type": 0},
		}
		if change != nil {
			change(p)
		}
		return p
	}

	signedPayload := func(t *testing.T, value any) discord.SignedPayload {
		t.Helper()
		bytes, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		signed, ok := discord.VerifySignedRequest(
			discord.SignedRequest{Body: bytes, Signature: signer.Sign(timestamp, bytes), Timestamp: timestamp},
			signer.PublicKeyHex, nowMs)
		if !ok {
			t.Fatal("the test payload did not verify")
		}
		return signed
	}

	t.Run("takes its fields from the signed payload, with a thread's parent", func(t *testing.T) {
		interaction, ok := discord.VerifiedInteractionFrom(signedPayload(t, payload(nil)))
		thread, threadOK := discord.VerifiedInteractionFrom(signedPayload(t, payload(func(p map[string]any) {
			p["channel"] = map[string]any{"id": id(3), "type": 11, "parent_id": id(4)}
		})))
		text, textOK := discord.VerifiedInteractionFrom(signedPayload(t, payload(func(p map[string]any) {
			p["channel"] = map[string]any{"id": id(3), "type": 0, "parent_id": id(4)}
		})))

		if !ok || !threadOK || !textOK {
			t.Fatalf("refused: %t %t %t", ok, threadOK, textOK)
		}
		if interaction.ID() != id(1) || interaction.GuildID() != id(2) || interaction.ChannelID() != id(3) || interaction.ChannelType() != 0 {
			t.Errorf("fields = %s %s %s %d", interaction.ID(), interaction.GuildID(), interaction.ChannelID(), interaction.ChannelType())
		}
		if interaction.Token() != token {
			t.Errorf("token = %q", interaction.Token())
		}
		if parent, set := thread.ParentID(); !set || parent != id(4) {
			t.Errorf("thread parent = %q, %t", parent, set)
		}
		if parent, set := text.ParentID(); set {
			t.Errorf("a text channel kept the parent %q", parent)
		}
	})

	for _, tc := range []struct {
		label  string
		change func(map[string]any)
	}{
		{"a malformed id", func(p map[string]any) { p["id"] = "../1" }},
		{"no guild, as in a direct message", func(p map[string]any) { delete(p, "guild_id") }},
		{"a malformed channel id", func(p map[string]any) { p["channel"] = map[string]any{"id": "1", "type": 0} }},
		{"a malformed thread parent", func(p map[string]any) {
			p["channel"] = map[string]any{"id": id(3), "type": 11, "parent_id": "1"}
		}},
		{"a token of one dot", func(p map[string]any) { p["token"] = "." }},
		{"a token of two dots", func(p map[string]any) { p["token"] = ".." }},
		{"an empty token", func(p map[string]any) { p["token"] = "" }},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			if _, ok := discord.VerifiedInteractionFrom(signedPayload(t, payload(tc.change))); ok {
				t.Error("the payload was accepted")
			}
		})
	}

	t.Run("refuses no payload", func(t *testing.T) {
		if _, ok := discord.VerifiedInteractionFrom(signedPayload(t, nil)); ok {
			t.Error("a null payload was accepted")
		}
	})

	t.Run("keeps the token out of inspection and JSON", func(t *testing.T) {
		signed := signedPayload(t, payload(nil))
		interaction, _ := discord.VerifiedInteractionFrom(signed)
		// A struct that keeps one in a private field is out of reach of Format.
		type holder struct {
			signed      discord.SignedPayload
			interaction discord.VerifiedInteraction
		}
		var text strings.Builder
		for _, value := range []any{signed, &signed, interaction, &interaction, []any{signed, interaction}, holder{signed, interaction}, &holder{signed, interaction}} {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			text.Write(encoded)
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%t", "%x", "%q"} {
				fmt.Fprintf(&text, verb, value)
			}
		}

		if strings.Contains(text.String(), token) {
			t.Errorf("the token showed up in %q", text.String())
		}
	})

	t.Run("refuses a payload or interaction that did not pass a signature", func(t *testing.T) {
		if _, ok := discord.VerifiedInteractionFrom(discord.SignedPayload{}); ok {
			t.Error("an unsigned payload was accepted")
		}
		if token := (discord.VerifiedInteraction{}).Token(); token != "" {
			t.Errorf("a forged interaction has the token %q", token)
		}
	})
}
