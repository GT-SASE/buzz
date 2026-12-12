package public

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/singleflight"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// queryTimeout bounds the query of a read that callers share, from the moment it
// holds its slot, so a read that waited for the slot has all of it. It does not
// follow any one caller's context: the caller who starts it may hang up, or send a
// deadline of a millisecond in Connect-Timeout-Ms, and the others would fail with
// it. The wait for the slot has the bound of the gate it waits at, so a read ends
// within that and queryTimeout together: at most fixedWait + queryTimeout (7 s)
// for a fixed read, keyedWait + queryTimeout (5.25 s) for a keyed one, and
// lookupWait + keyedWait + queryTimeout (9.25 s) for SeatedNow, which waits at the
// lookups and then at the keyed slots. The image and calendar routes that wait for
// these reads give up on their own context (10 s a request), and the read goes on
// for the others. The /api/public mount sets no deadline of its own (forAnonymous
// drops the client's), so a caller there waits out the read's own bound.
const queryTimeout = 5 * time.Second

// The reads of this package hold at most fixedSlots + keyedSlots database
// connections between them. The pool has five that /rpc shares, so /rpc keeps
// the rest. The reads of a fixed answer (the banner, the calendar) have a slot of
// their own, and the reads that take a slug or an id the caller chose have
// others: a caller who asks for a new key each time gets a query of its own
// however long a memo keeps the others, and the reads it makes cannot make a
// refresh of the banner wait.
//
// Two visitors who open two pages nobody has read for ten seconds ask for two
// keys at once, and both must be answered, so there are keyedSlots of them. A
// burst of more finds the slots taken and waits for one, but only for keyedWait,
// and only keyedLine reads wait at a time: a read that finds the line full is
// refused at once. So a flood of made-up keys holds a few reads for a moment and
// refuses the rest without a query, and no queue grows with it.
//
// The anonymous routes that look up one row by an id the caller chose (the two
// image routes, one event's calendar file; cmd/server) are readers of the keyed
// slots too, through Lookup, and so is SeatedNow with its read of the board.
// Neither adds a slot, so the budget stays what it was. But a lookup reads a row
// of up to a megabyte, and the slots are a first-come queue, so a line of them
// would keep a cold page or event from either slot for longer than keyedWait: the
// lookups have a gate of their own, of lookupSlots, that a lookup takes before its
// keyed slot. At most lookupSlots of them hold a keyed slot at once, and the other
// is always for the memo reads. A page asks for all its images at once (the
// browser does not defer a plain <img>), each a read of up to a megabyte, and the
// one slot may be held a second or more by a pool that has to dial a sleeping
// database, so the line for the lookups is much longer, and the wait for a place
// much longer, than a keyed memo's (lookupLine, lookupWait). A place in the line
// costs a parked goroutine and no connection, and the wait is inside the
// timeouts of the routes (10 s): past it a request is refused at once, as any
// other.
const (
	fixedSlots  = 1
	fixedWait   = 2 * time.Second
	keyedSlots  = 2
	keyedLine   = 4
	keyedWait   = 250 * time.Millisecond
	lookupSlots = 1
	lookupLine  = 32
	lookupWait  = 4 * time.Second
)

// maxKeys is how many answers a keyed memo holds. The keys are slugs and ids an
// anonymous caller chose, so what is kept cannot grow with what they send.
const maxKeys = 256

// gate holds the slots of the reads that share it. A nil gate has no limit.
type gate struct {
	slots chan struct{}
	// wait is how long a read with no slot free waits for one, never past its own
	// deadline. With none the read is refused at once.
	wait time.Duration
	// line holds a place for each read that waits, and a read that finds none is
	// refused at once. It is nil for a gate whose waiting reads are few by
	// construction: there is one fixed read for each memo.
	line chan struct{}
	// under, when set, is the gate whose slot a read takes once it has one of this
	// gate's, and holds with it: reads of this gate hold no more of under's slots
	// than this gate has.
	under *gate
}

// newGate is a gate of slots, where a read waits for one for wait and at most
// line reads wait at a time (line 0: any number may).
func newGate(slots int, wait time.Duration, line int) *gate {
	g := &gate{slots: make(chan struct{}, slots), wait: wait}
	if line > 0 {
		g.line = make(chan struct{}, line)
	}
	return g
}

// busy is what a read answers when no slot came free in time: a refusal the
// caller can retry, which logs as a warning and not as a fault.
var busy = rpc.Refuse(connect.CodeResourceExhausted, "Too many requests. Try again shortly.")

// IsBusy is whether err is that refusal, for a caller that is not an RPC (the
// routes that call Lookup answer it with a 503 and Retry-After).
func IsBusy(err error) bool { return errors.Is(err, busy) }

// enter takes a slot, and one of the gate under it if there is one, or refuses
// the read as busy.
func (g *gate) enter(ctx context.Context) error {
	if g == nil {
		return nil
	}
	if err := g.take(ctx); err != nil {
		return err
	}
	if err := g.under.enter(ctx); err != nil {
		<-g.slots
		return err
	}
	return nil
}

// take takes a slot of g itself.
func (g *gate) take(ctx context.Context) error {
	select {
	case g.slots <- struct{}{}:
		return nil
	default:
	}
	if g.wait <= 0 {
		return busy
	}
	if g.line != nil {
		select {
		case g.line <- struct{}{}:
			defer func() { <-g.line }()
		default:
			return busy
		}
	}
	ctx, cancel := context.WithTimeout(ctx, g.wait)
	defer cancel()
	select {
	case g.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return busy
	}
}

func (g *gate) leave() {
	if g != nil {
		g.under.leave()
		<-g.slots
	}
}

// memo is one public read that costs the database one query per ttl, however
// many callers ask: anyone on the internet can call a method of this package as
// often as they like, and the pool has five connections that /rpc shares (the
// reason /healthz/db keeps its answer, see cachedProbe in cmd/server). Callers
// that arrive while the query runs share it, and an answer is reused for ttl. An
// error is shared by the callers that waited for it and never kept, so the next
// call asks again. A ttl of 0 keeps nothing: only the callers of one running
// query share it. A caller waits for the query no longer than its own context
// lasts, and the query goes on without it.
type memo[T any] struct {
	ttl  time.Duration
	now  func() time.Time
	gate *gate
	// timeout bounds load once the slot is held: queryTimeout, which a test shortens.
	timeout time.Duration
	// ended, when set, is told how each read ended, by the read and not by the
	// callers that waited for it, who may have left.
	ended func(v T, err error)

	flight singleflight.Group
	mu     sync.Mutex
	at     time.Time // when v was read; zero before the first read.
	v      T
}

func newMemo[T any](ttl time.Duration) *memo[T] {
	return &memo[T]{ttl: ttl, now: time.Now, timeout: queryTimeout}
}

// newGated is a memo whose query runs in a slot of g.
func newGated[T any](ttl time.Duration, g *gate) *memo[T] {
	m := newMemo[T](ttl)
	m.gate = g
	return m
}

// get returns the answer of load, read at most once per ttl. It waits for the
// read only while ctx lasts: a caller whose deadline passes or who hangs up gets
// ctx's error (rpc.Public maps it to DeadlineExceeded or Canceled) and the read
// goes on for the others, and is kept as any other when it ends.
func (m *memo[T]) get(ctx context.Context, load func(context.Context) (T, error)) (T, error) {
	var none T
	if v, ok := m.fresh(); ok {
		return v, nil
	}
	res := m.flight.DoChan("load", func() (any, error) { return m.read(ctx, load) })
	select {
	case r := <-res:
		if r.Err != nil {
			return none, r.Err
		}
		return r.Val.(T), nil
	case <-ctx.Done():
		return none, ctx.Err()
	}
}

// read is the query the callers of get share. DoChan runs it on a goroutine of
// its own, where nothing can recover a panic and the process would end, so a
// panic in load is returned as an error with its stack, and ends the read as any
// error does.
func (m *memo[T]) read(ctx context.Context, load func(context.Context) (T, error)) (_ any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("public read panicked: %v\n%s", p, debug.Stack())
			if m.ended != nil {
				var none T
				m.ended(none, err)
			}
		}
	}()
	// A caller that missed just as another's read finished comes here as a flight
	// of its own. It takes that answer, and does not read again.
	if v, ok := m.fresh(); ok {
		return v, nil
	}
	v, err := m.query(context.WithoutCancel(ctx), load)
	if m.ended != nil {
		m.ended(v, err)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// query runs load in a slot of the gate and keeps its answer. The wait for the
// slot ends with the gate's own wait, and the timeout of load starts when the slot
// is held: a read that waited at the end of a line has all of queryTimeout for its
// query, as the one that waited for nothing has.
func (m *memo[T]) query(ctx context.Context, load func(context.Context) (T, error)) (T, error) {
	var none T
	if err := m.gate.enter(ctx); err != nil {
		return none, err
	}
	defer m.gate.leave()
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	v, err := load(ctx)
	if err != nil {
		return none, err
	}
	if m.ttl > 0 {
		m.mu.Lock()
		m.at, m.v = m.now(), v
		m.mu.Unlock()
	}
	return v, nil
}

func (m *memo[T]) fresh() (v T, ok bool) {
	if m.ttl <= 0 {
		return v, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.v, !m.at.IsZero() && m.now().Sub(m.at) < m.ttl
}

// readAt is when the memo last read its answer: zero while it has read none, so
// before the first read is done, and always with a ttl of 0.
func (m *memo[T]) readAt() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.at
}

// keyed is a memo for each key of a read that takes a slug or an id, at most
// maxKeys of them. Only an answer that keep accepts stays in the table: a miss
// (no such page) is a key a caller made up, and a flood of them must not push the
// real ones out. When real answers still fill it, the ones past their ttl go, and
// then the oldest.
type keyed[T any] struct {
	ttl  time.Duration
	gate *gate
	now  func() time.Time
	keep func(T) bool

	mu    sync.Mutex
	memos map[string]*memo[T]
}

func newKeyed[T any](ttl time.Duration, g *gate, keep func(T) bool) *keyed[T] {
	return &keyed[T]{ttl: ttl, gate: g, now: time.Now, keep: keep, memos: map[string]*memo[T]{}}
}

// get returns the answer of load for key, read at most once per ttl.
func (k *keyed[T]) get(ctx context.Context, key string, load func(context.Context) (T, error)) (T, error) {
	k.mu.Lock()
	m, ok := k.memos[key]
	if !ok {
		k.makeRoom()
		m = newGated[T](k.ttl, k.gate)
		m.now = k.now
		// Whether an answer stays is decided once, when the read ends, and not by each
		// caller that waited for it: a caller that left on its own context must neither
		// drop the memo of a read that still runs nor leave one that found nothing
		// worth keeping.
		m.ended = func(v T, err error) {
			if err != nil || k.ttl <= 0 || !k.keep(v) {
				k.forget(key, m)
			}
		}
		k.memos[key] = m
	}
	k.mu.Unlock()
	return m.get(ctx, load)
}

// forget drops m from key, unless a newer memo has taken the place.
func (k *keyed[T]) forget(key string, m *memo[T]) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.memos[key] == m {
		delete(k.memos, key)
	}
}

// makeRoom frees a place when the table is full: the answers past their ttl, and
// if that is not enough the oldest. A memo that has read nothing yet is running
// its first read, and stays.
func (k *keyed[T]) makeRoom() {
	if len(k.memos) < maxKeys {
		return
	}
	var oldest string
	var oldestAt time.Time
	now := k.now()
	for key, m := range k.memos {
		at := m.readAt()
		switch {
		case at.IsZero():
		case now.Sub(at) >= k.ttl:
			delete(k.memos, key)
		case oldestAt.IsZero() || at.Before(oldestAt):
			oldest, oldestAt = key, at
		}
	}
	if len(k.memos) >= maxKeys && oldest != "" {
		delete(k.memos, oldest)
	}
}
