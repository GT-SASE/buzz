package rpc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
)

var update = flag.Bool("update", false, "rewrite access.golden")

// allowAll is an Internal check that lets every request in, for the tests that
// are about what the Mux does after the internal secret.
func allowAll(http.Header) bool { return true }

// probe describes one method of the test service test.v1.Probe. Its request and
// response are google.protobuf.Empty, or test.v1.Named when validated is set.
type probe struct {
	name      string
	access    buzzv1.Access
	stream    bool
	validated bool
	run       func(context.Context) error // nil: succeeds
}

// namedDesc is test.v1.Named: a message whose name must not be empty, a
// protovalidate rule. No message of the contract has a rule yet.
var namedDesc protoreflect.MessageDescriptor

// named is a request of type test.v1.Named, which connect needs as a Go type.
type named struct{ msg *dynamicpb.Message }

func (n *named) ProtoReflect() protoreflect.Message {
	if n.msg == nil {
		n.msg = dynamicpb.NewMessage(namedDesc)
	}
	return n.msg.ProtoReflect()
}

// probeFiles returns a registry holding test.v1.Probe, built at run time
// because generated code cannot express a method with no access option.
func probeFiles(t *testing.T, probes []probe) *protoregistry.Files {
	t.Helper()
	svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Probe")}
	for _, p := range probes {
		m := &descriptorpb.MethodDescriptorProto{
			Name:       proto.String(p.name),
			InputType:  proto.String(".google.protobuf.Empty"),
			OutputType: proto.String(".google.protobuf.Empty"),
		}
		if p.validated {
			m.InputType = proto.String(".test.v1.Named")
		}
		if p.access != buzzv1.Access_ACCESS_UNSPECIFIED {
			m.Options = &descriptorpb.MethodOptions{}
			proto.SetExtension(m.Options, buzzv1.E_Access, p.access)
		}
		if p.stream {
			m.ServerStreaming = proto.Bool(true)
		}
		svc.Method = append(svc.Method, m)
	}
	nameRules := &descriptorpb.FieldOptions{}
	proto.SetExtension(nameRules, validate.E_Field, &validate.FieldRules{
		Type: &validate.FieldRules_String_{String_: &validate.StringRules{MinLen: proto.Uint64(1)}},
	})
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       proto.String("test/v1/probe.proto"),
		Package:    proto.String("test.v1"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/empty.proto", "buf/validate/validate.proto"},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Named"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name:     proto.String("name"),
				Number:   proto.Int32(1),
				Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
				Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				JsonName: proto.String("name"),
				Options:  nameRules,
			}},
		}},
		Service: []*descriptorpb.ServiceDescriptorProto{svc},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	namedDesc = fd.Messages().ByName("Named")
	files := new(protoregistry.Files)
	if err := files.RegisterFile(fd); err != nil {
		t.Fatal(err)
	}
	return files
}

// probeService is what a generated NewXServiceHandler would return for
// test.v1.Probe.
func probeService(files *protoregistry.Files, probes []probe) func(...connect.HandlerOption) (string, http.Handler) {
	return func(opts ...connect.HandlerOption) (string, http.Handler) {
		d, _ := files.FindDescriptorByName("test.v1.Probe")
		methods := d.(protoreflect.ServiceDescriptor).Methods()
		inner := http.NewServeMux()
		for _, p := range probes {
			if p.stream {
				continue
			}
			path := "/test.v1.Probe/" + p.name
			schema := connect.WithSchema(methods.ByName(protoreflect.Name(p.name)))
			run := func(ctx context.Context) (*connect.Response[emptypb.Empty], error) {
				if p.run != nil {
					if err := p.run(ctx); err != nil {
						return nil, err
					}
				}
				return connect.NewResponse(&emptypb.Empty{}), nil
			}
			if p.validated {
				inner.Handle(path, connect.NewUnaryHandler(path,
					func(ctx context.Context, _ *connect.Request[named]) (*connect.Response[emptypb.Empty], error) {
						return run(ctx)
					}, schema, connect.WithHandlerOptions(opts...)))
				continue
			}
			inner.Handle(path, connect.NewUnaryHandler(path,
				func(ctx context.Context, _ *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
					return run(ctx)
				}, schema, connect.WithHandlerOptions(opts...)))
		}
		return "/test.v1.Probe/", inner
	}
}

// testMux keeps what the Mux logs. The tests call the Mux in-process, so the
// buffer needs no lock.
type testMux struct {
	*Mux
	log bytes.Buffer
}

// newProbeMux returns a Mux serving test.v1.Probe. A request names its role in
// the X-Test-Role header; none means anonymous.
func newProbeMux(t *testing.T, probes []probe) *testMux {
	t.Helper()
	m := &testMux{}
	m.Mux = NewMux(Config{
		Log:      &m.log,
		Internal: allowAll,
		Authenticate: func(_ context.Context, h http.Header) (*Caller, error) {
			if role := h.Get("X-Test-Role"); role != "" {
				return &Caller{ID: "u1", Role: role}, nil
			}
			return nil, nil
		},
	})
	files := probeFiles(t, probes)
	m.files = files
	if err := m.Register(probeService(files, probes)); err != nil {
		t.Fatal(err)
	}
	return m
}

type reply struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

// post sends an empty Connect JSON request to path as role.
func post(t *testing.T, h http.Handler, path, role string) reply {
	t.Helper()
	return postWith(t, t.Context(), h, path, role)
}

// postWith is post for a caller whose request carries ctx.
func postWith(t *testing.T, ctx context.Context, h http.Handler, path, role string) reply {
	t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, Prefix+path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	r := reply{status: rec.Code}
	if rec.Code != http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return r
}

func lastLine(t *testing.T, log *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &line); err != nil {
		t.Fatalf("log %q: %v", log.String(), err)
	}
	return line
}

func TestAccessLevels(t *testing.T) {
	probes := []probe{
		{name: "Member", access: buzzv1.Access_ACCESS_MEMBER},
		{name: "Officer", access: buzzv1.Access_ACCESS_OFFICER},
		{name: "SuperAdmin", access: buzzv1.Access_ACCESS_SUPER_ADMIN},
	}
	m := newProbeMux(t, probes)
	const (
		ok     = ""
		member = "Member access required."
		office = "Officer access required."
		super  = "Super admin access required."
		anon   = "UNAUTHORIZED"
	)
	for _, tc := range []struct {
		role                      string
		member, officer, superAdm string // the error message, or ok
	}{
		{"", anon, anon, anon},
		{"GUEST", member, office, super},
		{"MEMBER", ok, office, super},
		{"ADMIN", ok, ok, super},
		{"SUPER_ADMIN", ok, ok, ok},
	} {
		for method, want := range map[string]string{"Member": tc.member, "Officer": tc.officer, "SuperAdmin": tc.superAdm} {
			got := post(t, m, "/test.v1.Probe/"+method, tc.role)
			if want == ok {
				if got.status != http.StatusOK {
					t.Errorf("role %q on %s: %d %s %q, want success", tc.role, method, got.status, got.Code, got.Message)
				}
				continue
			}
			code := "permission_denied"
			if want == anon {
				code = "unauthenticated"
			}
			if got.Code != code || got.Message != want {
				t.Errorf("role %q on %s: %s %q, want %s %q", tc.role, method, got.Code, got.Message, code, want)
			}
		}
	}
}

func TestRegisterRefusesUnguardedMethods(t *testing.T) {
	for name, probes := range map[string][]probe{
		"no access option": {{name: "Open"}},
		"streaming":        {{name: "Watch", access: buzzv1.Access_ACCESS_MEMBER, stream: true}},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewMux(Config{})
			files := probeFiles(t, probes)
			m.files = files
			err := m.Register(probeService(files, probes))
			if err == nil || !strings.Contains(err.Error(), "test.v1.Probe."+probes[0].name) {
				t.Fatalf("Register = %v, want an error naming test.v1.Probe.%s", err, probes[0].name)
			}
		})
	}
}

// waitForCaller is a handler that runs until its caller leaves, then returns what
// a query does for it. It says on started that it has begun.
func waitForCaller(started chan<- struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return fmt.Errorf("query: %w", ctx.Err())
	}
}

func TestFailuresLogOneLinePerError(t *testing.T) {
	started := make(chan struct{}, 1) // the handler of a call that waits has begun
	probes := []probe{
		{name: "Officer", access: buzzv1.Access_ACCESS_OFFICER},
		{name: "Missing", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return Refuse(connect.CodeNotFound, "No such event.")
		}},
		{name: "WrappedNotFound", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return connect.NewError(connect.CodeNotFound, errors.New(`pq: relation "buzz_event" does not exist`))
		}},
		{name: "Driver", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return errors.New("pq: password authentication failed for user buzz")
		}},
		{name: "WrappedDriver", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return connect.NewError(connect.CodeInternal, errors.New("pq: relation buzz_event does not exist"))
		}},
		{name: "Panic", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			panic("boom")
		}},
		// Out of time, whoever set the clock: the call ran past its budget.
		{name: "Slow", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return fmt.Errorf("query: %w", context.DeadlineExceeded)
		}},
		// A Canceled error while the caller still waits: the handler's own bug.
		{name: "Stray", access: buzzv1.Access_ACCESS_MEMBER, run: func(context.Context) error {
			return fmt.Errorf("query: %w", context.Canceled)
		}},
		// What a query returns when the caller leaves while it runs: soon after the
		// call began, which is a navigation, or after goneWithin, which is slow work.
		{name: "Left", access: buzzv1.Access_ACCESS_MEMBER, run: waitForCaller(started)},
		{name: "Late", access: buzzv1.Access_ACCESS_MEMBER, run: waitForCaller(started)},
	}
	m := newProbeMux(t, probes)
	was := goneWithin
	t.Cleanup(func() { goneWithin = was })

	for _, tc := range []struct {
		method, role string
		status       string // what the client sees
		shown        string
		level        string
		logged       string // the message in the log line
		userID       any
	}{
		{"Officer", "MEMBER", "permission_denied", "Officer access required.", "warn", "Officer access required.", "u1"},
		{"Officer", "", "unauthenticated", "UNAUTHORIZED", "warn", "UNAUTHORIZED", nil},
		{"Missing", "MEMBER", "not_found", "No such event.", "warn", "No such event.", "u1"},
		{"WrappedNotFound", "MEMBER", "not_found", "Request failed.", "warn", `pq: relation "buzz_event" does not exist`, "u1"},
		{"Driver", "MEMBER", "internal", "Internal server error.", "error", "pq: password authentication failed for user buzz", "u1"},
		{"WrappedDriver", "MEMBER", "internal", "Internal server error.", "error", "pq: relation buzz_event does not exist", "u1"},
		{"Panic", "MEMBER", "internal", "Internal server error.", "error", "panic: boom", "u1"},
		{"Slow", "MEMBER", "deadline_exceeded", "context deadline exceeded", "error", "query: context deadline exceeded", "u1"},
		{"Stray", "MEMBER", "canceled", "context canceled", "error", "query: context canceled", "u1"},
		{"Left", "MEMBER", "canceled", "context canceled", "info", "query: context canceled", "u1"},
		{"Late", "MEMBER", "canceled", "context canceled", "error", "query: context canceled", "u1"},
	} {
		m.log.Reset()
		ctx := t.Context()
		goneWithin = was
		if tc.method == "Late" {
			goneWithin = 20 * time.Millisecond
		}
		if tc.method == "Left" || tc.method == "Late" {
			var leave context.CancelFunc
			ctx, leave = context.WithCancel(ctx)
			wait := 0 * time.Millisecond
			if tc.method == "Late" {
				wait = 3 * goneWithin
			}
			go func() {
				<-started
				time.Sleep(wait)
				leave()
			}()
		}
		got := postWith(t, ctx, m, "/test.v1.Probe/"+tc.method, tc.role)
		if got.Code != tc.status || got.Message != tc.shown {
			t.Errorf("%s: client saw %s %q, want %s %q", tc.method, got.Code, got.Message, tc.status, tc.shown)
		}
		if n := strings.Count(m.log.String(), "\n"); n != 1 {
			t.Fatalf("%s: %d log lines, want 1: %q", tc.method, n, m.log.String())
		}
		line := lastLine(t, &m.log)
		want := map[string]any{
			"level": tc.level, "event": "rpc.error", "path": "test.v1.Probe/" + tc.method,
			"code": tc.status, "message": tc.logged, "userId": tc.userID,
		}
		for k, v := range want {
			if line[k] != v {
				t.Errorf("%s: log %s = %v, want %v (line %v)", tc.method, k, line[k], v, line)
			}
		}
		if _, hasStack := line["stack"]; hasStack != (tc.method == "Panic") {
			t.Errorf("%s: stack present = %v", tc.method, hasStack)
		}
	}
	if line := lastLine(t, &m.log); line["role"] != "MEMBER" {
		t.Errorf("role = %v, want MEMBER", line["role"])
	}
}

// The interceptors run failures, access, then protovalidate: a signed-in caller
// gets the violations of a bad request, an anonymous one is refused before any
// rule runs.
func TestProtovalidateRunsAfterAccess(t *testing.T) {
	m := newProbeMux(t, []probe{{name: "Named", access: buzzv1.Access_ACCESS_MEMBER, validated: true}})

	got := post(t, m, "/test.v1.Probe/Named", "MEMBER") // the body has no name
	if got.Code != "invalid_argument" || !strings.Contains(got.Message, "name") {
		t.Errorf("signed in: %s %q, want invalid_argument naming the field", got.Code, got.Message)
	}
	if line := lastLine(t, &m.log); line["level"] != "warn" || line["code"] != "invalid_argument" {
		t.Errorf("log %v, want a warn for invalid_argument", line)
	}

	if got := post(t, m, "/test.v1.Probe/Named", ""); got.Code != "unauthenticated" {
		t.Errorf("anonymous: %s %q, want unauthenticated", got.Code, got.Message)
	}
}

func TestSuccessLogsNothing(t *testing.T) {
	m := newProbeMux(t, []probe{{name: "Member", access: buzzv1.Access_ACCESS_MEMBER}})
	if got := post(t, m, "/test.v1.Probe/Member", "MEMBER"); got.status != http.StatusOK {
		t.Fatalf("status %d", got.status)
	}
	if m.log.Len() != 0 {
		t.Fatalf("logged %q", m.log.String())
	}
}

// The real service is mounted with the real interceptors: with no Authenticate
// nobody gets in, a body over 5 MB is refused before it is read, and a
// compressed body is refused outright, because inflating one past the cap costs
// far more than the cap.
func TestAuthServiceIsGuarded(t *testing.T) {
	m := NewMux(Config{Internal: allowAll})
	if err := m.Register(func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAuthServiceHandler(buzzv1connect.UnimplementedAuthServiceHandler{}, o...)
	}); err != nil {
		t.Fatal(err)
	}
	if got := post(t, m, buzzv1connect.AuthServiceWhoamiProcedure, "MEMBER"); got.Code != "unauthenticated" {
		t.Errorf("without Authenticate: %s, want unauthenticated", got.Code)
	}

	big := strings.NewReader(`{"pad":"` + strings.Repeat("a", maxReadBytes) + `"}`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Prefix+buzzv1connect.AuthServiceWhoamiProcedure, big)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	var got reply
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Code != "resource_exhausted" {
		t.Errorf("oversized body: %d %s, want resource_exhausted", rec.Code, rec.Body.String())
	}

	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write([]byte("{}"))
	_ = zw.Close()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, Prefix+buzzv1connect.AuthServiceWhoamiProcedure, &zipped)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	got = reply{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Code != "unimplemented" {
		t.Errorf("gzip body: %d %s, want unimplemented", rec.Code, rec.Body.String())
	}
}

// access.golden lists every method of the contract with its access level, so a
// downgrade is a reviewed diff. Regenerate with: go test ./internal/rpc -update
func TestAccessGolden(t *testing.T) {
	var lines []string
	protoregistry.GlobalFiles.RangeFilesByPackage("buzz.v1", func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			if err := checkAccess(sd); err != nil {
				t.Error(err)
			}
			for j := range sd.Methods().Len() {
				md := sd.Methods().Get(j)
				level := strings.TrimPrefix(accessOf(md).String(), "ACCESS_")
				lines = append(lines, fmt.Sprintf("%s/%s %s", sd.FullName(), md.Name(), level))
			}
		}
		return true
	})
	slices.Sort(lines)
	got := strings.Join(lines, "\n") + "\n"
	if *update {
		if err := os.WriteFile("access.golden", []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("access.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("access.golden is stale; run go test ./internal/rpc -update and review the diff\ngot:\n%swant:\n%s", got, want)
	}
}
