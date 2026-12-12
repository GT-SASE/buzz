// ports: sites/discord-bot/src/lib/env.test.ts (describe "isCronAuthorized", the 11
// cases of packages/api/src/cron-auth.ts), and the refusals of the route in
// tests/integration/elections-v2.integration.test.ts (describe "the cron route")
package cron_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
)

// secret is built at run time, so no source file holds a secret-shaped string.
var secret = strings.Repeat("s", cron.MinSecretLen)

func TestAuthorized(t *testing.T) {
	for _, tc := range []struct {
		name, header, secret string
		want                 bool
	}{
		{"the bearer value of the secret", "Bearer " + secret, secret, true},
		{"a secret stored with a newline", "Bearer " + secret, secret + "\n", true},
		{"no header", "", secret, false},
		{"a wrong secret", "Bearer " + strings.Repeat("t", cron.MinSecretLen), secret, false},
		{"a longer secret", "Bearer " + secret + "x", secret, false},
		{"the bare secret", secret, secret, false},
		{"a padded header", " Bearer " + secret, secret, false},
		{"a header with a newline", "Bearer " + secret + "\n", secret + "\n", false},
		{"a lower case scheme", "bearer " + secret, secret, false},
	} {
		if got := cron.Authorized(tc.header, tc.secret); got != tc.want {
			t.Errorf("%s: Authorized = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEveryRequestIsRefusedWhenTheSecretIsUnusable(t *testing.T) {
	for name, s := range map[string]string{
		"unset":                 "",
		"31 characters":         strings.Repeat("s", cron.MinSecretLen-1),
		"short once trimmed":    " " + strings.Repeat("s", cron.MinSecretLen-1) + " " + strings.Repeat(" ", 10),
		"15 emoji, 30 units":    strings.Repeat("\U0001F600", 15),
		"only white space":      strings.Repeat(" ", 40),
		"31 characters, padded": "\n" + strings.Repeat("s", cron.MinSecretLen-1) + "\n",
	} {
		if cron.SecretUsable(s) {
			t.Errorf("a secret that is %s is usable", name)
		}
		for _, header := range []string{"Bearer undefined", "Bearer ", "Bearer " + s, ""} {
			if cron.Authorized(header, s) {
				t.Errorf("a secret that is %s authorized %q", name, header)
			}
		}
	}
	// 16 emoji are 32 UTF-16 units, which is what the TypeScript counts.
	if !cron.SecretUsable(strings.Repeat("\U0001F600", 16)) {
		t.Error("a secret of 32 UTF-16 units is refused")
	}
}

func TestHandlerRunsOnlyForTheSecret(t *testing.T) {
	// ports: elections-v2 "the cron route refuses everyone without the secret and flips due elections with it" (the refusals)
	ran := 0
	run := func(context.Context) (any, error) { ran++; return map[string]int{"flipped": 1, "skipped": 2}, nil }
	call := func(h http.Handler, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/cron/elections?token="+secret, http.NoBody)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		// Nothing but the header counts: not Vercel's own, not the user agent, not the query.
		req.Header.Set("x-vercel-cron-signature", secret)
		req.Header.Set("User-Agent", "vercel-cron/1.0")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	h := cron.Handler("cron.test", secret, run)

	for name, header := range map[string]string{"no header": "", "a wrong secret": "Bearer nope", "the bare secret": secret} {
		rec := call(h, header)
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != "unauthorized" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q (%v), want 401 unauthorized, not cached", name, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	// A secret that is too short refuses even a matching header.
	short := "short"
	if rec := call(cron.Handler("cron.test", short, run), "Bearer "+short); rec.Code != http.StatusUnauthorized {
		t.Errorf("a short secret answered %d, want 401", rec.Code)
	}
	if ran != 0 {
		t.Fatalf("the job ran %d times for callers that were refused", ran)
	}

	rec := call(h, "Bearer "+secret)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"flipped":1,"skipped":2}` || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("an authorized call answered %d %q %v, want the job's answer as JSON", rec.Code, rec.Body.String(), rec.Header())
	}
	if ran != 1 {
		t.Errorf("the job ran %d times, want once", ran)
	}
}

func TestHandlerFailureKeepsTheCauseOutOfTheReply(t *testing.T) {
	h := cron.Handler("cron.test", secret, func(context.Context) (any, error) {
		return nil, errors.New("connection to db.internal:5432 refused")
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error" {
		t.Errorf("a failed job answered %d %q, want 500 internal error", rec.Code, rec.Body.String())
	}
}

func TestHandlerGivesTheJobADeadline(t *testing.T) {
	var deadlineSet bool
	h := cron.Handler("cron.test", secret, func(ctx context.Context) (any, error) {
		_, deadlineSet = ctx.Deadline()
		return struct{}{}, nil
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+secret)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !deadlineSet {
		t.Error("the job was given no deadline")
	}
}

func TestARunDoesNotStopWhenTheClientHangsUp(t *testing.T) {
	// A send that worked must be marked, and a flip that committed announced, whether or not
	// anyone is left to read the answer: the run is bounded by RunTimeout, not by the client.
	for name, handler := range map[string]func(run func(context.Context) (any, error), text func(context.Context) bool) http.Handler{
		"Handler": func(run func(context.Context) (any, error), _ func(context.Context) bool) http.Handler {
			return cron.Handler("test", secret, run)
		},
		"TextHandler": func(_ func(context.Context) (any, error), text func(context.Context) bool) http.Handler {
			return cron.TextHandler("test", secret, text)
		},
	} {
		var sawErr error
		var sawDeadline time.Time
		observe := func(ctx context.Context) {
			sawErr = ctx.Err()
			sawDeadline, _ = ctx.Deadline()
		}
		h := handler(
			func(ctx context.Context) (any, error) { observe(ctx); return "ok", nil },
			func(ctx context.Context) bool { observe(ctx); return true },
		)
		hungUp, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequestWithContext(hungUp, http.MethodGet, "/", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+secret)

		h.ServeHTTP(httptest.NewRecorder(), req)

		if sawErr != nil || time.Until(sawDeadline) <= 0 || time.Until(sawDeadline) > cron.RunTimeout {
			t.Errorf("%s: the run saw error %v and deadline in %v, want a live context that ends within %v", name, sawErr, time.Until(sawDeadline), cron.RunTimeout)
		}
	}
}
