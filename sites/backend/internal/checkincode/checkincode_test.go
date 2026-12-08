// ports: tests/api/check-in-code.test.ts (the shape of a code, the window it is
// accepted in, and a missing secret), and event-router.test.ts "normalizeCode
// (through event.checkIn)". The vectors are what the TypeScript returned, frozen:
// they pin the algorithm, so a code on screen survives a deploy.
package checkincode

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// secret is built at run time, so no literal in the source looks like a
// credential.
var secret = strings.Repeat("test-auth-secret-", 2) + "0123456789"

func codes(t *testing.T) Codes {
	t.Helper()
	c, err := New(secret)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func at(ms int64) time.Time { return time.UnixMilli(ms) }

// Window 0's code, frozen from the TypeScript; every code is now window 0's.
var vectors = []struct {
	eventID, key string
	at           int64
	want         string
}{
	{eventID: "e", key: "K", at: 0, want: "K7PQCHEKV"},
	{eventID: "e", key: "K", at: 1795561200000, want: "K7PQCHEKV"},
}

func TestCodesMatchTheFrozenVectors(t *testing.T) {
	c := codes(t)
	for _, v := range vectors {
		if got := c.For(v.eventID, v.key, at(v.at)); got != v.want {
			t.Errorf("For(%q, %q, %d) = %q, want %q", v.eventID, v.key, v.at, got, v.want)
		}
		if !c.IsCurrent(v.eventID, v.key, v.want, at(v.at)) {
			t.Errorf("the vector %q is not accepted", v.want)
		}
	}
}

const t0 = 1795561200000 // a window boundary

func TestIsTheStoredKeyFollowedByAMACOfTheWindow(t *testing.T) {
	code := codes(t).For("event-1", "ABCD2345", at(t0))
	if !strings.HasPrefix(code, "ABCD2345") || len(code) != 8+MACLength {
		t.Fatalf("code %q is not key + %d characters", code, MACLength)
	}
	for _, r := range code[8:] {
		if !strings.ContainsRune(Alphabet, r) {
			t.Errorf("%q is outside the alphabet", r)
		}
	}
}

func TestIsStaticAndAcceptedAtAnyTime(t *testing.T) {
	c := codes(t)
	win := Window.Milliseconds()
	code := c.For("event-1", "ABCD2345", at(t0))
	for _, ms := range []int64{t0 - 1, t0, t0 + win, t0 + 100*win, t0 + 1_000_000*win} {
		if got := c.For("event-1", "ABCD2345", at(ms)); got != code {
			t.Errorf("code changed at +%d ms", ms-t0)
		}
		if !c.IsCurrent("event-1", "ABCD2345", code, at(ms)) {
			t.Errorf("refused at +%d ms", ms-t0)
		}
	}
}

func TestRefusesTheBareKeyAnotherEventsMACAGuessAndAShortCode(t *testing.T) {
	c := codes(t)
	if c.IsCurrent("event-1", "ABCD2345", "ABCD2345", at(t0)) {
		t.Error("the stored key alone was accepted")
	}
	crossed := "ABCD2345" + c.For("event-2", "ABCD2345", at(t0))[8:]
	if c.IsCurrent("event-1", "ABCD2345", crossed, at(t0)) {
		t.Error("another event's MAC was accepted")
	}
	if c.IsCurrent("event-1", "ABCD2345", "ABCD234522222222", at(t0)) {
		t.Error("a guess at the MAC was accepted")
	}
	if c.IsCurrent("event-1", "ABCD2345", "ABCD2345BMMFG2N", at(t0)) {
		t.Error("a MAC cut short was accepted")
	}
	if c.IsCurrent("event-1", "ABCD2345", "ZZZZ2345BMMFG2N8", at(t0)) {
		t.Error("another key was accepted")
	}
}

func TestADifferentSecretMakesDifferentCodes(t *testing.T) {
	other, err := New(strings.Repeat("a-different-secret-", 2) + "0000")
	if err != nil {
		t.Fatal(err)
	}
	if codes(t).For("event-1", "ABCD2345", at(t0)) == other.For("event-1", "ABCD2345", at(t0)) {
		t.Error("two secrets made the same code")
	}
}

func TestFailsClosedWithoutASecret(t *testing.T) {
	if _, err := New(""); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("New(\"\") = %v, want ErrNotConfigured", err)
	}
}

// A secret under MinSecretLen fails closed as an unset one does, and whitespace
// around it does not make it longer. The key is still made from the value as
// written, so a padded secret that is long enough makes the codes it always made.
func TestFailsClosedWithAShortSecret(t *testing.T) {
	short := strings.Repeat("s", MinSecretLen-1)
	for name, value := range map[string]string{
		"one under":         short,
		"padded to length":  short + " ",
		"padded both sides": "\t" + short + "\r\n",
		"blank":             strings.Repeat(" ", 64),
		"a short word":      "secret",
	} {
		if _, err := New(value); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("%s: New = %v, want ErrNotConfigured", name, err)
		}
	}

	exact := strings.Repeat("s", MinSecretLen)
	plain, err := New(exact)
	if err != nil {
		t.Fatalf("a secret of exactly %d characters: %v", MinSecretLen, err)
	}
	padded, err := New(exact + "\n")
	if err != nil {
		t.Fatalf("a padded secret of %d characters: %v", MinSecretLen, err)
	}
	if plain.For("event-1", "ABCD2345", at(t0)) == padded.For("event-1", "ABCD2345", at(t0)) {
		t.Error("the key is made from the value as written, so padding changes it")
	}
}

// ports: event-router.test.ts "check-in code generation (through
// event.regenerateCode)", which draws 3000 codes.
func TestNewKeyIsAFixedLengthCodeOfTheAlphabetThatNeverRepeats(t *testing.T) {
	const samples = 3000
	seen := map[string]bool{}
	glyphs := map[rune]bool{}
	for range samples {
		key, err := NewKey()
		if err != nil {
			t.Fatal(err)
		}
		if len(key) != KeyLength {
			t.Fatalf("key %q has %d characters, want %d", key, len(key), KeyLength)
		}
		seen[key] = true
		for _, r := range key {
			glyphs[r] = true
		}
	}
	// Members read the code off a projector and type it on a phone: I, 1, L, O, 0
	// and U are the glyphs that get mistyped.
	for _, r := range "ILOU01" {
		if glyphs[r] {
			t.Errorf("a key holds the ambiguous glyph %q", r)
		}
	}
	// Both ways round: a glyph quietly dropped shrinks the keyspace. 24000
	// drawn characters over 30 glyphs leave none out by chance.
	for _, r := range Alphabet {
		if !glyphs[r] {
			t.Errorf("no key holds %q", r)
		}
	}
	if len(glyphs) != len(Alphabet) {
		t.Errorf("keys hold %d glyphs, the alphabet has %d", len(glyphs), len(Alphabet))
	}
	// Rotation is a revocation, so it has to rotate.
	if len(seen) != samples {
		t.Errorf("%d distinct keys of %d draws", len(seen), samples)
	}
}

// Peek calls Normalize from many requests at once. A shared cases.Caser keeps
// state between calls, so under -race this fails if Normalize holds one.
func TestNormalizeIsSafeForConcurrentUse(t *testing.T) {
	inputs := map[string]string{
		" sase-gt 26 abcd-2345 ": "SASEGT26ABCD2345",
		"abßcd":                  "ABSSCD",
		"ﬁx":                     "FIX",
		"ẖẗ":                     "HT",
		"\U0001F600ab":           "AB",
	}
	var wg sync.WaitGroup
	for range 16 {
		for in, want := range inputs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 200 {
					if got := Normalize(in); got != want {
						t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
						return
					}
				}
			}()
		}
	}
	wg.Wait()
}

// ports: event-router.test.ts "uppercases and strips separators before the
// lookup", and what JavaScript's toUpperCase().replace(/[^A-Z0-9]/g, "") does
// with the characters whose upper case is longer than one character.
func TestNormalizeIsWhatTheTypeScriptDoes(t *testing.T) {
	for in, want := range map[string]string{
		" sase-gt 26 abcd-2345 ": "SASEGT26ABCD2345",
		"ab\u00dfcd":             "ABSSCD", // ß
		"\ufb01x":                "FIX",    // ﬁ
		"\u0149n":                "NN",     // ŉ
		"\u0131z":                "IZ",     // dotless ı
		"\u017f2":                "S2",     // long ſ
		"\u01f0":                 "J",
		"\ufb03":                 "FFI",
		"\ufb05":                 "ST",
		"\u212a":                 "", // Kelvin sign
		"\u0130":                 "", // İ
		"\u1e96\u1e97":           "HT",
		"\U0001F600ab":           "AB",
		"abc\x00def":             "ABCDEF",
		"\u00e9a\u0301":          "A",
		"\u0345":                 "",
		"\u1fb3":                 "",
		"":                       "",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
