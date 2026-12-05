package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/endpoint"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The bot's two routes sit behind the internal secret and nothing else, and on no path
// a public rewrite sends here.
func TestBotRoutesAnswerOnlyTheInternalSecret(t *testing.T) {
	engine := newEngine(build{}, nil)
	if err := mountBot(engine, nil, testSecret); err != nil {
		t.Fatal(err)
	}
	post := func(path string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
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
		engine := newEngine(build{}, nil)
		if err := mountBot(engine, nil, "short"); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, endpoint.InteractionsPath, strings.NewReader("{}"))
		req.Header.Set(auth.InternalHeader, "short")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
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

// A bot that cannot be set up turns only its own routes off.
func TestABotThatCannotStartTurnsOnlyItselfOff(t *testing.T) {
	for name, tt := range map[string]struct {
		url   string
		mount func(*gin.Engine, *bot.Store, string) error
	}{
		"a database URL that does not parse": {"postgres://marker-host-value:notaport/db", mountBot},
		"routes that cannot be built":        {"", func(*gin.Engine, *bot.Store, string) error { return errors.New("marker-detail-value") }},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			t.Setenv("DISCORD_BOT_DATABASE_URL", tt.url)
			engine := newEngine(build{Version: "3.0.12"}, nil)

			_, stop := startBotWith(t.Context(), engine, testSecret, tt.mount)
			stop()

			do := func(method, path, secret string) *httptest.ResponseRecorder {
				req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
				if secret != "" {
					req.Header.Set(auth.InternalHeader, secret)
				}
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				return rec
			}
			if rec := do(http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
				t.Errorf("the rest of the server answers %d", rec.Code)
			}
			if rec := do(http.MethodPost, endpoint.InteractionsPath, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("without the secret: %d, want 401", rec.Code)
			}
			for _, path := range []string{endpoint.InteractionsPath, endpoint.DeferredPath} {
				rec := do(http.MethodPost, path, testSecret)
				if rec.Code != http.StatusServiceUnavailable || strings.TrimSpace(rec.Body.String()) != "the bot is unavailable" {
					t.Errorf("%s with the secret: %d %q, want the fixed 503", path, rec.Code, rec.Body.String())
				}
			}
			out := logs.String()
			if !strings.Contains(out, "the bot is off") || strings.Contains(out, "marker-host-value") || strings.Contains(out, "marker-detail-value") {
				t.Errorf("log = %s", out)
			}
		})
	}
}
