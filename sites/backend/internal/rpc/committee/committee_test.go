package committee

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// fakeMail is the only mail transport these tests have: it keeps what it is
// handed, and no test reaches a mail server. onSend runs inside Send, so a test
// can look at the database at the moment a message leaves.
type fakeMail struct {
	mu       sync.Mutex
	sent     []mail.Message
	rejected map[string]bool
	onSend   func() string
	seen     []string
}

func (f *fakeMail) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rejected[m.To] {
		return errors.New("550 mailbox unavailable")
	}
	f.sent = append(f.sent, m)
	if f.onSend != nil {
		f.seen = append(f.seen, f.onSend())
	}
	return nil
}

// rig is the service on a fresh database behind the real Mux, with a clock the
// test moves and a mail transport that goes nowhere.
type rig struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *rpctest.Server
	mail *fakeMail
	now  time.Time
}

// closes is the close instant of the fall-2026 cycle the tests open.
var closes = at("2026-09-10T04:00:00Z")

func newRig(t *testing.T) *rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	r := &rig{t: t, pool: pool, mail: &fakeMail{rejected: map[string]bool{}}, now: closes.Add(-24 * time.Hour)}
	n := &notify.Notifier{
		Mail: &mail.Mailer{User: "chapter" + "@example.com", Transport: r.mail},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	svc := New(pool, n)
	svc.limits = rpctest.Limiter(pool)
	svc.now = func() time.Time { return r.now }
	r.srv = rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewCommitteeServiceHandler(svc, opts...)
	})
	rpctest.User(t, pool, "member-1", "MEMBER")
	rpctest.User(t, pool, "member-2", "MEMBER")
	rpctest.User(t, pool, "officer-1", "ADMIN")
	return r
}

func (r *rig) as(id, role string) buzzv1connect.CommitteeServiceClient {
	return buzzv1connect.NewCommitteeServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, role))
}

func (r *rig) member() buzzv1connect.CommitteeServiceClient  { return r.as("member-1", "MEMBER") }
func (r *rig) member2() buzzv1connect.CommitteeServiceClient { return r.as("member-2", "MEMBER") }
func (r *rig) officer() buzzv1connect.CommitteeServiceClient { return r.as("officer-1", "ADMIN") }

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) queryString(sql string, args ...any) string {
	r.t.Helper()
	var s string
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&s); err != nil {
		r.t.Fatal(err)
	}
	return s
}

// cycle inserts a recruiting window created long ago, so it is open until closes.
func (r *rig) cycle(id string, closes time.Time, committees ...string) {
	r.t.Helper()
	if len(committees) == 0 {
		committees = committeeIDs
	}
	r.exec(`INSERT INTO buzz_committee_cycle (id, "closesAt", "createdAt", committees) VALUES ($1, $2, to_timestamp(0), $3)`,
		id, closes, committees)
}

// application inserts a row as an applicant would have left it.
func (r *rig) application(userID, status string) string {
	r.t.Helper()
	return r.queryString(`INSERT INTO buzz_committee_application ("userId", cycle, "wantsEvents", "discordHandle", status)
		VALUES ($1, 'fall-2026', true, 'applicant', $2) RETURNING id`, userID, status)
}

func (r *rig) status(id string) string {
	r.t.Helper()
	return r.queryString(`SELECT status FROM buzz_committee_application WHERE id = $1`, id)
}

type auditRow struct {
	ActorID, Action, TargetType string
	TargetID, TargetLabel       *string
	Before, After               map[string]any
}

func (r *rig) audit() []auditRow {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(),
		`SELECT "actorId", action, "targetType", "targetId", "targetLabel", before, after FROM buzz_audit_log ORDER BY at, id`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(&a.ActorID, &a.Action, &a.TargetType, &a.TargetID, &a.TargetLabel, &a.Before, &a.After); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func ptr(s string) *string { return &s }

func treasury() *buzzv1.CommitteeServiceSubmitRequest {
	return &buzzv1.CommitteeServiceSubmitRequest{
		DiscordHandle: "samanyu",
		WantsTreasury: true,
		TreasuryWhy:   ptr("I want to learn how SASE handles money."),
	}
}

// result is a call's response and error held as one value: Go does not allow
// ok(t, call()) for a call that returns two, and ok needs the test beside it.
type result[T any] struct {
	res *connect.Response[T]
	err error
}

func of[T any](res *connect.Response[T], err error) result[T] { return result[T]{res, err} }

func ok[T any](t testing.TB, r result[T]) *T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.res.Msg
}

const (
	officerOnly = "Officer access required."
	notFoundMsg = "Application not found."
)

// ports: tests/api/committee-router.test.ts "committee.list" and "committee cycle officer procedures"
func TestOfficerProceduresRefuseAMember(t *testing.T) {
	r := newRig(t)
	m := r.member()
	ctx := t.Context()
	calls := map[string]func() error{
		"list": func() error {
			_, err := m.List(ctx, connect.NewRequest(&buzzv1.CommitteeServiceListRequest{}))
			return err
		},
		"byId": func() error {
			_, err := m.ById(ctx, connect.NewRequest(&buzzv1.CommitteeServiceByIdRequest{Id: "x"}))
			return err
		},
		"setNotes": func() error {
			_, err := m.SetNotes(ctx, connect.NewRequest(&buzzv1.CommitteeServiceSetNotesRequest{Id: "x"}))
			return err
		},
		"setStatus": func() error {
			_, err := m.SetStatus(ctx, connect.NewRequest(&buzzv1.CommitteeServiceSetStatusRequest{Id: "app-1", Status: buzzv1.CommitteeStatus_COMMITTEE_STATUS_INTERVIEWING}))
			return err
		},
		"exportCycle": func() error {
			_, err := m.ExportCycle(ctx, connect.NewRequest(&buzzv1.CommitteeServiceExportCycleRequest{Cycle: ptr("fall-2026")}))
			return err
		},
		"cycles": func() error {
			_, err := m.Cycles(ctx, connect.NewRequest(&buzzv1.CommitteeServiceCyclesRequest{}))
			return err
		},
		"openCycle": func() error {
			_, err := m.OpenCycle(ctx, connect.NewRequest(&buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(at("2099-01-01T00:00:00Z"))}))
			return err
		},
		"setCycleCloses": func() error {
			_, err := m.SetCycleCloses(ctx, connect.NewRequest(&buzzv1.CommitteeServiceSetCycleClosesRequest{Id: "fall-2026", ClosesAt: timestamppb.Now()}))
			return err
		},
		"setCycleCommittees": func() error {
			_, err := m.SetCycleCommittees(ctx, connect.NewRequest(&buzzv1.CommitteeServiceSetCycleCommitteesRequest{
				Id: "fall-2026", Committees: &buzzv1.CommitteeIdList{Ids: []buzzv1.CommitteeId{buzzv1.CommitteeId_COMMITTEE_ID_EVENTS}},
			}))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name+" refuses a MEMBER session before touching the database", func(t *testing.T) {
			rpctest.Refused(t, "call", call(), connect.CodePermissionDenied, officerOnly)
		})
	}
	if rows := r.audit(); len(rows) != 0 {
		t.Errorf("a refused call left audit rows: %+v", rows)
	}
}

// ports: tests/api/committee-router.test.ts "committee.mine"
func TestMine(t *testing.T) {
	t.Run("omits officer notes from the member payload", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		id := r.application("member-1", "submitted")
		r.exec(`UPDATE buzz_committee_application SET "officerNotes" = 'do not leak this' WHERE id = $1`, id)

		res := ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
		if res.Application.GetId() != id || res.Application.GetDiscordHandle() != "applicant" {
			t.Errorf("application = %v", res.Application)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), "do not leak") || strings.Contains(strings.ToLower(string(raw)), "officernotes") {
			t.Errorf("the notes reached the member: %s", raw)
		}
	})

	t.Run("reports no cycle when officers have not opened one", func(t *testing.T) {
		r := newRig(t)
		res := ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
		if res.Cycle != nil || res.ClosesAt != nil || res.Open || res.Application != nil || res.Label != "Fall 2026" {
			t.Errorf("got %v", res)
		}
	})

	t.Run("a member never sees another member's application", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		r.application("member-2", "submitted")
		res := ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
		if res.Application != nil {
			t.Errorf("member-1 got %v", res.Application)
		}
		other := ok(t, of(r.member2().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
		if other.Application.GetUserId() != "member-2" {
			t.Errorf("member-2 got %v", other.Application)
		}
	})
}

// ports: tests/api/committee-router.test.ts "committee.submit"
func TestSubmit(t *testing.T) {
	submit := func(r *rig, m *buzzv1.CommitteeServiceSubmitRequest) (*connect.Response[buzzv1.CommitteeServiceSubmitResponse], error) {
		return r.member().Submit(t.Context(), connect.NewRequest(m))
	}

	t.Run("inserts a first-time treasury application", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		a := ok(t, of(submit(r, treasury())))
		if a.UserId != "member-1" || a.Cycle != "fall-2026" || a.Status != buzzv1.CommitteeStatus_COMMITTEE_STATUS_SUBMITTED ||
			!a.WantsTreasury || a.WantsEvents || a.GetTreasuryWhy() != "I want to learn how SASE handles money." {
			t.Errorf("application = %v", a)
		}
		// Drizzle's $onUpdate fills updatedAt on insert too, so a new row has it.
		if a.UpdatedAt == nil || a.SubmittedAt == nil || a.Id == "" {
			t.Errorf("a new row has an id, submittedAt and updatedAt: %v", a)
		}
	})

	t.Run("refuses a committee the cycle is not taking", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes, "website")
		_, err := submit(r, treasury())
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "That committee is not taking applications right now.")
		if n := r.queryString(`SELECT count(*)::text FROM buzz_committee_application`); n != "0" {
			t.Errorf("%s rows written", n)
		}
	})

	t.Run("refuses to rewrite a row already in review", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		id := r.application("member-1", "interviewing")
		_, err := submit(r, treasury())
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "This application is already in review. Ask an officer if something should change.")
		if got := r.queryString(`SELECT "discordHandle" FROM buzz_committee_application WHERE id = $1`, id); got != "applicant" {
			t.Errorf("handle = %q, the row was rewritten", got)
		}
	})

	t.Run("refuses after the cycle closes", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		r.now = closes
		_, err := submit(r, treasury())
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Committee applications are closed.")
	})

	t.Run("refuses when no cycle is open this semester", func(t *testing.T) {
		r := newRig(t)
		_, err := submit(r, treasury())
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Committee applications are closed.")
	})

	t.Run("rewrites an application still in the inbox", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		first := ok(t, of(submit(r, treasury())))
		again := treasury()
		again.DiscordHandle = "  samanyu2  "
		again.WantsEvents, again.EventsWhy = true, ptr("Run the socials.")
		second := ok(t, of(submit(r, again)))
		if second.Id != first.Id || second.DiscordHandle != "samanyu2" || !second.WantsEvents || second.UpdatedAt == nil {
			t.Errorf("second = %v", second)
		}
		if n := r.queryString(`SELECT count(*)::text FROM buzz_committee_application`); n != "1" {
			t.Errorf("%s rows, want 1", n)
		}
	})

	t.Run("keeps a committee the member already saved after the cycle closes it", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		ok(t, of(submit(r, treasury())))
		r.exec(`UPDATE buzz_committee_cycle SET committees = ARRAY['website']`)
		again := treasury()
		again.Comments = ptr("edited")
		if got := ok(t, of(submit(r, again))).GetComments(); got != "edited" {
			t.Errorf("comments = %q", got)
		}
	})

	t.Run("recognises a second application to a cycle as a unique violation", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		q := buzz.New(r.pool)
		p := buzz.InsertCommitteeApplicationParams{UserID: "member-1", Cycle: "fall-2026", DiscordHandle: "h", WantsTreasury: true}
		if _, err := q.InsertCommitteeApplication(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if _, err := q.InsertCommitteeApplication(t.Context(), p); !uniqueViolation(err) {
			t.Errorf("err = %v, want SQLSTATE 23505", err)
		}
	})

	t.Run("refuses an invalid application with the web's messages", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		_, err := submit(r, &buzzv1.CommitteeServiceSubmitRequest{DiscordHandle: "x", WantsEvents: true})
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "validation error: events_why: Tell us why you want Events, and what you would run.")
		var ce *connect.Error
		errors.As(err, &ce)
		if len(ce.Details()) != 1 {
			t.Fatalf("details = %d, want the violations", len(ce.Details()))
		}
		detail, derr := ce.Details()[0].Value()
		if derr != nil {
			t.Fatal(derr)
		}
		vs, isViolations := detail.(*validate.Violations)
		if !isViolations || len(vs.Violations) != 1 || protovalidate.FieldPathString(vs.Violations[0].GetField()) != "events_why" {
			t.Errorf("detail = %v, want one violation of events_why", detail)
		}
	})

	t.Run("limits an applicant to 10 a minute on the key the TypeScript uses", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		for i := range 10 {
			if _, err := submit(r, treasury()); err != nil {
				t.Fatalf("call %d: %v", i+1, err)
			}
		}
		_, err := submit(r, treasury())
		rpctest.Refused(t, "call", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if n := r.queryString(`SELECT max(count)::text FROM buzz_rate_limit WHERE key = 'committee-apply:member-1'`); n != "11" {
			t.Errorf("count = %s, want 11 on committee-apply:member-1", n)
		}
	})
}

// ports: tests/api/committee-router.test.ts "committee.withdraw"
func TestWithdraw(t *testing.T) {
	t.Run("marks a submitted row withdrawn", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		id := r.application("member-1", "submitted")
		a := ok(t, of(r.member().Withdraw(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceWithdrawRequest{}))))
		if a.Id != id || a.Status != buzzv1.CommitteeStatus_COMMITTEE_STATUS_WITHDRAWN || a.UpdatedAt == nil {
			t.Errorf("application = %v", a)
		}
	})

	t.Run("is NOT_FOUND without an application", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		_, err := r.member().Withdraw(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceWithdrawRequest{}))
		rpctest.Refused(t, "call", err, connect.CodeNotFound, notFoundMsg)
	})

	t.Run("refuses a row already in review", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		id := r.application("member-1", "accepted")
		_, err := r.member().Withdraw(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceWithdrawRequest{}))
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "This application is already in review. Ask an officer if something should change.")
		if got := r.status(id); got != "accepted" {
			t.Errorf("status = %q", got)
		}
	})
}

func setStatus(r *rig, id string, s buzzv1.CommitteeStatus) (*connect.Response[buzzv1.CommitteeServiceSetStatusResponse], error) {
	return r.officer().SetStatus(r.t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetStatusRequest{Id: id, Status: s}))
}

const (
	interviewing = buzzv1.CommitteeStatus_COMMITTEE_STATUS_INTERVIEWING
	accepted     = buzzv1.CommitteeStatus_COMMITTEE_STATUS_ACCEPTED
	declined     = buzzv1.CommitteeStatus_COMMITTEE_STATUS_DECLINED
)

// ports: tests/api/committee-router.test.ts "committee.setStatus"
func TestSetStatus(t *testing.T) {
	t.Run("refuses a change made from a status someone else has replaced", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		from := func(to, expected buzzv1.CommitteeStatus) error {
			_, err := r.officer().SetStatus(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetStatusRequest{Id: id, Status: to, ExpectedStatus: &expected}))
			return err
		}
		const submitted = buzzv1.CommitteeStatus_COMMITTEE_STATUS_SUBMITTED
		if err := from(accepted, submitted); err != nil {
			t.Fatal(err)
		}
		rpctest.Refused(t, "call", from(declined, submitted), connect.CodeAborted, "Someone else changed the status after you opened this application. Check it, then choose again.")
		if got := r.status(id); got != "accepted" {
			t.Errorf("status = %q", got)
		}
		if err := from(accepted, submitted); err != nil {
			t.Errorf("the same status again: %v", err)
		}
		if err := from(declined, accepted); err != nil {
			t.Errorf("a change from the status held: %v", err)
		}
	})

	t.Run("lets an officer move a row to interviewing", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		res := ok(t, of(setStatus(r, id, interviewing)))
		if res.Status != interviewing || res.UpdatedAt == nil {
			t.Errorf("application = %v", res)
		}
		if got := r.status(id); got != "interviewing" {
			t.Errorf("status = %q", got)
		}
	})

	t.Run("logs the decision with the status it replaced", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		ok(t, of(setStatus(r, id, accepted)))
		want := []auditRow{{
			ActorID: "officer-1", Action: "committee.set_status", TargetType: "application",
			TargetID: &id, TargetLabel: ptr("member-1@gatech.edu"),
			Before: map[string]any{"status": "submitted", "cycle": "fall-2026"},
			After:  map[string]any{"status": "accepted", "cycle": "fall-2026"},
		}}
		if got := r.audit(); !reflect.DeepEqual(got, want) {
			t.Errorf("audit = %+v, want %+v", got, want)
		}
	})

	t.Run("logs nothing when the status is the one it already had", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "accepted")
		res := ok(t, of(setStatus(r, id, accepted)))
		if rows := r.audit(); len(rows) != 0 {
			t.Errorf("audit = %+v", rows)
		}
		if res.Notice.GetSent() != 0 || len(r.mail.sent) != 0 {
			t.Errorf("notice = %v, mail = %v", res.Notice, r.mail.sent)
		}
		// The row is still written, as the TypeScript does: updatedAt moves.
		if res.UpdatedAt == nil {
			t.Error("updatedAt not set")
		}
	})

	t.Run("is NOT_FOUND, and logs nothing, for an application that is not there", func(t *testing.T) {
		r := newRig(t)
		_, err := setStatus(r, "missing", accepted)
		rpctest.Refused(t, "call", err, connect.CodeNotFound, notFoundMsg)
		if rows := r.audit(); len(rows) != 0 {
			t.Errorf("audit = %+v", rows)
		}
	})

	t.Run("refuses a status the contract does not have", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		for _, s := range []buzzv1.CommitteeStatus{buzzv1.CommitteeStatus_COMMITTEE_STATUS_UNSPECIFIED, 99} {
			_, err := setStatus(r, id, s)
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("status %v: err = %v", s, err)
			}
		}
		if got := r.status(id); got != "submitted" {
			t.Errorf("status = %q", got)
		}
	})
}

// ports: tests/integration/notifications.integration.test.ts "application decisions"
func TestApplicationDecisions(t *testing.T) {
	t.Run("email the applicant, and only once the decision has committed", func(t *testing.T) {
		r := newRig(t)
		r.exec(`UPDATE buzz_user SET name = 'Ada Lovelace' WHERE id = 'member-1'`)
		id := r.application("member-1", "submitted")
		// A send that left while the transaction was open would read the old row.
		r.mail.onSend = func() string {
			// Not r.status: this runs on the server goroutine, not the test's.
			var s string
			if err := r.pool.QueryRow(context.Background(), `SELECT status FROM buzz_committee_application WHERE id = $1`, id).Scan(&s); err != nil {
				return err.Error()
			}
			return s
		}

		res := ok(t, of(setStatus(r, id, accepted)))
		if n := res.Notice; n.Sent != 1 || n.Failed != 0 || n.Skipped != 0 || n.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
			t.Errorf("notice = %v", n)
		}
		if len(r.mail.sent) != 1 || r.mail.sent[0].To != "member-1@gatech.edu" || !strings.Contains(r.mail.sent[0].Subject, "accepted") ||
			!strings.HasPrefix(r.mail.sent[0].Text, "Hi Ada,") || !strings.Contains(r.mail.sent[0].Text, "Fall 2026") {
			t.Errorf("sent = %+v", r.mail.sent)
		}
		if !reflect.DeepEqual(r.mail.seen, []string{"accepted"}) {
			t.Errorf("the send saw status %q, want the committed one", r.mail.seen)
		}
	})

	t.Run("are sent even to a member who switched every optional email off", func(t *testing.T) {
		r := newRig(t)
		r.exec(`INSERT INTO buzz_notification_preference ("userId", "eventEmails", "electionEmails") VALUES ('member-1', false, false)`)
		id := r.application("member-1", "submitted")
		res := ok(t, of(setStatus(r, id, declined)))
		if res.Notice.Sent != 1 || len(r.mail.sent) != 1 || r.mail.sent[0].To != "member-1@gatech.edu" {
			t.Errorf("notice = %v, sent = %+v", res.Notice, r.mail.sent)
		}
	})

	t.Run("say nothing for a status that is not a decision, or one already set", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		interview := ok(t, of(setStatus(r, id, interviewing)))
		ok(t, of(setStatus(r, id, accepted)))
		r.mail.sent = nil
		again := ok(t, of(setStatus(r, id, accepted)))
		for name, n := range map[string]*buzzv1.Notice{"interviewing": interview.Notice, "again": again.Notice} {
			if n.Sent != 0 || n.Failed != 0 || n.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
				t.Errorf("%s: notice = %v, want none", name, n)
			}
		}
		if len(r.mail.sent) != 0 {
			t.Errorf("sent = %+v", r.mail.sent)
		}
	})

	t.Run("keep the decision when the email bounces, and report it", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		r.mail.rejected["member-1@gatech.edu"] = true
		res := ok(t, of(setStatus(r, id, accepted)))
		if res.Status != accepted || res.Notice.Failed != 1 || res.Notice.Sent != 0 {
			t.Errorf("response = %v", res)
		}
		if got := r.status(id); got != "accepted" {
			t.Errorf("status = %q", got)
		}
	})

	t.Run("keep the decision when email is not configured, and report it", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		svc := New(r.pool, &notify.Notifier{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
		svc.now = func() time.Time { return r.now }
		srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewCommitteeServiceHandler(svc, opts...)
		})
		c := buzzv1connect.NewCommitteeServiceClient(http.DefaultClient, srv.URL, rpctest.As("officer-1", "ADMIN"))
		res := ok(t, of(c.SetStatus(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetStatusRequest{Id: id, Status: declined}))))
		if res.Notice.Failed != 1 || r.status(id) != "declined" || len(r.mail.sent) != 0 {
			t.Errorf("notice = %v, status = %s", res.Notice, r.status(id))
		}
	})

	t.Run("send nothing when the decision rolls back", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		// The audit row is written inside the transaction; refuse it.
		r.exec(`ALTER TABLE buzz_audit_log ADD CONSTRAINT refuse_for_the_test CHECK (false) NOT VALID`)
		_, err := setStatus(r, id, accepted)
		rpctest.Refused(t, "call", err, connect.CodeInternal, "Internal server error.")
		if got := r.status(id); got != "submitted" {
			t.Errorf("status = %q, want the change rolled back", got)
		}
		if len(r.mail.sent) != 0 {
			t.Errorf("sent = %+v", r.mail.sent)
		}
	})
}

// ports: tests/api/committee-router.test.ts "committee.exportCycle"
func TestExportCycle(t *testing.T) {
	t.Run("logs the export with its cycle and row count", func(t *testing.T) {
		r := newRig(t)
		r.exec(`UPDATE buzz_user SET name = 'Ada' WHERE id = 'member-1'`)
		r.application("member-1", "submitted")
		r.application("member-2", "submitted")
		res := ok(t, of(r.officer().ExportCycle(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceExportCycleRequest{Cycle: ptr("fall-2026")}))))
		if len(res.Rows) != 2 || res.Truncated || res.Cycle != "fall-2026" {
			t.Fatalf("response = %v", res)
		}
		names := []string{res.Rows[0].Email, res.Rows[1].Email}
		if !reflect.DeepEqual(names, []string{"member-1@gatech.edu", "member-2@gatech.edu"}) && !reflect.DeepEqual(names, []string{"member-2@gatech.edu", "member-1@gatech.edu"}) {
			t.Errorf("emails = %v", names)
		}
		id := "fall-2026"
		want := []auditRow{{
			ActorID: "officer-1", Action: "export.committee", TargetType: "cycle", TargetID: &id,
			After: map[string]any{"rows": float64(2), "truncated": false},
		}}
		if got := r.audit(); !reflect.DeepEqual(got, want) {
			t.Errorf("audit = %+v, want %+v", got, want)
		}
	})

	t.Run("takes the default cycle and limits an officer to 5 a minute", func(t *testing.T) {
		r := newRig(t)
		r.cycle("fall-2026", closes)
		r.application("member-1", "submitted")
		for i := range 5 {
			res := ok(t, of(r.officer().ExportCycle(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceExportCycleRequest{}))))
			if res.Cycle != "fall-2026" || len(res.Rows) != 1 {
				t.Fatalf("call %d: %v", i+1, res)
			}
		}
		_, err := r.officer().ExportCycle(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceExportCycleRequest{}))
		rpctest.Refused(t, "call", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if n := r.queryString(`SELECT count(*)::text FROM buzz_rate_limit WHERE key = 'export-committee:officer-1'`); n != "1" {
			t.Errorf("%s rate-limit rows for export-committee:officer-1, want 1", n)
		}
	})
}

// ports: committee.list, committee.byId and committee.setNotes of committee.ts
func TestOfficerReads(t *testing.T) {
	t.Run("list is one cycle newest first, with who applied", func(t *testing.T) {
		r := newRig(t)
		r.exec(`UPDATE buzz_user SET name = 'Ada' WHERE id = 'member-1'`)
		first := r.application("member-1", "submitted")
		second := r.application("member-2", "submitted")
		r.exec(`UPDATE buzz_committee_application SET "submittedAt" = now() - interval '1 day' WHERE id = $1`, first)
		r.exec(`INSERT INTO buzz_committee_application ("userId", cycle, "wantsEvents", "discordHandle") VALUES ('officer-1', 'spring-2027', true, 'x')`)

		res := ok(t, of(r.officer().List(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceListRequest{Cycle: ptr("fall-2026")}))))
		if len(res.Rows) != 2 || res.Rows[0].Id != second || res.Rows[1].Id != first {
			t.Fatalf("rows = %v", res.Rows)
		}
		if r := res.Rows[1]; r.GetName() != "Ada" || r.Email != "member-1@gatech.edu" {
			t.Errorf("row = %v", r)
		}
		if res.Rows[0].Name != nil {
			t.Errorf("a member with no name has name %q", res.Rows[0].GetName())
		}
	})

	t.Run("list with no cycle takes the current one, else the latest to close", func(t *testing.T) {
		r := newRig(t)
		r.exec(`INSERT INTO buzz_committee_application ("userId", cycle, "wantsEvents", "discordHandle") VALUES ('member-1', 'spring-2020', true, 'x')`)
		r.cycle("spring-2020", at("2020-02-01T00:00:00Z"))
		res := ok(t, of(r.officer().List(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceListRequest{}))))
		if len(res.Rows) != 1 {
			t.Errorf("rows = %v, want the latest cycle's", res.Rows)
		}
		r.cycle("fall-2026", closes)
		res = ok(t, of(r.officer().List(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceListRequest{}))))
		if len(res.Rows) != 0 {
			t.Errorf("rows = %v, want the current cycle's (none)", res.Rows)
		}
	})

	t.Run("byId is the application with its notes, or NOT_FOUND", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		r.exec(`UPDATE buzz_committee_application SET "officerNotes" = 'strong' WHERE id = $1`, id)
		res := ok(t, of(r.officer().ById(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceByIdRequest{Id: id}))))
		if res.GetOfficerNotes() != "strong" || res.Email != "member-1@gatech.edu" {
			t.Errorf("application = %v", res)
		}
		_, err := r.officer().ById(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceByIdRequest{Id: "missing"}))
		rpctest.Refused(t, "call", err, connect.CodeNotFound, notFoundMsg)
	})

	t.Run("setNotes trims, clears on empty, and is NOT_FOUND for a missing row", func(t *testing.T) {
		r := newRig(t)
		id := r.application("member-1", "submitted")
		set := func(s *string) (*connect.Response[buzzv1.CommitteeServiceSetNotesResponse], error) {
			return r.officer().SetNotes(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetNotesRequest{Id: id, OfficerNotes: s}))
		}
		if got := ok(t, of(set(ptr("  call back  ")))); got.GetOfficerNotes() != "call back" || got.UpdatedAt == nil {
			t.Errorf("got %v", got)
		}
		if got := ok(t, of(set(ptr("   ")))); got.OfficerNotes != nil {
			t.Errorf("notes = %q, want cleared", got.GetOfficerNotes())
		}
		if got := r.queryString(`SELECT coalesce("officerNotes", 'NULL') FROM buzz_committee_application WHERE id = $1`, id); got != "NULL" {
			t.Errorf("column = %q, want NULL", got)
		}
		ok(t, of(set(ptr("x"))))
		if got := ok(t, of(set(nil))); got.OfficerNotes != nil {
			t.Errorf("an omitted notes field left %q", got.GetOfficerNotes())
		}
		from := func(notes, expected string) error {
			_, err := r.officer().SetNotes(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetNotesRequest{Id: id, OfficerNotes: &notes, ExpectedNotes: &expected}))
			return err
		}
		if err := from("theirs", ""); err != nil {
			t.Fatal(err)
		}
		if err := from("mine", ""); connect.CodeOf(err) != connect.CodeAborted {
			t.Errorf("notes edited from older ones: %v, want aborted", err)
		}
		if err := from("theirs", ""); err != nil {
			t.Errorf("the same notes again: %v", err)
		}
		if err := from("both", "theirs"); err != nil {
			t.Errorf("notes edited from the saved ones: %v", err)
		}
		if got := r.queryString(`SELECT "officerNotes" FROM buzz_committee_application WHERE id = $1`, id); got != "both" {
			t.Errorf("notes = %q, want both", got)
		}
		_, err := set(ptr(strings.Repeat("n", 4001)))
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "validation error: officer_notes: Too big: expected string to have <=4000 characters")
		_, err = r.officer().SetNotes(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetNotesRequest{Id: "missing"}))
		rpctest.Refused(t, "call", err, connect.CodeNotFound, notFoundMsg)
	})
}

// ports: tests/integration/committee-cycles.integration.test.ts "committee cycles"
func TestCommitteeCycles(t *testing.T) {
	// A semester no real cycle will ever use, so the suite owns its row.
	const cycle = "spring-2091"
	now := at("2091-02-01T17:00:00Z")
	closesAt := at("2091-02-15T05:00:00Z")
	r := newRig(t)
	r.now = now
	open := func(c buzzv1connect.CommitteeServiceClient, req *buzzv1.CommitteeServiceOpenCycleRequest) (*connect.Response[buzzv1.CommitteeServiceOpenCycleResponse], error) {
		return c.OpenCycle(t.Context(), connect.NewRequest(req))
	}
	mine := func(c buzzv1connect.CommitteeServiceClient) *buzzv1.CommitteeServiceMineResponse {
		return ok(t, of(c.Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
	}

	t.Run("refuses applications before officers open the semester", func(t *testing.T) {
		got := mine(r.member())
		if got.Cycle != nil || got.Label != "Spring 2091" || got.Open {
			t.Errorf("mine = %v", got)
		}
		_, err := r.member().Submit(t.Context(), connect.NewRequest(treasury()))
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Committee applications are closed.")
	})

	t.Run("keeps opening cycles to officers and future dates", func(t *testing.T) {
		_, err := open(r.member(), &buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(closesAt)})
		rpctest.Refused(t, "call", err, connect.CodePermissionDenied, officerOnly)
		_, err = open(r.officer(), &buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(now.Add(-time.Second))})
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Pick a close date in the future.")
		_, err = open(r.officer(), &buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(now)})
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Pick a close date in the future.")
	})

	t.Run("opens this semester once, then takes applications", func(t *testing.T) {
		opened := ok(t, of(open(r.officer(), &buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(closesAt)})))
		if opened.Id != cycle || opened.GetCreatedById() != "officer-1" || len(opened.Committees) != 4 || opened.UpdatedAt == nil {
			t.Errorf("opened = %v", opened)
		}
		// createdAt is the database's now(), long before 2091 starts, so the
		// cycle is open at the test's clock.
		_, err := open(r.officer(), &buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(closesAt)})
		rpctest.Refused(t, "call", err, connect.CodeAlreadyExists, "Spring 2091 applications already exist. Change the close date instead.")

		if got := mine(r.member()); got.GetCycle() != cycle || !got.Open {
			t.Errorf("mine = %v", got)
		}
		applied := ok(t, of(r.member().Submit(t.Context(), connect.NewRequest(treasury()))))
		if applied.Cycle != cycle || applied.Status != buzzv1.CommitteeStatus_COMMITTEE_STATUS_SUBMITTED {
			t.Errorf("applied = %v", applied)
		}

		listed := ok(t, of(r.officer().List(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceListRequest{Cycle: ptr(cycle)}))))
		if len(listed.Rows) != 1 || listed.Rows[0].UserId != "member-1" {
			t.Errorf("listed = %v", listed.Rows)
		}
		cycles := ok(t, of(r.officer().Cycles(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceCyclesRequest{}))))
		if cycles.Current != cycle || len(cycles.Cycles) != 1 || !cycles.Cycles[0].Open || cycles.Cycles[0].Applications != 1 || cycles.Cycles[0].Label != "Spring 2091" {
			t.Errorf("cycles = %v", cycles)
		}
	})

	t.Run("closes early when an officer moves the date to now", func(t *testing.T) {
		moved := ok(t, of(r.officer().SetCycleCloses(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleClosesRequest{Id: cycle, ClosesAt: timestamppb.New(now)}))))
		if moved.UpdatedAt == nil || !moved.ClosesAt.AsTime().Equal(now) {
			t.Errorf("moved = %v", moved)
		}
		if got := mine(r.member()); got.GetCycle() != cycle || got.Open {
			t.Errorf("mine = %v, want the cycle still shown but closed", got)
		}
		_, err := r.member().Submit(t.Context(), connect.NewRequest(treasury()))
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Committee applications are closed.")
		_, err = r.officer().SetCycleCloses(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleClosesRequest{Id: "fall-2092", ClosesAt: timestamppb.New(closesAt)}))
		rpctest.Refused(t, "call", err, connect.CodeNotFound, "Committee cycle not found.")
	})
}

// ports: tests/integration/committee-cycles.integration.test.ts "committee cycle opened in December"
func TestCommitteeCycleOpenedInDecember(t *testing.T) {
	r := newRig(t)
	closesAt := at("2095-01-31T05:00:00Z")
	open := func(req *buzzv1.CommitteeServiceOpenCycleRequest) (*connect.Response[buzzv1.CommitteeServiceOpenCycleResponse], error) {
		return r.officer().OpenCycle(t.Context(), connect.NewRequest(req))
	}
	mine := func() *buzzv1.CommitteeServiceMineResponse {
		return ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
	}

	t.Run("names the cycle for the semester it recruits, not the day it opened", func(t *testing.T) {
		r.now = at("2094-12-20T17:00:00Z")
		if got := ok(t, of(open(&buzzv1.CommitteeServiceOpenCycleRequest{ClosesAt: timestamppb.New(closesAt)}))).Id; got != "spring-2095" {
			t.Errorf("id = %q, want spring-2095", got)
		}
		if got := mine(); got.GetCycle() != "spring-2095" || !got.Open {
			t.Errorf("mine = %v", got)
		}
	})

	t.Run("keeps taking applications after January 1", func(t *testing.T) {
		r.now = at("2095-01-02T17:00:00Z")
		if got := mine(); got.GetCycle() != "spring-2095" || got.Label != "Spring 2095" || !got.Open {
			t.Errorf("mine = %v", got)
		}
		applied := ok(t, of(r.member().Submit(t.Context(), connect.NewRequest(treasury()))))
		if applied.Cycle != "spring-2095" || applied.Status != buzzv1.CommitteeStatus_COMMITTEE_STATUS_SUBMITTED {
			t.Errorf("applied = %v", applied)
		}
		if got := mine(); got.Application.GetCycle() != "spring-2095" {
			t.Errorf("mine = %v", got)
		}
		cycles := ok(t, of(r.officer().Cycles(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceCyclesRequest{}))))
		if cycles.Current != "spring-2095" || cycles.Cycles[0].Id != "spring-2095" || !cycles.Cycles[0].Open || cycles.Cycles[0].Applications != 1 {
			t.Errorf("cycles = %v", cycles)
		}
		listed := ok(t, of(r.officer().List(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceListRequest{}))))
		if len(listed.Rows) != 1 {
			t.Errorf("listed = %v", listed.Rows)
		}
		withdrawn := ok(t, of(r.member().Withdraw(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceWithdrawRequest{}))))
		if withdrawn.Cycle != "spring-2095" || withdrawn.Status != buzzv1.CommitteeStatus_COMMITTEE_STATUS_WITHDRAWN {
			t.Errorf("withdrawn = %v", withdrawn)
		}
	})

	t.Run("takes an explicit semester when the close date falls in the other one", func(t *testing.T) {
		r.now = at("2095-12-20T17:00:00Z")
		// Closes December 31, which is still fall by the calendar.
		got := ok(t, of(open(&buzzv1.CommitteeServiceOpenCycleRequest{Semester: ptr("spring-2096"), ClosesAt: timestamppb.New(at("2096-01-01T04:00:00Z"))})))
		if got.Id != "spring-2096" {
			t.Errorf("id = %q", got.Id)
		}
		_, err := open(&buzzv1.CommitteeServiceOpenCycleRequest{Semester: ptr("spring-2099"), ClosesAt: timestamppb.New(at("2096-01-01T04:00:00Z"))})
		rpctest.Refused(t, "call", err, connect.CodeInvalidArgument, "Open applications for this semester or the next one.")

		cycles := ok(t, of(r.officer().Cycles(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceCyclesRequest{}))))
		var ids []string
		for _, o := range cycles.Openable {
			ids = append(ids, o.Id)
		}
		if !reflect.DeepEqual(ids, []string{"fall-2095"}) {
			t.Errorf("openable = %v, want [fall-2095]", ids)
		}
	})

	t.Run("still shows it once it closes before its semester starts", func(t *testing.T) {
		// 23:30 on December 31 in Atlanta: closed, and still fall.
		r.now = at("2096-01-01T04:30:00Z")
		if got := mine(); got.GetCycle() != "spring-2096" || got.Open {
			t.Errorf("mine = %v", got)
		}
	})
}

func TestNextCycleClosedKeepsThisSemestersApplication(t *testing.T) {
	r := newRig(t)
	r.now = at("2026-12-28T17:00:00Z")
	r.cycle("fall-2026", at("2026-09-15T04:00:00Z"))
	r.cycle("spring-2027", at("2026-12-20T05:00:00Z"))
	id := r.application("member-1", "submitted")

	got := ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
	if got.GetCycle() != "fall-2026" || got.Label != "Fall 2026" || got.Open || got.Application.GetId() != id {
		t.Errorf("mine = %v", got)
	}
	got = ok(t, of(r.member2().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
	if got.GetCycle() != "spring-2027" || got.Application != nil {
		t.Errorf("mine without an application = %v", got)
	}
	ok(t, of(r.member().Withdraw(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceWithdrawRequest{}))))
	if s := r.status(id); s != "withdrawn" {
		t.Errorf("status = %q", s)
	}
}

func TestOpenCycleCommittees(t *testing.T) {
	r := newRig(t)
	r.now = at("2091-02-01T17:00:00Z")
	list := func(ids ...buzzv1.CommitteeId) *buzzv1.CommitteeIdList { return &buzzv1.CommitteeIdList{Ids: ids} }
	const (
		website = buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE
		events  = buzzv1.CommitteeId_COMMITTEE_ID_EVENTS
	)

	t.Run("stores the committees in canonical order, once each", func(t *testing.T) {
		got := ok(t, of(r.officer().OpenCycle(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceOpenCycleRequest{
			ClosesAt: timestamppb.New(at("2091-02-15T05:00:00Z")), Committees: list(website, events, website),
		}))))
		if !reflect.DeepEqual(got.Committees, []buzzv1.CommitteeId{events, website}) {
			t.Errorf("committees = %v", got.Committees)
		}
	})

	t.Run("refuses an empty list that was sent", func(t *testing.T) {
		_, err := r.officer().OpenCycle(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceOpenCycleRequest{
			Semester: ptr("fall-2091"), ClosesAt: timestamppb.New(at("2091-09-15T05:00:00Z")), Committees: list(),
		}))
		// The refusal is at committees, where committeeIdsSchema reports it, and
		// not at committees.ids, where the list's own field would put it.
		wantViolation(t, err, "committees: Open at least one committee.")
	})

	t.Run("setCycleCommittees replaces them, and is NOT_FOUND for a cycle that is not there", func(t *testing.T) {
		got := ok(t, of(r.officer().SetCycleCommittees(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleCommitteesRequest{
			Id: "spring-2091", Committees: list(buzzv1.CommitteeId_COMMITTEE_ID_TREASURY),
		}))))
		if !reflect.DeepEqual(got.Committees, []buzzv1.CommitteeId{buzzv1.CommitteeId_COMMITTEE_ID_TREASURY}) || got.UpdatedAt == nil {
			t.Errorf("cycle = %v", got)
		}
		_, err := r.officer().SetCycleCommittees(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleCommitteesRequest{
			Id: "fall-2092", Committees: list(events),
		}))
		rpctest.Refused(t, "call", err, connect.CodeNotFound, "Committee cycle not found.")
	})

	t.Run("setCycleCommittees refuses an empty list at committees too", func(t *testing.T) {
		_, err := r.officer().SetCycleCommittees(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleCommitteesRequest{
			Id: "spring-2091", Committees: list(),
		}))
		wantViolation(t, err, "committees: Open at least one committee.")
	})

	t.Run("rejects a malformed semester id", func(t *testing.T) {
		for _, id := range []string{"", "fall2026", "winter-2026", "fall-26", "fall-2026\n"} {
			_, err := r.officer().SetCycleCloses(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleClosesRequest{Id: id, ClosesAt: timestamppb.Now()}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("id %q: err = %v", id, err)
			}
		}
	})
}

// ports: pg-errors.ts isUndefinedTable, as committee.ts uses it: a deployment
// whose migration has not run has no cycle, no application and an empty list.
func TestWithoutTheCommitteeTables(t *testing.T) {
	r := newRig(t)
	r.exec(`DROP TABLE buzz_committee_application, buzz_committee_cycle CASCADE`)

	mine := ok(t, of(r.member().Mine(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceMineRequest{}))))
	if mine.Cycle != nil || mine.Application != nil || mine.Open {
		t.Errorf("mine = %v", mine)
	}
	for name, req := range map[string]*buzzv1.CommitteeServiceListRequest{
		"no cycle named": {},
		"a cycle named":  {Cycle: ptr("fall-2026")},
	} {
		if list := ok(t, of(r.officer().List(t.Context(), connect.NewRequest(req)))); len(list.Rows) != 0 {
			t.Errorf("%s: rows = %v", name, list.Rows)
		}
	}
	_, err := r.member().Submit(t.Context(), connect.NewRequest(treasury()))
	rpctest.Refused(t, "submit", err, connect.CodeInvalidArgument, "Committee applications are closed.")
	// Every other read still fails: only these three answer a default.
	_, err = r.officer().ById(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceByIdRequest{Id: "x"}))
	rpctest.Refused(t, "byId", err, connect.CodeInternal, "Internal server error.")
}

// A service built with no notifier has nothing to send with: no mailer and no
// webhook.
func TestNoNotifierSendsNothing(t *testing.T) {
	n := New(nil, nil).notify
	if n == nil || n.Mail != nil || n.Webhook != "" {
		t.Errorf("notifier = %+v, want one with no mailer and no webhook", n)
	}
}

// wantViolation expects err to be InvalidArgument with exactly one violation,
// read from the buf.validate.Violations detail a client gets, as "path: message".
func wantViolation(t *testing.T, err error, want string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
	var got []string
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if derr != nil {
			t.Fatal(derr)
		}
		if vs, ok := v.(*validate.Violations); ok {
			for _, x := range vs.Violations {
				got = append(got, protovalidate.FieldPathString(x.GetField())+": "+x.GetMessage())
			}
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("violations = %q, want [%q]", got, want)
	}
}

// A change that says what it was made from does not replace another's.
func TestSetCycleCommitteesFromAnOpenedList(t *testing.T) {
	const (
		events    = buzzv1.CommitteeId_COMMITTEE_ID_EVENTS
		marketing = buzzv1.CommitteeId_COMMITTEE_ID_MARKETING
		website   = buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE
	)
	list := func(ids ...buzzv1.CommitteeId) *buzzv1.CommitteeIdList { return &buzzv1.CommitteeIdList{Ids: ids} }
	r := newRig(t)
	r.cycle("fall-2026", closes, "events")
	save := func(opened *buzzv1.CommitteeIdList, ids ...buzzv1.CommitteeId) error {
		_, err := r.officer().SetCycleCommittees(t.Context(), connect.NewRequest(&buzzv1.CommitteeServiceSetCycleCommitteesRequest{
			Id: "fall-2026", Committees: list(ids...), Opened: opened,
		}))
		return err
	}
	held := func() string {
		return r.queryString(`SELECT array_to_string(committees, ',') FROM buzz_committee_cycle WHERE id = 'fall-2026'`)
	}

	if err := save(list(events), events, website); err != nil {
		t.Fatal(err)
	}
	// Sent again after a lost answer.
	if err := save(list(events), events, website); err != nil {
		t.Fatal(err)
	}
	// The next change starts from the first one.
	if err := save(list(website, events), website); err != nil {
		t.Fatal(err)
	}

	rpctest.Refused(t, "save over a change", save(list(events), events, marketing), connect.CodeAborted,
		"Someone else changed these committees. Check them, then choose again.")
	if got := held(); got != "website" {
		t.Errorf("committees = %q, want the refused save to write nothing", got)
	}

	// A web build that sends no opened list saves over anything, as before.
	if err := save(nil, events, marketing); err != nil {
		t.Fatal(err)
	}
	if got := held(); got != "events,marketing" {
		t.Errorf("committees = %q", got)
	}
}

func TestSetStatusOfAWithdrawnApplication(t *testing.T) {
	r := newRig(t)
	r.cycle("fall-2026", closes)
	id := r.application("member-1", "withdrawn")

	for _, status := range []buzzv1.CommitteeStatus{interviewing, accepted, declined} {
		_, err := setStatus(r, id, status)
		rpctest.Refused(t, "call", err, connect.CodeFailedPrecondition, "This application was withdrawn.")
	}
	if got := r.status(id); got != "withdrawn" {
		t.Errorf("status = %q", got)
	}
	if len(r.audit()) != 0 || len(r.mail.sent) != 0 {
		t.Errorf("audit = %+v, mail = %v", r.audit(), r.mail.sent)
	}
	// The officer's own "withdrawn", sent again after a lost answer.
	ok(t, of(setStatus(r, id, buzzv1.CommitteeStatus_COMMITTEE_STATUS_WITHDRAWN)))

	// Applying again brings it back to the inbox, where it can be decided.
	ok(t, of(r.member().Submit(t.Context(), connect.NewRequest(treasury()))))
	ok(t, of(setStatus(r, id, interviewing)))
}
