// Package cron is how a scheduled job reaches the service: a Vercel Cron GET
// that proves itself with `Authorization: Bearer $CRON_SECRET`. It ports
// packages/api/src/cron-auth.ts and the shape of the route
// sites/web/src/app/api/cron/elections/route.ts, both deleted when the elections
// cron moved here.
//
// The URL of a cron route is public, so nothing runs until the header holds the
// secret. `x-vercel-cron-*` headers and the user agent can be sent by anyone and
// authorize nothing, and neither does the query string, which is never read.
package cron

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// MinSecretLen is the shortest CRON_SECRET that authorizes anything, counted in
// UTF-16 units once trimmed, as `secret.trim().length` counts it.
const MinSecretLen = 32

// RunTimeout bounds one run, under the 60 s a function is given. A flip the
// deadline cuts rolls back and is tried again by the next run.
const RunTimeout = 55 * time.Second

// SecretUsable reports whether a secret authorizes anything. An unset or short
// one refuses everything, and is worth an operator's notice.
func SecretUsable(secret string) bool {
	return jstext.UTF16Len(jstext.Trim(secret)) >= MinSecretLen
}

// Authorized reports whether authorization, the request's header ("" when it has
// none), is the cron secret. Digests are compared in constant time, so the
// comparison does not reveal the secret's length. The secret is trimmed like
// every other setting, because a pasted value can bring a trailing newline that
// no request's header can carry. The header is not trimmed.
func Authorized(authorization, secret string) bool {
	if authorization == "" || !SecretUsable(secret) {
		return false
	}
	got := sha256.Sum256([]byte(authorization))
	want := sha256.Sum256([]byte("Bearer " + jstext.Trim(secret)))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// reply writes a plain answer, as the route does: its text and nothing after it.
func reply(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

// guarded serves a cron route: a call without the secret, or one made while the
// secret is unusable, is 401 and runs nothing. A call that has it gets the answer of
// serve, within RunTimeout, with caching off. The run does not stop when the client
// hangs up, as the TypeScript routes do not: a send that worked must be marked, a flip
// that committed must be announced, and the platform may cut the connection of a cron
// call that runs long. RunTimeout bounds it instead.
func guarded(name, secret string, serve func(ctx context.Context, w http.ResponseWriter, r *http.Request)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !SecretUsable(secret) {
			slog.ErrorContext(r.Context(), "CRON_SECRET is unset or shorter than 32 characters", "cron", name)
			reply(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !Authorized(r.Header.Get("Authorization"), secret) {
			reply(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), RunTimeout)
		defer cancel()
		serve(ctx, w, r)
	})
}

// Handler serves the cron route name. A call without the secret, or one made
// while the secret is unusable, is 401 and runs nothing. run answers what the
// route replies with, as JSON; its failure is 500 "internal error" and a log
// line, with the cause kept out of the reply. Mount it on a GET pattern: the
// route answers no other method.
func Handler(name, secret string, run func(context.Context) (any, error)) http.Handler {
	return guarded(name, secret, func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		result, err := run(ctx)
		var body []byte
		if err == nil {
			body, err = json.Marshal(result)
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "cron failed", "cron", name, "err", err)
			reply(w, http.StatusInternalServerError, "internal error")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
}

// TextHandler is Handler for a job that says nothing about what it found: its reply is
// the text "ok", or 500 "internal error" when run says it failed. The job logs its own
// reasons.
func TextHandler(name, secret string, run func(context.Context) bool) http.Handler {
	return guarded(name, secret, func(ctx context.Context, w http.ResponseWriter, _ *http.Request) {
		if run(ctx) {
			reply(w, http.StatusOK, "ok")
			return
		}
		reply(w, http.StatusInternalServerError, "internal error")
	})
}
