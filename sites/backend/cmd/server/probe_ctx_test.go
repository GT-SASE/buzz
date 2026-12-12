package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// heldProbe is a probe that waits until the test frees it, and counts the
// probes that started.
type heldProbe struct {
	started chan struct{} // closed when the first probe starts
	release chan struct{}
	probes  atomic.Int32
	once    sync.Once
}

func newHeldProbe(t *testing.T) *heldProbe {
	h := &heldProbe{started: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(h.free) // a test that fails leaves no probe waiting
	return h
}

func (h *heldProbe) probe(context.Context) error {
	if h.probes.Add(1) == 1 {
		close(h.started)
	}
	<-h.release
	return nil
}

func (h *heldProbe) free() { h.once.Do(func() { close(h.release) }) }

// askProbe makes the check on a goroutine of its own and answers on the channel.
func askProbe(ctx context.Context, check func(context.Context) error) <-chan error {
	c := make(chan error, 1)
	go func() { c <- check(ctx) }()
	return c
}

func probeAnsweredBy(t *testing.T, what string, c <-chan error) error {
	t.Helper()
	select {
	case err := <-c:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: still waiting", what)
		return nil
	}
}

// A caller waits for the probe no longer than it has time for: one whose
// deadline passes is answered with that however long the probe takes, and the
// probe goes on for the callers still waiting.
func TestCachedProbeCallerLeavesWhenItsDeadlinePasses(t *testing.T) {
	t.Parallel()
	h := newHeldProbe(t)
	p := newCachedProbe(h.probe, time.Hour)

	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := probeAnsweredBy(t, "the caller with a deadline of 20 ms", askProbe(short, p.check)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the caller whose deadline passed got %v, want DeadlineExceeded", err)
	}

	<-h.started // the probe goes on without it
	b := askProbe(t.Context(), p.check)
	h.free()
	if err := probeAnsweredBy(t, "the caller with no deadline", b); err != nil {
		t.Errorf("the caller with no deadline got %v, want the probe's nil", err)
	}
}

// The caller that started the probe may be the one who hangs up. The probe is
// still the one the next callers share, and its answer is kept: the probe ran
// once.
func TestCachedProbeOfACallerThatHungUpIsSharedAndKept(t *testing.T) {
	t.Parallel()
	h := newHeldProbe(t)
	p := newCachedProbe(h.probe, time.Hour)

	ctx, hangUp := context.WithCancel(t.Context())
	first := askProbe(ctx, p.check)
	<-h.started
	hangUp()
	if err := probeAnsweredBy(t, "the caller that hung up", first); !errors.Is(err, context.Canceled) {
		t.Fatalf("the caller that hung up got %v, want Canceled", err)
	}

	second := askProbe(t.Context(), p.check)
	h.free()
	if err := probeAnsweredBy(t, "the second caller", second); err != nil {
		t.Fatalf("the second caller got %v, want the probe's nil", err)
	}
	if err := p.check(t.Context()); err != nil {
		t.Errorf("a call inside the ttl got %v, want the answer kept", err)
	}
	if n := h.probes.Load(); n != 1 {
		t.Errorf("%d probes for three callers, want 1", n)
	}
}

// The probe runs where nothing can recover a panic in it, and a panic there
// would end the process: it comes back to the callers as an error, kept like any
// other failure for the ttl.
func TestCachedProbePanicIsAnErrorForItsCallers(t *testing.T) {
	t.Parallel()
	var probes atomic.Int32
	p := newCachedProbe(func(context.Context) error {
		probes.Add(1)
		panic("pool is nil")
	}, time.Hour)

	for range 2 {
		func() {
			defer func() {
				if v := recover(); v != nil {
					t.Errorf("a panic in the probe reached its caller: %v", v)
				}
			}()
			if err := p.check(t.Context()); err == nil || !strings.Contains(err.Error(), "pool is nil") {
				t.Errorf("a probe that panicked answered %v, want an error that says why", err)
			}
		}()
	}
	if n := probes.Load(); n != 1 {
		t.Errorf("%d probes for two callers, want the failure kept: 1", n)
	}
}

// A monitor that hangs up while the probe runs is not waited for, and the
// database is not reported down because of it: 499, and a line at info that says
// the caller left, not the warning of a check that failed.
func TestHealthzDBCallerThatLeavesIsNotWaitedForNorReportedAsADatabaseFailure(t *testing.T) {
	h := newHeldProbe(t)
	logged := captureLog(t)
	engine := newEngine(build{}, newCachedProbe(h.probe, time.Hour).check)

	rec, took := serveUntilLeft(t, engine, "/healthz/db", func() {
		select {
		case <-h.started:
		case <-time.After(5 * time.Second):
			t.Error("the probe never started")
		}
	})

	if took > time.Second {
		t.Errorf("the handler ended %v after its caller left", took)
	}
	if rec.Code != 499 {
		t.Errorf("status = %d, want 499", rec.Code)
	}
	if got := levelsOf(logged(), "database check failed"); len(got) != 0 {
		t.Errorf("a caller that left logged the database as failed at %v", got)
	}
	if got := levelsOf(logged(), "caller left"); len(got) != 1 || got[0] != "INFO" {
		t.Errorf("the log has %v for the caller that left, want one INFO", got)
	}
}
