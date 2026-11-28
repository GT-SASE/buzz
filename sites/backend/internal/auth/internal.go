// Package auth tells the Go service who is calling. Next forwards two headers
// on every call: x-buzz-internal, a shared secret that proves the request came
// from the Next app, and x-buzz-session, the Auth.js session cookie's value,
// which names a row of buzz_session. Auth.js still owns sign-in and the
// session rows; this package only reads them.
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

// InternalHeader carries BACKEND_INTERNAL_SECRET.
const InternalHeader = "x-buzz-internal"

// MinSecretLen is the shortest BACKEND_INTERNAL_SECRET the service accepts.
const MinSecretLen = 32

// Internal returns the check behind rpc.Config.Internal: a request passes when
// its x-buzz-internal header holds secret. A secret shorter than MinSecretLen,
// which includes an unset one, passes nothing, so a deployment that forgot it
// refuses every call instead of accepting any.
//
// Whitespace around secret is dropped, as fetch drops it from a header value:
// a variable saved with a trailing CRLF still matches what Next sends. The
// comparison runs on SHA-256 digests, so its time depends on neither the
// secret's length nor where a guess first differs.
func Internal(secret string) func(http.Header) bool {
	if !SecretUsable(secret) {
		return func(http.Header) bool { return false }
	}
	want := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	return func(h http.Header) bool {
		got := sha256.Sum256([]byte(h.Get(InternalHeader)))
		return subtle.ConstantTimeCompare(got[:], want[:]) == 1
	}
}

// SecretUsable reports whether Internal would accept anything with secret.
func SecretUsable(secret string) bool {
	return len(strings.TrimSpace(secret)) >= MinSecretLen
}
