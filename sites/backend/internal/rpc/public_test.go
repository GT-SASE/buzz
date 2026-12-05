package rpc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// postTo sends body to path of h as a Connect JSON call, with the given headers.
func postTo(t *testing.T, h http.Handler, path, body string, headers map[string]string) (int, reply) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	r := reply{status: rec.Code}
	// A path nothing is mounted on is the ServeMux's plain 404, not a Connect error.
	if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, r
}

// anyone sends what a hostile caller would: the internal secret, a session
// cookie, and every header the private mount reads to find out who is calling.
var anyone = map[string]string{
	"X-Test-Role":     "SUPER_ADMIN",
	"X-Test-Inside":   "yes",
	"X-Buzz-Internal": "anything",
	"Cookie":          "__Secure-authjs.session-token=anything",
}

// The anonymous mount answers a public method to a caller who brings nothing,
// and still asks nobody who they are: whatever the request says, the handler
// has no caller and Authenticate is never called.
func TestPublicMuxAnswersEveryoneAndAsksNoOne(t *testing.T) {
	var asked int
	var callerErr error
	probes := []probe{{name: "Open", access: buzzv1.Access_ACCESS_PUBLIC, run: func(ctx context.Context) error {
		_, callerErr = CallerFrom(ctx)
		return nil
	}}}
	m := NewMux(Config{
		Public:   true,
		Internal: func(http.Header) bool { return false }, // ignored: there is no secret here
		Authenticate: func(context.Context, http.Header) (*Caller, error) {
			asked++
			return &Caller{ID: "root", Role: "SUPER_ADMIN"}, nil
		},
	})
	files := probeFiles(t, probes)
	m.files = files
	if err := m.Register(probeService(files, probes)); err != nil {
		t.Fatal(err)
	}

	for name, headers := range map[string]map[string]string{"nothing": nil, "everything": anyone} {
		callerErr = nil
		if status, r := postTo(t, m, PublicPrefix+"/test.v1.Probe/Open", "{}", headers); status != http.StatusOK {
			t.Errorf("%s: %d %s %q, want success", name, status, r.Code, r.Message)
		}
		if callerErr == nil {
			t.Errorf("%s: the handler had a caller", name)
		}
	}
	if asked != 0 {
		t.Errorf("Authenticate ran %d times, want never", asked)
	}
	// It serves under its own prefix only.
	if status, _ := postTo(t, m, Prefix+"/test.v1.Probe/Open", "{}", nil); status != http.StatusNotFound {
		t.Errorf("under /rpc: %d, want 404", status)
	}
}

// Each Mux refuses to register what the other serves: a public method has no
// role on the secret-gated mount, and any other method would answer, on the
// anonymous one, a caller nobody has identified.
func TestEachMuxRefusesTheOtherMuxsMethods(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg   Config
		probe probe
	}{
		"a public method on /rpc":       {Config{Internal: allowAll}, probe{name: "Open", access: buzzv1.Access_ACCESS_PUBLIC}},
		"a member method on public":     {Config{Public: true}, probe{name: "Member", access: buzzv1.Access_ACCESS_MEMBER}},
		"an officer method on public":   {Config{Public: true}, probe{name: "Officer", access: buzzv1.Access_ACCESS_OFFICER}},
		"an unguarded method on public": {Config{Public: true}, probe{name: "Bare"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewMux(tc.cfg)
			files := probeFiles(t, []probe{tc.probe})
			m.files = files
			err := m.Register(probeService(files, []probe{tc.probe}))
			if err == nil || !strings.Contains(err.Error(), "test.v1.Probe."+tc.probe.name) {
				t.Fatalf("Register = %v, want an error naming test.v1.Probe.%s", err, tc.probe.name)
			}
		})
	}
	// And the two do take their own.
	for name, tc := range map[string]struct {
		cfg   Config
		probe probe
	}{
		"a public method on public": {Config{Public: true}, probe{name: "Open", access: buzzv1.Access_ACCESS_PUBLIC}},
		"a member method on /rpc":   {Config{Internal: allowAll}, probe{name: "Member", access: buzzv1.Access_ACCESS_MEMBER}},
	} {
		m := NewMux(tc.cfg)
		files := probeFiles(t, []probe{tc.probe})
		m.files = files
		if err := m.Register(probeService(files, []probe{tc.probe})); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Register is the first guard and the interceptors are the second: a handler
// built with one mount's options but never registered still refuses a method of
// the other kind, so a closure that skips Register changes nothing.
func TestTheInterceptorsRefuseTheOtherKindOfMethodToo(t *testing.T) {
	ran := 0
	count := func(context.Context) error { ran++; return nil }
	asAnyone := func(context.Context, http.Header) (*Caller, error) {
		return &Caller{ID: "root", Role: "SUPER_ADMIN"}, nil
	}
	for name, tc := range map[string]struct {
		cfg    Config
		access buzzv1.Access
	}{
		"a public method behind the secret": {Config{Internal: allowAll, Authenticate: asAnyone}, buzzv1.Access_ACCESS_PUBLIC},
		"a member method on public":         {Config{Public: true}, buzzv1.Access_ACCESS_MEMBER},
		"an officer method on public":       {Config{Public: true, Authenticate: asAnyone}, buzzv1.Access_ACCESS_OFFICER},
	} {
		probes := []probe{{name: "Method", access: tc.access, run: count}}
		files := probeFiles(t, probes)
		_, h := probeService(files, probes)(NewMux(tc.cfg).opts...)
		status, r := postTo(t, h, "/test.v1.Probe/Method", "{}", nil)
		if status != http.StatusForbidden || r.Code != connect.CodePermissionDenied.String() || r.Message != "No access rule for this method." {
			t.Errorf("%s: %d %s %q, want permission_denied with no access rule", name, status, r.Code, r.Message)
		}
	}
	if ran != 0 {
		t.Fatalf("a handler ran %d times", ran)
	}
}

// Nobody who is not signed in has a reason to send more than a few short fields,
// and an anonymous body is read whole, so the anonymous mount reads 4 KiB.
func TestPublicMuxReadsLittle(t *testing.T) {
	probes := []probe{{name: "Open", access: buzzv1.Access_ACCESS_PUBLIC}}
	m := NewMux(Config{Public: true})
	files := probeFiles(t, probes)
	m.files = files
	if err := m.Register(probeService(files, probes)); err != nil {
		t.Fatal(err)
	}
	pad := func(n int) string { return `{"pad":"` + strings.Repeat("a", n) + `"}` }
	if _, r := postTo(t, m, PublicPrefix+"/test.v1.Probe/Open", pad(publicMaxReadBytes), nil); r.Code != "resource_exhausted" {
		t.Errorf("a body over %d bytes: %q, want resource_exhausted", publicMaxReadBytes, r.Code)
	}
	// Under the cap the body is read; Connect's JSON drops a field the message lacks.
	if status, r := postTo(t, m, PublicPrefix+"/test.v1.Probe/Open", pad(100), nil); status != http.StatusOK {
		t.Errorf("a small body: %d %s, want success", status, r.Code)
	}
}
