package event

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
)

// What the writes' tests share: requests that are valid until a test breaks one
// thing, and readers of the rows a write leaves.

func stamp(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

// newEvent is a create request that is valid: an event of 10 points a day from
// now, with no seats limit.
func newEvent(title string) *buzzv1.EventServiceCreateRequest {
	return &buzzv1.EventServiceCreateRequest{Title: title, StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10))}
}

func create(t *testing.T, c buzzv1connect.EventServiceClient, r *buzzv1.EventServiceCreateRequest) *buzzv1.EventServiceCreateResponse {
	t.Helper()
	res, err := c.Create(t.Context(), req(r))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func update(t *testing.T, c buzzv1connect.EventServiceClient, r *buzzv1.EventServiceUpdateRequest) *buzzv1.EventServiceUpdateResponse {
	t.Helper()
	res, err := c.Update(t.Context(), req(r))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func setArchived(t *testing.T, c buzzv1connect.EventServiceClient, id string, archived bool, scope buzzv1.EventScope) *buzzv1.EventServiceSetArchivedResponse {
	t.Helper()
	res, err := c.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: id, Archived: &archived, Scope: scope}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// failedWith fails the test unless err is a Connect error with code and, when
// message is not empty, a message that has it in it. A violation of the form
// reads "validation error: <field>: <message>", which is why it is not equal.
func failedWith(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || !strings.Contains(ce.Message(), message) {
		t.Errorf("%s: got %v, want %s %q", what, err, code, message)
	}
}

// occurrence is an event of a series, as the table holds it.
type occurrence struct {
	ID, Title, Location string
	StartsAt            time.Time
	Archived            bool
	Position            int
	Seats               int // -1 for NULL seats
	Points              int32
}

// occurrences is the series of an event, in order. An event in no series is
// returned alone.
func (f *fixture) occurrences(id string) []occurrence {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
		SELECT e.id, e.title, coalesce(e.location, ''), e."startsAt", e."archivedAt" IS NOT NULL, coalesce(m."position", 0),
		       coalesce(e."maxCheckIns", -1), e."pointsValue"
		FROM buzz_event e
		LEFT JOIN buzz_event_series_member m ON m."eventId" = e.id
		WHERE e.id = $1 OR m."seriesId" = (SELECT "seriesId" FROM buzz_event_series_member WHERE "eventId" = $1)
		ORDER BY coalesce(m."position", 0)`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []occurrence
	for rows.Next() {
		var o occurrence
		if err := rows.Scan(&o.ID, &o.Title, &o.Location, &o.StartsAt, &o.Archived, &o.Position, &o.Seats, &o.Points); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// logRow is a row of the audit log. Before and After are nil for a NULL.
type logRow struct {
	Actor, Action, TargetType, TargetID, Label string
	Before, After                              map[string]any
}

// audit is the rows of the log for an action, on a target when targetID is not
// empty, in the order they were written.
func (f *fixture) audit(action, targetID string) []logRow {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
		SELECT "actorId", action, "targetType", coalesce("targetId", ''), coalesce("targetLabel", ''), before, after
		FROM buzz_audit_log WHERE action = $1 AND ($2 = '' OR "targetId" = $2) ORDER BY at, id`, action, targetID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []logRow
	for rows.Next() {
		var r logRow
		var before, after []byte
		if err := rows.Scan(&r.Actor, &r.Action, &r.TargetType, &r.TargetID, &r.Label, &before, &after); err != nil {
			f.t.Fatal(err)
		}
		for _, side := range []struct {
			raw []byte
			to  *map[string]any
		}{{before, &r.Before}, {after, &r.After}} {
			if side.raw != nil {
				if err := json.Unmarshal(side.raw, side.to); err != nil {
					f.t.Fatal(err)
				}
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// ledgerRow is a row of the points ledger.
type ledgerRow struct {
	Source, Reason, Event, ActedBy string
	Delta                          int
}

// ledgerOf is a member's rows of the ledger, oldest first.
func (f *fixture) ledgerOf(userID string) []ledgerRow {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
		SELECT source, reason, coalesce("eventId", ''), coalesce("actedByUserId", ''), delta
		FROM buzz_points_ledger WHERE "userId" = $1 ORDER BY at, delta DESC`, userID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.Source, &r.Reason, &r.Event, &r.ActedBy, &r.Delta); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// refuse makes the database refuse every insert into table that has a row for
// which cond is true, so a test can see that a write which could not finish left
// nothing behind. It is DDL on a disposable test database.
func (f *fixture) refuse(table, cond string) {
	f.t.Helper()
	f.exec(`ALTER TABLE ` + table + ` ADD CONSTRAINT test_refuses CHECK (NOT (` + cond + `))`)
}

// allow lifts what refuse put in place.
func (f *fixture) allow(table string) {
	f.t.Helper()
	f.exec(`ALTER TABLE ` + table + ` DROP CONSTRAINT test_refuses`)
}

// whileLocked runs call with the row of event id locked by a transaction of the
// test's own, which it releases once call is waiting on the lock, and moves the
// service's clock to later at that moment. So what call reads of the clock before
// it takes the lock is not what it reads after: the TypeScript's `Date.now()` is
// read after the wait, and so is this.
func (f *fixture) whileLocked(id string, later time.Time, call func()) {
	f.t.Helper()
	f.whileLockedUntil(1, id, later, call)
}

// whileLockedUntil is whileLocked for a call that sends several requests: the
// row is released once that many of them are waiting.
func (f *fixture) whileLockedUntil(waiters int, id string, later time.Time, call func()) {
	f.t.Helper()
	ctx := f.t.Context()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM buzz_event WHERE id = $1 FOR UPDATE`, id); err != nil {
		f.t.Fatal(err)
	}
	var ms atomic.Int64
	ms.Store(f.svc.clock().UnixMilli())
	f.svc.clock = func() time.Time { return time.UnixMilli(ms.Load()) }

	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	// Wait for the backends to be waiting on a lock: the call, at the row.
	for range 200 {
		var waiting int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&waiting); err != nil {
			f.t.Fatal(err)
		}
		if waiting >= waiters {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	ms.Store(later.UnixMilli())
	if err := tx.Commit(ctx); err != nil {
		f.t.Fatal(err)
	}
	<-done
}

// storedKey is the key an event is stored with.
func (f *fixture) storedKey(id string) (key string) {
	f.t.Helper()
	f.scan(`SELECT "checkInCode" FROM buzz_event WHERE id = $1`, []any{id}, &key)
	return key
}

// startsAtOf is when an event is stored to start.
func (f *fixture) startsAtOf(id string) (at time.Time) {
	f.t.Helper()
	f.scan(`SELECT "startsAt" FROM buzz_event WHERE id = $1`, []any{id}, &at)
	return at
}

// going is who has a seat at an event, by id.
func (f *fixture) going(id string) []string {
	return f.ids(`SELECT "userId" FROM buzz_event_rsvp WHERE "eventId" = $1 ORDER BY "userId"`, id)
}

// waiting is who is on the waitlist of an event, in line order.
func (f *fixture) waiting(id string) []string {
	return f.ids(`SELECT "userId" FROM buzz_event_waitlist WHERE "eventId" = $1 ORDER BY "createdAt", "userId"`, id)
}

func (f *fixture) ids(sql string, args ...any) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), sql, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}
