// Package checkincode is the rotating check-in code.
//
// A code is `<key><mac>`: key is the event's stored checkInCode, which only
// finds the row, and mac is MACLength characters of HMAC-SHA256 over
// "<event id>:<window>", in Alphabet. The stored key alone admits nobody. A code
// is valid in the 30 second window it was issued for and the one before it.
// The MAC key is derived from AUTH_SECRET, so there is no variable of its own, and
// a secret shorter than MinSecretLen is refused as an unset one is.
package checkincode

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// Window is how long one code is on screen.
const Window = 30 * time.Second

// windowsAccepted is the windows a code is accepted in, counting its own.
const windowsAccepted = 2

// Alphabet is Crockford-style base32 without I, L, O, U, 0 and 1: members read
// these codes off a projector and type them on a phone. The stored key uses it
// too.
const Alphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"

// MACLength is how many characters of MAC follow the key.
const MACLength = 8

// KeyLength is how many characters an event's stored key has.
const KeyLength = 8

// NewKey draws the stored key of an event: KeyLength characters of Alphabet, each
// drawn uniformly, as newCheckInCode does with randomInt. A modulo of random
// bytes would favour the first glyphs.
func NewKey() (string, error) {
	var key [KeyLength]byte
	n := big.NewInt(int64(len(Alphabet)))
	for i := range key {
		d, err := rand.Int(rand.Reader, n)
		if err != nil {
			return "", err
		}
		key[i] = Alphabet[d.Int64()]
	}
	return string(key[:]), nil
}

// MinSecretLen is the shortest AUTH_SECRET New accepts, the rule of
// BACKEND_INTERNAL_SECRET (auth.MinSecretLen): the codes' MAC key is only as
// strong as the secret it is made from, and Auth.js asks the same of its own use.
const MinSecretLen = 32

// ErrNotConfigured is a missing AUTH_SECRET, or one under MinSecretLen. It fails
// closed: a constant in its place would make every code forgeable.
var ErrNotConfigured = errors.New("checkincode: AUTH_SECRET is not set, or is shorter than 32 characters")

// Codes makes and checks codes under one secret.
type Codes struct{ key []byte }

// New derives the MAC key from AUTH_SECRET's value. The length is judged without
// the whitespace around it, as BACKEND_INTERNAL_SECRET's is, so padding does not
// count; the key is still made from the value as written, which Auth.js reads
// too, so no code on screen changes.
func New(authSecret string) (Codes, error) {
	if len(strings.TrimSpace(authSecret)) < MinSecretLen {
		return Codes{}, ErrNotConfigured
	}
	h := hmac.New(sha256.New, []byte(authSecret))
	h.Write([]byte("buzz:check-in:v1"))
	return Codes{key: h.Sum(nil)}, nil
}

// WindowAt is the number of the window that contains at.
func WindowAt(at time.Time) int64 { return at.UnixMilli() / Window.Milliseconds() }

// WindowEnd is when the window that contains at ends.
func WindowEnd(at time.Time) time.Time {
	return time.UnixMilli((WindowAt(at) + 1) * Window.Milliseconds())
}

func (c Codes) mac(eventID string, window int64) string {
	h := hmac.New(sha256.New, c.key)
	h.Write([]byte(eventID + ":" + strconv.FormatInt(window, 10)))
	digest := h.Sum(nil)
	out := make([]byte, MACLength)
	for i := range out {
		out[i] = Alphabet[int(digest[i])%len(Alphabet)]
	}
	return string(out)
}

// For is the code to show for the window that contains at.
func (c Codes) For(eventID, storedKey string, at time.Time) string {
	return storedKey + c.mac(eventID, WindowAt(at))
}

// IsCurrent reports whether submitted, already Normalize'd, is a code the event
// accepts at the given time: its key followed by the MAC of the current or the
// previous window. Every window is compared, so the time taken does not say
// which one matched.
func (c Codes) IsCurrent(eventID, storedKey, submitted string, at time.Time) bool {
	if !strings.HasPrefix(submitted, storedKey) {
		return false
	}
	given := []byte(submitted[len(storedKey):])
	current := WindowAt(at)
	ok := 0
	for back := range int64(windowsAccepted) {
		ok |= subtle.ConstantTimeCompare(given, []byte(c.mac(eventID, current-back)))
	}
	return ok == 1
}

// Normalize is normalizeCode: "  ab-cd ef " is "ABCDEF". Members retype these,
// so case, spaces and dashes do not matter. JavaScript's toUpperCase applies the
// full case mapping ("ß" is "SS", "ﬁ" is "FI"), so this does too, before every
// character outside A-Z and 0-9 is dropped. A cases.Caser keeps state between
// calls and is not safe for concurrent use, so each call makes its own.
func Normalize(input string) string {
	var b strings.Builder
	for _, r := range cases.Upper(language.Und).String(input) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
