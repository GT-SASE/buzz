package event

import (
	"context"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// delayConn adds rtt to every request and answer pair, as the network to a
// remote Postgres would: half of it before a request reaches the server and half
// after the answer is ready, so the server's own time is not hidden inside it. It
// is how the benchmark shows what a round trip costs where the database is not on
// the same machine.
type delayConn struct {
	net.Conn
	rtt   time.Duration
	wrote atomic.Bool
}

func (c *delayConn) Write(p []byte) (int, error) {
	time.Sleep(c.rtt / 2)
	c.wrote.Store(true)
	return c.Conn.Write(p)
}

func (c *delayConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.wrote.Swap(false) {
		time.Sleep(c.rtt / 2)
	}
	return n, err
}

// seedChapter fills pool with a chapter at the fixed clock: 2000 members, 500
// events (420 past, 80 open), 20000 check-ins, about 2000 RSVPs, and the member
// m0, who has attended 60 events, holds the seats of 2 open capped events, goes
// to 2 open events with no limit and stands in line, behind 12 others, at 10
// more. Two thirds of the open events have 30 seats, and the capped ones among
// the first 20, which Home shows, have 30 RSVPs: full.
func seedChapter(b testing.TB, pool *pgxpool.Pool) {
	b.Helper()
	// The pool's statements stop at 10 s, which a busy machine can pass on the
	// check-ins: seed on one connection with no limit, and give it back as it was.
	conn, err := pool.Acquire(b.Context())
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(b.Context()), "RESET statement_timeout")
		conn.Release()
	}()
	if _, err := conn.Exec(b.Context(), "SET statement_timeout = 0"); err != nil {
		b.Fatal(err)
	}
	// Open events e420..e499 start every 6 hours from now; open event e is
	// capped unless (e - 420) % 3 = 2. Past events e0..e419 are one a day.
	if _, err := conn.Exec(b.Context(), `INSERT INTO buzz_user (id, email, role, name)
		SELECT 'm' || i, 'm' || i || '@gatech.edu', 'MEMBER', 'Member ' || i FROM generate_series(0, 1999) i`); err != nil {
		b.Fatal(err)
	}
	if _, err := conn.Exec(b.Context(), `INSERT INTO buzz_user (id, email, role) VALUES ('officer', 'officer@gatech.edu', 'ADMIN')`); err != nil {
		b.Fatal(err)
	}
	if _, err := conn.Exec(b.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "createdById")
		SELECT 'e' || i, 'Event ' || i,
		       CASE WHEN i < 420 THEN $1::timestamptz - make_interval(days => 420 - i)
		            ELSE $1::timestamptz + make_interval(hours => (i - 419) * 6) END,
		       10, 'K' || i, true, CASE WHEN i >= 420 AND (i - 420) % 3 <> 2 THEN 30 END, 'officer'
		FROM generate_series(0, 499) i`, clock); err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{
		// 47 members at each past event, and m0 at every seventh. A past event e
		// started 420 - e days ago, and the check-in is 10 minutes in.
		`INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt")
		 SELECT 'e' || n, 'm' || ((n * 37 + k * 41) % 1999 + 1), 'code', 10, $1::timestamptz - make_interval(days => 420 - n, mins => -10)
		 FROM generate_series(0, 419) n, generate_series(0, 46) k
		 UNION ALL
		 SELECT 'e' || n, 'm0', 'code', 10, $1::timestamptz - make_interval(days => 420 - n, mins => -10)
		 FROM generate_series(0, 419, 7) n`,
		`INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId")
		 SELECT "userId", "pointsEarned", 'check-in', 'check_in', "eventId" FROM buzz_event_check_in`,
		// 25 RSVPs at each open event, 30 at a capped one of the first 20.
		`INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
		 SELECT 'e' || e, 'm' || ((e * 53 + k * 7) % 1990 + 10), now()
		 FROM generate_series(420, 499) e, generate_series(0, 29) k
		 WHERE k < CASE WHEN e < 440 AND (e - 420) % 3 <> 2 THEN 30 ELSE 25 END`,
		`INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
		 SELECT 'e' || e, 'm0', now() FROM unnest(ARRAY[435, 436, 422, 425]) e`,
		`INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt")
		 SELECT 'e' || e, 'm' || (1700 + k), now() - make_interval(mins => 60 - k)
		 FROM unnest(ARRAY[420, 421, 423, 424, 426, 427, 429, 430, 432, 433]) e, generate_series(0, 11) k
		 UNION ALL
		 SELECT 'e' || e, 'm0', now() - interval '30 minutes'
		 FROM unnest(ARRAY[420, 421, 423, 424, 426, 427, 429, 430, 432, 433]) e`,
		`ANALYZE`,
	} {
		// Only the check-ins read the clock; the other statements take no argument.
		var args []any
		if strings.Contains(q, "$1") {
			args = append(args, clock)
		}
		if _, err := conn.Exec(b.Context(), q, args...); err != nil {
			b.Fatalf("%s: %v", q, err)
		}
	}
}

// BenchmarkMemberReads times each read as m0 against the seeded chapter: the
// median of every call, and the statements each call sends. BENCH_RTT, a
// duration such as 2ms, adds that much to every round trip, to show what the
// reads cost where Postgres is across a network.
func BenchmarkMemberReads(b *testing.B) {
	pool, _ := testdb.New(b)
	seedChapter(b, pool)

	log := &testdb.QueryLog{}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = log
	if rtt, _ := time.ParseDuration(os.Getenv("BENCH_RTT")); rtt > 0 {
		dial := cfg.ConnConfig.DialFunc
		cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &delayConn{Conn: c, rtt: rtt}, nil
		}
	}
	counted, err := pgxpool.NewWithConfig(b.Context(), cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(counted.Close)
	svc := New(counted, nil)
	svc.clock = func() time.Time { return clock }
	ctx := rpc.WithCaller(b.Context(), &rpc.Caller{ID: "m0", Email: "m0@gatech.edu", Role: "MEMBER"})

	// The page asks about the events it lists: the first 20 open ones.
	var ids []string
	for e := 420; e < 440; e++ {
		ids = append(ids, fmt.Sprintf("e%d", e))
	}
	for _, read := range []struct {
		name string
		do   func() error
	}{
		{"Home", func() error {
			_, err := svc.Home(ctx, connect.NewRequest(&buzzv1.EventServiceHomeRequest{}))
			return err
		}},
		{"Upcoming", func() error {
			_, err := svc.Upcoming(ctx, connect.NewRequest(&buzzv1.EventServiceUpcomingRequest{}))
			return err
		}},
		{"RsvpState", func() error {
			_, err := svc.RsvpState(ctx, connect.NewRequest(&buzzv1.EventServiceRsvpStateRequest{EventIds: ids}))
			return err
		}},
	} {
		b.Run(read.name, func(b *testing.B) {
			if err := read.do(); err != nil { // warm the connection and the caches
				b.Fatal(err)
			}
			log.Take()
			took := make([]time.Duration, 0, b.N)
			for b.Loop() {
				start := time.Now()
				if err := read.do(); err != nil {
					b.Fatal(err)
				}
				took = append(took, time.Since(start))
			}
			slices.Sort(took)
			b.ReportMetric(float64(took[len(took)/2].Nanoseconds()), "median-ns/op")
			b.ReportMetric(float64(len(log.Take()))/float64(b.N), "queries/op")
		})
	}
}
