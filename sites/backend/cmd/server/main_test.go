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

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec
}

func TestVersion(t *testing.T) {
	rec := get(t, newMux(build{Version: "3.0.12", Commit: "abc1234"}, nil), "/api/backend/version")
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
	rec := get(t, newMux(build{}, nil), "/healthz")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q, want 200 \"ok\"", rec.Code, rec.Body.String())
	}
}

func TestHealthzDB(t *testing.T) {
	t.Parallel()
	t.Run("answers ok when the probe passes", func(t *testing.T) {
		t.Parallel()
		rec := get(t, newMux(build{}, func(context.Context) error { return nil }), "/healthz/db")
		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("got %d %q, want 200 \"ok\"", rec.Code, rec.Body.String())
		}
	})

	t.Run("answers 503 and leaks no detail when it fails", func(t *testing.T) {
		t.Parallel()
		secret := "failed to connect to host=ep-secret.neon.tech user=app"
		rec := get(t, newMux(build{}, func(context.Context) error { return errors.New(secret) }), "/healthz/db")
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
	mux := newMux(build{}, probe)

	if rec := get(t, mux, "/healthz/db"); rec.Code != http.StatusOK {
		t.Fatalf("with a database: status = %d, want 200", rec.Code)
	}
	pool.Close()
	if rec := get(t, mux, "/healthz/db"); rec.Code != http.StatusServiceUnavailable {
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
	mux := newMux(build{}, nil)
	s := stack{cfg: rpc.Config{Internal: auth.Internal(secret)}}
	if err := mountRPC(mux, s, &s); err != nil {
		t.Fatal(err)
	}
	return mux
}

// eachMethod calls fn with "/<service>/<method>" for every method of every
// service in the contract, not only the ones written so far.
func eachMethod(t *testing.T, fn func(method string)) {
	t.Helper()
	calls := 0
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			for j := range sd.Methods().Len() {
				calls++
				fn("/" + string(sd.FullName()) + "/" + string(sd.Methods().Get(j).Name()))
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
	mux := rpcServer(t, testSecret)
	eachMethod(t, func(method string) {
		if rec := post(t, mux, "/rpc"+method, testSecret); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthenticated"`) || strings.Contains(rec.Body.String(), "Internal secret") {
			t.Errorf("/rpc%s: got %d %s, want 401 unauthenticated from the access check", method, rec.Code, rec.Body.String())
		}
		if rec := post(t, mux, method, testSecret); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404: a service is mounted outside /rpc", method, rec.Code)
		}
	})
}

// A call that carries rpc.ShadowHeader is answered by the shadow stack, every
// other by the live one, and the shadow stack is as guarded as the live one.
func TestShadowCallsGoToTheShadowStack(t *testing.T) {
	signedInAs := func(id string) rpc.Authenticate {
		return func(context.Context, http.Header) (*rpc.Caller, error) {
			return &rpc.Caller{ID: id, Email: id + "@example.com", Role: "MEMBER"}, nil
		}
	}
	live := stack{cfg: rpc.Config{Internal: auth.Internal(testSecret), Authenticate: signedInAs("live")}}
	shadow := stack{cfg: rpc.Config{Internal: auth.Internal(testSecret), Authenticate: signedInAs("shadow")}}
	whoami := func(h http.Handler, shadowHeader, secret string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/rpc/buzz.v1.AuthService/Whoami", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.InternalHeader, secret)
		if shadowHeader != "" {
			req.Header.Set(rpc.ShadowHeader, shadowHeader)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	idOf := func(rec *httptest.ResponseRecorder) string {
		var body struct{ ID string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%d %s: %v", rec.Code, rec.Body.String(), err)
		}
		return body.ID
	}

	mux := newMux(build{}, nil)
	if err := mountRPC(mux, live, &shadow); err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{"": "live", "1": "shadow", "0": "live", "true": "live"} {
		if got := idOf(whoami(mux, header, testSecret)); got != want {
			t.Errorf("%s %q: answered by %q, want %q", rpc.ShadowHeader, header, got, want)
		}
	}
	// The header opens nothing: the secret is checked on the shadow stack too.
	if rec := whoami(mux, "1", "wrong"); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Internal secret required.") {
		t.Errorf("shadow call with a wrong secret: %d %s, want 401 Internal secret required.", rec.Code, rec.Body.String())
	}

	// With no read-only pool, shadow calls get 503 and live calls are unaffected.
	mux = newMux(build{}, nil)
	if err := mountRPC(mux, live, nil); err != nil {
		t.Fatal(err)
	}
	if rec := whoami(mux, "1", testSecret); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("shadow call with no shadow stack: %d, want 503", rec.Code)
	}
	if got := idOf(whoami(mux, "", testSecret)); got != "live" {
		t.Errorf("live call with no shadow stack: answered by %q", got)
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
		mux := rpcServer(t, tc.server)
		eachMethod(t, func(method string) {
			rec := post(t, mux, "/rpc"+method, tc.header)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Internal secret required.") {
				t.Errorf("%s: /rpc%s: got %d %s, want 401 Internal secret required.", name, method, rec.Code, rec.Body.String())
			}
		})
	}
}
