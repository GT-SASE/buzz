package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func TestMain(m *testing.M) {
	// Debug mode, Gin's default, prints every route a test mounts.
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec
}

func TestVersion(t *testing.T) {
	rec := get(t, newEngine(build{Version: "3.0.12", Commit: "abc1234"}, nil), "/api/backend/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q, want application/json", ct)
	}
	var got build
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := (build{Version: "3.0.12", Commit: "abc1234"}); got != want {
		t.Fatalf("body = %+v, want %+v", got, want)
	}
}

// A build with no ldflags (Vercel's Go build is one) reports the repo version
// from package.json, not "dev"; a build that knows a fuller one reports that.
func TestCurrentBuildReportsTheRepoVersion(t *testing.T) {
	t.Setenv("VERCEL_GIT_COMMIT_SHA", "0123456789abcdef")
	raw, err := os.ReadFile("../../package.json")
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}

	if got := currentBuild(); got != (build{Version: pkg.Version, Commit: "0123456"}) || got.Version == "dev" {
		t.Fatalf("currentBuild() = %+v, want version %q and commit 0123456", got, pkg.Version)
	}

	before := version
	t.Cleanup(func() { version = before })
	version = "3.0.12"
	if got := currentBuild().Version; got != "3.0.12" {
		t.Fatalf("with -X main.version=3.0.12 the version = %q", got)
	}
}

func TestHealthz(t *testing.T) {
	rec := get(t, newEngine(build{}, nil), "/healthz")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q, want 200 \"ok\"", rec.Code, rec.Body.String())
	}
}

// The engine routes as net/http's mux did where a caller can tell: a GET route
// answers HEAD, a known path with the wrong method is 405 with its Allow header,
// a path with a slash its route lacks is 404 and not a redirect, and a subtree
// the bot or the RPC mux owns reaches the secret check whatever the path under it.
func TestEngineRoutesAsTheNetHTTPMuxDid(t *testing.T) {
	engine := newEngine(build{}, nil)
	if err := mountBot(engine, nil, testSecret); err != nil {
		t.Fatal(err)
	}
	if err := mountRPC(engine, stack{cfg: rpc.Config{Internal: auth.Internal(testSecret)}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, allow string
		want                int
	}{
		{http.MethodHead, "/healthz", "", http.StatusOK},
		{http.MethodPost, "/healthz", "GET, HEAD", http.StatusMethodNotAllowed},
		{http.MethodGet, "/healthz/", "", http.StatusNotFound},
		{http.MethodGet, "/nope", "", http.StatusNotFound},
		{http.MethodDelete, "/internal/discord/anything", "", http.StatusUnauthorized},
		{http.MethodGet, "/rpc/nope", "", http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, http.NoBody))
		if rec.Code != tc.want || rec.Header().Get("Allow") != tc.allow || rec.Header().Get("Location") != "" {
			t.Errorf("%s %s: %d (Allow %q, Location %q), want %d (Allow %q)", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), rec.Header().Get("Location"), tc.want, tc.allow)
		}
	}
}

// A path that needs cleaning is 404 whatever the caller holds. Gin routes on the
// path as sent, so without plainPath these would reach the handlers of /rpc,
// /internal/discord, the drain and the cron, behind secrets this test supplies.
func TestEngineRefusesPathsThatNeedCleaning(t *testing.T) {
	engine := newEngine(build{}, nil)
	if err := mountRPC(engine, stack{cfg: rpc.Config{Internal: auth.Internal(testSecret)}}); err != nil {
		t.Fatal(err)
	}
	if err := mountBot(engine, nil, testSecret); err != nil {
		t.Fatal(err)
	}
	cronSecret := strings.Repeat("c", 40)
	mountCron(engine, nil, nil, cronSecret)
	mountDrain(engine, nil, testSecret)

	serve := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.InternalHeader, testSecret)
		req.Header.Set("Authorization", "Bearer "+cronSecret)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{
		"/rpc/../api/backend/version", "/rpc/%2e%2e/api/backend/version", "/rpc/%2E%2E/healthz", "/rpc/.%2e/healthz",
		"/rpc/./buzz.v1.AuthService/Whoami", "/rpc/%2e/buzz.v1.AuthService/Whoami",
		"/rpc%2Fbuzz.v1.AuthService%2FWhoami", "/rpc%2fbuzz.v1.AuthService/Whoami", "/rpc/buzz.v1.AuthService%2FWhoami",
		"/internal%2Fdiscord%2Fx", "/internal/discord%2Fx", "/internal/election%2Fannouncements/drain",
		"/api/cron%2Felections", "/api/backend/../../rpc/x",
		"//healthz", "/healthz//", "/./healthz", "/a/../healthz", "/rpc//x", "/rpc/buzz.v1.AuthService//Whoami",
		"/internal/discord//interactions",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if rec := serve(method, path); rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
				t.Errorf("%s %s: %d (Location %q), want 404", method, path, rec.Code, rec.Header().Get("Location"))
			}
		}
	}

	// The same paths without the oddity are served: the check is on the path and nothing else.
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodGet, "/api/backend/version", http.StatusOK},
		{http.MethodPost, "/rpc/buzz.v1.AuthService/Whoami", http.StatusUnauthorized},
		{http.MethodPost, "/internal/discord/interactions", http.StatusUnauthorized},
		{http.MethodPost, drainPath, http.StatusServiceUnavailable},
		{http.MethodGet, electionsPath, http.StatusInternalServerError},
	} {
		if rec := serve(tc.method, tc.path); rec.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
}

func TestHealthzDB(t *testing.T) {
	t.Parallel()
	t.Run("answers ok when the probe passes", func(t *testing.T) {
		t.Parallel()
		rec := get(t, newEngine(build{}, func(context.Context) error { return nil }), "/healthz/db")
		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("got %d %q, want 200 \"ok\"", rec.Code, rec.Body.String())
		}
	})

	t.Run("answers 503 and leaks no detail when it fails", func(t *testing.T) {
		t.Parallel()
		secret := "failed to connect to host=ep-secret.neon.tech user=app"
		rec := get(t, newEngine(build{}, func(context.Context) error { return errors.New(secret) }), "/healthz/db")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(body, "ep-secret") || strings.Contains(body, "user=") {
			t.Fatalf("body %q leaks the error", body)
		}
	})
}

// With a real database behind it the probe answers 200, and after the pool is
// gone it answers 503.
func TestHealthzDBWithAPool(t *testing.T) {
	pool, _ := testdb.New(t)
	probe := func(ctx context.Context) error { return db.Check(ctx, pool, dbTimeout) }
	engine := newEngine(build{}, probe)

	if rec := get(t, engine, "/healthz/db"); rec.Code != http.StatusOK {
		t.Fatalf("with a database: status = %d, want 200", rec.Code)
	}
	pool.Close()
	if rec := get(t, engine, "/healthz/db"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("after the pool closed: status = %d, want 503", rec.Code)
	}
}

func TestCurrentBuildShortensCommit(t *testing.T) {
	t.Setenv("VERCEL_GIT_COMMIT_SHA", "0123456789abcdef")
	if got := currentBuild().Commit; got != "0123456" {
		t.Fatalf("commit = %q, want 0123456", got)
	}
}

// A request that is in flight when the context is cancelled still gets its
// answer, and run then returns nil.
func TestRunShutsDownGracefully(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inFlight := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inFlight)
		<-release
		_, _ = io.WriteString(w, "done")
	})
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, ln, h) }()

	body := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			body <- err.Error()
			return
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		body <- string(b)
	}()

	<-inFlight
	cancel()
	select {
	case err := <-stopped:
		t.Fatalf("run returned %v while a request was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "done" {
		t.Fatalf("response = %q, want done", got)
	}
	if err := <-stopped; err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
}

// testSecret is a BACKEND_INTERNAL_SECRET long enough to be accepted.
var testSecret = strings.Repeat("s", auth.MinSecretLen)

// rpcServer is the real routes with the services mounted behind a secret.
func rpcServer(t *testing.T, secret string) http.Handler {
	t.Helper()
	engine := newEngine(build{}, nil)
	s := stack{cfg: rpc.Config{Internal: auth.Internal(secret)}}
	if err := mountRPC(engine, s); err != nil {
		t.Fatal(err)
	}
	return engine
}

// eachMethod calls fn with "/<service>/<method>" for every method of every
// service in the contract, not only the ones written so far, but the public
// ones, which are the anonymous mount's (public_test.go).
func eachMethod(t *testing.T, fn func(method string)) {
	t.Helper()
	eachMethodOf(t, func(method string, access buzzv1.Access) {
		if access != buzzv1.Access_ACCESS_PUBLIC {
			fn(method)
		}
	})
}

// eachMethodOf calls fn with "/<service>/<method>" and the access level of every
// method of every service in the contract.
func eachMethodOf(t *testing.T, fn func(method string, access buzzv1.Access)) {
	t.Helper()
	calls := 0
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			for j := range sd.Methods().Len() {
				calls++
				md := sd.Methods().Get(j)
				access, _ := proto.GetExtension(md.Options(), buzzv1.E_Access).(buzzv1.Access)
				fn("/"+string(sd.FullName())+"/"+string(md.Name()), access)
			}
		}
		return true
	})
	if calls == 0 {
		t.Fatal("no service in the registry")
	}
}

func post(t *testing.T, h http.Handler, path, internal string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if internal != "" {
		req.Header.Set(auth.InternalHeader, internal)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Every method, from the Next app but with no session, refuses an anonymous
// caller under /rpc and is absent anywhere else. A service mounted without the
// Mux's options, mounted outside the Mux, or left unmounted fails here.
func TestRPCRefusesAnonymousCallers(t *testing.T) {
	engine := rpcServer(t, testSecret)
	eachMethod(t, func(method string) {
		if rec := post(t, engine, "/rpc"+method, testSecret); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthenticated"`) || strings.Contains(rec.Body.String(), "Internal secret") {
			t.Errorf("/rpc%s: got %d %s, want 401 unauthenticated from the access check", method, rec.Code, rec.Body.String())
		}
		if rec := post(t, engine, method, testSecret); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404: a service is mounted outside /rpc", method, rec.Code)
		}
	})
}

// A signed-in call under /rpc is answered as the caller its stack's Authenticate
// names.
func TestRPCAnswersAsTheAuthenticatedCaller(t *testing.T) {
	live := stack{cfg: rpc.Config{Internal: auth.Internal(testSecret), Authenticate: func(context.Context, http.Header) (*rpc.Caller, error) {
		return &rpc.Caller{ID: "live", Email: "live@example.com", Role: "MEMBER"}, nil
	}}}
	engine := newEngine(build{}, nil)
	if err := mountRPC(engine, live); err != nil {
		t.Fatal(err)
	}
	rec := post(t, engine, "/rpc/buzz.v1.AuthService/Whoami", testSecret)
	var body struct{ ID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.ID != "live" {
		t.Errorf("Whoami answered %d %s (%v), want the caller live", rec.Code, rec.Body.String(), err)
	}
}

// With the secret missing, wrong, too short or unset, no method answers: the
// Mux refuses before it reads the request. An unset secret must not match an
// absent header.
func TestRPCRefusesWithoutTheInternalSecret(t *testing.T) {
	short := testSecret[:auth.MinSecretLen-1]
	for name, tc := range map[string]struct{ server, header string }{
		"no header":         {server: testSecret},
		"wrong header":      {server: testSecret, header: short + "x"},
		"prefix of it":      {server: testSecret, header: short},
		"secret too short":  {server: short, header: short},
		"secret unset":      {server: ""},
		"secret only space": {server: strings.Repeat(" ", 40), header: ""},
	} {
		engine := rpcServer(t, tc.server)
		eachMethod(t, func(method string) {
			rec := post(t, engine, "/rpc"+method, tc.header)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Internal secret required.") {
				t.Errorf("%s: /rpc%s: got %d %s, want 401 Internal secret required.", name, method, rec.Code, rec.Body.String())
			}
		})
	}
}
