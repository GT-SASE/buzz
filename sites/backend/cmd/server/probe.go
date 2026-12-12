package main

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// cachedProbe is a readiness probe that costs the database one round trip per
// ttl, however many callers ask. /healthz/db answers anyone who can reach it,
// and each uncached probe would wake a sleeping Neon compute and take a
// connection from the five the pool has. A failure is cached like a success, so
// a database that is down is not hammered either. Callers that arrive while a
// probe runs share its answer.
type cachedProbe struct {
	probe func(context.Context) error
	ttl   time.Duration
	now   func() time.Time

	flight singleflight.Group
	// beforeFlight, when set, runs between a caller's read of the cache and its join of
	// the flight: the moment a probe can finish in. Only a test sets it.
	beforeFlight func()
	mu           sync.Mutex
	at           time.Time // when err was measured; zero before the first probe.
	err          error
}

func newCachedProbe(probe func(context.Context) error, ttl time.Duration) *cachedProbe {
	return &cachedProbe{probe: probe, ttl: ttl, now: time.Now}
}

// check returns the probe's answer, run at most once per ttl. A caller waits for
// the probe no longer than its own context lasts: one that hangs up is answered
// with its context's error at once and the probe goes on, so the next call finds
// its answer.
func (c *cachedProbe) check(ctx context.Context) error {
	if fresh, err := c.cached(); fresh {
		return err
	}
	if c.beforeFlight != nil {
		c.beforeFlight()
	}
	res := c.flight.DoChan("probe", func() (any, error) {
		// A caller that missed the cache just as another's probe finished comes here as a
		// flight of its own. It takes that answer, and does not probe again.
		if fresh, err := c.cached(); fresh {
			return nil, err
		}
		// The caller that starts the probe may hang up while others wait on it.
		err := c.run(context.WithoutCancel(ctx))
		c.mu.Lock()
		c.at, c.err = c.now(), err
		c.mu.Unlock()
		return nil, err
	})
	select {
	case r := <-res:
		return r.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// run is the probe. DoChan runs it on a goroutine of its own, where nothing can
// recover a panic and the process would end, so a panic is returned as an error
// with its stack, and is kept as any failure is.
func (c *cachedProbe) run(ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("database probe panicked: %v\n%s", p, debug.Stack())
		}
	}()
	return c.probe(ctx)
}

func (c *cachedProbe) cached() (fresh bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.at.IsZero() && c.now().Sub(c.at) < c.ttl, c.err
}
