package rpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// A request that is not from the Next app is refused before the Mux routes it,
// decodes its body, or asks who the caller is: a SUPER_ADMIN session, a garbage
// body and an unknown path all get the same 401, and no handler runs.
func TestMuxRefusesOutsiders(t *testing.T) {
	ran := 0
	m := newProbeMux(t, []probe{{name: "Member", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
		ran++
		return nil
	}}})
	m.internal = func(h http.Header) bool { return h.Get("X-Test-Inside") == "yes" }

	for name, tc := range map[string]struct {
		path, body string
		inside     string
	}{
		"no header":         {path: "/test.v1.Probe/Member", body: "{}"},
		"wrong header":      {path: "/test.v1.Probe/Member", body: "{}", inside: "no"},
		"garbage body":      {path: "/test.v1.Probe/Member", body: "\x00not json"},
		"unknown service":   {path: "/test.v1.Nothing/Member", body: "{}"},
		"path outside /rpc": {path: "/../healthz", body: "{}"},
	} {
		m.log.Reset()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Prefix+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "SUPER_ADMIN")
		if tc.inside != "" {
			req.Header.Set("X-Test-Inside", tc.inside)
		}
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthenticated"`) || !strings.Contains(rec.Body.String(), "Internal secret required.") {
			t.Errorf("%s: got %d %s, want 401 unauthenticated", name, rec.Code, rec.Body.String())
		}
		line := lastLine(t, &m.log)
		if line["level"] != "warn" || line["event"] != "rpc.error" || line["code"] != "unauthenticated" || line["userId"] != nil {
			t.Errorf("%s: log %v, want a warn rpc.error for unauthenticated with no user", name, line)
		}
	}
	if ran != 0 {
		t.Fatalf("a handler ran %d times for outsiders", ran)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Prefix+"/test.v1.Probe/Member", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Role", "MEMBER")
	req.Header.Set("X-Test-Inside", "yes")
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ran != 1 {
		t.Fatalf("from inside: got %d, ran %d, want 200 and 1", rec.Code, ran)
	}
}

// A Mux built without an Internal check serves no one, so forgetting to wire
// the secret refuses everything instead of opening everything.
func TestMuxWithoutInternalRefusesEveryone(t *testing.T) {
	m := newProbeMux(t, []probe{{name: "Member", access: buzzv1.Access_ACCESS_MEMBER}})
	m.internal = nil
	if got := post(t, m, "/test.v1.Probe/Member", "SUPER_ADMIN"); got.status != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", got.status)
	}
}

// A handler reads the user from the context and gets the caller the access
// interceptor admitted; outside the Mux there is none.
func TestCallerFrom(t *testing.T) {
	var got Caller
	var err error
	m := newProbeMux(t, []probe{{name: "Member", access: buzzv1.Access_ACCESS_MEMBER, run: func(ctx context.Context) error {
		got, err = CallerFrom(ctx)
		return nil
	}}})
	if r := post(t, m, "/test.v1.Probe/Member", "ADMIN"); r.status != http.StatusOK {
		t.Fatalf("status %d", r.status)
	}
	if err != nil || got.ID != "u1" || got.Role != "ADMIN" {
		t.Fatalf("CallerFrom = %+v, %v, want u1 ADMIN", got, err)
	}
	if _, err := CallerFrom(t.Context()); err == nil {
		t.Fatal("CallerFrom on a bare context succeeded")
	}
}

// A member method acts for the caller, who comes from the session, so its
// request must not carry a user to act for. A field named user_id would let one
// member read or change another's rows.
func TestMemberRequestsCarryNoUserID(t *testing.T) {
	protoregistry.GlobalFiles.RangeFilesByPackage("buzz.v1", func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			for j := range sd.Methods().Len() {
				md := sd.Methods().Get(j)
				if accessOf(md) != buzzv1.Access_ACCESS_MEMBER {
					continue
				}
				if md.Input().Fields().ByName("user_id") != nil {
					t.Errorf("%s is a member method whose request has a user_id field", md.FullName())
				}
			}
		}
		return true
	})
}
