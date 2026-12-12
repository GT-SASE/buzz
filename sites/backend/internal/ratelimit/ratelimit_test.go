// ports: tests/integration/rate-limit.integration.test.ts describe("rate limiter on Postgres")
package ratelimit

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

var options = Options{Limit: 3, Interval: time.Minute}

// start is minute-aligned, so a window begins exactly at it. Each test has its
// own database, so none can see another's windows.
var start = time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC)

// rig is a fresh database with a limiter whose clock the test moves.
type rig struct {
	*Limiter
	pool  *pgxpool.Pool
	url   string
	clock *atomic.Int64 // Unix milliseconds.
}

func newRig(t *testing.T) *rig {
	t.Helper()
	testdb.Parallel(t)
	pool, url := testdb.New(t)
	r := &rig{Limiter: New(pool), pool: pool, url: url, clock: &atomic.Int64{}}
	r.clock.Store(start.UnixMilli())
	r.now = func() time.Time { return time.UnixMilli(r.clock.Load()) }
	return r
}

func (r *rig) at(ms int64) { r.clock.Store(ms) }

// second is another instance of the service: its own pool, the same database
// and the same clock.
func (r *rig) second(t *testing.T) *Limiter {
	t.Helper()
	pool, err := db.Connect(t.Context(), r.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	l := New(pool)
	l.now = r.now
	return l
}

func take(t *testing.T, l *Limiter, key string, o Options) bool {
	t.Helper()
	ok, err := l.Take(t.Context(), key, o)
	if err != nil {
		t.Fatalf("Take(%q): %v", key, err)
	}
	return ok
}

// burst makes hits concurrent Takes and returns how many were allowed.
func burst(t *testing.T, l *Limiter, key string, o Options, hits int) int {
	t.Helper()
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for range hits {
		wg.Go(func() {
			ok, err := l.Take(context.WithoutCancel(t.Context()), key, o)
			if err != nil {
				t.Errorf("Take: %v", err)
			}
			if ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	return int(allowed.Load())
}

func TestAllowsTheLimitThenRefusesPerKey(t *testing.T) {
	r := newRig(t)
	for range options.Limit {
		if !take(t, r.Limiter, "a", options) {
			t.Fatal("refused within the limit")
		}
	}
	if take(t, r.Limiter, "a", options) {
		t.Error("allowed past the limit")
	}
	if !take(t, r.Limiter, "b", options) {
		t.Error("key b was refused on key a's count")
	}
}

func TestStartsAFreshCountWhenTheNextWindowOpens(t *testing.T) {
	r := newRig(t)
	for range options.Limit {
		take(t, r.Limiter, "roll", options)
	}
	if take(t, r.Limiter, "roll", options) {
		t.Fatal("allowed past the limit")
	}

	r.at(start.Add(time.Minute).UnixMilli() - 1)
	if take(t, r.Limiter, "roll", options) {
		t.Error("allowed in the last millisecond of the window")
	}

	r.at(start.Add(time.Minute).UnixMilli())
	for range options.Limit {
		if !take(t, r.Limiter, "roll", options) {
			t.Fatal("refused in the new window")
		}
	}
	if take(t, r.Limiter, "roll", options) {
		t.Error("allowed past the limit in the new window")
	}
}

// Neither would count correctly: the first has no window, the second has its
// live rows swept by the prune.
func TestRefusesAnIntervalItCannotCountIn(t *testing.T) {
	r := newRig(t)
	for _, interval := range []time.Duration{0, -time.Minute, time.Millisecond - 1, time.Hour + 1} {
		if ok, err := r.Take(t.Context(), "bad-interval", Options{Limit: 3, Interval: interval}); err == nil || ok {
			t.Errorf("Take with interval %v = %v, %v; want an error", interval, ok, err)
		}
	}
	for _, interval := range []time.Duration{time.Millisecond, time.Hour} {
		if _, err := r.Take(t.Context(), "edge-interval", Options{Limit: 3, Interval: interval}); err != nil {
			t.Errorf("Take with interval %v: %v", interval, err)
		}
	}
}

func TestAdmitsExactlyTheLimitFromASimultaneousBurst(t *testing.T) {
	r := newRig(t)
	o := Options{Limit: 10, Interval: time.Minute}
	if got := burst(t, r.Limiter, "burst", o, 40); got != o.Limit {
		t.Errorf("allowed %d of 40, want %d", got, o.Limit)
	}
}

func TestHoldsOneLimitAcrossTwoInstances(t *testing.T) {
	r := newRig(t)
	other := r.second(t)
	shared := Options{Limit: 10, Interval: time.Minute}

	for range shared.Limit {
		if !take(t, r.Limiter, "serial", shared) {
			t.Fatal("refused within the limit")
		}
	}
	for range 5 {
		if take(t, other, "serial", shared) {
			t.Fatal("the other instance was allowed past the limit")
		}
	}

	// Both hitting at once still add up to the limit, not twice it.
	var wg sync.WaitGroup
	var mine, theirs int
	wg.Go(func() { mine = burst(t, r.Limiter, "both", shared, 12) })
	wg.Go(func() { theirs = burst(t, other, "both", shared, 12) })
	wg.Wait()
	if mine+theirs != shared.Limit {
		t.Errorf("allowed %d + %d, want %d together", mine, theirs, shared.Limit)
	}
}

func TestPruneDropsRowsPastAnHourAndKeepsNewerOnes(t *testing.T) {
	r := newRig(t)
	for _, at := range []time.Time{
		start.Add(-2 * time.Hour),
		start.Add(-time.Hour - time.Minute),
		start.Add(-10 * time.Minute),
		start,
	} {
		insertRow(t, r.pool, "prune", at)
	}

	if err := r.prune(t.Context(), start); err != nil {
		t.Fatal(err)
	}

	want := []time.Time{start.Add(-10 * time.Minute), start}
	if got := windowStarts(t, r.pool, "prune"); !slices.EqualFunc(got, want, time.Time.Equal) {
		t.Errorf("windows left = %v, want %v", got, want)
	}
}

func TestSweepsStaleRowsFromAHitAtMostOncePerSweepInterval(t *testing.T) {
	r := newRig(t)

	// The first hit sweeps.
	insertRow(t, r.pool, "sweep", start.Add(-180*time.Minute))
	take(t, r.Limiter, "sweep-hit", options)
	if got := windowStarts(t, r.pool, "sweep"); len(got) != 0 {
		t.Errorf("after the first hit: %v, want none", got)
	}

	// A second hit a minute later does not.
	r.at(start.Add(time.Minute).UnixMilli())
	insertRow(t, r.pool, "sweep", start.Add(-240*time.Minute))
	take(t, r.Limiter, "sweep-hit", options)
	if got := windowStarts(t, r.pool, "sweep"); len(got) != 1 {
		t.Errorf("a minute later: %v, want the stale row kept", got)
	}

	// Five minutes after the first sweep, one does.
	r.at(start.Add(5 * time.Minute).UnixMilli())
	take(t, r.Limiter, "sweep-hit", options)
	if got := windowStarts(t, r.pool, "sweep"); len(got) != 0 {
		t.Errorf("five minutes later: %v, want none", got)
	}
}

func insertRow(t *testing.T, pool *pgxpool.Pool, key string, at time.Time) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO buzz_rate_limit (key, "windowStart", count) VALUES ($1, $2, 1)`, key, at)
	if err != nil {
		t.Fatal(err)
	}
}

func windowStarts(t *testing.T, pool *pgxpool.Pool, key string) []time.Time {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT "windowStart" FROM buzz_rate_limit WHERE key = $1 ORDER BY 1`, key)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			t.Fatal(err)
		}
		out = append(out, at)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
