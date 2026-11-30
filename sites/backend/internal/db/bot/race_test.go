package bot

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Races between real connections, ported from test/db-concurrency/race.ts. Each
// test has T1, a connection logged in as bot_app, hold a transaction open. The
// second side is the store under test, which sends the same statements as in
// production through the pool. The race proves through pg_blocking_pids that the
// store's query waits on T1, then lets T1 finish and returns what the store got.

// waitLimit bounds every wait on the server.
const waitLimit = 30 * time.Second

// stmt is one statement T1 runs in a race.
type stmt struct {
	sql  string
	args []any
}

// racers are T1 and T2, two connections logged in as bot_app, for one test.
type racers struct {
	b      *testdb.Bot
	t1, t2 *pgx.Conn
	pids   map[*pgx.Conn]int32
}

// newRacers opens T1 and T2 and closes them when the test ends.
func newRacers(t *testing.T, b *testdb.Bot) *racers {
	t.Helper()
	ctx := t.Context()
	r := &racers{b: b, pids: map[*pgx.Conn]int32{}}
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(ctx, b.BotURL)
		if err != nil {
			t.Fatalf("connect as bot_app: %v", err)
		}
		t.Cleanup(func() {
			closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = conn.Close(closing)
		})
		// The pid is read here, while the connection is idle: a query on one that is
		// already blocked would queue behind the blocked statement.
		var pid int32
		if err := conn.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatalf("read the backend pid: %v", err)
		}
		r.pids[conn] = pid
		return conn
	}
	r.t1, r.t2 = connect(), connect()
	return r
}

// blockedOn is whether the waiter, or with no waiter any bot_app backend, is blocked
// by the backend with this pid.
func (r *racers) blockedOn(ctx context.Context, waiter *pgx.Conn, blocker int32) (bool, error) {
	if waiter == nil {
		var blocked int
		err := r.b.Admin.QueryRow(ctx,
			"SELECT count(*)::int FROM pg_stat_activity WHERE usename = 'bot_app' AND $1 = ANY (pg_blocking_pids(pid))",
			blocker).Scan(&blocked)
		return blocked > 0, err
	}
	var blockers []int32
	err := r.b.Admin.QueryRow(ctx, "SELECT pg_blocking_pids($1)", r.pids[waiter]).Scan(&blockers)
	return slices.Contains(blockers, blocker), err
}

// waitUntilBlocked waits until the waiter, or with none any bot_app backend such as
// the store's pooled connection, is blocked by the blocker. Both must be connections
// this value opened.
func (r *racers) waitUntilBlocked(ctx context.Context, waiter, blocker *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, waitLimit)
	defer cancel()
	pid := r.pids[blocker]
	for {
		blocked, err := r.blockedOn(ctx, waiter, pid)
		if blocked && err == nil {
			return nil
		}
		if err != nil && ctx.Err() == nil {
			return fmt.Errorf("ask who is blocked on %d: %w", pid, err)
		}
		select {
		case <-ctx.Done():
			who := "no bot_app query"
			if waiter != nil {
				who = fmt.Sprintf("connection %d", r.pids[waiter])
			}
			return fmt.Errorf("%s was ever blocked on %d within %s", who, pid, waitLimit)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// race has T1 begin and run its statements, starts the call under test, waits until
// the call is blocked on T1, finishes T1 with finish (COMMIT or ROLLBACK) and returns
// what the call returned.
func race[T any](t *testing.T, r *racers, first []stmt, second func(context.Context) (T, error), finish string) (T, error) {
	t.Helper()
	ctx := t.Context()
	if _, err := r.t1.Exec(ctx, "BEGIN"); err != nil {
		t.Fatalf("T1 BEGIN: %v", err)
	}
	for _, s := range first {
		if _, err := r.t1.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("T1 %s: %v", s.sql, err)
		}
	}
	done := make(chan outcome[T], 1)
	go func() {
		value, err := second(context.WithoutCancel(ctx))
		done <- outcome[T]{value, err}
	}()
	blocked := r.waitUntilBlocked(ctx, nil, r.t1)
	// T1 finishes either way, so the call is not left waiting on it.
	if _, err := r.t1.Exec(context.WithoutCancel(ctx), finish); err != nil {
		t.Fatalf("T1 %s: %v", finish, err)
	}
	got := <-done
	if blocked != nil {
		t.Fatal(blocked)
	}
	return got.value, got.err
}

// outcome is what one call returned.
type outcome[T any] struct {
	value T
	err   error
}

// together runs n calls at the same moment, released by one signal so that they
// overlap, and returns what each returned.
func together[T any](n int, call func(i int) (T, error)) []outcome[T] {
	results := make([]outcome[T], n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			results[i].value, results[i].err = call(i)
		})
	}
	close(start)
	wg.Wait()
	return results
}

// wantOneWinner fails unless exactly one call succeeded and every other failed with
// this category and code.
func wantOneWinner[T any](t testing.TB, results []outcome[T], category Category, code string) {
	t.Helper()
	won := 0
	for _, result := range results {
		if result.err == nil {
			won++
			continue
		}
		wantError(t, result.err, category, code)
	}
	if won != 1 {
		t.Fatalf("%d of %d calls succeeded, want exactly 1", won, len(results))
	}
}

// countOf is the single number a count query returns, read as the superuser.
func countOf(t testing.TB, b *testdb.Bot, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := b.Admin.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// statusesOf is the status of every run of the job, sorted.
func statusesOf(t testing.TB, b *testdb.Bot, jobName string) []string {
	t.Helper()
	rows, err := b.Admin.Query(context.Background(),
		"SELECT status::text FROM discord_bot.job_runs WHERE job_name = $1 ORDER BY status", jobName)
	if err != nil {
		t.Fatalf("read the runs of %s: %v", jobName, err)
	}
	statuses, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read the runs of %s: %v", jobName, err)
	}
	return statuses
}

// within polls until check holds, and is false if it does not within limit.
func within(limit time.Duration, check func() bool) bool {
	deadline := time.Now().Add(limit)
	for !check() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
	return true
}
