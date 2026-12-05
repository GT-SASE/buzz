package public

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/singleflight"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// queryTimeout bounds a read that callers share. It does not follow any one
// caller's context: the caller who starts it may hang up, or send a deadline of
// a millisecond in Connect-Timeout-Ms, and the others would fail with it.
const queryTimeout = 5 * time.Second

// The reads of this package hold at most fixedSlots + keyedSlots database
// connections between them. The pool has five that /rpc shares, so /rpc keeps
// the rest. The reads of a fixed answer (the banner, the calendar) have a slot of
// their own, and the reads that take a slug or an id the caller chose have
// another: a caller who asks for a new key each time gets a query of its own
// however long a memo keeps the others, and the queue it makes is its own, so it
// cannot make a refresh of the banner wait behind it.
const (
	fixedSlots = 1
	keyedSlots = 1
)

// maxKeys is how many answers a keyed memo holds. The keys are slugs and ids an
// anonymous caller chose, so what is kept cannot grow with what they send.
const maxKeys = 256

// gate holds the slots of the reads that share it. A nil gate has no limit.
type gate chan struct{}

func newGate(slots int) gate { return make(gate, slots) }

// busy is what a read answers when no slot came free in time: a refusal the
// caller can retry, which logs as a warning and not as a fault.
var busy = rpc.Refuse(connect.CodeResourceExhausted, "Too many requests. Try again shortly.")

// enter waits for a slot until ctx is done.
func (g gate) enter(ctx context.Context) error {
	if g == nil {
		return nil
	}
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return busy
	}
}

func (g gate) leave() {
	if g != nil {
		<-g
	}
}

// memo is one public read that costs the database one query per ttl, however
// many callers ask: anyone on the internet can call a method of this package as
// often as they like, and the pool has five connections that /rpc shares (the
// reason /healthz/db keeps its answer, see cachedProbe in cmd/server). Callers
// that arrive while the query runs share it, and an answer is reused for ttl. An
// error is shared by the callers that waited for it and never kept, so the next
// call asks again. A ttl of 0 keeps nothing: only the callers of one running
// query share it.
type memo[T any] struct {
	ttl  time.Duration
	now  func() time.Time
	gate gate

	flight singleflight.Group
	mu     sync.Mutex
	at     time.Time // when v was read; zero before the first read.
	v      T
}

func newMemo[T any](ttl time.Duration) *memo[T] { return &memo[T]{ttl: ttl, now: time.Now} }

// newGated is a memo whose query runs in a slot of g.
func newGated[T any](ttl time.Duration, g gate) *memo[T] {
	m := newMemo[T](ttl)
	m.gate = g
	return m
}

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
		if err := m.gate.enter(ctx); err != nil {
			return nil, err
		}
		defer m.gate.leave()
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

// keyed is a memo for each key of a read that takes a slug or an id, at most
// maxKeys of them. When the table is full it is emptied: what is lost is a
// second query, which the gate bounds.
type keyed[T any] struct {
	ttl  time.Duration
	gate gate

	mu    sync.Mutex
	memos map[string]*memo[T]
}

func newKeyed[T any](ttl time.Duration, g gate) *keyed[T] {
	return &keyed[T]{ttl: ttl, gate: g, memos: map[string]*memo[T]{}}
}

// get returns the answer of load for key, read at most once per ttl.
func (k *keyed[T]) get(ctx context.Context, key string, load func(context.Context) (T, error)) (T, error) {
	k.mu.Lock()
	m, ok := k.memos[key]
	if !ok {
		if len(k.memos) >= maxKeys {
			clear(k.memos)
		}
		m = newGated[T](k.ttl, k.gate)
		k.memos[key] = m
	}
	k.mu.Unlock()
	return m.get(ctx, load)
}
