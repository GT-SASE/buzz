// Go only: what keeps one member from another and a member from the roster.
// The TypeScript procedures got this from their builders (protectedProcedure,
// adminProcedure, superAdminProcedure) and from taking ctx.session.user; here
// it comes from the access option of each method and rpc.CallerFrom, so each
// is pinned.
package member

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Every method says who may call it, and a member method has no field that could
// name anyone else.
func TestMethodsAreGuardedByTheirAccessOption(t *testing.T) {
	want := map[string]buzzv1.Access{
		"List": buzzv1.Access_ACCESS_OFFICER, "Metrics": buzzv1.Access_ACCESS_OFFICER,
		"ExportRoster": buzzv1.Access_ACCESS_OFFICER, "ById": buzzv1.Access_ACCESS_OFFICER,
		"RevokeSessions": buzzv1.Access_ACCESS_OFFICER, "GraduationYears": buzzv1.Access_ACCESS_OFFICER,
		"SetGraduationYear": buzzv1.Access_ACCESS_OFFICER,
		"SetRole":           buzzv1.Access_ACCESS_SUPER_ADMIN,
		"Handover":          buzzv1.Access_ACCESS_SUPER_ADMIN, "Remove": buzzv1.Access_ACCESS_SUPER_ADMIN,
		"RemoveSelf":  buzzv1.Access_ACCESS_MEMBER,
		"Leaderboard": buzzv1.Access_ACCESS_MEMBER, "Profile": buzzv1.Access_ACCESS_MEMBER,
		"SetProfile": buzzv1.Access_ACCESS_MEMBER, "LeaderboardPreference": buzzv1.Access_ACCESS_MEMBER,
		"SetLeaderboardPreference": buzzv1.Access_ACCESS_MEMBER,
	}
	methods := buzzv1.File_buzz_v1_member_proto.Services().ByName("MemberService").Methods()
	if methods.Len() != len(want) {
		t.Errorf("MemberService has %d methods, this test knows %d", methods.Len(), len(want))
	}
	for i := range methods.Len() {
		m := methods.Get(i)
		got, _ := proto.GetExtension(m.Options(), buzzv1.E_Access).(buzzv1.Access)
		if got != want[string(m.Name())] {
			t.Errorf("%s is %v, want %v", m.Name(), got, want[string(m.Name())])
		}
		if got != buzzv1.Access_ACCESS_MEMBER {
			continue
		}
		fields := m.Input().Fields()
		for j := range fields.Len() {
			switch name := string(fields.Get(j).Name()); name {
			case "user_id", "user_ids", "member_id", "id", "email":
				t.Errorf("%s is a member method whose request has a %s field", m.Name(), name)
			}
		}
	}
}

func TestOfficerMethodsRefuseMembersAndTheSignedOut(t *testing.T) {
	calls := map[string]func(c buzzv1connect.MemberServiceClient) error{
		"List": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
			return err
		},
		"Metrics": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.Metrics(t.Context(), connect.NewRequest(&buzzv1.MemberServiceMetricsRequest{}))
			return err
		},
		"ExportRoster": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{}))
			return err
		},
		"ById": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.ById(t.Context(), connect.NewRequest(&buzzv1.MemberServiceByIdRequest{Id: "victim"}))
			return err
		},
		"RevokeSessions": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.RevokeSessions(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRevokeSessionsRequest{UserId: "victim"}))
			return err
		},
		"GraduationYears": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.GraduationYears(t.Context(), connect.NewRequest(&buzzv1.MemberServiceGraduationYearsRequest{UserIds: []string{"victim"}}))
			return err
		},
		"SetGraduationYear": func(c buzzv1connect.MemberServiceClient) error {
			_, err := c.SetGraduationYear(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetGraduationYearRequest{UserId: "victim", GraduationYear: ptr(int32(2030))}))
			return err
		},
	}
	superOnly := func(c buzzv1connect.MemberServiceClient) error {
		_, err := c.SetRole(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetRoleRequest{UserId: "victim", Role: buzzv1.Role_ROLE_SUPER_ADMIN}))
		return err
	}

	r := newRig(t)
	r.people(t)
	r.user(t, "victim", nil, "MEMBER")
	r.session(t, "victim", "victim-token")

	for name, call := range calls {
		rpctest.Refused(t, name+" as a member", call(r.member()), connect.CodePermissionDenied, "Officer access required.")
		rpctest.Refused(t, name+" signed out", call(r.anonymous()), connect.CodeUnauthenticated, "UNAUTHORIZED")
		// A super admin keeps every officer power. SetRole's gate is the only one
		// above it.
		if name != "ExportRoster" && name != "RevokeSessions" && name != "SetGraduationYear" {
			if err := call(r.super()); err != nil {
				t.Errorf("%s as a super admin: %v", name, err)
			}
		}
	}
	for who, c := range map[string]buzzv1connect.MemberServiceClient{"a member": r.member(), "an officer": r.officer()} {
		rpctest.Refused(t, "SetRole as "+who, superOnly(c), connect.CodePermissionDenied, "Super admin access required.")
	}
	rpctest.Refused(t, "SetRole signed out", superOnly(r.anonymous()), connect.CodeUnauthenticated, "UNAUTHORIZED")

	handover := func(c buzzv1connect.MemberServiceClient) error {
		_, err := c.Handover(t.Context(), connect.NewRequest(&buzzv1.MemberServiceHandoverRequest{}))
		return err
	}
	rpctest.Refused(t, "Handover as a member", handover(r.member()), connect.CodePermissionDenied, "Super admin access required.")
	rpctest.Refused(t, "Handover as an officer", handover(r.officer()), connect.CodePermissionDenied, "Super admin access required.")
	rpctest.Refused(t, "Handover signed out", handover(r.anonymous()), connect.CodeUnauthenticated, "UNAUTHORIZED")

	// Nothing a refused call could write is there.
	if r.role(t, "victim") != "MEMBER" {
		t.Error("a refused SetRole moved a role")
	}
	for _, q := range []string{
		`SELECT count(*) FROM buzz_audit_log`,
		`SELECT count(*) FROM buzz_rate_limit`,
		`SELECT count(*) FROM buzz_member_profile`,
		`SELECT count(*) FROM buzz_session WHERE "sessionToken" <> 'victim-token'`,
	} {
		if n := r.count(t, q); n != 0 {
			t.Errorf("%s = %d after the refusals, want 0", q, n)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "sessionToken" = 'victim-token'`); n != 1 {
		t.Errorf("the victim has %d sessions, want the 1 they had", n)
	}
}

// Member A can never read or write member B: every member method takes the
// user from the session, whatever the body names.
func TestAMemberNeverReadsOrWritesAnother(t *testing.T) {
	r := boardRig(t)
	r.user(t, "ada", ptr("Ada"), "MEMBER")
	r.user(t, "bea", ptr("Bea"), "MEMBER")
	r.event(t, "e1", at("2031-10-01T18:00:00Z"), false)
	r.ledger(t, "ada", "e1", "check_in", 50, at("2031-10-01T18:00:00Z"))
	ada, bea := r.as("ada", "MEMBER"), r.as("bea", "MEMBER")

	// Ada's own state.
	if _, err := setProfile(t, ada, ptr(int32(2028))); err != nil {
		t.Fatal(err)
	}
	if _, err := ada.SetLeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetLeaderboardPreferenceRequest{HideName: ptr(true)})); err != nil {
		t.Fatal(err)
	}

	// Bea reads none of it, however she asks.
	if got := profile(t, bea); got != nil {
		t.Errorf("bea reads Ada's year %d", *got)
	}
	pref, err := bea.LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
	if got := must(t, pref, err); got.HideName {
		t.Error("bea reads Ada's hidden name as her own")
	}
	got := r.srv.Post(t, buzzv1connect.MemberServiceLeaderboardProcedure, "bea", "MEMBER", `{"userId": "ada", "user_id": "ada", "period": "LEADERBOARD_PERIOD_ALL"}`)
	if got.Status != http.StatusOK || got.Body["you"] != nil {
		t.Errorf("bea's board names a standing for her: %d %v, want none (Ada's is not hers)", got.Status, got.Body["you"])
	}

	// Bea writes only her own, whatever the body names.
	for procedure, body := range map[string]string{
		buzzv1connect.MemberServiceSetProfileProcedure:               `{"graduationYear": 2031, "userId": "ada", "user_id": "ada", "id": "ada"}`,
		buzzv1connect.MemberServiceSetLeaderboardPreferenceProcedure: `{"hideName": false, "userId": "ada", "user_id": "ada", "id": "ada"}`,
	} {
		if got := r.srv.Post(t, procedure, "bea", "MEMBER", body); got.Status != http.StatusOK {
			t.Fatalf("%s: got %d %v", procedure, got.Status, got.Body)
		}
	}
	if got := profile(t, ada); !eq(got, ptr(int32(2028))) {
		t.Errorf("Ada's year is %v after Bea's save, want 2028", deref(got))
	}
	pref, err = ada.LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
	if got := must(t, pref, err); !got.HideName {
		t.Error("Ada's hidden name was undone by Bea's save")
	}
	if got := profile(t, bea); !eq(got, ptr(int32(2031))) {
		t.Errorf("Bea's year is %v, want 2031", deref(got))
	}
	for _, q := range []string{
		`SELECT count(*) FROM buzz_member_profile WHERE "userId" NOT IN ('ada', 'bea')`,
		`SELECT count(*) FROM buzz_leaderboard_preference WHERE "userId" NOT IN ('ada', 'bea')`,
	} {
		if n := r.count(t, q); n != 0 {
			t.Errorf("%s = %d, want 0", q, n)
		}
	}
	// A rate limit is Bea's own too.
	for _, key := range []string{"member-profile:bea", "leaderboard-pref:bea", "member-profile:ada", "leaderboard-pref:ada"} {
		if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit WHERE key = $1`, key); n != 1 {
			t.Errorf("%s has %d rows, want 1", key, n)
		}
	}
}

// sessionServer serves MemberService behind the real Mux with the real session
// check, so a token is what makes a call, as it is behind the Next app.
func sessionServer(t *testing.T) (rig, func(token string) buzzv1connect.MemberServiceClient) {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	svc := New(pool, nil)
	svc.limit = rpctest.Limiter(pool)
	m := rpc.NewMux(rpc.Config{
		Log:          &bytes.Buffer{},
		Internal:     func(http.Header) bool { return true },
		Authenticate: auth.NewSessions(pool).Authenticate,
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewMemberServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)

	r := rig{pool: pool, svc: svc}
	r.user(t, "creator", nil, "ADMIN")
	return r, func(token string) buzzv1connect.MemberServiceClient {
		return buzzv1connect.NewMemberServiceClient(http.DefaultClient, srv.URL+rpc.Prefix, connect.WithInterceptors(
			connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
				return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
					req.Header().Set(auth.SessionHeader, token)
					return next(ctx, req)
				}
			})))
	}
}

func TestSessionChecksHoldOnTheNextCall(t *testing.T) {
	t.Run("revokeSessions deletes the rows, and the token is refused on the very next call", func(t *testing.T) {
		r, as := sessionServer(t)
		r.user(t, "officer", nil, "ADMIN")
		r.user(t, "victim", nil, "MEMBER")
		r.session(t, "officer", "officer-token")
		r.session(t, "victim", "victim-token-1")
		r.session(t, "victim", "victim-token-2")
		victim := func(token string) error {
			_, err := as(token).Profile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceProfileRequest{}))
			return err
		}
		for _, token := range []string{"victim-token-1", "victim-token-2"} {
			if err := victim(token); err != nil {
				t.Fatalf("%s before the revoke: %v", token, err)
			}
		}

		res, err := revoke(as("officer-token"), t, "victim")
		if err != nil || res.Revoked != 2 {
			t.Fatalf("revoke = %v, %v, want 2 revoked", res, err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "userId" = 'victim'`); n != 0 {
			t.Errorf("%d session rows are left", n)
		}
		for _, token := range []string{"victim-token-1", "victim-token-2"} {
			rpctest.Refused(t, token+" after the revoke", victim(token), connect.CodeUnauthenticated, "UNAUTHORIZED")
		}
		// The officer's own session is not the victim's.
		if _, err := as("officer-token").List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{})); err != nil {
			t.Errorf("the officer's own token after the revoke: %v", err)
		}
	})

	t.Run("a demotion takes effect on the very next call, and so does a promotion", func(t *testing.T) {
		r, as := sessionServer(t)
		r.user(t, "super", nil, "SUPER_ADMIN")
		r.user(t, "staff", nil, "ADMIN")
		r.session(t, "super", "super-token")
		r.session(t, "staff", "staff-token")
		staff := func() error {
			_, err := as("staff-token").List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
			return err
		}
		if err := staff(); err != nil {
			t.Fatalf("an officer before the demotion: %v", err)
		}
		if _, err := setRole(t, as("super-token"), "staff", buzzv1.Role_ROLE_MEMBER); err != nil {
			t.Fatal(err)
		}
		rpctest.Refused(t, "the demoted officer's next call", staff(), connect.CodePermissionDenied, "Officer access required.")
		if _, err := setRole(t, as("super-token"), "staff", buzzv1.Role_ROLE_ADMIN); err != nil {
			t.Fatal(err)
		}
		if err := staff(); err != nil {
			t.Errorf("the promoted member's next call: %v", err)
		}
		// An officer cannot promote anyone, themself included.
		_, err := setRole(t, as("staff-token"), "staff", buzzv1.Role_ROLE_SUPER_ADMIN)
		rpctest.Refused(t, "an officer promoting themself", err, connect.CodePermissionDenied, "Super admin access required.")
	})

	t.Run("an officer cannot drop a super admin's sessions, and the super admin keeps working", func(t *testing.T) {
		r, as := sessionServer(t)
		r.user(t, "super", nil, "SUPER_ADMIN")
		r.user(t, "staff", nil, "ADMIN")
		r.session(t, "super", "super-token")
		r.session(t, "staff", "staff-token")
		_, err := revoke(as("staff-token"), t, "super")
		rpctest.Refused(t, "revoke", err, connect.CodePermissionDenied, "Only a super admin can edit a super admin.")
		if _, err := as("super-token").List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{})); err != nil {
			t.Errorf("the super admin's token after the refused revoke: %v", err)
		}
	})

	t.Run("an expired, an unknown and a missing token are signed out", func(t *testing.T) {
		r, as := sessionServer(t)
		r.user(t, "officer", nil, "ADMIN")
		r.session(t, "officer", "live")
		r.exec(t, `INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('stale', 'officer', now() - interval '1 second')`)
		for _, token := range []string{"stale", "never-issued", ""} {
			_, err := as(token).List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
			rpctest.Refused(t, "token "+token, err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		}
		if _, err := as("live").List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{})); err != nil {
			t.Errorf("a live token: %v", err)
		}
	})

	t.Run("a member's own methods answer with the session's user, not the body's", func(t *testing.T) {
		r, as := sessionServer(t)
		r.user(t, "ada", nil, "MEMBER")
		r.user(t, "bea", nil, "MEMBER")
		r.session(t, "ada", "ada-token")
		r.session(t, "bea", "bea-token")
		if _, err := setProfile(t, as("ada-token"), ptr(int32(2028))); err != nil {
			t.Fatal(err)
		}
		if got := profile(t, as("bea-token")); got != nil {
			t.Errorf("bea reads %d with her own token", *got)
		}
		if got := profile(t, as("ada-token")); !eq(got, ptr(int32(2028))) {
			t.Errorf("ada reads %v", deref(got))
		}
	})
}
