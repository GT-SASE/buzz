package endpoint

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// A deferred route's work runs in a second request. What it needs is the interaction
// the first request verified, which holds the token that lets its holder reply as the
// bot. So that the token never sits in a header, a URL, a log or anything the caller
// between the two requests can read, the first answer carries it sealed: AES-256-GCM
// under a key only this service can make, from BACKEND_INTERNAL_SECRET. The caller
// passes the sealed text back unread, and the second request opens it, checks the
// signature on what it holds again as the first did, and runs the work.
//
// What is sealed is the exact signed request: the signature, the timestamp and the
// body, so the second request is judged by the same checks as the first, including the
// five minutes a signature stays fresh. Nothing here is a log line.

const sealLabel = "buzz/discord/deferred/v1"

type sealer struct{ aead cipher.AEAD }

// newSealer derives the key from whatever secret it is given, and does not judge it.
// One too short to use never gets a request this far, because auth.Internal, built
// from the same secret, refuses every request first.
func newSealer(secret string) (*sealer, error) {
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(secret)))
	mac.Write([]byte(sealLabel))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead}, nil
}

// signedRequest is what Discord sent.
type signedRequest struct {
	signature, timestamp string
	body                 []byte
}

// seal is the request as text that is safe to hand to a caller.
func (s *sealer) seal(request signedRequest) (string, error) {
	plain := make([]byte, 0, len(request.signature)+len(request.timestamp)+len(request.body)+2)
	plain = append(plain, request.signature...)
	plain = append(plain, '\n')
	plain = append(plain, request.timestamp...)
	plain = append(plain, '\n')
	plain = append(plain, request.body...)
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := s.aead.Seal(nonce, nonce, plain, []byte(sealLabel))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

var errNotSealed = errors.New("not a sealed request")

// open reverses seal. It fails for anything this service did not seal.
func (s *sealer) open(text string) (signedRequest, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(sealed) < s.aead.NonceSize() {
		return signedRequest{}, errNotSealed
	}
	nonce, ciphertext := sealed[:s.aead.NonceSize()], sealed[s.aead.NonceSize():]
	plain, err := s.aead.Open(nil, nonce, ciphertext, []byte(sealLabel))
	if err != nil {
		return signedRequest{}, errNotSealed
	}
	signature, rest, ok := strings.Cut(string(plain[:min(len(plain), 200)]), "\n")
	if !ok {
		return signedRequest{}, errNotSealed
	}
	timestamp, _, ok := strings.Cut(rest, "\n")
	if !ok {
		return signedRequest{}, errNotSealed
	}
	body := plain[len(signature)+len(timestamp)+2:]
	return signedRequest{signature: signature, timestamp: timestamp, body: body}, nil
}
