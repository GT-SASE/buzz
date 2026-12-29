// A writer of an event locks its row before the rows that hang off it, and in one
// order, or Postgres ends one of two writers as a deadlock: Rsvp and CancelRsvp
// take the row FOR UPDATE, as an officer's write does, and a scan takes it FOR
// SHARE. These tests hold Go to that, by reading what it sends the database, and
// run the writers of one series at once.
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

// What each call sends: the event row first, then the rows that hang off it. A
// "lock" is FOR UPDATE, a "share" FOR SHARE; the others are one statement each.
func TestEveryMemberWriteTakesTheEventRowFirstAndThenItsRows(t *testing.T) {
	f, w, as := tracedDesk(t)
	// A stored seat limit changes nothing that is sent.
	f.door(spec{id: "door", startsAt: clock, seats: 5})
	f.event(spec{id: "ahead", startsAt: clock.Add(day), seats: 1})

	for _, c := range []struct {
		name string
		call func() error
		want []string
	}{
		{
			// checkIn: eventForCode's findFirst, the shared lock, the insert,
			// recordPoints, and the totals after the commit. Scans share the row, so
			// none waits on another.
			"checkIn",
			func() error { _, err := checkIn(as("ada"), f.shown("door")); return err },
			[]string{"select buzz_event", "share buzz_event", "insert buzz_event_check_in", "insert buzz_points_ledger", "select buzz_event_check_in"},
		},
		{
			"rsvp",
			func() error { _, err := rsvp(as("ada"), "ahead"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp", "insert buzz_event_rsvp"},
		},
		{
			"rsvp, again",
			func() error { _, err := rsvp(as("ada"), "ahead"); return err },
			[]string{"lock buzz_event", "select buzz_event_rsvp"},
		},
		{
			"cancelRsvp",
			func() error { _, err := cancelRsvp(as("ada"), "ahead"); return err },
			[]string{"lock buzz_event", "delete buzz_event_rsvp"},
		},
		{
			"cancelRsvp, nothing to leave",
			func() error { _, err := cancelRsvp(as("bob"), "ahead"); return err },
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

// The restore of a series takes the rows of every occurrence together, in start
// order, before it writes anything: the order an edit of the series, an RSVP and
// a cancel already take, so each queues behind the others at an event and none
// meets another halfway. Twelve members and three officers work on the events of
// one series at once, over several rounds, and no call may end in a deadlock.
func TestARestoreOfASeriesQueuesWithRsvpsCancelsAndEditsWithoutADeadlock(t *testing.T) {
	f := setup(t)
	members := f.users(12)
	const occurrences = 6
	broken := func(err error) bool {
		switch connect.CodeOf(err) {
		case connect.CodeInternal, connect.CodeUnknown, connect.CodeUnavailable, connect.CodeAborted:
			return err != nil
		}
		return deadlocked(err)
	}
	for round := range 5 {
		prefix := fmt.Sprintf("flip%d", round)
		first := f.seedSeries(prefix, occurrences, 2)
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
		// call moves it.
		run("restore", func() error {
			_, err := officer.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: first.ID, Archived: ptr(false), Scope: future}))
			return err
		})
		run("archive", func() error {
			_, err := officer.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: event(2), Archived: ptr(true), Scope: future}))
			return err
		})
		run("edit", func() error {
			_, err := officer.Update(t.Context(), req(editing(first, future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(first.StartsAt.Add(hour)) })))
			return err
		})
		// Each member RSVPs to one occurrence and cancels at another.
		for i, who := range members {
			run("rsvp "+who, func() error {
				_, err := rsvp(f.as(who), event(i))
				if connect.CodeOf(err) == connect.CodeInvalidArgument || connect.CodeOf(err) == connect.CodeNotFound {
					return nil // started, or archived at that moment
				}
				return err
			})
			run("cancel "+who, func() error {
				_, err := cancelRsvp(f.as(who), event(i+1))
				return err
			})
		}
		close(start)
		wg.Wait()
	}
}
