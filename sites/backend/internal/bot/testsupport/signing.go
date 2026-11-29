package testsupport

import (
	"crypto/ed25519"
	"encoding/hex"
)

// SignedAt is the timestamp header the tests sign with. It is a fixed instant, so
// a test passes it to the verifier as the current time.
const SignedAt = "1700000000"

// Signer stands in for Discord: it signs request bodies with a key made for the
// test run, whose public half is PublicKeyHex.
type Signer struct {
	PublicKeyHex string
	private      ed25519.PrivateKey
}

// NewSigner makes a key pair.
func NewSigner() *Signer {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		panic("testsupport: no randomness for a key: " + err.Error())
	}
	return &Signer{PublicKeyHex: hex.EncodeToString(public), private: private}
}

// Sign signs the timestamp followed by the body, as Discord does, and returns the
// signature in hex.
func (s *Signer) Sign(timestamp string, body []byte) string {
	message := append([]byte(timestamp), body...)
	return hex.EncodeToString(ed25519.Sign(s.private, message))
}
