// A reporter, not a check: how long a crowd scanning the door at once waits.
//
//	BUZZ_BURST=1 go test ./internal/rpc/event -run TestBurstReport -count=1 -v
//
// It fires n distinct members at one event, through the real Connect handler and
// the production pool shape (db.Connect, five connections), and prints the wall
// time of the burst and the p50/p95 of one call, over several rounds. The scan
// that waits on another scan's row lock shows up twice: in the latency, and in
// "lock waiters", the most backends pg_stat_activity saw waiting on a lock during
// the burst. BURST_SIZES (default 50,150) and BURST_ROUNDS (default 5) change it,
// and BURST_CONNS sets the pool's size (production's is 5) to tell a wait on the
// pool from a wait on a lock. A local database answers in microseconds, which hides
// how long a lock is held: point TEST_DATABASE_URL at a TCP proxy that delays each
// chunk to put a network between the service and the database.
package event

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// burst has n fresh members scan the door of one fresh event together, and says
// how long each call took, how long the whole burst took and how many backends
// were waiting on a lock at the worst moment.
func (f *fixture) burst(round, n, seats int) (calls []time.Duration, wall time.Duration, waiters int, kinds string, errs []error) {
	f.t.Helper()
	tag := fmt.Sprintf("r%d-%d-%d", round, n, seats)
	members := make([]string, n)
	for i := range members {
		members[i] = fmt.Sprintf("%s-m%d", tag, i)
		f.roles[members[i]] = "MEMBER"
	}
	f.exec(`INSERT INTO buzz_user (id, email, role, name)
	        SELECT id, id || '@gatech.edu', 'MEMBER', 'Member ' || id FROM unnest($1::text[]) AS id`, members)
	// A stored key is eight characters of the code alphabet, so one is drawn per event.
	id := "ev-" + tag
	f.door(spec{id: id, key: fmt.Sprintf("BURST%03d", burstSeq.Add(1)), startsAt: clock.Add(time.Hour), points: 7, seats: seats})
	code := f.shown(id)

	// Clients are built before the clock starts, so the number is the call.
	clients := make([]func() error, n)
	for i, who := range members {
		c := f.as(who)
		clients[i] = func() error { _, err := checkIn(c, code); return err }
	}

	probe, err := pgx.Connect(f.t.Context(), f.pool.Config().ConnString())
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = probe.Close(f.t.Context()) }()
	var peak atomic.Int32
	var seen sync.Map // the wait events of the lock waiters: "transactionid" is a row lock
	stop := make(chan struct{})
	var sampler sync.WaitGroup
	sampler.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			var k int32
			var kinds string
			if err := probe.QueryRow(f.t.Context(), `SELECT count(*), coalesce(string_agg(DISTINCT wait_event, ','), '') FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock' AND pid <> pg_backend_pid()`).Scan(&k, &kinds); err == nil {
				if k > peak.Load() {
					peak.Store(k)
				}
				if kinds != "" {
					seen.Store(kinds, true)
				}
			}
			time.Sleep(time.Millisecond)
		}
	})

	calls = make([]time.Duration, n)
	errs = make([]error, n)
	var ready, done sync.WaitGroup
	gate := make(chan struct{})
	ready.Add(n)
	for i := range clients {
		done.Go(func() {
			ready.Done()
			<-gate
			t0 := time.Now()
			errs[i] = clients[i]()
			calls[i] = time.Since(t0)
		})
	}
	ready.Wait()
	start := time.Now()
	close(gate)
	done.Wait()
	wall = time.Since(start)
	close(stop)
	sampler.Wait()
	var events []string
	seen.Range(func(k, _ any) bool { events = append(events, k.(string)); return true })
	slices.Sort(events)
	return calls, wall, int(peak.Load()), strings.Join(events, "|"), errs
}

var burstSeq atomic.Int32

func percentile(sorted []time.Duration, p float64) time.Duration {
	return sorted[min(len(sorted)-1, int(p*float64(len(sorted))))]
}

func intsFromEnv(name, fallback string) []int {
	v := os.Getenv(name)
	if v == "" {
		v = fallback
	}
	var out []int
	for _, s := range strings.Split(v, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			panic(name + ": " + err.Error())
		}
		out = append(out, n)
	}
	return out
}

func TestBurstReport(t *testing.T) {
	if os.Getenv("BUZZ_BURST") == "" {
		t.Skip("a reporter: set BUZZ_BURST=1")
	}
	sizes := intsFromEnv("BURST_SIZES", "50,150")
	rounds := intsFromEnv("BURST_ROUNDS", "5")[0]

	f := setup(t)
	if n, _ := strconv.ParseInt(os.Getenv("BURST_CONNS"), 10, 32); n > 0 {
		cfg := f.pool.Config()
		cfg.MaxConns = int32(n)
		pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		f.pool = pool
		f.svc.pool, f.svc.q, f.svc.limit = pool, buzz.New(pool), rpctest.Limiter(pool)
	}
	for _, kind := range []string{"uncapped", "capped"} {
		for _, n := range sizes {
			seats := 0
			if kind == "capped" {
				seats = n // everyone fits: the capacity check runs, nobody is turned away
			}
			var all, walls []time.Duration
			var worst int
			waits := map[string]bool{}
			for r := range rounds {
				calls, wall, waiters, kinds, errs := f.burst(r, n, seats)
				if kinds != "" {
					waits[kinds] = true
				}
				for i, err := range errs {
					if err != nil {
						t.Fatalf("%s n=%d round %d: member %d: %v", kind, n, r, i, err)
					}
				}
				all = append(all, calls...)
				walls = append(walls, wall)
				worst = max(worst, waiters)
			}
			slices.Sort(all)
			slices.Sort(walls)
			t.Logf("burst %-8s n=%-3d wall median %8.1fms (min %.1f max %.1f)  call p50 %8.1fms p95 %8.1fms max %8.1fms  lock waiters peak %d %s",
				kind, n, ms(walls[len(walls)/2]), ms(walls[0]), ms(walls[len(walls)-1]),
				ms(percentile(all, 0.50)), ms(percentile(all, 0.95)), ms(all[len(all)-1]), worst, strings.Join(slices.Sorted(maps.Keys(waits)), " "))
		}
	}
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
