// ports: tests/api/auth-session.test.ts (what a session reveals to its holder)
// ports: tests/api/admin-actions.test.ts (the MEMBER, ADMIN and SUPER_ADMIN gates)
package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

var testSecret = strings.Repeat("s", MinSecretLen)

func TestInternal(t *testing.T) {
	header := func(v string) http.Header {
		h := http.Header{}
		if v != "" {
			h.Set(InternalHeader, v)
		}
		return h
	}
	for name, tc := range map[string]struct {
		secret string
		header string
		want   bool
	}{
		"the secret":                    {testSecret, testSecret, true},
		"no header":                     {testSecret, "", false},
		"another secret":                {testSecret, strings.ToUpper(testSecret), false},
		"a prefix":                      {testSecret, testSecret[:31], false},
		"one character more":            {testSecret, testSecret + "0", false},
		"saved with a CRLF":             {testSecret + "\r\n", testSecret, true},
		"31 characters, sent back":      {testSecret[:31], testSecret[:31], false},
		"unset, no header":              {"", "", false},
		"unset, any header":             {"", testSecret, false},
		"blank, no header":              {strings.Repeat(" ", 40), "", false},
		"32 characters of the same one": {strings.Repeat("a", 32), strings.Repeat("a", 32), true},
	} {
		if got := Internal(tc.secret)(header(tc.header)); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

// gates is test.v1.Gates, one method per access level. Generated code cannot
// express it, because the only service so far is AuthService, so the test builds
// the descriptor and registers it for rpc.Mux.Register to find.
var gates = sync.OnceValue(func() protoreflect.ServiceDescriptor {
	svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Gates")}
	for name, level := range map[string]buzzv1.Access{
		"Member":     buzzv1.Access_ACCESS_MEMBER,
		"Officer":    buzzv1.Access_ACCESS_OFFICER,
		"SuperAdmin": buzzv1.Access_ACCESS_SUPER_ADMIN,
	} {
		m := &descriptorpb.MethodDescriptorProto{
			Name:       proto.String(name),
			InputType:  proto.String(".google.protobuf.Empty"),
			OutputType: proto.String(".google.protobuf.Empty"),
			Options:    &descriptorpb.MethodOptions{},
		}
		proto.SetExtension(m.Options, buzzv1.E_Access, level)
		svc.Method = append(svc.Method, m)
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       proto.String("test/v1/gates.proto"),
		Package:    proto.String("test.v1"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/empty.proto"},
		Service:    []*descriptorpb.ServiceDescriptorProto{svc},
	}, protoregistry.GlobalFiles)
	if err == nil {
		err = protoregistry.GlobalFiles.RegisterFile(fd)
	}
	if err != nil {
		panic(err)
	}
	return fd.Services().Get(0)
})

// rig is the real Mux, sessions and AuthService on a fresh database, plus
// test.v1.Gates, whose handlers count how often they run.
type rig struct {
	pool    *pgxpool.Pool
	mux     *rpc.Mux
	log     bytes.Buffer
	reached atomic.Int32
}

// Tests that can run beside the others call testdb.Parallel before this; one that uses
// t.Setenv (cookie_test.go) cannot, so it stays out of the helper.
func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{pool: pool}
	r.mux = rpc.NewMux(rpc.Config{
		Log:          &r.log,
		Internal:     Internal(testSecret),
		Authenticate: NewSessions(pool).Authenticate,
	})
	if err := r.mux.Register(func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAuthServiceHandler(Service{}, o...)
	}); err != nil {
		t.Fatal(err)
	}
	sd := gates()
	if err := r.mux.Register(func(o ...connect.HandlerOption) (string, http.Handler) {
		inner := http.NewServeMux()
		for i := range sd.Methods().Len() {
			md := sd.Methods().Get(i)
			path := "/test.v1.Gates/" + string(md.Name())
			inner.Handle(path, connect.NewUnaryHandler(path,
				func(context.Context, *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
					r.reached.Add(1)
					return connect.NewResponse(&emptypb.Empty{}), nil
				}, connect.WithSchema(md), connect.WithHandlerOptions(o...)))
		}
		return "/test.v1.Gates/", inner
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

// user inserts a member with role and returns their id. name is NULL when empty.
func (r *rig) user(t *testing.T, id, role, name string) string {
	t.Helper()
	var n *string
	if name != "" {
		n = &name
	}
	_, err := r.pool.Exec(t.Context(),
		`INSERT INTO buzz_user (id, email, name, role) VALUES ($1, $2, $3, $4)`,
		id, id+"@gatech.edu", n, role)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// session gives userID a session that expires after ttl (negative: already) and
// returns its token.
func (r *rig) session(t *testing.T, userID string, ttl time.Duration) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(b)
	_, err := r.pool.Exec(t.Context(),
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + $3 * interval '1 second')`,
		token, userID, ttl.Seconds())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

type reply struct {
	status int
	body   map[string]any
}

func (r *rig) call(t *testing.T, procedure, token string) reply {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, rpc.Prefix+procedure, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(InternalHeader, testSecret)
	if token != "" {
		req.Header.Set(SessionHeader, token)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	out := reply{status: rec.Code, body: map[string]any{}}
	if err := json.Unmarshal(rec.Body.Bytes(), &out.body); err != nil {
		t.Fatalf("%s: body %q: %v", procedure, rec.Body.String(), err)
	}
	return out
}

// refused asserts a reply is the Connect error code with message.
func refused(t *testing.T, what string, got reply, code, message string) {
	t.Helper()
	if got.body["code"] != code || got.body["message"] != message {
		t.Errorf("%s: got %d %v, want %s %q", what, got.status, got.body, code, message)
	}
}

const (
	whoami  = buzzv1connect.AuthServiceWhoamiProcedure
	member  = "/test.v1.Gates/Member"
	officer = "/test.v1.Gates/Officer"
	super   = "/test.v1.Gates/SuperAdmin"
)

// Whoami says who the session belongs to and nothing else: no token, and each
// member sees their own row. A missing, unknown or expired token is
// Unauthenticated.
func TestWhoami(t *testing.T) {
	testdb.Parallel(t)
	r := newRig(t)
	ada := r.user(t, "ada", "ADMIN", "Ada")
	grace := r.user(t, "grace", "MEMBER", "")
	adaToken := r.session(t, ada, time.Hour)
	graceToken := r.session(t, grace, time.Hour)

	got := r.call(t, whoami, adaToken)
	want := map[string]any{"id": "ada", "email": "ada@gatech.edu", "name": "Ada", "role": "ROLE_ADMIN"}
	if got.status != http.StatusOK || !jsonEqual(got.body, want) {
		t.Errorf("signed in: got %d %v, want %v", got.status, got.body, want)
	}
	if b, _ := json.Marshal(got.body); strings.Contains(string(b), adaToken) {
		t.Errorf("the reply carries the session token: %s", b)
	}

	got = r.call(t, whoami, graceToken)
	want = map[string]any{"id": "grace", "email": "grace@gatech.edu", "role": "ROLE_MEMBER"} // name is NULL
	if got.status != http.StatusOK || !jsonEqual(got.body, want) {
		t.Errorf("another member, no name: got %d %v, want %v", got.status, got.body, want)
	}

	for name, token := range map[string]string{
		"no token":      "",
		"unknown token": "not-a-session",
		"not UTF-8":     "\xff",
		"expired":       r.session(t, ada, -time.Second),
	} {
		got := r.call(t, whoami, token)
		refused(t, name, got, "unauthenticated", "UNAUTHORIZED")
		if got.status != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, got.status)
		}
	}
}

func jsonEqual(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// Each role reaches its level and the ones below, and is refused above it
// before the handler runs, with the messages trpc.ts sends.
func TestRoleGates(t *testing.T) {
	testdb.Parallel(t)
	r := newRig(t)
	const ok = ""
	for _, tc := range []struct {
		role                     string
		member, officer, superAd string // the refusal message, or ok
	}{
		{"MEMBER", ok, "Officer access required.", "Super admin access required."},
		{"ADMIN", ok, ok, "Super admin access required."},
		{"SUPER_ADMIN", ok, ok, ok},
	} {
		token := r.session(t, r.user(t, strings.ToLower(tc.role), tc.role, ""), time.Hour)
		for procedure, want := range map[string]string{member: tc.member, officer: tc.officer, super: tc.superAd} {
			before := r.reached.Load()
			got := r.call(t, procedure, token)
			ran := r.reached.Load() - before
			if want == ok {
				if got.status != http.StatusOK || ran != 1 {
					t.Errorf("%s on %s: got %d %v, ran %d, want success", tc.role, procedure, got.status, got.body, ran)
				}
				continue
			}
			refused(t, tc.role+" on "+procedure, got, "permission_denied", want)
			if ran != 0 {
				t.Errorf("%s on %s: the handler ran %d times", tc.role, procedure, ran)
			}
		}
	}
	for _, p := range []string{member, officer, super} {
		before := r.reached.Load()
		refused(t, "anonymous on "+p, r.call(t, p, ""), "unauthenticated", "UNAUTHORIZED")
		if r.reached.Load() != before {
			t.Errorf("anonymous on %s reached the handler", p)
		}
	}
}

// A demotion takes effect on the caller's very next call, because the role is
// read from the database each time, not carried in the session.
func TestDemotionTakesEffectOnTheNextCall(t *testing.T) {
	testdb.Parallel(t)
	r := newRig(t)
	id := r.user(t, "officer", "ADMIN", "")
	token := r.session(t, id, time.Hour)

	if got := r.call(t, officer, token); got.status != http.StatusOK {
		t.Fatalf("before: %d %v", got.status, got.body)
	}
	if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_user SET role = 'MEMBER' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	refused(t, "after the demotion", r.call(t, officer, token), "permission_denied", "Officer access required.")
	if got := r.call(t, whoami, token); got.body["role"] != "ROLE_MEMBER" {
		t.Errorf("whoami after the demotion: %v, want ROLE_MEMBER", got.body)
	}
}

// member.revokeSessions deletes the member's session rows. Every token then
// stops working on the next call, and another member's session is untouched.
func TestRevokedSessionsStopWorkingOnTheNextCall(t *testing.T) {
	testdb.Parallel(t)
	r := newRig(t)
	id := r.user(t, "revoked", "MEMBER", "")
	other := r.user(t, "bystander", "MEMBER", "")
	laptop, phone := r.session(t, id, time.Hour), r.session(t, id, time.Hour)
	bystander := r.session(t, other, time.Hour)

	for _, token := range []string{laptop, phone} {
		if got := r.call(t, whoami, token); got.status != http.StatusOK {
			t.Fatalf("before: %d %v", got.status, got.body)
		}
	}
	if _, err := r.pool.Exec(t.Context(), `DELETE FROM buzz_session WHERE "userId" = $1`, id); err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"laptop": laptop, "phone": phone} {
		refused(t, name, r.call(t, whoami, token), "unauthenticated", "UNAUTHORIZED")
	}
	if got := r.call(t, whoami, bystander); got.status != http.StatusOK {
		t.Errorf("another member's session: %d %v, want it to survive", got.status, got.body)
	}
}

// A database that cannot answer is not "anonymous": the caller gets an internal
// error, and the log keeps the cause but never the session token or the secret.
func TestDatabaseFailureIsNotAnonymous(t *testing.T) {
	testdb.Parallel(t)
	r := newRig(t)
	token := r.session(t, r.user(t, "ada", "MEMBER", ""), time.Hour)
	refused(t, "officer method as a member", r.call(t, officer, token), "permission_denied", "Officer access required.")
	r.pool.Close()

	got := r.call(t, whoami, token)
	refused(t, "pool closed", got, "internal", "Internal server error.")

	logged := r.log.String()
	if !strings.Contains(logged, "auth: session lookup") {
		t.Errorf("the log lacks the cause: %q", logged)
	}
	for _, secret := range []string{token, testSecret} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log holds a credential: %q", logged)
		}
	}
}
