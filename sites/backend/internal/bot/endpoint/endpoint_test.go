package endpoint

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// ports: sites/discord-bot/src/discord/interactions-endpoint.test.ts, and the cases of
// the same file that the Go endpoint adds: it re-verifies what the TypeScript front
// forwards, and only answers a caller that holds the internal secret.
//
// Environment settings are set with t.Setenv, so these tests do not run in parallel.

var (
	signer       = testsupport.NewSigner()
	allowedGuild = testsupport.NumberedID(11)
	otherGuild   = testsupport.NumberedID(12)
	member       = testsupport.NumberedID(13)
	appID        = testsupport.NumberedID(14)
	interaction  = "interaction-token-that-must-not-be-logged"
	secret       = strings.Repeat("s", auth.MinSecretLen)
)

const wellFormedSignature = "abababababababababababababababababababababababababababababababababababababababababababababababababababababababababababababababababababab"

type obj = map[string]any

// fakeRouter stands in for the router: it answers what a test scripts, and records
// what it was asked to finish.
type fakeRouter struct {
	mu       sync.Mutex
	outcome  func() (handlers.Outcome, error)
	handled  []string
	finished []string
	tokens   []string
}

func (f *fakeRouter) Handle(_ context.Context, _ discord.GuildInteraction, verified discord.VerifiedInteraction, _ handlers.Dependencies) (handlers.Outcome, error) {
	f.mu.Lock()
	f.handled = append(f.handled, verified.ID())
	f.mu.Unlock()
	return f.outcome()
}

func (f *fakeRouter) Finish(_ context.Context, _ discord.GuildInteraction, verified discord.VerifiedInteraction, _ handlers.Dependencies) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finished = append(f.finished, verified.ID())
	f.tokens = append(f.tokens, verified.Token())
}

func (f *fakeRouter) finishedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.finished...)
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type rig struct {
	t       *testing.T
	handler http.Handler
	logs    *logBuffer
	now     time.Time
}

// newRig is the endpoint over a router, with the settings the TypeScript test starts from.
func newRig(t *testing.T, router Interactions) *rig {
	t.Helper()
	t.Setenv("DISCORD_PUBLIC_KEY", signer.PublicKeyHex)
	t.Setenv("DISCORD_APP_ID", appID)
	t.Setenv("ALLOWED_GUILD_IDS", allowedGuild)
	r := &rig{t: t, logs: &logBuffer{}, now: time.Now()}
	handler, err := New(Config{
		Router: router, Internal: auth.Internal(secret), Secret: secret,
		Log: slog.New(slog.NewJSONHandler(r.logs, nil)),
		Now: func() time.Time { return r.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	r.handler = handler
	return r
}

func realRouter(t *testing.T) *handlers.Router {
	t.Helper()
	router, _, err := handlers.Registry()
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func (r *rig) timestamp() string { return strconv.FormatInt(r.now.Unix(), 10) }

// request is what the TypeScript front sends: the raw body, Discord's two headers, and
// the internal secret.
type request struct {
	path      string
	body      []byte
	headers   map[string]string
	noSecret  bool
	method    string
	noHeaders []string
}

func (r *rig) do(q request) *httptest.ResponseRecorder {
	r.t.Helper()
	method := q.method
	if method == "" {
		method = http.MethodPost
	}
	path := q.path
	if path == "" {
		path = InteractionsPath
	}
	req := httptest.NewRequestWithContext(r.t.Context(), method, path, bytes.NewReader(q.body))
	if !q.noSecret {
		req.Header.Set(auth.InternalHeader, secret)
	}
	for name, value := range q.headers {
		req.Header.Set(name, value)
	}
	for _, name := range q.noHeaders {
		req.Header.Del(name)
	}
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec
}

// signedBody signs bytes as Discord would, at the rig's time.
func (r *rig) signedBody(body []byte) request {
	return request{body: body, headers: map[string]string{
		"x-signature-ed25519":   signer.Sign(r.timestamp(), body),
		"x-signature-timestamp": r.timestamp(),
	}}
}

func (r *rig) signed(payload any) request {
	body, err := json.Marshal(payload)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.signedBody(body)
}

func (r *rig) badlySigned(payload any) request {
	body, _ := json.Marshal(payload)
	return request{body: body, headers: map[string]string{
		"x-signature-ed25519": wellFormedSignature, "x-signature-timestamp": r.timestamp(),
	}}
}

func command(overrides obj) obj {
	payload := obj{
		"type": discord.InteractionApplicationCommand, "id": testsupport.NumberedID(6), "token": interaction,
		"channel": obj{"id": testsupport.NumberedID(7), "type": 0}, "application_id": appID, "guild_id": allowedGuild,
		"context": discord.ContextGuild, "authorizing_integration_owners": obj{"0": allowedGuild},
		"member": obj{"user": obj{"id": member}, "roles": []any{}, "permissions": "0"},
		"data":   obj{"type": discord.CommandTypeChatInput, "name": "ping"},
	}
	for k, v := range overrides {
		if v == nil {
			delete(payload, k)
		} else {
			payload[k] = v
		}
	}
	return payload
}

var ping = obj{"type": discord.InteractionPing}

func decode(t *testing.T, rec *httptest.ResponseRecorder) obj {
	t.Helper()
	var out obj
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("a body that is not JSON: %q", rec.Body.String())
	}
	return out
}

func equalJSON(t *testing.T, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got %s, want %s", g, w)
	}
}

var (
	fixedRefusalReply = obj{
		"type": discord.ResponseChannelMessageWithSource,
		"data": obj{
			"content": "You can't do that, or it doesn't exist.", "flags": discord.MessageFlagEphemeral | discord.MessageFlagSuppressEmbeds,
			"allowed_mentions": obj{"parse": []any{}, "users": []any{}},
		},
	}
	pongReply = obj{
		"type": discord.ResponseChannelMessageWithSource,
		"data": obj{
			"content": "Pong!", "flags": discord.MessageFlagEphemeral | discord.MessageFlagSuppressEmbeds,
			"allowed_mentions": obj{"parse": []any{}, "users": []any{}},
		},
	}
)

func TestSignatureChecks(t *testing.T) {
	t.Run("accepts a valid signature, needing only the public key", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		t.Setenv("ALLOWED_GUILD_IDS", "")
		t.Setenv("DISCORD_APP_ID", "")

		rec := r.do(r.signed(ping))

		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("status %d, content-type %q", rec.Code, rec.Header().Get("Content-Type"))
		}
		equalJSON(t, decode(t, rec), obj{"reply": obj{"type": discord.ResponsePong}})
	})

	t.Run("refuses a bad signature, even with the internal secret", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		if rec := r.do(r.badlySigned(command(nil))); rec.Code != 401 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	for _, missing := range []string{"x-signature-ed25519", "x-signature-timestamp"} {
		t.Run("refuses a request without "+missing, func(t *testing.T) {
			r := newRig(t, realRouter(t))
			q := r.signed(ping)
			q.noHeaders = []string{missing}
			if rec := r.do(q); rec.Code != 401 {
				t.Fatalf("status = %d", rec.Code)
			}
		})
	}

	t.Run("refuses a correctly signed timestamp older than 5 minutes, even with the internal secret", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		body, _ := json.Marshal(ping)
		stale := strconv.FormatInt(r.now.Unix()-301, 10)
		q := request{body: body, headers: map[string]string{"x-signature-ed25519": signer.Sign(stale, body), "x-signature-timestamp": stale}}
		if rec := r.do(q); rec.Code != 401 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("refuses a correctly signed timestamp too far ahead", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		body, _ := json.Marshal(ping)
		ahead := strconv.FormatInt(r.now.Unix()+301, 10)
		q := request{body: body, headers: map[string]string{"x-signature-ed25519": signer.Sign(ahead, body), "x-signature-timestamp": ahead}}
		if rec := r.do(q); rec.Code != 401 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("accepts a timestamp inside the window", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		body, _ := json.Marshal(ping)
		inside := strconv.FormatInt(r.now.Unix()-299, 10)
		q := request{body: body, headers: map[string]string{"x-signature-ed25519": signer.Sign(inside, body), "x-signature-timestamp": inside}}
		if rec := r.do(q); rec.Code != 200 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("decides from the signed payload alone, whatever forwarding headers say", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		q := r.signed(command(nil))
		q.headers["x-forwarded-host"] = "discord.com"
		q.headers["x-forwarded-for"] = "1.2.3.4"
		q.headers["x-vercel-id"] = "iad1::abc"
		rec := r.do(q)
		if rec.Code != 200 {
			t.Fatalf("status = %d", rec.Code)
		}
		equalJSON(t, decode(t, rec)["reply"], pongReply)
	})
}

func TestTheInternalSecret(t *testing.T) {
	for _, path := range []string{InteractionsPath, DeferredPath} {
		t.Run("answers nobody at "+path+" without the secret, however well the request is signed", func(t *testing.T) {
			router := &fakeRouter{outcome: func() (handlers.Outcome, error) { t.Error("the router ran"); return handlers.Outcome{}, nil }}
			r := newRig(t, router)
			q := r.signed(command(nil))
			q.path = path
			q.noSecret = true
			if rec := r.do(q); rec.Code != 401 || len(router.handled) != 0 {
				t.Fatalf("status = %d", rec.Code)
			}
		})
		t.Run("answers nobody at "+path+" with a wrong secret", func(t *testing.T) {
			r := newRig(t, &fakeRouter{outcome: func() (handlers.Outcome, error) { t.Error("the router ran"); return handlers.Outcome{}, nil }})
			q := r.signed(command(nil))
			q.path = path
			q.noSecret = true
			q.headers[auth.InternalHeader] = strings.Repeat("x", auth.MinSecretLen)
			if rec := r.do(q); rec.Code != 401 {
				t.Fatalf("status = %d", rec.Code)
			}
		})
	}

	t.Run("serves no one when the secret is too short to use", func(t *testing.T) {
		t.Setenv("DISCORD_PUBLIC_KEY", signer.PublicKeyHex)
		short := "short"
		handler, err := New(Config{Router: realRouter(t), Internal: auth.Internal(short), Secret: short})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InteractionsPath, nil)
		req.Header.Set(auth.InternalHeader, short)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("serves no one when no check is configured", func(t *testing.T) {
		handler, err := New(Config{Router: realRouter(t), Secret: secret})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InteractionsPath, nil)
		req.Header.Set(auth.InternalHeader, secret)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("answers only POST", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		if rec := r.do(request{method: http.MethodGet}); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET status = %d", rec.Code)
		}
		if rec := r.do(request{path: "/internal/discord/other"}); rec.Code != http.StatusNotFound {
			t.Fatalf("other path status = %d", rec.Code)
		}
	})
}

type countingBody struct {
	reads atomic.Int64
}

func (c *countingBody) Read([]byte) (int, error) {
	c.reads.Add(1)
	return 0, io.EOF
}

func TestRequestSize(t *testing.T) {
	t.Run("does not read an oversized unsigned POST", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		body := &countingBody{}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InteractionsPath, body)
		req.Header.Set(auth.InternalHeader, secret)
		req.Header.Set("Content-Length", strconv.Itoa(10*1024*1024))
		rec := httptest.NewRecorder()
		r.handler.ServeHTTP(rec, req)
		if rec.Code != 401 || body.reads.Load() != 0 {
			t.Fatalf("status %d after %d reads", rec.Code, body.reads.Load())
		}
	})

	for _, tt := range []struct {
		size   int
		status int
	}{{discord.MaxBodyBytes, 200}, {discord.MaxBodyBytes + 1, 413}} {
		t.Run("answers a signed body of "+strconv.Itoa(tt.size)+" bytes with "+strconv.Itoa(tt.status), func(t *testing.T) {
			r := newRig(t, realRouter(t))
			start, _ := json.Marshal(ping)
			body := append(start, bytes.Repeat([]byte(" "), tt.size-len(start))...)
			if rec := r.do(r.signedBody(body)); rec.Code != tt.status {
				t.Fatalf("status = %d", rec.Code)
			}
		})
	}

	t.Run("refuses a declared length over the limit before reading, and a length that is not a number", func(t *testing.T) {
		for _, length := range []string{strconv.Itoa(discord.MaxBodyBytes + 1), "1e1", "-1", "10, 10"} {
			r := newRig(t, realRouter(t))
			q := r.signed(ping)
			q.headers["Content-Length"] = length
			if rec := r.do(q); rec.Code != 413 {
				t.Fatalf("length %q: status = %d", length, rec.Code)
			}
		}
	})
}

func TestHostileJSONThatIsCorrectlySigned(t *testing.T) {
	t.Run("does not let a duplicate type turn a command into a PING", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		body, _ := json.Marshal(command(nil))
		text := `{"type":1,` + string(body[1:])
		rec := r.do(r.signedBody([]byte(text)))
		equalJSON(t, decode(t, rec)["reply"], pongReply)
	})

	t.Run("does not read fields through __proto__", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		rest := command(obj{"guild_id": nil, "member": nil})
		body, _ := json.Marshal(rest)
		text := strings.TrimSuffix(string(body), "}") + `,"__proto__":{"guild_id":"` + allowedGuild + `","member":{"user":{"id":"` + member + `"}}}}`
		if rec := r.do(r.signedBody([]byte(text))); rec.Code != 403 {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("answers a body that is not JSON with 400, and one that is not UTF-8 as well", func(t *testing.T) {
		for _, body := range [][]byte{[]byte("not json"), {0xff, 0xfe, 0x7b}} {
			r := newRig(t, realRouter(t))
			if rec := r.do(r.signedBody(body)); rec.Code != 400 {
				t.Fatalf("status = %d for %q", rec.Code, body)
			}
		}
	})
}

func TestAccess(t *testing.T) {
	t.Run("answers /ping privately and with no mentions", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		rec := r.do(r.signed(command(nil)))
		if rec.Code != 200 {
			t.Fatalf("status = %d", rec.Code)
		}
		equalJSON(t, decode(t, rec), obj{"reply": pongReply})
	})

	for _, tt := range []struct {
		name      string
		overrides obj
	}{
		{"a guild that is not allowed", obj{"guild_id": otherGuild}},
		{"another application", obj{"application_id": testsupport.NumberedID(15)}},
		{"a DM context", obj{"context": discord.ContextBotDM}},
		{"a user install", obj{"authorizing_integration_owners": obj{"1": member}}},
		{"a member id that is not an ID", obj{"member": obj{"user": obj{"id": "1"}}}},
		{"a token of two dots", obj{"token": ".."}},
	} {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			r := newRig(t, realRouter(t))
			rec := r.do(r.signed(command(tt.overrides)))
			if rec.Code != 403 || strings.TrimSpace(rec.Body.String()) != "forbidden" {
				t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("does not repeat member names in its reply", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		hostile := "@everyone [phish](https://evil.example)"
		who := obj{
			"nick": hostile, "roles": []any{}, "permissions": "0",
			"user": obj{"id": member, "username": hostile, "global_name": hostile},
		}
		rec := r.do(r.signed(command(obj{"member": who})))
		if rec.Code != 200 || strings.Contains(rec.Body.String(), "phish") {
			t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
		}
	})

	for _, tt := range []struct {
		name      string
		overrides obj
	}{
		{"an unknown command", obj{"data": obj{"type": 1, "name": "unknown"}}},
		{"a user command named ping", obj{"data": obj{"type": 2, "name": "ping"}}},
		{"a member of the wrong shape", obj{"member": obj{"user": obj{"id": member}, "roles": "x"}}},
	} {
		t.Run("gives "+tt.name+" the fixed private refusal", func(t *testing.T) {
			r := newRig(t, realRouter(t))
			rec := r.do(r.signed(command(tt.overrides)))
			equalJSON(t, decode(t, rec), obj{"reply": fixedRefusalReply})
		})
	}
}

// answers builds a router that acknowledges, as a route with work to do.
func deferring(reply func() discord.Body[discord.DirectResponse]) *fakeRouter {
	return &fakeRouter{outcome: func() (handlers.Outcome, error) {
		return handlers.Outcome{Reply: reply(), Deferred: true}, nil
	}}
}

func TestWorkDoneAfterTheReply(t *testing.T) {
	t.Run("acknowledges privately, then finishes what the sealed answer carries, once, with the same interaction", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		q := r.signed(command(obj{"data": obj{"type": 1, "name": "setup"}}))

		rec := r.do(q)

		got := decode(t, rec)
		equalJSON(t, got["reply"], obj{"type": discord.ResponseDeferredChannelMessageWithSource, "data": obj{"flags": discord.MessageFlagEphemeral}})
		sealed, _ := got["deferred"].(string)
		if sealed == "" {
			t.Fatalf("answer = %v, want a sealed request", got)
		}
		if len(router.finishedIDs()) != 0 {
			t.Fatal("finished before it was asked to")
		}

		second := r.do(request{path: DeferredPath, body: []byte(sealed)})

		if second.Code != http.StatusNoContent {
			t.Fatalf("deferred status = %d: %s", second.Code, second.Body.String())
		}
		requireEqual(t, router.finishedIDs(), []string{testsupport.NumberedID(6)})
		requireEqual(t, router.tokens, []string{interaction})
	})

	t.Run("does not defer what the router answered at once", func(t *testing.T) {
		r := newRig(t, realRouter(t))
		got := decode(t, r.do(r.signed(command(nil))))
		if _, deferred := got["deferred"]; deferred {
			t.Fatalf("answer = %v", got)
		}
	})

	t.Run("seals the token: nothing in the answer holds it in the clear", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		rec := r.do(r.signed(command(nil)))
		sealed, _ := decode(t, rec)["deferred"].(string)
		raw, err := base64.RawURLEncoding.DecodeString(sealed)
		if err != nil {
			t.Fatalf("the sealed text is not base64url: %v", err)
		}
		for _, text := range []string{rec.Body.String(), sealed, string(raw)} {
			if strings.Contains(text, interaction) || strings.Contains(text, "token") {
				t.Fatalf("the answer holds the token or the body in the clear: %.80q", text)
			}
		}
		for name, values := range rec.Header() {
			if strings.Contains(strings.Join(values, ""), interaction) {
				t.Fatalf("header %s holds the token", name)
			}
		}
	})

	t.Run("seals each answer differently", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		q := r.signed(command(nil))
		first, _ := decode(t, r.do(q))["deferred"].(string)
		second, _ := decode(t, r.do(q))["deferred"].(string)
		if first == second {
			t.Fatal("two answers share a sealed text")
		}
	})

	t.Run("refuses a sealed request after its signature has gone stale", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		sealed, _ := decode(t, r.do(r.signed(command(nil))))["deferred"].(string)

		r.now = r.now.Add(301 * time.Second)
		rec := r.do(request{path: DeferredPath, body: []byte(sealed)})

		if rec.Code != 401 || len(router.finishedIDs()) != 0 {
			t.Fatalf("status = %d, finished %v", rec.Code, router.finishedIDs())
		}
	})

	t.Run("refuses a sealed request for a guild that is no longer allowed", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		sealed, _ := decode(t, r.do(r.signed(command(nil))))["deferred"].(string)

		t.Setenv("ALLOWED_GUILD_IDS", otherGuild)
		rec := r.do(request{path: DeferredPath, body: []byte(sealed)})

		if rec.Code != 403 || len(router.finishedIDs()) != 0 {
			t.Fatalf("status = %d, finished %v", rec.Code, router.finishedIDs())
		}
	})

	t.Run("refuses anything that is not what the first answer sealed", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)
		q := r.signed(command(nil))
		sealed, _ := decode(t, r.do(q))["deferred"].(string)
		flipped := []byte(sealed)
		flipped[len(flipped)/2] ^= 1 // one bit of the ciphertext
		other, err := newSealer(strings.Repeat("o", auth.MinSecretLen))
		if err != nil {
			t.Fatal(err)
		}
		foreign, err := other.seal(signedRequest{signature: wellFormedSignature, timestamp: r.timestamp(), body: q.body})
		if err != nil {
			t.Fatal(err)
		}

		for name, body := range map[string][]byte{
			"a flipped bit":                flipped,
			"a raw signed body":            q.body,
			"a sealed text of another key": []byte(foreign),
			"nothing":                      nil,
			"text that is not base64":      []byte("%%%"),
			"a truncated sealed text":      []byte(sealed[:10]),
		} {
			rec := r.do(request{path: DeferredPath, body: body})
			if rec.Code != 400 {
				t.Errorf("%s: status = %d", name, rec.Code)
			}
		}
		if len(router.finishedIDs()) != 0 {
			t.Fatalf("finished %v", router.finishedIDs())
		}
	})

	t.Run("refuses an oversized deferred request without opening it", func(t *testing.T) {
		r := newRig(t, deferring(discord.DeferredEphemeralReply))
		rec := r.do(request{path: DeferredPath, body: bytes.Repeat([]byte("a"), maxSealedBytes+1)})
		if rec.Code != 400 {
			t.Fatalf("status = %d", rec.Code)
		}
	})
}

func TestResponsesThatCouldPostPublicly(t *testing.T) {
	text, err := safetext.EscapeUserText("canary text", 0)
	if err != nil {
		t.Fatal(err)
	}
	input := discord.MessageInput{Content: text}
	reply, err := discord.NewInteractionReply(input)
	if err != nil {
		t.Fatal(err)
	}
	update, err := discord.NewUpdateMessage(input)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]discord.Body[discord.DirectResponse]{
		"interactionReply": discord.Body[discord.DirectResponse](reply),
		"updateMessage":    discord.Body[discord.DirectResponse](update),
		"deferredReply":    discord.Body[discord.DirectResponse](discord.DeferredReply()),
	} {
		t.Run("refuses to return "+name+", even if a handler produces one", func(t *testing.T) {
			router := &fakeRouter{outcome: func() (handlers.Outcome, error) { return handlers.Outcome{Reply: body}, nil }}
			r := newRig(t, router)

			rec := r.do(r.signed(command(nil)))

			if rec.Code != 500 || strings.TrimSpace(rec.Body.String()) != "internal error" {
				t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestFailures(t *testing.T) {
	for _, name := range []string{"DISCORD_PUBLIC_KEY", "DISCORD_APP_ID", "ALLOWED_GUILD_IDS"} {
		t.Run("fails closed when "+name+" is not configured", func(t *testing.T) {
			r := newRig(t, realRouter(t))
			q := r.signed(command(nil))
			t.Setenv(name, "")
			if rec := r.do(q); rec.Code != 500 {
				t.Fatalf("status = %d", rec.Code)
			}
		})
	}

	t.Run("answers a router failure with 500, and logs the failure's type and nothing it holds", func(t *testing.T) {
		router := &fakeRouter{outcome: func() (handlers.Outcome, error) {
			return handlers.Outcome{}, errors.New("text with " + interaction)
		}}
		r := newRig(t, router)
		rec := r.do(r.signed(command(nil)))
		if rec.Code != 500 || strings.TrimSpace(rec.Body.String()) != "internal error" || strings.Contains(r.logs.String(), interaction) {
			t.Fatalf("status %d, body %q, log %s", rec.Code, rec.Body.String(), r.logs.String())
		}
	})

	t.Run("never logs the body, the token or a setting's value", func(t *testing.T) {
		router := deferring(discord.DeferredEphemeralReply)
		r := newRig(t, router)

		sealed, _ := decode(t, r.do(r.signed(command(nil))))["deferred"].(string)
		r.do(request{path: DeferredPath, body: []byte(sealed)})
		r.do(r.signed(command(obj{"guild_id": otherGuild})))
		r.do(r.badlySigned(command(nil)))
		r.do(request{path: DeferredPath, body: []byte("not sealed")})
		t.Setenv("ALLOWED_GUILD_IDS", "not-a-guild-id")
		r.do(r.signed(command(nil)))

		// The configuration failure is the one outcome that writes a log line.
		lines := strings.Split(strings.TrimSpace(r.logs.String()), "\n")
		output := r.logs.String()
		if len(lines) != 1 || !strings.Contains(output, "ALLOWED_GUILD_IDS") || strings.Contains(output, interaction) ||
			strings.Contains(output, "not-a-guild-id") || strings.Contains(output, sealed) || strings.Contains(output, wellFormedSignature) {
			t.Fatalf("log = %s", output)
		}
	})
}

func TestSealing(t *testing.T) {
	s, err := newSealer(secret)
	if err != nil {
		t.Fatal(err)
	}
	request := signedRequest{signature: wellFormedSignature, timestamp: "1700000000", body: []byte("line one\nline two\n\n")}

	t.Run("opens what it sealed, newlines in the body included", func(t *testing.T) {
		sealed, err := s.seal(request)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.open(sealed)
		if err != nil || got.signature != request.signature || got.timestamp != request.timestamp || !bytes.Equal(got.body, request.body) {
			t.Fatalf("opened %+v, %v", got, err)
		}
	})

	t.Run("does not open under another secret, nor with the secret's whitespace the only difference", func(t *testing.T) {
		sealed, _ := s.seal(request)
		other, _ := newSealer(strings.Repeat("o", auth.MinSecretLen))
		if _, err := other.open(sealed); err == nil {
			t.Fatal("opened under another secret")
		}
		same, _ := newSealer("  " + secret + "\r\n")
		if _, err := same.open(sealed); err != nil {
			t.Fatalf("a secret saved with a trailing newline did not open it: %v", err)
		}
	})
}

func requireEqual(t *testing.T, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got %s, want %s", g, w)
	}
}
