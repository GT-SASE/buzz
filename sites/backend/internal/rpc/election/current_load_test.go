package election

// What a call to Current costs the pool. The pool is five connections (db.Connect),
// and on election day many members load the page at once, so every connection a
// call holds is one that another member's call, or a session lookup, waits for.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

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
