package public

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a time a test moves by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClockedMemo(ttl time.Duration) (*memo[int], *clock) {
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	m := newMemo[int](ttl)
	m.now = c.now
	return m, c
}

// counter is a read that answers its own count, so a test sees how often it ran.
func counter(n *atomic.Int32) func(context.Context) (int, error) {
	return func(context.Context) (int, error) { return int(n.Add(1)), nil }
}

func TestMemoReadsOncePerTTL(t *testing.T) {
	m, c := newClockedMemo(10 * time.Second)
	var reads atomic.Int32
	for i, want := range []int{1, 1, 1} {
		got, err := m.get(t.Context(), counter(&reads))
		if err != nil || got != want {
			t.Fatalf("call %d inside the ttl = %d, %v; want %d", i, got, err, want)
		}
		c.advance(3 * time.Second)
	}
	c.advance(time.Second) // 10 s since the read
	if got, err := m.get(t.Context(), counter(&reads)); err != nil || got != 2 {
		t.Fatalf("after the ttl = %d, %v; want a second read", got, err)
	}
}

func TestMemoWithNoTTLKeepsNothing(t *testing.T) {
	m, _ := newClockedMemo(0)
	var reads atomic.Int32
	for want := 1; want <= 3; want++ {
		if got, err := m.get(t.Context(), counter(&reads)); err != nil || got != want {
			t.Fatalf("call %d = %d, %v; want a read each time", want, got, err)
		}
	}
}

// An error is the answer of the callers that waited for it and nobody's after:
// the next call reads again, so a database that was down is not cached as down,
// and nothing is cached as "no banner" because the read failed.
func TestMemoNeverKeepsAnError(t *testing.T) {
	m, _ := newClockedMemo(time.Hour)
	down := errors.New("connection refused")
	var reads atomic.Int32
	failing := func(context.Context) (int, error) { reads.Add(1); return 0, down }
	for range 2 {
		if _, err := m.get(t.Context(), failing); !errors.Is(err, down) {
			t.Fatalf("err = %v, want the read's own", err)
		}
	}
	if reads.Load() != 2 {
		t.Fatalf("%d reads for two failing calls, want 2", reads.Load())
	}
	if got, err := m.get(t.Context(), counter(&reads)); err != nil || got != 3 {
		t.Fatalf("the call after the failures = %d, %v; want a read", got, err)
	}
	if got, err := m.get(t.Context(), counter(&reads)); err != nil || got != 3 {
		t.Fatalf("the call after that = %d, %v; want the answer kept", got, err)
	}
}

// However many callers ask while a read runs, one read answers them all, with or
// without a ttl.
func TestMemoCallersOfARunningReadShareIt(t *testing.T) {
	for name, ttl := range map[string]time.Duration{"with a ttl": time.Hour, "with none": 0} {
		t.Run(name, func(t *testing.T) {
			m, _ := newClockedMemo(ttl)
			var reads atomic.Int32
			started, release := make(chan struct{}), make(chan struct{})
			load := func(context.Context) (int, error) {
				if reads.Add(1) == 1 {
					close(started)
				}
				<-release
				return 7, nil
			}
			const callers = 20
			var wg sync.WaitGroup
			answers := make(chan int, callers)
			wg.Go(func() { got, _ := m.get(t.Context(), load); answers <- got })
			<-started // the read is running; the rest arrive while it does
			for range callers - 1 {
				wg.Go(func() { got, _ := m.get(t.Context(), load); answers <- got })
			}
			time.Sleep(100 * time.Millisecond)
			close(release)
			wg.Wait()
			close(answers)
			for got := range answers {
				if got != 7 {
					t.Errorf("a caller got %d, want 7", got)
				}
			}
			if reads.Load() != 1 {
				t.Errorf("%d reads for %d callers, want 1", reads.Load(), callers)
			}
		})
	}
}

// The read runs on its own deadline, not the caller's: a caller that hung up, or
// sent a deadline that is over, does not fail the callers sharing its read.
func TestMemoReadIsNotTheCallers(t *testing.T) {
	m, _ := newClockedMemo(0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var live bool
	var left time.Duration
	_, err := m.get(ctx, func(ctx context.Context) (int, error) {
		live = ctx.Err() == nil
		if d, ok := ctx.Deadline(); ok {
			left = time.Until(d)
		}
		return 1, nil
	})
	if err != nil || !live {
		t.Fatalf("a read for a caller that is gone: err = %v, live = %v; want it to run", err, live)
	}
	if left <= 0 || left > queryTimeout {
		t.Errorf("the read has %v left, want a deadline within %v", left, queryTimeout)
	}
}
