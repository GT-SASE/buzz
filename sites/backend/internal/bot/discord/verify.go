package discord

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// The signature covers the timestamp header followed by the exact bytes of the
// body, so the body must reach this file unparsed and undecoded.
//
// SignedPayload and VerifiedInteraction keep their fields private, and the only
// route to a non-zero value of either goes through VerifySignedRequest, so
// neither can exist unless a signature passed.

const maxTimestampSkewMs = 5 * 60 * 1000

// MaxBodyBytes is the largest interaction body the endpoint reads. The body comes
// from an unauthenticated caller, and the signature covers all of it.
const MaxBodyBytes = 64 * 1024

// SignedRequest is the raw body and the two signature headers Discord sent.
type SignedRequest struct {
	Body      []byte
	Signature string
	Timestamp string
}

func isHex(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func isUnixSeconds(s string) bool {
	if len(s) < 1 || len(s) > 12 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// HasWellFormedSignatureHeaders is cheap enough to run before reading the body
// of an unauthenticated request. Either case of hex decodes to the same bytes,
// so one signature has more than one accepted spelling: never use the signature
// string as a dedupe key.
func HasWellFormedSignatureHeaders(signature, timestamp string) bool {
	return len(signature) == 128 && isHex(signature) && isUnixSeconds(timestamp)
}

// HasValidSignature checks the Ed25519 signature over the timestamp and body
// against Discord's raw 32-byte public key in hex. A key of any other shape
// matches nothing.
func HasValidSignature(request SignedRequest, publicKeyHex string) bool {
	if !HasWellFormedSignatureHeaders(request.Signature, request.Timestamp) {
		return false
	}
	publicKey, err := hex.DecodeString(publicKeyHex)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	signature, err := hex.DecodeString(request.Signature)
	if err != nil {
		return false
	}
	message := make([]byte, 0, len(request.Timestamp)+len(request.Body))
	message = append(message, request.Timestamp...)
	message = append(message, request.Body...)
	return ed25519.Verify(publicKey, message, signature)
}

// IsFreshTimestamp limits how long a captured request can be replayed. It is
// only meaningful once the signature has passed, because the signature is what
// makes the timestamp trustworthy.
func IsFreshTimestamp(timestamp string, nowMs int64) bool {
	if !isUnixSeconds(timestamp) {
		return false
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	skew := nowMs - seconds*1000
	if skew < 0 {
		skew = -skew
	}
	return skew <= maxTimestampSkewMs
}

// ParseInteractionBody returns nil for anything that is not UTF-8 encoded JSON.
func ParseInteractionBody(body []byte) any {
	if !utf8.Valid(body) {
		return nil
	}
	var value any
	if err := json.Unmarshal(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")), &value); err != nil {
		return nil
	}
	return value
}

// SignedPayload is what Discord signed, decoded. Its zero value is not signed.
//
// The payload holds the interaction token, so it sits behind a function. fmt
// prints a function as an address under every verb, where it would print the
// fields of a pointer's target, and Format prints nothing of it at the top.
type SignedPayload struct {
	signed func() any
}

// Payload is nil if the signed bytes are not UTF-8 encoded JSON.
func (s SignedPayload) Payload() any {
	if s.signed == nil {
		return nil
	}
	return s.signed()
}

// Format keeps the payload out of logs under every fmt verb.
func (SignedPayload) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "discord.SignedPayload")
}

// VerifySignedRequest returns false unless the signature passes and the
// timestamp is fresh.
func VerifySignedRequest(request SignedRequest, publicKeyHex string, nowMs int64) (SignedPayload, bool) {
	if !HasValidSignature(request, publicKeyHex) || !IsFreshTimestamp(request.Timestamp, nowMs) {
		return SignedPayload{}, false
	}
	payload := ParseInteractionBody(request.Body)
	return SignedPayload{signed: func() any { return payload }}, true
}

// VerifiedInteraction is an interaction from a signed payload. This is what
// ties a reply to the channel it lands in: the channel comes from what Discord
// signed, not from the caller. Its zero value has no token and is refused by the
// client.
type VerifiedInteraction struct {
	id string
	// The token sits behind a function, which fmt prints as an address under
	// every verb, such as in a private field of another struct.
	token       func() string
	guildID     string
	channelID   string
	channelType int
	parentID    string
}

func (i VerifiedInteraction) ID() string        { return i.id }
func (i VerifiedInteraction) GuildID() string   { return i.guildID }
func (i VerifiedInteraction) ChannelID() string { return i.channelID }
func (i VerifiedInteraction) ChannelType() int  { return i.channelType }

// ParentID is set only for a thread, and only if the payload included it.
func (i VerifiedInteraction) ParentID() (string, bool) { return i.parentID, i.parentID != "" }

// Token is the interaction token, which is a credential for 15 minutes. It is
// empty for an interaction that was not made by VerifiedInteractionFrom.
func (i VerifiedInteraction) Token() string {
	if i.token == nil {
		return ""
	}
	return i.token()
}

// Format keeps the token out of logs under every fmt verb.
func (VerifiedInteraction) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "discord.VerifiedInteraction")
}

// VerifiedInteractionFrom returns false if the payload does not name everything
// a reply needs, such as an interaction from a direct message, which has no
// guild, or if it did not pass a signature check.
func VerifiedInteractionFrom(signed SignedPayload) (VerifiedInteraction, bool) {
	if signed.signed == nil {
		return VerifiedInteraction{}, false
	}
	payload := signed.signed()
	id, _ := lib.Field(payload, "id").(string)
	token, _ := lib.Field(payload, "token").(string)
	guildID, _ := lib.Field(payload, "guild_id").(string)
	channel := lib.Field(payload, "channel")
	channelID, _ := lib.Field(channel, "id").(string)
	channelType, isNumber := lib.AsInt(lib.Field(channel, "type"))
	// A token of "." or ".." would turn into path traversal in the request URL.
	if !lib.IsSnowflake(id) || !lib.IsSnowflake(guildID) || !lib.IsSnowflake(channelID) ||
		!isNumber || token == "" || token == "." || token == ".." {
		return VerifiedInteraction{}, false
	}

	parentID := ""
	if IsThreadChannelType(channelType) {
		if parent, present := lib.FieldOK(channel, "parent_id"); present && parent != nil {
			text, _ := parent.(string)
			if !lib.IsSnowflake(text) {
				return VerifiedInteraction{}, false
			}
			parentID = text
		}
	}
	return VerifiedInteraction{
		id:          id,
		token:       func() string { return token },
		guildID:     guildID,
		channelID:   channelID,
		channelType: channelType,
		parentID:    parentID,
	}, true
}
