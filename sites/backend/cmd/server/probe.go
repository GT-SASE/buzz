package main

import (
	"context"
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
	mu     sync.Mutex
	at     time.Time // when err was measured; zero before the first probe.
	err    error
}

func newCachedProbe(probe func(context.Context) error, ttl time.Duration) *cachedProbe {
	return &cachedProbe{probe: probe, ttl: ttl, now: time.Now}
}

func (c *cachedProbe) check(ctx context.Context) error {
	if fresh, err := c.cached(); fresh {
		return err
	}
	_, err, _ := c.flight.Do("probe", func() (any, error) {
		// The caller that starts the probe may hang up while others wait on it.
		err := c.probe(context.WithoutCancel(ctx))
		c.mu.Lock()
		c.at, c.err = c.now(), err
		c.mu.Unlock()
		return nil, err
	})
	return err
}

func (c *cachedProbe) cached() (fresh bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.at.IsZero() && c.now().Sub(c.at) < c.ttl, c.err
}
