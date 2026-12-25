package member

import (
	"errors"
	"net/http"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/event"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// rig is a MemberService behind the real Mux on a fresh database.
type rig struct {
	pool *pgxpool.Pool
	svc  *Service
	srv  *rpctest.Server
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	svc := New(pool, event.New(pool, nil))
	svc.limit = rpctest.Limiter(pool)
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewMemberServiceHandler(svc, opts...)
	})
	r := rig{pool, svc, srv}
	// The events below need someone to have created them.
	r.user(t, "creator", nil, "ADMIN")
	return r
}

func ptr[T any](v T) *T { return &v }

// exec runs SQL the test's setup needs.
func (r rig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// count is the one number a query returns.
func (r rig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// user inserts a member whose email is "<id>@gatech.edu", as rpctest's callers
// have, and returns the id.
func (r rig) user(t *testing.T, id string, name *string, role string) string {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_user (id, name, email, role) VALUES ($1, $2, $3, $4)`, id, name, id+"@gatech.edu", role)
	return id
}

// event inserts an event that started at startsAt.
func (r rig) event(t *testing.T, id string, startsAt time.Time, archived bool) string {
	t.Helper()
	var archivedAt *time.Time
	if archived {
		archivedAt = ptr(time.Now())
	}
	r.exec(t, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt")
		VALUES ($1, $2, $3, $4, 'creator', $5)`, id, "Event "+id, startsAt, id, archivedAt)
	return id
}

// checkIn is a member's check-in at an event, as the check-in writers leave it.
func (r rig) checkIn(t *testing.T, user, event string, points int, at time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt") VALUES ($1, $2, $3, $4)`,
		event, user, points, at)
}

// ledger is a row of the points ledger. A removal carries the negated delta.
func (r rig) ledger(t *testing.T, user, event, source string, delta int, at time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId", at) VALUES ($1, $2, 'test', $3, $4, $5)`,
		user, delta, source, event, at)
}

// as is a client for the user id with role. The user must exist for any method
// that reads the database for them; the Mux does not look them up.
func (r rig) as(id, role string) buzzv1connect.MemberServiceClient {
	return buzzv1connect.NewMemberServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, role))
}

// anonymous is a client that sends no caller.
func (r rig) anonymous() buzzv1connect.MemberServiceClient {
	return buzzv1connect.NewMemberServiceClient(http.DefaultClient, r.srv.URL)
}

// officer, member and super are clients for users that already exist as
// "officer", "member" and "super".
func (r rig) officer() buzzv1connect.MemberServiceClient { return r.as("officer", "ADMIN") }
func (r rig) member() buzzv1connect.MemberServiceClient  { return r.as("member", "MEMBER") }
func (r rig) super() buzzv1connect.MemberServiceClient   { return r.as("super", "SUPER_ADMIN") }

// people inserts the three fixed callers.
func (r rig) people(t *testing.T) {
	t.Helper()
	r.user(t, "officer", ptr("Olive Officer"), "ADMIN")
	r.user(t, "member", ptr("Mia Member"), "MEMBER")
	r.user(t, "super", ptr("Sol Super"), "SUPER_ADMIN")
}

// must returns a reply's message, and fails the test on an error.
func must[T any](t *testing.T, res *connect.Response[T], err error) *T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func at(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

// violations are what a refused call names, as "field: message".
func violations(t *testing.T, err error) []string {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("got %v, want an invalid_argument error", err)
	}
	var out []string
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if derr != nil {
			t.Fatal(derr)
		}
		for _, x := range v.(*validate.Violations).Violations {
			out = append(out, x.GetField().GetElements()[0].GetFieldName()+": "+x.GetMessage())
		}
	}
	return out
}

func emails(members []*buzzv1.RosterMember) []string {
	out := make([]string, len(members))
	for i, m := range members {
		out[i] = m.Email
	}
	return out
}

func pgtz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
