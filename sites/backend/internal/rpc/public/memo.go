package public

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// queryTimeout bounds a read that callers share. It does not follow any one
// caller's context: the caller who starts it may hang up, or send a deadline of
// a millisecond in Connect-Timeout-Ms, and the others would fail with it.
const queryTimeout = 5 * time.Second

// memo is one public read that costs the database one query per ttl, however
// many callers ask: anyone on the internet can call a method of this package as
// often as they like, and the pool has five connections that /rpc shares (the
// reason /healthz/db keeps its answer, see cachedProbe in cmd/server). Callers
// that arrive while the query runs share it, and an answer is reused for ttl. An
// error is shared by the callers that waited for it and never kept, so the next
// call asks again. A ttl of 0 keeps nothing: only the callers of one running
// query share it.
type memo[T any] struct {
	ttl time.Duration
	now func() time.Time

	flight singleflight.Group
	mu     sync.Mutex
	at     time.Time // when v was read; zero before the first read.
	v      T
}

func newMemo[T any](ttl time.Duration) *memo[T] { return &memo[T]{ttl: ttl, now: time.Now} }

// get returns the answer of load, read at most once per ttl.
func (m *memo[T]) get(ctx context.Context, load func(context.Context) (T, error)) (T, error) {
	if v, ok := m.fresh(); ok {
		return v, nil
	}
	r, err, _ := m.flight.Do("load", func() (any, error) {
		// A caller that missed just as another's read finished comes here as a flight
		// of its own. It takes that answer, and does not read again.
		if v, ok := m.fresh(); ok {
			return v, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		v, err := load(ctx)
		if err != nil {
			return nil, err
		}
		if m.ttl > 0 {
			m.mu.Lock()
			m.at, m.v = m.now(), v
			m.mu.Unlock()
		}
		return v, nil
	})
	if err != nil {
		var none T
		return none, err
	}
	return r.(T), nil
}

func (m *memo[T]) fresh() (v T, ok bool) {
	if m.ttl <= 0 {
		return v, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.v, !m.at.IsZero() && m.now().Sub(m.at) < m.ttl
}
