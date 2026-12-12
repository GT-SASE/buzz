package election

// What a call to Current costs the pool. The pool is five connections (db.Connect),
// and on election day many members load the page at once, so every connection a
// call holds is one that another member's call, or a session lookup, waits for.

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// meter is a pgx tracer that counts the statements sent and, of those, the most
// that were running at once: each runs on a connection of its own, so that is
// the connections the calls held together.
type meter struct {
	mu      sync.Mutex
	running int
	peak    int
	sent    []string
}

func (m *meter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.running++
	m.peak = max(m.peak, m.running)
	m.sent = append(m.sent, d.SQL)
	return ctx
}

func (m *meter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.running--
}

// reset forgets what was counted, and answers it: the most statements that ran
// at once and every statement sent.
func (m *meter) reset() (peak int, sent []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	peak, sent = m.peak, m.sent
	m.running, m.peak, m.sent = 0, 0, nil
	return peak, sent
}

// serviceOn is the service on a pool set up as db.Connect sets it up, which also
// reports every statement to tracer.
func serviceOn(t testing.TB, dbURL string, tracer pgx.QueryTracer) *Service {
	t.Helper()
	ref, err := db.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg := ref.Config()
	ref.Close()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// A pool dials as it is asked, so a first call sees fewer connections at work
	// than it would on a server that has been up: open them all.
	var held []*pgxpool.Conn
	for range cfg.MaxConns {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	for _, c := range held {
		c.Release()
	}
	return New(pool, flow.New(pool, nil))
}

func currentAs(ctx context.Context, s *Service, id string) (*buzzv1.ElectionServiceCurrentResponse, error) {
	res, err := s.Current(rpc.WithCaller(ctx, &rpc.Caller{ID: id, Email: id + "@gatech.edu", Role: "MEMBER"}), connect.NewRequest(&buzzv1.ElectionServiceCurrentRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestCurrentHoldsFewConnectionsAndReadsNoBallotUntilPublished(t *testing.T) {
	testdb.Parallel(t)
	pool, dbURL := testdb.New(t)
	seedYear(t, pool)
	m := &meter{}
	svc := serviceOn(t, dbURL, m)

	call := func(what string) (int, []string) {
		t.Helper()
		m.reset()
		if _, err := currentAs(t.Context(), svc, "me"); err != nil {
			t.Fatal(err)
		}
		peak, sent := m.reset()
		t.Logf("%s: %d statements, at most %d at once", what, len(sent), peak)
		return peak, sent
	}
	readsBallots := func(sent []string) bool {
		return slices.ContainsFunc(sent, func(s string) bool { return strings.Contains(s, "buzz_election_ballot") })
	}

	peak, sent := call("an election is published")
	if peak > 2 {
		t.Errorf("a call to Current ran %d statements at once, want at most 2: it takes a connection of a pool of five for each", peak)
	}
	if !readsBallots(sent) {
		t.Error("a published election shows counts, but no statement read the ballots")
	}

	// The counts show only once an officer has published, so before that the
	// ballots are not read.
	if _, err := pool.Exec(t.Context(), `UPDATE buzz_election SET phase = 'closed' WHERE phase = 'published'`); err != nil {
		t.Fatal(err)
	}
	peak, sent = call("nothing is published")
	if peak > 2 {
		t.Errorf("a call to Current ran %d statements at once, want at most 2", peak)
	}
	if readsBallots(sent) {
		t.Errorf("no election is published and no count shows, but a statement read the ballots: %v", sent)
	}
}

// slowLink listens on a local port and passes every byte to target, each way
// after a delay, so a statement costs 2*oneWay more than the database takes. It
// stands in for the distance to a database that is not on this machine.
func slowLink(t testing.TB, target string, oneWay time.Duration) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	type chunk struct {
		data []byte
		due  time.Time
	}
	pump := func(dst, src net.Conn) {
		queue := make(chan chunk, 4096)
		go func() {
			for c := range queue {
				time.Sleep(time.Until(c.due))
				if _, err := dst.Write(c.data); err != nil {
					break
				}
			}
			_ = dst.Close()
			_ = src.Close()
		}()
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				queue <- chunk{data: slices.Clone(buf[:n]), due: time.Now().Add(oneWay)}
			}
			if err != nil {
				close(queue)
				return
			}
		}
	}
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			go pump(server, client)
			go pump(client, server)
		}
	}()
	return ln.Addr().String()
}

// seedCrowd adds what election day has on top of seedYear: members, their
// check-ins, the voter list of the voting election, and the voters of two of its
// positions and the ballots of one.
func seedCrowd(t testing.TB, pool *pgxpool.Pool, members int) {
	t.Helper()
	// The pool's ten-second statement timeout is for requests, not for a bulk insert
	// on a busy machine.
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), `SET statement_timeout = 0`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO buzz_user (id, email, role) SELECT 'm' || g, 'm' || g || '@gatech.edu', 'MEMBER' FROM generate_series(0, {n} - 1) g`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
			SELECT 'bulk-' || g, 'Bulk ' || g, now(), 'B' || g, 'officer' FROM generate_series(0, 39) g`,
		`INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned")
			SELECT 'bulk-' || e, 'm' || u, 10 FROM generate_series(0, 39) e, generate_series(0, {n} - 1) u WHERE (e + u) % 7 < 3`,
		`INSERT INTO buzz_election_roll ("electionId", "userId") SELECT 'e-voting', 'm' || g FROM generate_series(0, {n} * 2 / 3) g`,
		`INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId")
			SELECT 'e-voting', p, 'm' || g FROM generate_series(0, {n} / 2) g, unnest(ARRAY['p-vote-chair', 'p-vote-sec']) p`,
		`INSERT INTO buzz_election_ballot ("positionId", "candidateId")
			SELECT 'p-vote-chair', 'c-vote-cara' FROM generate_series(0, {n} / 2) g`,
	} {
		if _, err := conn.Exec(t.Context(), strings.ReplaceAll(q, "{n}", strconv.Itoa(members))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(t.Context(), `ANALYZE`); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkCurrentParallel is election day: 20 members load the page at the same
// moment, every round, against a pool of five connections. CURRENT_RTT is the
// round trip to add between this process and the database (0 by default: it is
// on the same machine). It reports the latency of one call as p50-ms and p95-ms,
// and how many statements a call sent.
//
//	go test ./internal/rpc/election -run '^$' -bench CurrentParallel -benchtime 50x -count 6
//	CURRENT_RTT=4ms go test ...
func BenchmarkCurrentParallel(b *testing.B) {
	const callers = 20
	pool, dbURL := testdb.New(b)
	seedYear(b, pool)
	seedCrowd(b, pool, 3000)
	// Nothing is published on the day itself.
	if _, err := pool.Exec(b.Context(), `UPDATE buzz_election SET phase = 'closed' WHERE phase = 'published'`); err != nil {
		b.Fatal(err)
	}
	if rtt := os.Getenv("CURRENT_RTT"); rtt != "" {
		d, err := time.ParseDuration(rtt)
		if err != nil {
			b.Fatal(err)
		}
		u, err := url.Parse(dbURL)
		if err != nil {
			b.Fatal(err)
		}
		u.Host = slowLink(b, u.Host, d/2)
		dbURL = u.String()
	}
	m := &meter{}
	svc := serviceOn(b, dbURL, m)

	var took []time.Duration
	var mu sync.Mutex
	var failed atomic.Int64
	round := func(record bool) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range callers {
			wg.Go(func() {
				<-start
				t0 := time.Now()
				_, err := currentAs(b.Context(), svc, fmt.Sprintf("m%d", i))
				d := time.Since(t0)
				if err != nil {
					failed.Add(1)
				}
				if record {
					mu.Lock()
					took = append(took, d)
					mu.Unlock()
				}
			})
		}
		close(start)
		wg.Wait()
	}
	// Two rounds first, so every connection has described each statement (pgx
	// caches that per connection) and the first timed round is not slower.
	round(false)
	round(false)
	m.reset()
	b.ResetTimer()
	for range b.N {
		round(true)
	}
	b.StopTimer()
	if n := failed.Load(); n > 0 {
		b.Fatalf("%d calls failed", n)
	}
	_, sent := m.reset()
	slices.Sort(took)
	ms := func(p float64) float64 { return float64(took[int(float64(len(took)-1)*p)]) / float64(time.Millisecond) }
	b.ReportMetric(ms(0.50), "p50-ms")
	b.ReportMetric(ms(0.95), "p95-ms")
	b.ReportMetric(float64(len(sent))/float64(len(took)), "stmts/call")
}
