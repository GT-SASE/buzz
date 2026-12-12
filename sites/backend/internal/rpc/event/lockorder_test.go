// While a router moves, a TypeScript writer and a Go writer of the same event
// share its rows, so they have to take the locks in one order or Postgres ends
// one of them as a deadlock. The rule is waitlist.ts's: whatever adds or removes
// an RSVP, joins or leaves the waitlist or changes the seat count takes the event
// row FOR UPDATE first, and checkIn does the same before it reads the counter (an
// event without seats has none, and takes the row FOR SHARE).
// These tests hold Go to the order the TypeScript statements are in, by reading
// what it sends the database, and run both writers on one event at once.
package event

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// wire records every statement a pool sends, in order.
type wire struct {
	mu  sync.Mutex
	sql []string
}

func (w *wire) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sql = append(w.sql, d.SQL)
	return ctx
}

func (w *wire) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (w *wire) take() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.sql
	w.sql = nil
	return out
}

var (
	verbOf  = regexp.MustCompile(`(?i)^\s*(select|insert|update|delete)\b`)
	fromOf  = regexp.MustCompile(`(?i)\bfrom\s+(buzz_\w+)`)
	intoOf  = regexp.MustCompile(`(?i)\binto\s+(buzz_\w+)`)
	updates = regexp.MustCompile(`(?i)^\s*update\s+(buzz_\w+)`)
)

// shape is a statement as "verb table", or "lock table" for a row lock (FOR UPDATE)
// and "share table" for a shared one (FOR SHARE). What is not
// about the event's rows is left out: the transaction's own statements and its
// savepoints, and the rate limit, which is taken before any transaction.
func shape(sql string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(sql, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			b.WriteString(line + "\n")
		}
	}
	s := b.String()
	verb := verbOf.FindStringSubmatch(s)
	if verb == nil {
		return ""
	}
	var table []string
	switch strings.ToLower(verb[1]) {
	case "insert":
		table = intoOf.FindStringSubmatch(s)
	case "update":
		table = updates.FindStringSubmatch(s)
	default:
		table = fromOf.FindStringSubmatch(s)
	}
	if table == nil || table[1] == "buzz_rate_limit" || table[1] == "buzz_session" {
		return ""
	}
	if strings.EqualFold(verb[1], "select") && strings.Contains(strings.ToUpper(s), "FOR UPDATE") {
		return "lock " + table[1]
	}
	if strings.EqualFold(verb[1], "select") && strings.Contains(strings.ToUpper(s), "FOR SHARE") {
		return "share " + table[1]
	}
	return strings.ToLower(verb[1]) + " " + table[1]
}

func shapes(sql []string) []string {
	var out []string
	for _, s := range sql {
		if sh := shape(s); sh != "" {
			out = append(out, sh)
		}
	}
	return out
}

// tracedDesk is a fixture and a second service on the same database through a pool
// that records what it sends, behind a server of its own.
func tracedDesk(t *testing.T) (*fixture, *wire, func(id string) buzzv1connect.EventServiceClient) {
	t.Helper()
	f := setup(t)
	cfg, err := pgxpool.ParseConfig(f.pool.Config().ConnConfig.ConnString())
	if err != nil {
		t.Fatal(err)
	}
	w := &wire{}
	cfg.ConnConfig.Tracer = w
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	svc := New(pool, nil)
	svc.clock, svc.authSecret = f.svc.clock, f.svc.authSecret
	srv := rpctest.Start(t, func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewEventServiceHandler(svc, o...)
	})
	return f, w, func(id string) buzzv1connect.EventServiceClient {
		return buzzv1connect.NewEventServiceClient(http.DefaultClient, srv.URL, rpctest.As(id, f.roles[id]))
	}
}

// What each call sends, in the order of packages/api/src/routers/event.ts and
// waitlist.ts: the event row first, then the rows that hang off it. A "lock" is
// the TypeScript's `.for("update")`; the others are one statement each.
func TestEveryMemberWriteTakesTheEventRowFirstAndThenItsRowsInTheTypeScriptsOrder(t *testing.T) {
	f, w, as := tracedDesk(t)
	f.door(spec{id: "capped", startsAt: clock, seats: 5})
	f.door(spec{id: "free", startsAt: clock})
	f.event(spec{id: "seats", startsAt: clock.Add(day), seats: 2})
	f.event(spec{id: "open", startsAt: clock.Add(day)})
	f.event(spec{id: "line", startsAt: clock.Add(day), seats: 1})
	f.rsvp("line", "bob", clock.Add(-hour))
	f.wait("line", "cy", clock.Add(-hour))
	f.event(spec{id: "queue", startsAt: clock.Add(day), seats: 1})
	f.rsvp("queue", "ada", clock.Add(-2*hour))
	f.wait("queue", "bob", clock.Add(-hour))
	f.event(spec{id: "stuck", startsAt: clock.Add(day), seats: 2})
	f.rsvp("stuck", "bob", clock.Add(-2*hour))
	f.wait("stuck", "cy", clock.Add(-hour))
	f.event(spec{id: "none", startsAt: clock.Add(day)})
	f.rsvp("none", "ada", clock.Add(-hour))
	f.event(spec{id: "gone", startsAt: clock.Add(day)})

	for _, c := range []struct {
		name string
		call func() error
		want []string
	}{
		{
			// checkIn: eventForCode's findFirst, the locked select, the check for a
			// duplicate (an event with seats only), the insert, recordPoints, the
			// counter, and the totals after the commit.
			"checkIn, an event with seats",
			func() error { _, err := checkIn(as("ada"), f.shown("capped")); return err },
			[]string{"select buzz_event", "lock buzz_event", "select buzz_event_check_in", "insert buzz_event_check_in", "insert buzz_points_ledger", "update buzz_event", "select buzz_event_check_in"},
		},
		{
			// The scans of an event without seats share the row, so none waits on another.
			"checkIn, an event without seats",
			func() error { _, err := checkIn(as("ada"), f.shown("free")); return err },
			[]string{"select buzz_event", "share buzz_event", "insert buzz_event_check_in", "insert buzz_points_ledger", "select buzz_event_check_in"},
		},
		{
			// rsvp: lockEvent, the member's own row, the count, who else waits (a seat
			// is free, so a newcomer must not pass them), the insert, and the
			// member's own place in line going.
			"rsvp, a seat left",
			func() error { _, err := rsvp(as("ada"), "seats"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp", "select buzz_event_rsvp", "select buzz_event_waitlist", "insert buzz_event_rsvp", "delete buzz_event_waitlist"},
		},
		{
			"rsvp, no seats limit",
			func() error { _, err := rsvp(as("ada"), "open"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp", "insert buzz_event_rsvp", "delete buzz_event_waitlist"},
		},
		{
			// A seat free while a member waits: the line has it first (promoteWaitlist:
			// the count, who is next, their row, their seat), then the caller, full
			// again, joins the line.
			"rsvp, a seat free while a member waits",
			func() error { _, err := rsvp(as("ada"), "stuck"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp", "select buzz_event_rsvp", "select buzz_event_waitlist", "select buzz_event_rsvp", "select buzz_event_waitlist", "delete buzz_event_waitlist", "insert buzz_event_rsvp", "insert buzz_event_waitlist", "select buzz_event_waitlist", "select buzz_event_waitlist"},
		},
		{
			// A full event: the line is joined in a savepoint, then the place is read.
			"rsvp, the seats taken",
			func() error { _, err := rsvp(as("ada"), "line"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp", "select buzz_event_rsvp", "insert buzz_event_waitlist", "select buzz_event_waitlist", "select buzz_event_waitlist"},
		},
		{
			// cancelRsvp: lockEvent, the delete, then in a savepoint the waitlist row
			// and promoteWaitlist (the count, who is next, their row, their seat).
			"cancelRsvp, which promotes the first in line",
			func() error { _, err := cancelRsvp(as("ada"), "queue"); return err },
			[]string{"lock buzz_event", "delete buzz_event_rsvp", "delete buzz_event_waitlist", "select buzz_event_rsvp", "select buzz_event_waitlist", "delete buzz_event_waitlist", "insert buzz_event_rsvp"},
		},
		{
			"cancelRsvp, a place in line",
			func() error { _, err := cancelRsvp(as("cy"), "line"); return err },
			[]string{"lock buzz_event", "delete buzz_event_rsvp", "delete buzz_event_waitlist"},
		},
		{
			"cancelRsvp, no seats limit",
			func() error { _, err := cancelRsvp(as("ada"), "none"); return err },
			[]string{"lock buzz_event", "delete buzz_event_rsvp", "delete buzz_event_waitlist", "select buzz_event_waitlist"},
		},
		{
			"cancelRsvp, nothing to leave",
			func() error { _, err := cancelRsvp(as("bob"), "open"); return err },
			[]string{"lock buzz_event", "delete buzz_event_rsvp"},
		},
		{
			"cancelRsvp, no such event",
			func() error { _, err := cancelRsvp(as("ada"), "gone-for-good"); return err },
			[]string{"lock buzz_event"},
		},
	} {
		w.take()
		if err := c.call(); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := shapes(w.take()); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, got, c.want)
		}
	}
}

// ------------------------------------------------------------- both at once

func deadlocked(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40P01"
}

// tsRsvp is what the TypeScript's rsvp does, one statement for each of its own
// (event.ts and waitlist.ts), on a connection that is not Go's: with a seat free
// and members waiting, the line is moved up onto the seats first (promoteWaitlist),
// and the caller is seated if one is left, or put in line behind the rest.
func tsRsvp(ctx context.Context, pool *pgxpool.Pool, eventID, userID string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var seats *int32
		if err := tx.QueryRow(ctx, `SELECT "maxCheckIns" FROM buzz_event WHERE id = $1 FOR UPDATE`, eventID).Scan(&seats); err != nil {
			return err
		}
		var going int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID).Scan(&going); err != nil || going > 0 {
			return err
		}
		if seats != nil {
			var taken, others int32
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = $1`, eventID).Scan(&taken); err != nil {
				return err
			}
			if taken < *seats {
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM buzz_event_waitlist w WHERE w."eventId" = $1 AND w."userId" <> $2
					AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")`, eventID, userID).Scan(&others); err != nil {
					return err
				}
			}
			if others > 0 {
				moved, err := tsPromote(ctx, tx, eventID, seats)
				if err != nil || slices.Contains(moved, userID) {
					return err
				}
				taken += count(len(moved))
			}
			if taken >= *seats {
				at := time.Now().Truncate(time.Millisecond)
				if _, err := tx.Exec(ctx, `INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt") VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, eventID, userID, at); err != nil {
					return err
				}
				var joinedAt time.Time
				if err := tx.QueryRow(ctx, `SELECT "createdAt" FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID).Scan(&joinedAt); err != nil {
					return err
				}
				var place int
				return tx.QueryRow(ctx, `SELECT count(*) FROM buzz_event_waitlist w WHERE w."eventId" = $1 AND w."createdAt" <= $2
					AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")`, eventID, joinedAt).Scan(&place)
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt") VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, eventID, userID, time.Now().Truncate(time.Millisecond))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID)
		return err
	})
}

// tsPromote is promoteWaitlist: the free seats go to the members waiting the
// longest, and a member who holds a seat already is not waiting. It answers who
// moved up.
func tsPromote(ctx context.Context, tx pgx.Tx, eventID string, seats *int32) ([]string, error) {
	free := int32(1 << 30)
	if seats != nil {
		var taken int32
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = $1`, eventID).Scan(&taken); err != nil {
			return nil, err
		}
		free = *seats - taken
	}
	if free <= 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT w."userId" FROM buzz_event_waitlist w JOIN buzz_user u ON u.id = w."userId"
		WHERE w."eventId" = $1 AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")
		ORDER BY w."createdAt", w."userId" LIMIT $2`, eventID, free)
	if err != nil {
		return nil, err
	}
	next, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(next) == 0 {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = ANY($2)`, eventID, next); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt") SELECT $1::text, u, $3::timestamptz FROM unnest($2::text[]) u ON CONFLICT DO NOTHING`, eventID, next, time.Now().Truncate(time.Millisecond))
	return next, err
}

// tsCancel is cancelRsvp, with promoteWaitlist.
func tsCancel(ctx context.Context, pool *pgxpool.Pool, eventID, userID string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var seats *int32
		if err := tx.QueryRow(ctx, `SELECT "maxCheckIns" FROM buzz_event WHERE id = $1 FOR UPDATE`, eventID).Scan(&seats); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID)
		if err != nil {
			return err
		}
		removed := tag.RowsAffected() > 0
		if seats == nil && !removed {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID); err != nil || !removed {
			return err
		}
		_, err = tsPromote(ctx, tx, eventID, seats)
		return err
	})
}

var errFull = errors.New("this event is full")

// tsCheckIn is checkIn on an event the code was already matched to.
func tsCheckIn(ctx context.Context, pool *pgxpool.Pool, eventID, userID string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var seats *int32
		var current, points int32
		if err := tx.QueryRow(ctx, `SELECT "maxCheckIns", "currentCheckIns", "pointsValue" FROM buzz_event WHERE id = $1 FOR UPDATE`, eventID).Scan(&seats, &current, &points); err != nil {
			return err
		}
		if seats != nil {
			var inside bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM buzz_event_check_in WHERE "eventId" = $1 AND "userId" = $2)`, eventID, userID).Scan(&inside); err != nil {
				return err
			}
			if inside {
				return errors.New("already checked in")
			}
			if current >= *seats {
				return errFull
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned") VALUES ($1, $2, 'code', $3)`, eventID, userID, points); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId") VALUES ($1, $2, 'Checked in', 'check_in', $3)`, userID, points, eventID); err != nil {
			return err
		}
		if seats != nil {
			_, err := tx.Exec(ctx, `UPDATE buzz_event SET "currentCheckIns" = $2 WHERE id = $1`, eventID, current+1)
			return err
		}
		return nil
	})
}

// mixed runs one writer for each member at once, the odd ones through the
// TypeScript's statements and the even ones through Go, and fails the test on any
// error that is not what the writers answer to a full event.
func mixed(t *testing.T, members []string, goCall func(who string) error, tsCall func(ctx context.Context, who string) error) {
	t.Helper()
	var wg sync.WaitGroup
	for i, who := range members {
		wg.Go(func() {
			kind, call := "TypeScript", func() error { return tsCall(t.Context(), who) }
			if i%2 == 0 {
				kind, call = "Go", func() error { return goCall(who) }
			}
			err := call()
			full := errors.Is(err, errFull) || (connect.CodeOf(err) == connect.CodeInvalidArgument && strings.Contains(fmt.Sprint(err), "This event is full."))
			if err != nil && !full {
				t.Errorf("%s (%s): %v (deadlock: %v)", who, kind, err, deadlocked(err))
			}
		})
	}
	wg.Wait()
}

func TestAGoWriterAndATypeScriptWriterQueueOnOneEventWithoutADeadlock(t *testing.T) {
	f := setup(t)
	members := f.users(12)
	for round := range 4 {
		id := fmt.Sprintf("both%d", round)
		f.event(spec{id: id, startsAt: clock.Add(2 * day), seats: 3})

		// Twelve RSVPs at once: three get seats, nine wait, whoever each came through.
		mixed(t, members,
			func(who string) error { _, err := rsvp(f.as(who), id); return err },
			func(ctx context.Context, who string) error { return tsRsvp(ctx, f.pool, id, who) })
		if g, w := len(f.going(id)), len(f.waiting(id)); g != 3 || w != 9 {
			t.Fatalf("round %d: %d seated and %d waiting, want 3 and 9", round, g, w)
		}

		// Eleven cancels at once, the writers now the other way round: seats pass
		// down the line, and when the twelfth member's goes last nobody is left
		// holding one or waiting.
		mixed(t, members[1:],
			func(who string) error { _, err := cancelRsvp(f.as(who), id); return err },
			func(ctx context.Context, who string) error { return tsCancel(ctx, f.pool, id, who) })
		if err := tsCancel(t.Context(), f.pool, id, members[0]); err != nil {
			t.Fatal(err)
		}
		if g, w := len(f.going(id)), len(f.waiting(id)); g != 0 || w != 0 {
			t.Fatalf("round %d: %d still seated and %d still waiting", round, g, w)
		}
	}
}

// An event that is stuck (seats free and members waiting for them, one of the
// seated members with a place in line left behind) is healed by whichever writer
// comes first, so a Go RSVP and a TypeScript RSVP each give the free seats to
// the line before the newcomers they race; and those RSVPs and the cancels that
// race them never deadlock, leave more going than seats, or leave a seat free
// while a member who does not hold one waits.
func TestAGoWriterAndATypeScriptWriterHealAStuckEventWithoutADeadlock(t *testing.T) {
	f := setup(t)
	members := f.users(12)
	const seats = 6

	// Three seated, three seats free, three waiting for them, and the third seated
	// member also has a place in line that a seat they hold left behind.
	stuck := func(id string) {
		f.event(spec{id: id, startsAt: clock.Add(2 * day), seats: seats})
		for i, who := range members[:3] {
			f.rsvp(id, who, clock.Add(time.Duration(-9+i)*hour))
		}
		f.wait(id, members[2], clock.Add(-8*hour))
		for i, who := range members[3:6] {
			f.wait(id, who, clock.Add(time.Duration(-6+i)*hour))
		}
	}
	check := func(id string, wantWaiting int) {
		t.Helper()
		var going, waiting int
		f.scan(`SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = $1`, []any{id}, &going)
		f.scan(`SELECT count(*) FROM buzz_event_waitlist w WHERE w."eventId" = $1
			AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")`, []any{id}, &waiting)
		switch {
		case going > seats:
			t.Fatalf("%s: %d going for %d seats", id, going, seats)
		case going < seats && waiting > 0:
			t.Fatalf("%s: %d going for %d seats and %d still waiting", id, going, seats, waiting)
		case going != seats || waiting != wantWaiting:
			t.Fatalf("%s: %d going and %d waiting, want %d and %d", id, going, waiting, seats, wantWaiting)
		}
		// The seats the line was waiting for are the line's, not a newcomer's.
		got := f.going(id)
		for _, who := range members[3:6] {
			if !slices.Contains(got, who) {
				t.Fatalf("%s: %s waited for a free seat and does not have it: going = %v", id, who, got)
			}
		}
	}

	// Six newcomers ask at once, all through Go, all through the TypeScript's
	// statements, and half and half: the three waiting have the free seats, and
	// the six queue behind them.
	for _, mode := range []string{"go", "ts", "both"} {
		for round := range 2 {
			id := fmt.Sprintf("heal-%s-%d", mode, round)
			stuck(id)
			goCall := func(who string) error { _, err := rsvp(f.as(who), id); return err }
			tsCall := func(ctx context.Context, who string) error { return tsRsvp(ctx, f.pool, id, who) }
			switch mode {
			case "go":
				tsCall = func(_ context.Context, who string) error { return goCall(who) }
			case "ts":
				goCall = func(who string) error { return tsCall(t.Context(), who) }
			}
			mixed(t, members[6:], goCall, tsCall)
			check(id, 6)
		}
	}

	// Two seated members leave while the six ask, whoever each came through: ten
	// members are left to share six seats.
	for round := range 3 {
		id := fmt.Sprintf("heal-can-%d", round)
		stuck(id)
		leaving := map[string]bool{members[0]: true, members[1]: true}
		mixed(t, slices.Concat(members[:2], members[6:]),
			func(who string) error {
				if leaving[who] {
					_, err := cancelRsvp(f.as(who), id)
					return err
				}
				_, err := rsvp(f.as(who), id)
				return err
			},
			func(ctx context.Context, who string) error {
				if leaving[who] {
					return tsCancel(ctx, f.pool, id, who)
				}
				return tsRsvp(ctx, f.pool, id, who)
			})
		check(id, 4)
	}
}

// The restore of a series takes the rows of every occurrence together, in start
// order, before it writes or promotes anything, and moves every line up in one
// statement: the order an edit of the series, an RSVP and a cancel (Go's and the
// TypeScript's) already take, so each queues behind the others at an event and
// none meets another halfway. Twelve members and three officers work on the
// events of one series at once, over several rounds, and no call may end in a
// deadlock or leave an event with more members going than seats.
func TestARestoreOfASeriesQueuesWithRsvpsCancelsAndEditsWithoutADeadlock(t *testing.T) {
	f := setup(t)
	members := f.users(12)
	const occurrences, seats = 6, 4
	broken := func(err error) bool {
		switch connect.CodeOf(err) {
		case connect.CodeInternal, connect.CodeUnknown, connect.CodeUnavailable, connect.CodeAborted:
			return err != nil
		}
		return deadlocked(err)
	}
	for round := range 5 {
		prefix := fmt.Sprintf("flip%d", round)
		first := f.seedSeries(prefix, occurrences, seats, 2, 4)
		event := func(i int) string { return fmt.Sprintf("%s-%d", prefix, i%occurrences) }
		officer := f.as("officer")
		setArchived(t, officer, first.ID, true, future)

		start := make(chan struct{})
		var wg sync.WaitGroup
		run := func(what string, call func() error) {
			wg.Go(func() {
				<-start
				if err := call(); broken(err) {
					t.Errorf("round %d, %s: %v (deadlock: %v)", round, what, err, deadlocked(err))
				}
			})
		}
		// The series is restored while another officer cancels it again and a third
		// call raises its seats.
		run("restore", func() error {
			_, err := officer.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: first.ID, Archived: ptr(false), Scope: future}))
			return err
		})
		run("archive", func() error {
			_, err := officer.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: event(2), Archived: ptr(true), Scope: future}))
			return err
		})
		run("edit", func() error {
			_, err := officer.Update(t.Context(), req(editing(first, future, func(r *buzzv1.EventServiceUpdateRequest) { r.MaxCheckIns = ptr(int32(seats + 2)) })))
			return err
		})
		// Each member asks for a seat at one occurrence and gives one up at another,
		// the odd ones through the TypeScript's statements.
		for i, who := range members {
			run("rsvp "+who, func() error {
				if i%2 == 1 {
					return tsRsvp(t.Context(), f.pool, event(i), who)
				}
				_, err := rsvp(f.as(who), event(i))
				if connect.CodeOf(err) == connect.CodeInvalidArgument || connect.CodeOf(err) == connect.CodeNotFound {
					return nil // full, started, or archived at that moment
				}
				return err
			})
			run("cancel "+who, func() error {
				if i%2 == 1 {
					return tsCancel(t.Context(), f.pool, event(i+1), who)
				}
				_, err := cancelRsvp(f.as(who), event(i+1))
				return err
			})
		}
		close(start)
		wg.Wait()

		for i := range occurrences {
			var going int32
			var limit *int32
			f.scan(`SELECT (SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = e.id)::int, e."maxCheckIns" FROM buzz_event e WHERE e.id = $1`, []any{event(i)}, &going, &limit)
			if limit != nil && going > *limit {
				t.Errorf("round %d: %s has %d going for %d seats", round, event(i), going, *limit)
			}
		}
	}
}

func TestAGoCheckInAndATypeScriptCheckInQueueOnOneEventAndAdmitExactlyItsSeats(t *testing.T) {
	f := setup(t)
	members := f.users(10)
	for round := range 4 {
		id := fmt.Sprintf("door%d", round)
		f.door(spec{id: id, startsAt: clock, seats: 3, points: 4})
		code := f.shown(id)

		mixed(t, members,
			func(who string) error { _, err := checkIn(f.as(who), code); return err },
			func(ctx context.Context, who string) error { return tsCheckIn(ctx, f.pool, id, who) })

		if n, c := len(f.checkedIn(id)), f.current(id); n != 3 || c != 3 {
			t.Fatalf("round %d: %d rows and a counter of %d, want 3 and 3", round, n, c)
		}
		var paid int
		f.scan(`SELECT count(*) FROM buzz_points_ledger WHERE "eventId" = $1 AND source = 'check_in' AND delta = 4`, []any{id}, &paid)
		if paid != 3 {
			t.Fatalf("round %d: %d ledger rows, want 3", round, paid)
		}
	}
}
