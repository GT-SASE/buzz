package main

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const announcementPath = "/api/public/buzz.v1.PublicService/Announcement"

// publicStack is the real routes with /rpc behind its secret and /api/public
// beside it, over a stack whose Authenticate would make any caller a super admin
// and counts how often it is asked. The public mount keeps answers for ttl.
func publicStack(t *testing.T, asked *atomic.Int32, live stack, ttl time.Duration) *gin.Engine {
	t.Helper()
	live.cfg.Internal = auth.Internal(testSecret)
	live.cfg.Authenticate = func(context.Context, http.Header) (*rpc.Caller, error) {
		asked.Add(1)
		return &rpc.Caller{ID: "root", Email: "root@example.com", Role: "SUPER_ADMIN"}, nil
	}
	engine := newEngine(build{}, nil)
	if err := mountRPC(engine, live); err != nil {
		t.Fatal(err)
	}
	if _, err := mountPublic(engine, live, ttl); err != nil {
		t.Fatal(err)
	}
	return engine
}

// unusedPool is a pool that has never dialed, for a test whose calls are all
// refused before a handler could use it.
func unusedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), "postgres://nobody@127.0.0.1:1/none")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// credentials are everything a caller could bring to be taken for someone.
func credentials(r *http.Request) {
	r.Header.Set(auth.InternalHeader, testSecret)
	r.Header.Set("Cookie", "__Secure-authjs.session-token=anything; authjs.session-token=anything")
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("c", 40))
}

func send(t *testing.T, h http.Handler, method, path, body string, with ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, f := range with {
		f(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The anonymous mount serves PublicService and nothing else, and /rpc serves
// everything but PublicService: with every credential a caller could bring, a
// method of any other service is not found under /api/public, and a public
// method is not found under /rpc. So the only way to an officer's method is
// still the secret and a session.
func TestPublicMountServesOnlyPublicMethodsAndRPCServesNone(t *testing.T) {
	var asked atomic.Int32
	engine := publicStack(t, &asked, stack{pool: unusedPool(t)}, 0)
	var public, private int
	eachMethodOf(t, func(method string, access buzzv1.Access) {
		if access == buzzv1.Access_ACCESS_PUBLIC {
			public++
			if rec := send(t, engine, http.MethodPost, "/rpc"+method, "{}", credentials); rec.Code != http.StatusNotFound {
				t.Errorf("/rpc%s: got %d, want 404: a public method is mounted behind the secret", method, rec.Code)
			}
			return
		}
		private++
		for name, with := range map[string][]func(*http.Request){"anonymous": nil, "with every credential": {credentials}} {
			if rec := send(t, engine, http.MethodPost, "/api/public"+method, "{}", with...); rec.Code != http.StatusNotFound {
				t.Errorf("/api/public%s %s: got %d %s, want 404: a method that needs a role is mounted on the anonymous path", method, name, rec.Code, rec.Body.String())
			}
		}
	})
	if public == 0 || private == 0 {
		t.Fatalf("%d public and %d other methods in the registry, so this checks nothing", public, private)
	}
	if got := asked.Load(); got != 0 {
		t.Errorf("Authenticate ran %d times, want never: none of these calls is routed to a handler", got)
	}
}

// What a caller brings does not make /api/public ask who they are, and the mount
// takes POST and nothing else, reads little, sets no CORS header and is never
// cached. None of this needs a database: the handler is never reached.
func TestPublicMountIsAnonymousPostOnlyAndSmall(t *testing.T) {
	var asked atomic.Int32
	engine := publicStack(t, &asked, stack{pool: unusedPool(t)}, 0)

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		rec := send(t, engine, method, announcementPath, "{}", credentials, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s: got %d (Allow %q), want 405 with Allow: POST", method, rec.Code, rec.Header().Get("Allow"))
		}
		if h := rec.Header().Get("Access-Control-Allow-Origin"); h != "" {
			t.Errorf("%s: Access-Control-Allow-Origin = %q, want none", method, h)
		}
	}

	big := send(t, engine, http.MethodPost, announcementPath, `{"pad":"`+strings.Repeat("a", 8<<10)+`"}`)
	if !strings.Contains(big.Body.String(), `"resource_exhausted"`) {
		t.Errorf("an 8 KiB body: got %d %s, want resource_exhausted", big.Code, big.Body.String())
	}
	if rec := send(t, engine, http.MethodPost, announcementPath, "{}", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); rec.Code < 400 || rec.Code >= 500 {
		t.Errorf("a text/plain body: got %d, want a 4xx from Connect", rec.Code)
	}
	if rec := send(t, engine, http.MethodPost, "/api/public/buzz.v1.PublicService/Nope", "{}"); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown method: got %d, want 404", rec.Code)
	}
	if rec := send(t, engine, http.MethodPost, "/api/public/", "{}"); rec.Code != http.StatusNotFound {
		t.Errorf("the bare prefix: got %d, want 404", rec.Code)
	}
	// A path that needs cleaning never reaches /rpc from here, or anything else.
	for _, path := range []string{
		"/api/public/../rpc/buzz.v1.AuthService/Whoami", "/api/public/%2e%2e/rpc/buzz.v1.AuthService/Whoami",
		"/api/public%2Fbuzz.v1.PublicService%2FAnnouncement", "/api/public//buzz.v1.PublicService/Announcement",
		"/api/public/buzz.v1.PublicService//Announcement", "/api/public/./buzz.v1.PublicService/Announcement",
	} {
		if rec := send(t, engine, http.MethodPost, path, "{}", credentials); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, rec.Code)
		}
	}
	if got := asked.Load(); got != 0 {
		t.Errorf("Authenticate ran %d times for /api/public, want never", got)
	}
}

// The banner over the wire: the same answer whoever asks and whatever they
// bring, JSON that a browser or the web's own client can read, and never cached.
func TestPublicMountAnswersTheBannerToAnyone(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	var asked atomic.Int32
	engine := publicStack(t, &asked, stack{pool: pool}, 0)

	answer := func(with ...func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		rec := send(t, engine, http.MethodPost, announcementPath, "{}", with...)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d %s, want 200", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
		return rec
	}

	if body := answer().Body.String(); strings.TrimSpace(body) != "{}" {
		t.Errorf("with no banner: %s, want {}", body)
	}

	if _, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_page (slug, title, description, body, published) VALUES ('site-banner', ' Spring kickoff is Thursday. ', 'See the calendar', '/events', true)`); err != nil {
		t.Fatal(err)
	}
	var want, got struct {
		Banner struct {
			Message   string `json:"message"`
			LinkLabel string `json:"linkLabel"`
			LinkHref  string `json:"linkHref"`
			UpdatedAt string `json:"updatedAt"`
		} `json:"banner"`
	}
	anonymous := answer().Body.Bytes()
	if err := json.Unmarshal(anonymous, &want); err != nil {
		t.Fatal(err)
	}
	if b := want.Banner; b.Message != "Spring kickoff is Thursday." || b.LinkLabel != "See the calendar" || b.LinkHref != "/events" || b.UpdatedAt == "" {
		t.Fatalf("banner = %+v, want the trimmed message, its link and a version", b)
	}
	rec := answer(credentials)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got != want {
		t.Errorf("with every credential: %s (%v), want the anonymous answer %s", rec.Body.String(), err, anonymous)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("Authenticate ran %d times, want never", n)
	}

	// The same call under /rpc is not found, with the secret or without.
	for _, with := range [][]func(*http.Request){nil, {credentials}} {
		if rec := send(t, engine, http.MethodPost, "/rpc/buzz.v1.PublicService/Announcement", "{}", with...); rec.Code != http.StatusNotFound && rec.Code != http.StatusUnauthorized {
			t.Errorf("/rpc: got %d, want 404 or 401", rec.Code)
		}
	}
}

// A server with no DATABASE_URL has no handler to build on a nil pool: the
// mount is left out, so a call is a plain 404 and not a panic with a stack in the
// log.
func TestPublicMountIsSkippedWithoutADatabase(t *testing.T) {
	var asked atomic.Int32
	engine := publicStack(t, &asked, stack{}, 0)
	if rec := send(t, engine, http.MethodPost, announcementPath, "{}"); rec.Code != http.StatusNotFound {
		t.Errorf("got %d %s, want 404", rec.Code, rec.Body.String())
	}
}

// The caller's own deadline never reaches a handler: connect-go would turn it
// into the context's, and a millisecond of it fails every read the call starts.
func TestPublicMountDropsTheCallersDeadline(t *testing.T) {
	var seen http.Header
	engine := gin.New()
	engine.POST("/x", forAnonymous, func(c *gin.Context) { seen = c.Request.Header.Clone() })
	rec := send(t, engine, http.MethodPost, "/x", "{}", func(r *http.Request) {
		r.Header.Set("Connect-Timeout-Ms", "1")
		r.Header.Set("Grpc-Timeout", "1n")
		r.Header.Set("X-Other", "kept")
	})
	if seen.Get("Connect-Timeout-Ms") != "" || seen.Get("Grpc-Timeout") != "" || seen.Get("X-Other") != "kept" {
		t.Errorf("handler saw %v, want no deadline header and the rest as sent", seen)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// With a deadline of a millisecond, a call is answered like any other and writes
// nothing to the log, whatever the database takes.
func TestPublicMountAnswersACallerWhoSetsAMillisecondDeadline(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	var asked atomic.Int32
	var log strings.Builder
	engine := publicStack(t, &asked, stack{pool: pool, cfg: rpc.Config{Log: &log}}, 0)
	for _, header := range []string{"Connect-Timeout-Ms", "Grpc-Timeout"} {
		rec := send(t, engine, http.MethodPost, announcementPath, "{}", func(r *http.Request) { r.Header.Set(header, "1") })
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
			t.Errorf("%s: got %d %s, want 200 {}", header, rec.Code, rec.Body.String())
		}
	}
	if log.Len() != 0 {
		t.Errorf("log = %q, want nothing", log.String())
	}
}

// The public mount keeps an answer for its ttl, so a flood of calls is one query
// and not a pool of them; a mount with no ttl sees a write at once. Only the
// internet and a build see the one that keeps: nothing else is mounted on it.
func TestPublicMountKeepsAnAnswerForItsTTL(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	var asked atomic.Int32
	keeping := publicStack(t, &asked, stack{pool: pool}, time.Hour)
	fresh := publicStack(t, &asked, stack{pool: pool}, 0)
	body := func(engine *gin.Engine) string {
		t.Helper()
		rec := send(t, engine, http.MethodPost, announcementPath, "{}")
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d %s, want 200", rec.Code, rec.Body.String())
		}
		return strings.TrimSpace(rec.Body.String())
	}

	if got := body(keeping); got != "{}" {
		t.Fatalf("with no banner: %s, want {}", got)
	}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_page (slug, title, published) VALUES ('site-banner', 'Kickoff', true)`); err != nil {
		t.Fatal(err)
	}
	if got := body(keeping); got != "{}" {
		t.Errorf("a mount with a ttl, after a write: %s, want the answer it kept", got)
	}
	if got := body(fresh); !strings.Contains(got, `"message":"Kickoff"`) {
		t.Errorf("a mount with no ttl, after a write: %s, want the new banner at once", got)
	}
}

// A database that fails is a 500 that says nothing about it, and the cause is in
// the log; the web reads it as an error and keeps no empty banner.
func TestPublicMountFailsClosedAndQuietly(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	pool.Close()
	var asked atomic.Int32
	var log strings.Builder
	engine := publicStack(t, &asked, stack{pool: pool, cfg: rpc.Config{Log: &log}}, 0)

	rec := send(t, engine, http.MethodPost, announcementPath, "{}")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Internal server error.") {
		t.Fatalf("got %d %s, want 500 Internal server error.", rec.Code, rec.Body.String())
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "pool") || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("the body %q names the failure", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store on a failure too", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(log.String(), `"event":"rpc.error"`) || !strings.Contains(log.String(), "PublicService/Announcement") {
		t.Errorf("log = %q, want one rpc.error line for the call", log.String())
	}
}

// Every method of PublicService, as it is posted to /api/public: the same answer
// to anyone, whatever they bring, never kept by a proxy, and holding nothing
// private that sits in the same tables (a check-in key, a session, a draft, an
// archived event, a pending candidate). A method added to the service is called
// here with no change to this test, with an empty body unless it is given one;
// the ones that take a slug or an id are asked about a row that exists, so the
// answer is not an empty one that holds nothing.
func TestEveryPublicMethodAnswersAnonymouslyAndHoldsNothingPrivate(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	for _, q := range []string{
		`INSERT INTO buzz_user (id, email, role, name) VALUES ('officer', 'zqxofficer@example.test', 'SUPER_ADMIN', 'Boss'), ('seated', 'zqxseated@example.test', 'MEMBER', 'Seated')`,
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('ZQXSESSION', 'officer', now() + interval '1 day')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt") VALUES
			('openevent', 'Open', now() + interval '1 day', 'ZQXKEY27', 'officer', null),
			('goneevent', 'ZQXARCHIVED', now() + interval '1 day', 'ZQXKEY28', 'officer', now())`,
		`INSERT INTO buzz_page (id, slug, title, body, published, "createdById") VALUES
			('p1', 'open-page', 'Open page', 'Open body', true, 'officer'),
			('p2', 'draft-page', 'ZQXDRAFT', 'ZQXDRAFT', false, 'officer')`,
		`INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ('old-address', 'p1')`,
		`INSERT INTO buzz_committee_cycle (id, "closesAt", "createdById") VALUES ('fall-2026', now() + interval '1 day', 'officer')`,
		`INSERT INTO buzz_election (id, year, title, phase) VALUES ('e', '9999-9999', 'Board', 'published')`,
		`INSERT INTO buzz_election_position (id, "electionId", title) VALUES ('pos', 'e', 'President')`,
		`INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ('c', 'pos', 'seated', 'ZQXSTATEMENT', 'approved')`,
		`INSERT INTO buzz_election_ballot (id, "positionId", "candidateId") VALUES ('b', 'pos', 'c')`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var asked atomic.Int32
	engine := publicStack(t, &asked, stack{pool: pool}, 0)

	bodies := map[string]string{
		"/buzz.v1.PublicService/Page":         `{"slug":"open-page"}`,
		"/buzz.v1.PublicService/PageRedirect": `{"slug":"old-address"}`,
		"/buzz.v1.PublicService/Event":        `{"id":"openevent"}`,
	}
	methods := 0
	eachMethodOf(t, func(method string, access buzzv1.Access) {
		if access != buzzv1.Access_ACCESS_PUBLIC {
			return
		}
		methods++
		body := cmp.Or(bodies[method], "{}")
		ask := func(with ...func(*http.Request)) string {
			t.Helper()
			rec := send(t, engine, http.MethodPost, "/api/public"+method, body, with...)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: got %d %s, want 200", method, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s: Cache-Control = %q, want no-store", method, got)
			}
			return strings.TrimSpace(rec.Body.String())
		}
		anonymous := ask()
		if anonymous == "{}" && method != "/buzz.v1.PublicService/Announcement" {
			t.Errorf("%s: answered nothing for a row that exists", method)
		}
		if withEverything := ask(credentials); withEverything != anonymous {
			t.Errorf("%s: with every credential %s, want the anonymous answer %s", method, withEverything, anonymous)
		}
		for _, private := range []string{"zqx", "example.test", "officer", "created"} {
			if strings.Contains(strings.ToLower(anonymous), private) {
				t.Errorf("%s holds %q: %s", method, private, anonymous)
			}
		}
		if rec := send(t, engine, http.MethodPost, "/rpc"+method, body, credentials); rec.Code != http.StatusNotFound {
			t.Errorf("/rpc%s: got %d, want 404", method, rec.Code)
		}
	})
	if methods < 8 {
		t.Fatalf("%d public methods in the registry, want the banner and the seven reads", methods)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("Authenticate ran %d times, want never", n)
	}
}
