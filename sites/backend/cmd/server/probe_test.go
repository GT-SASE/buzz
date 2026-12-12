package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock is a clock the test moves, safe for the probe's goroutines.
type fakeClock struct{ ms atomic.Int64 }

func (f *fakeClock) now() time.Time          { return time.UnixMilli(f.ms.Load()) }
func (f *fakeClock) advance(d time.Duration) { f.ms.Add(d.Milliseconds()) }

func TestCachedProbeAsksTheDatabaseOncePerTTL(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	clock := &fakeClock{}
	clock.ms.Store(1)
	p := newCachedProbe(func(context.Context) error { calls.Add(1); return nil }, 15*time.Second)
	p.now = clock.now

	for range 5 {
		if err := p.check(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe ran %d times for 5 calls inside the ttl, want 1", got)
	}

	clock.advance(14 * time.Second)
	_ = p.check(t.Context())
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe ran again after 14 s, calls = %d", got)
	}

	clock.advance(time.Second)
	_ = p.check(t.Context())
	if got := calls.Load(); got != 2 {
		t.Fatalf("probe did not run again at the ttl, calls = %d", got)
	}
}

func TestCachedProbeCachesAFailureToo(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	down := errors.New("down")
	clock := &fakeClock{}
	clock.ms.Store(1)
	p := newCachedProbe(func(context.Context) error { calls.Add(1); return down }, 15*time.Second)
	p.now = clock.now

	for range 3 {
		if err := p.check(t.Context()); !errors.Is(err, down) {
			t.Fatalf("check = %v, want the probe's error", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("a failing probe ran %d times in the ttl, want 1", got)
	}
}

// A flood arriving together shares one probe, and a caller that hangs up does
// not cancel it for the rest: it leaves with its own error, and the others get the
// probe's answer.
func TestCachedProbeSharesOneProbeAmongConcurrentCallers(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	p := newCachedProbe(func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return ctx.Err()
	}, 15*time.Second)

	first, hangUp := context.WithCancel(t.Context())
	left := make(chan error, 1)
	go func() { left <- p.check(first) }()
	<-started
	errs := make(chan error, 49)
	var wg sync.WaitGroup
	for range 49 {
		wg.Go(func() { errs <- p.check(t.Context()) })
	}
	hangUp()
	if err := probeAnsweredBy(t, "the caller that hung up", left); !errors.Is(err, context.Canceled) {
		t.Errorf("the caller that hung up got %v, want its own Canceled", err)
	}
	close(release)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("a caller got %v, want the probe's nil", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe ran %d times for 50 concurrent callers, want 1", got)
	}
}

// A caller that read the cache just before a probe finished joins no flight, and must
// not start a probe of its own: the answer is already there.
func TestCachedProbeDoesNotProbeAgainForACallerThatMissedTheCacheJustBeforeTheAnswer(t *testing.T) {
	t.Parallel()
	var calls, hooked atomic.Int64
	p := newCachedProbe(func(context.Context) error { calls.Add(1); return nil }, 15*time.Second)
	missed, resume := make(chan struct{}), make(chan struct{})
	p.beforeFlight = func() {
		if hooked.Add(1) == 1 {
			// The first caller has read an empty cache. It waits here while another probes.
			missed <- struct{}{}
			<-resume
		}
	}

	late := make(chan error, 1)
	go func() { late <- p.check(t.Context()) }()
	<-missed
	if err := p.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(resume)

	if err := <-late; err != nil {
		t.Fatalf("the late caller got %v, want the probe's nil", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe ran %d times, want 1", got)
	}
}
