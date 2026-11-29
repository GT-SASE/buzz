package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/endpoint"
)

// The bot's two routes sit behind the internal secret and nothing else, and on no path
// a public rewrite sends here.
func TestBotRoutesAnswerOnlyTheInternalSecret(t *testing.T) {
	mux := newMux(build{}, nil)
	if err := mountBot(mux, nil, testSecret); err != nil {
		t.Fatal(err)
	}
	post := func(path string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for _, path := range []string{endpoint.InteractionsPath, endpoint.DeferredPath} {
		if !strings.HasPrefix(path, "/internal/") {
			t.Errorf("%s is not under /internal, so a public rewrite could reach it", path)
		}
		t.Run(path, func(t *testing.T) {
			for name, headers := range map[string]map[string]string{
				"no secret":    nil,
				"wrong secret": {auth.InternalHeader: strings.Repeat("x", auth.MinSecretLen)},
			} {
				if rec := post(path, headers); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "internal secret required") {
					t.Errorf("%s: status %d, body %q", name, rec.Code, rec.Body.String())
				}
			}
			// With the secret it is the signature that stops an unsigned request.
			rec := post(path, map[string]string{auth.InternalHeader: testSecret})
			if rec.Code == http.StatusNotFound || strings.Contains(rec.Body.String(), "internal secret required") {
				t.Errorf("with the secret: status %d, body %q", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("an unsigned request is refused even with the secret", func(t *testing.T) {
		rec := post(endpoint.InteractionsPath, map[string]string{auth.InternalHeader: testSecret})
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid request signature") {
			t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("answers nobody when the secret is unusable", func(t *testing.T) {
		mux := newMux(build{}, nil)
		if err := mountBot(mux, nil, "short"); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, endpoint.InteractionsPath, strings.NewReader("{}"))
		req.Header.Set(auth.InternalHeader, "short")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d", rec.Code)
		}
	})
}

func TestTheBotDatabaseIsOptional(t *testing.T) {
	t.Setenv("DISCORD_BOT_DATABASE_URL", "")
	store, err := openBot(t.Context())
	if err != nil || store != nil {
		t.Fatalf("openBot = %v, %v, want nothing and no error", store, err)
	}
}
