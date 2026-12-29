// ports: tests/integration/audit-log.integration.test.ts describe("the officer lists"): the three cases
// ports: packages/api/src/routers/audit.ts input schemas (what zod refused, protovalidate refuses)
package audit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

var t0 = time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// addUser inserts a member. A blank name is NULL.
func addUser(t *testing.T, pool *pgxpool.Pool, id, name, role string) {
	t.Helper()
	var n *string
	if name != "" {
		n = &name
	}
	mustExec(t, pool, `INSERT INTO buzz_user (id, name, email, role) VALUES ($1, $2, $3, $4)`, id, n, id+"@example.invalid", role)
}

type auditRow struct {
	id, actor, action, targetType string
	targetID, targetLabel         *string
	before, after                 *string // JSON text
	at                            time.Time
}

func addAudit(t *testing.T, pool *pgxpool.Pool, r auditRow) {
	t.Helper()
	if r.targetType == "" {
		r.targetType = "member"
	}
	mustExec(t, pool, `INSERT INTO buzz_audit_log (id, "actorId", action, "targetType", "targetId", "targetLabel", before, after, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9)`,
		r.id, r.actor, r.action, r.targetType, r.targetID, r.targetLabel, r.before, r.after, r.at)
}

type ledgerRow struct {
	id, user, source, reason string
	delta                    int
	event, actedBy           *string
	at                       time.Time
}

func addLedger(t *testing.T, pool *pgxpool.Pool, r ledgerRow) {
	t.Helper()
	if r.reason == "" {
		r.reason = "test"
	}
	mustExec(t, pool, `INSERT INTO buzz_points_ledger (id, "userId", delta, reason, source, "eventId", "actedByUserId", at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, r.id, r.user, r.delta, r.reason, r.source, r.event, r.actedBy, r.at)
}

func str(s string) *string { return &s }

// rig is the service behind the real Mux on a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return &rig{pool: pool, srv: serve(t, New(pool))}
}

// serve mounts the service behind the real Mux. The log of failed calls is
// printed when the test fails, because the client sees only "Internal server
// error." for most faults.
func serve(t *testing.T, s *Service) *rpctest.Server {
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAuditServiceHandler(s, opts...)
	})
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("rpc.error log:\n%s", srv.Log)
		}
	})
	return srv
}

func (r *rig) officer() buzzv1connect.AuditServiceClient {
	return buzzv1connect.NewAuditServiceClient(http.DefaultClient, r.srv.URL, rpctest.As("officer", "ADMIN"))
}

func logIDs(res *buzzv1.AuditServiceLogResponse) []string {
	ids := []string{}
	for _, e := range res.Rows {
		ids = append(ids, e.Id)
	}
	return ids
}

// row is its operands separated by one space each.
func row(parts ...any) string { return strings.TrimSpace(fmt.Sprintln(parts...)) }

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if row(got) != row(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// ports: "page the log newest first and filter by officer, action and date"
func TestLogPagesNewestFirstAndFilters(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "officer", "Officer", "ADMIN")
	addUser(t, r.pool, "boss", "Boss", "SUPER_ADMIN")
	addAudit(t, r.pool, auditRow{id: "r1", actor: "boss", action: "member.set_role", at: t0})
	addAudit(t, r.pool, auditRow{id: "r2", actor: "officer", action: "export.roster", targetType: "roster", at: t0.Add(time.Hour)})
	addAudit(t, r.pool, auditRow{id: "r3", actor: "officer", action: "event.create", targetType: "event", at: t0.Add(2 * time.Hour)})
	// The same instant as r3: the id breaks the tie, descending.
	addAudit(t, r.pool, auditRow{id: "r4", actor: "officer", action: "event.update", targetType: "event", at: t0.Add(2 * time.Hour)})
	addAudit(t, r.pool, auditRow{id: "r5", actor: "boss", action: "export.roster", targetType: "roster", at: t0.Add(3 * time.Hour)})
	c := r.officer()
	ctx := t.Context()
	call := func(m *buzzv1.AuditServiceLogRequest) *buzzv1.AuditServiceLogResponse {
		t.Helper()
		res, err := c.Log(ctx, connect.NewRequest(m))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	all := call(&buzzv1.AuditServiceLogRequest{})
	equal(t, "everything, newest first", logIDs(all), []string{"r5", "r4", "r3", "r2", "r1"})
	equal(t, "total", all.Total, 5)

	byBoss := call(&buzzv1.AuditServiceLogRequest{ActorId: str("boss")})
	equal(t, "by actor", logIDs(byBoss), []string{"r5", "r1"})
	equal(t, "by actor, total", byBoss.Total, 2)

	byAction := call(&buzzv1.AuditServiceLogRequest{ActorId: str("officer"), Action: str("export.roster")})
	equal(t, "by actor and action", logIDs(byAction), []string{"r2"})
	equal(t, "by actor and action, total", byAction.Total, 1)

	// from is the first instant included and to the first one left out.
	equal(t, "from includes its instant", logIDs(call(&buzzv1.AuditServiceLogRequest{From: timestamppb.New(t0.Add(2 * time.Hour))})), []string{"r5", "r4", "r3"})
	equal(t, "to leaves its instant out", logIDs(call(&buzzv1.AuditServiceLogRequest{To: timestamppb.New(t0.Add(2 * time.Hour))})), []string{"r2", "r1"})
	window := call(&buzzv1.AuditServiceLogRequest{From: timestamppb.New(t0.Add(time.Hour)), To: timestamppb.New(t0.Add(3 * time.Hour))})
	equal(t, "from and to", logIDs(window), []string{"r4", "r3", "r2"})

	future := call(&buzzv1.AuditServiceLogRequest{ActorId: str("officer"), From: timestamppb.New(time.Now().Add(24 * time.Hour))})
	equal(t, "from in the future", future.Total, 0)
	past := call(&buzzv1.AuditServiceLogRequest{ActorId: str("officer"), To: timestamppb.New(time.Now().Add(-365 * 24 * time.Hour))})
	equal(t, "to a year ago", past.Total, 0)
	if len(future.Rows) != 0 {
		t.Errorf("rows = %v, want none", future.Rows)
	}

	page := call(&buzzv1.AuditServiceLogRequest{Limit: proto.Int32(2), Offset: proto.Int32(1)})
	equal(t, "second and third", logIDs(page), []string{"r4", "r3"})
	equal(t, "total counts every match, not the page", page.Total, 5)

	actors := map[string]string{}
	for _, e := range all.Rows {
		actors[e.Id] = e.GetActorName()
	}
	equal(t, "actor names", actors["r1"]+actors["r2"], "BossOfficer")
}

func TestLogDefaultsToFiftyRows(t *testing.T) {
	r := newRig(t)
	mustExec(t, r.pool, `INSERT INTO buzz_audit_log ("actorId", action, "targetType", at)
		SELECT 'a', 'event.create', 'event', $1::timestamptz + n * interval '1 second' FROM generate_series(1, 55) n`, t0)
	res, err := r.officer().Log(t.Context(), connect.NewRequest(&buzzv1.AuditServiceLogRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "rows", len(res.Msg.Rows), 50)
	equal(t, "total", res.Msg.Total, 55)
}

func TestLogRows(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "officer", "Officer", "ADMIN")
	addUser(t, r.pool, "target", "Target Name", "MEMBER")
	// The same id as the target member, but an event: its name must not show.
	addAudit(t, r.pool, auditRow{id: "member", actor: "officer", action: "member.set_role", targetID: str("target"), targetLabel: str("target@example.invalid"),
		before: str(`{"role":"MEMBER"}`), after: str(`{"role":"ADMIN","points":10,"nested":{"k":[1,"a"]},"saveId":"never shown"}`), at: t0})
	addAudit(t, r.pool, auditRow{id: "event", actor: "officer", action: "event.update", targetType: "event", targetID: str("target"), targetLabel: str("Kickoff"), at: t0.Add(time.Second)})
	// Both accounts are gone: only what the row itself kept is left.
	addAudit(t, r.pool, auditRow{id: "gone", actor: "deleted-actor", action: "member.set_role", targetID: str("deleted-target"), targetLabel: str("old@example.invalid"), at: t0.Add(2 * time.Second)})
	// An export has no target id and no before.
	addAudit(t, r.pool, auditRow{id: "export", actor: "officer", action: "export.roster", targetType: "roster", after: str(`{"rows":3}`), at: t0.Add(3 * time.Second)})

	res, err := r.officer().Log(t.Context(), connect.NewRequest(&buzzv1.AuditServiceLogRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]*buzzv1.AuditEntry{}
	for _, e := range res.Msg.Rows {
		rows[e.Id] = e
	}

	m := rows["member"]
	equal(t, "member: action", m.Action, "member.set_role")
	equal(t, "member: actor", m.GetActorName()+" "+m.GetActorEmail(), "Officer officer@example.invalid")
	equal(t, "member: target", m.GetTargetName()+" "+m.GetTargetEmail(), "Target Name target@example.invalid")
	equal(t, "member: label", m.GetTargetLabel(), "target@example.invalid")
	equal(t, "member: at", m.At.AsTime(), t0)
	equal(t, "member: before", m.Before.AsMap(), map[string]any{"role": "MEMBER"})
	equal(t, "member: after", m.After.AsMap(), map[string]any{"role": "ADMIN", "points": float64(10), "nested": map[string]any{"k": []any{float64(1), "a"}}})

	e := rows["event"]
	equal(t, "event: target type", e.TargetType, "event")
	if e.TargetName != nil || e.TargetEmail != nil {
		t.Errorf("event target shows a member's name %v / %v", e.TargetName, e.TargetEmail)
	}
	equal(t, "event: label", e.GetTargetLabel(), "Kickoff")
	if e.Before != nil || e.After != nil {
		t.Errorf("event: before and after are %v and %v, want unset", e.Before, e.After)
	}

	g := rows["gone"]
	if g.ActorName != nil || g.ActorEmail != nil || g.TargetName != nil || g.TargetEmail != nil {
		t.Errorf("gone: names of accounts that no longer exist: %v", g)
	}
	equal(t, "gone: actor id and label", g.ActorId+" "+g.GetTargetLabel(), "deleted-actor old@example.invalid")

	x := rows["export"]
	if x.TargetId != nil || x.Before != nil {
		t.Errorf("export: target id %v, before %v, want unset", x.TargetId, x.Before)
	}
	equal(t, "export: after", x.After.AsMap(), map[string]any{"rows": float64(3)})
}

// A zod schema refused these before any query ran; protovalidate does now.
func TestLogAndLedgerRefuseWhatZodRefused(t *testing.T) {
	r := newRig(t)
	c := r.officer()
	long := strings.Repeat("a", 256)
	for name, call := range map[string]func() error{
		"log: limit 0":        func() error { return log(c, &buzzv1.AuditServiceLogRequest{Limit: proto.Int32(0)}) },
		"log: limit 101":      func() error { return log(c, &buzzv1.AuditServiceLogRequest{Limit: proto.Int32(101)}) },
		"log: offset -1":      func() error { return log(c, &buzzv1.AuditServiceLogRequest{Offset: proto.Int32(-1)}) },
		"log: empty actor":    func() error { return log(c, &buzzv1.AuditServiceLogRequest{ActorId: str("")}) },
		"log: actor of 256":   func() error { return log(c, &buzzv1.AuditServiceLogRequest{ActorId: str(long)}) },
		"log: empty action":   func() error { return log(c, &buzzv1.AuditServiceLogRequest{Action: str("")}) },
		"log: unknown action": func() error { return log(c, &buzzv1.AuditServiceLogRequest{Action: str("member.teleport")}) },
		"log: wrong case":     func() error { return log(c, &buzzv1.AuditServiceLogRequest{Action: str("MEMBER.SET_ROLE")}) },
		"ledger: limit 0":     func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Limit: proto.Int32(0)}) },
		"ledger: limit 101":   func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Limit: proto.Int32(101)}) },
		"ledger: offset -1":   func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Offset: proto.Int32(-1)}) },
		"ledger: search of 101": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str(strings.Repeat("a", 101))})
		},
		// zod counts code points, as protovalidate does: an emoji is one.
		"log: actor of 256 emoji": func() error {
			return log(c, &buzzv1.AuditServiceLogRequest{ActorId: str(strings.Repeat("😀", 256))})
		},
		"ledger: search of 101 emoji": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str(strings.Repeat("😀", 101))})
		},
		// zod trims first and counts what is left.
		"ledger: search of 101 after the padding": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str("  " + strings.Repeat("a", 101) + "\u00a0")})
		},
		"log: from past year 9999": func() error {
			return log(c, &buzzv1.AuditServiceLogRequest{From: &timestamppb.Timestamp{Seconds: 253402300800}})
		},
		"log: to before year 1": func() error {
			return log(c, &buzzv1.AuditServiceLogRequest{To: &timestamppb.Timestamp{Seconds: -62135596801}})
		},
		"ledger: from past year 9999": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{From: &timestamppb.Timestamp{Seconds: 253402300800}})
		},
		"ledger: to before year 1": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{To: &timestamppb.Timestamp{Seconds: -62135596801}})
		},
		"ledger: empty source":   func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Source: str("")}) },
		"ledger: unknown source": func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Source: str("bonus")}) },
	} {
		if got := connect.CodeOf(call()); got != connect.CodeInvalidArgument {
			t.Errorf("%s: code %v, want invalid_argument", name, got)
		}
	}
	// The bounds themselves are fine.
	for name, call := range map[string]func() error{
		"log: limit 1":      func() error { return log(c, &buzzv1.AuditServiceLogRequest{Limit: proto.Int32(1)}) },
		"log: limit 100":    func() error { return log(c, &buzzv1.AuditServiceLogRequest{Limit: proto.Int32(100)}) },
		"log: actor of 255": func() error { return log(c, &buzzv1.AuditServiceLogRequest{ActorId: str(long[:255])}) },
		"log: the widest window": func() error {
			return log(c, &buzzv1.AuditServiceLogRequest{From: &timestamppb.Timestamp{Seconds: -62135596800}, To: &timestamppb.Timestamp{Seconds: 253402300799}})
		},
		"log: an action":   func() error { return log(c, &buzzv1.AuditServiceLogRequest{Action: str("kin_group.carry_forward")}) },
		"ledger: a source": func() error { return ledger(c, &buzzv1.AuditServiceLedgerRequest{Source: str("kin_group_award")}) },
		"ledger: search of 100": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str(strings.Repeat("a", 100))})
		},
		"log: actor of 255 emoji": func() error {
			return log(c, &buzzv1.AuditServiceLogRequest{ActorId: str(strings.Repeat("😀", 255))})
		},
		"ledger: search of 100 after the padding": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str("  " + strings.Repeat("a", 100) + "\u00a0\uFEFF")})
		},
		"ledger: search of 100 emoji": func() error {
			return ledger(c, &buzzv1.AuditServiceLedgerRequest{Search: str(strings.Repeat("😀", 100))})
		},
	} {
		if err := call(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func log(c buzzv1connect.AuditServiceClient, m *buzzv1.AuditServiceLogRequest) error {
	_, err := c.Log(context.Background(), connect.NewRequest(m))
	return err
}

func ledger(c buzzv1connect.AuditServiceClient, m *buzzv1.AuditServiceLedgerRequest) error {
	_, err := c.Ledger(context.Background(), connect.NewRequest(m))
	return err
}

func TestActors(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "u-zed", "zed", "ADMIN")
	addUser(t, r.pool, "u-amy", "Amy", "ADMIN")
	addUser(t, r.pool, "u-mail", "", "ADMIN") // no name: sorts by its email
	addAudit(t, r.pool, auditRow{id: "1", actor: "u-zed", action: "event.create", targetType: "event", at: t0})
	addAudit(t, r.pool, auditRow{id: "2", actor: "u-zed", action: "event.update", targetType: "event", at: t0})
	addAudit(t, r.pool, auditRow{id: "3", actor: "u-amy", action: "event.create", targetType: "event", at: t0})
	addAudit(t, r.pool, auditRow{id: "4", actor: "u-mail", action: "event.create", targetType: "event", at: t0})
	// An actor whose account is gone is listed by id, sorted as the id.
	addAudit(t, r.pool, auditRow{id: "5", actor: "bob-gone", action: "event.create", targetType: "event", at: t0})

	res, err := r.officer().Actors(t.Context(), connect.NewRequest(&buzzv1.AuditServiceActorsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range res.Msg.Actors {
		got = append(got, fmt.Sprintf("%s|%s|%s", a.Id, a.GetName(), a.GetEmail()))
	}
	// lower(coalesce(name, email, id)): amy, bob-gone, u-mail@example.invalid, zed.
	want := []string{"u-amy|Amy|u-amy@example.invalid", "bob-gone||", "u-mail||u-mail@example.invalid", "u-zed|zed|u-zed@example.invalid"}
	equal(t, "actors", got, want)
	if a := res.Msg.Actors[1]; a.Name != nil || a.Email != nil {
		t.Errorf("an actor with no account has a name or email: %v", a)
	}
}

func TestActorsStopAtTwoHundred(t *testing.T) {
	r := newRig(t)
	mustExec(t, r.pool, `INSERT INTO buzz_audit_log ("actorId", action, "targetType", at)
		SELECT 'actor-' || lpad(n::text, 3, '0'), 'event.create', 'event', $1 FROM generate_series(1, 205) n`, t0)
	res, err := r.officer().Actors(t.Context(), connect.NewRequest(&buzzv1.AuditServiceActorsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "actors", len(res.Msg.Actors), 200)
	equal(t, "first", res.Msg.Actors[0].Id, "actor-001")
}

// ports: "page the ledger and filter by member and source, with the net of every match"
func TestLedgerPagesAndFilters(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "officer", "Officer", "ADMIN")
	addUser(t, r.pool, "aud-removed", "Name removed", "MEMBER")
	addUser(t, r.pool, "other", "Someone Else", "MEMBER")
	mustExec(t, r.pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById") VALUES ('ev', 'Kickoff', $1, 'ABCD2345', 'officer')`, t0)
	addLedger(t, r.pool, ledgerRow{id: "l1", user: "aud-removed", delta: 9, source: "check_in", event: str("ev"), at: t0})
	addLedger(t, r.pool, ledgerRow{id: "l2", user: "aud-removed", delta: -9, source: "check_in_removed", event: str("ev"), actedBy: str("officer"), at: t0.Add(time.Hour)})
	addLedger(t, r.pool, ledgerRow{id: "l3", user: "other", delta: 5, source: "kin_award", reason: "Mentoring", actedBy: str("officer"), at: t0.Add(2 * time.Hour)})
	c := r.officer()
	call := func(m *buzzv1.AuditServiceLedgerRequest) *buzzv1.AuditServiceLedgerResponse {
		t.Helper()
		res, err := c.Ledger(t.Context(), connect.NewRequest(m))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	ids := func(res *buzzv1.AuditServiceLedgerResponse) []string {
		out := []string{}
		for _, e := range res.Rows {
			out = append(out, e.Id)
		}
		return out
	}

	everyone := call(&buzzv1.AuditServiceLedgerRequest{})
	equal(t, "everything, newest first", ids(everyone), []string{"l3", "l2", "l1"})
	equal(t, "everything: total and net", row(everyone.Total, everyone.Net), "3 5")

	forMember := call(&buzzv1.AuditServiceLedgerRequest{Search: str("aud-removed")})
	equal(t, "for a member: ids", ids(forMember), []string{"l2", "l1"})
	equal(t, "for a member: total", forMember.Total, 2)
	equal(t, "for a member: net", forMember.Net, 0)

	removals := call(&buzzv1.AuditServiceLedgerRequest{Search: str("aud-removed"), Source: str("check_in_removed")})
	equal(t, "removals: ids", ids(removals), []string{"l2"})
	equal(t, "removals: net", removals.Net, -9)

	// The net is of every match, not of the page.
	paged := call(&buzzv1.AuditServiceLedgerRequest{Search: str("aud-removed"), Limit: proto.Int32(1), Offset: proto.Int32(1)})
	equal(t, "paged: ids", ids(paged), []string{"l1"})
	equal(t, "paged: total and net", row(paged.Total, paged.Net), "2 0")
	byName := call(&buzzv1.AuditServiceLedgerRequest{Search: str("someone"), Limit: proto.Int32(1)})
	equal(t, "case-insensitive name match", ids(byName), []string{"l3"})
	equal(t, "name match: net", byName.Net, 5)

	// The window applies to the ledger's own instants, from included and to left out.
	equal(t, "from", ids(call(&buzzv1.AuditServiceLedgerRequest{From: timestamppb.New(t0.Add(time.Hour))})), []string{"l3", "l2"})
	equal(t, "to", ids(call(&buzzv1.AuditServiceLedgerRequest{To: timestamppb.New(t0.Add(time.Hour))})), []string{"l1"})

	// A search that matches no one is an empty page with a zero net, not an error.
	none := call(&buzzv1.AuditServiceLedgerRequest{Search: str("nobody by this name")})
	equal(t, "no match", row(len(none.Rows), none.Total, none.Net), "0 0 0")

	// Row fields: the member, who gave the points, and what the points were for.
	byID := map[string]*buzzv1.LedgerEntry{}
	for _, e := range everyone.Rows {
		byID[e.Id] = e
	}
	l2 := byID["l2"]
	equal(t, "l2", row(l2.Delta, l2.Source, l2.GetEventId(), l2.UserId, l2.GetName(), l2.Email, l2.GetActorName(), l2.GetActorEmail()),
		"-9 check_in_removed ev aud-removed Name removed aud-removed@example.invalid Officer officer@example.invalid")
	equal(t, "l2: at", l2.At.AsTime(), t0.Add(time.Hour))
	l1 := byID["l1"]
	if l1.ActorName != nil || l1.ActorEmail != nil {
		t.Errorf("a check-in by code names an actor: %v", l1)
	}
	equal(t, "l3: reason and no event", row(byID["l3"].Reason, byID["l3"].EventId), "Mentoring <nil>")
}

func TestLedgerSearchIsLiteralAndTrimmed(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "u1", "a_b", "MEMBER")
	addUser(t, r.pool, "u2", "axb", "MEMBER")
	addUser(t, r.pool, "u3", `back\slash`, "MEMBER")
	addUser(t, r.pool, "u4", "100% sure", "MEMBER")
	addUser(t, r.pool, "u5", "", "MEMBER") // no name: found by its email
	for _, u := range []string{"u1", "u2", "u3", "u4", "u5"} {
		addLedger(t, r.pool, ledgerRow{id: "l-" + u, user: u, delta: 1, source: "check_in", at: t0})
	}
	c := r.officer()
	total := func(search string) int32 {
		t.Helper()
		res, err := c.Ledger(t.Context(), connect.NewRequest(&buzzv1.AuditServiceLedgerRequest{Search: &search}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Total
	}
	for search, want := range map[string]int32{
		"%":                   1, // only "100% sure" contains a percent sign
		"_":                   1, // only "a_b" contains an underscore
		"a_b":                 1, // not "axb"
		`\`:                   1,
		`\\`:                  0,
		"100%":                1,
		"u5@example":          1,
		"  a_b  ":             1, // trimmed
		"\uFEFFa_b\u00a0":     1, // JavaScript's trim drops a byte order mark and a no-break space
		"   ":                 5, // blank after trimming: no filter
		"":                    5,
		"zzz":                 0,
		"'; DROP TABLE x; --": 0,
	} {
		if got := total(search); got != want {
			t.Errorf("search %q: total %d, want %d", search, got, want)
		}
	}
	mustExec(t, r.pool, `SELECT 1 FROM buzz_points_ledger LIMIT 1`)
}

// ports: "are for officers", and the gate before any query that tRPC's
// adminProcedure was
func TestOnlyOfficersCall(t *testing.T) {
	// No pool: a call that got past the gate would panic on it, and that comes
	// back as Internal.
	srv := serve(t, New(nil))
	for role, want := range map[string]struct {
		as   []connect.ClientOption
		code connect.Code
		msg  string
	}{
		"anonymous": {nil, connect.CodeUnauthenticated, "UNAUTHORIZED"},
		"MEMBER":    {[]connect.ClientOption{rpctest.As("member", "MEMBER")}, connect.CodePermissionDenied, "Officer access required."},
	} {
		c := buzzv1connect.NewAuditServiceClient(http.DefaultClient, srv.URL, want.as...)
		ctx := context.Background()
		_, errLog := c.Log(ctx, connect.NewRequest(&buzzv1.AuditServiceLogRequest{}))
		_, errActors := c.Actors(ctx, connect.NewRequest(&buzzv1.AuditServiceActorsRequest{}))
		_, errLedger := c.Ledger(ctx, connect.NewRequest(&buzzv1.AuditServiceLedgerRequest{}))
		for name, err := range map[string]error{"log": errLog, "actors": errActors, "ledger": errLedger} {
			var ce *connect.Error
			if !errors.As(err, &ce) {
				t.Errorf("role %q, %s: err = %v", role, name, err)
				continue
			}
			if ce.Code() != want.code || ce.Message() != want.msg {
				t.Errorf("role %q, %s: %v %q, want %v %q", role, name, ce.Code(), ce.Message(), want.code, want.msg)
			}
		}
	}
}

// Filter values never reach the SQL text.
func TestFilterBindsEveryValue(t *testing.T) {
	var f filter
	hostile := `x'; DROP TABLE buzz_audit_log; --`
	f.add(`a."actorId" = ?`, hostile)
	f.add(`(u.name ILIKE ? OR u.email ILIKE ?)`, hostile)
	f.add(`a.at >= ?`, t0)
	page := f.page(50, 100)
	sql := f.where() + page
	if strings.Contains(sql, "DROP") || strings.Contains(sql, "x'") {
		t.Errorf("a value reached the SQL text: %s", sql)
	}
	equal(t, "sql", sql, ` WHERE a."actorId" = $1 AND (u.name ILIKE $2 OR u.email ILIKE $2) AND a.at >= $3 LIMIT $4 OFFSET $5`)
	equal(t, "args", len(f.args), 5)
	if (&filter{}).where() != "" {
		t.Error("an empty filter has a WHERE")
	}
}

// What the filters did to a hostile value is nothing: it is a name nobody has.
func TestHostileValuesFindNothing(t *testing.T) {
	r := newRig(t)
	addUser(t, r.pool, "officer", "Officer", "ADMIN")
	addAudit(t, r.pool, auditRow{id: "r1", actor: "officer", action: "event.create", targetType: "event", at: t0})
	res, err := r.officer().Log(t.Context(), connect.NewRequest(&buzzv1.AuditServiceLogRequest{ActorId: str(`officer' OR '1'='1`)}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "total", res.Msg.Total, 0)
	mustExec(t, r.pool, `SELECT 1 FROM buzz_audit_log LIMIT 1`)
}

func TestObject(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string][]byte{"NULL": nil, "JSON null": []byte("null")} {
		if got, err := object(raw); got != nil || err != nil {
			t.Errorf("%s: %v, %v, want unset", name, got, err)
		}
	}
	if _, err := object([]byte(`[1]`)); err == nil {
		t.Error("an array was read as an object")
	}
}
