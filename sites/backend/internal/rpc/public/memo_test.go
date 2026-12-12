package public

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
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

// The read runs on its own deadline, not the caller's: a caller that hangs up
// while it runs does not fail the callers sharing it.
func TestMemoReadIsNotTheCallers(t *testing.T) {
	m, _ := newClockedMemo(0)
	ctx, cancel := context.WithCancel(t.Context())
	type seen struct {
		live bool
		left time.Duration
	}
	read := make(chan seen, 1)
	_, _ = m.get(ctx, func(ctx context.Context) (int, error) {
		cancel() // the caller hangs up while its read runs
		s := seen{live: ctx.Err() == nil}
		if d, ok := ctx.Deadline(); ok {
			s.left = time.Until(d)
		}
		read <- s
		return 1, nil
	})
	got := <-read
	if !got.live {
		t.Error("the read ended with its caller's context")
	}
	if got.left <= 0 || got.left > queryTimeout {
		t.Errorf("the read has %v left, want a deadline within %v", got.left, queryTimeout)
	}
}

// held is a read that waits for free, and counts the times it started. Its
// answer is v.
type held struct {
	v       int
	started chan struct{} // closed when the first read starts
	release chan struct{}
	reads   atomic.Int32
	once    sync.Once
}

func newHeld(t *testing.T, v int) *held {
	h := &held{v: v, started: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(h.free) // a test that fails leaves no read waiting
	return h
}

func (h *held) load(context.Context) (int, error) {
	if h.reads.Add(1) == 1 {
		close(h.started)
	}
	<-h.release
	return h.v, nil
}

func (h *held) free() { h.once.Do(func() { close(h.release) }) }

// answer is what a call returned.
type answer struct {
	v   int
	err error
}

// ask makes the call on a goroutine of its own, and answers on the channel.
func ask(ctx context.Context, get func(context.Context) (int, error)) <-chan answer {
	c := make(chan answer, 1)
	go func() {
		v, err := get(ctx)
		c <- answer{v, err}
	}()
	return c
}

// within is the answer of a call that must have come back by now: a read that
// waits for a caller who has no time for it never does, so it fails after a wait
// no machine takes to answer.
func within(t *testing.T, what string, c <-chan answer) answer {
	t.Helper()
	select {
	case a := <-c:
		return a
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: still waiting", what)
		return answer{}
	}
}

// A caller waits for a read no longer than it has time for: one whose deadline
// passes is answered with that, however long the read takes, and the read goes on
// for the callers still waiting. A call after it is served from the memo.
func TestMemoCallerLeavesWhenItsDeadlinePasses(t *testing.T) {
	m, _ := newClockedMemo(time.Hour)
	h := newHeld(t, 7)

	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	begun := time.Now()
	a := within(t, "the caller with a deadline of 50 ms", ask(short, func(ctx context.Context) (int, error) { return m.get(ctx, h.load) }))
	if !errors.Is(a.err, context.DeadlineExceeded) || rpc.Public(a.err).Code() != connect.CodeDeadlineExceeded {
		t.Fatalf("the caller whose deadline passed got %v, want DeadlineExceeded", a.err)
	}
	if took := time.Since(begun); took > 2*time.Second {
		t.Errorf("it left after %v, want about 50 ms", took)
	}

	<-h.started // the read goes on without it
	b := ask(t.Context(), func(ctx context.Context) (int, error) { return m.get(ctx, h.load) })
	h.free()
	if r := within(t, "the caller with no deadline", b); r.err != nil || r.v != 7 {
		t.Errorf("the caller with no deadline = %d, %v; want the answer of the read", r.v, r.err)
	}
	if got, err := m.get(t.Context(), h.load); err != nil || got != 7 {
		t.Errorf("a call inside the ttl = %d, %v; want the answer kept", got, err)
	}
	if n := h.reads.Load(); n != 1 {
		t.Errorf("%d reads, want 1 for the three callers", n)
	}
}

// The caller that started a read may be the one who hangs up, with nobody else
// waiting: its read still ends and is kept for the next call.
func TestMemoReadOfACallerThatHungUpIsKept(t *testing.T) {
	m, _ := newClockedMemo(time.Hour)
	h := newHeld(t, 7)
	ctx, cancel := context.WithCancel(t.Context())
	a := ask(ctx, func(ctx context.Context) (int, error) { return m.get(ctx, h.load) })
	<-h.started
	cancel()
	if r := within(t, "the caller that hung up", a); !errors.Is(r.err, context.Canceled) || rpc.Public(r.err).Code() != connect.CodeCanceled {
		t.Fatalf("the caller that hung up got %v, want Canceled", r.err)
	}
	h.free()
	eventually(t, "the read to be kept", func() bool { return !m.readAt().IsZero() })
	if got, err := m.get(t.Context(), h.load); err != nil || got != 7 || h.reads.Load() != 1 {
		t.Errorf("the next call = %d, %v after %d reads; want the answer kept", got, err, h.reads.Load())
	}
}

// The read runs where nothing can recover a panic in it, and a panic there ends
// the process: it comes back to the callers as an error, and is not kept.
func TestMemoPanicInTheReadIsAnErrorForItsCallers(t *testing.T) {
	m, _ := newClockedMemo(time.Hour)
	_, err := m.get(t.Context(), func(context.Context) (int, error) { panic("no such column") })
	if err == nil || !strings.Contains(err.Error(), "no such column") {
		t.Fatalf("err = %v, want the panic as an error", err)
	}
	if code := rpc.Public(err).Code(); code != connect.CodeInternal {
		t.Errorf("code = %v, want Internal", code)
	}
	if got, err := m.get(t.Context(), counter(new(atomic.Int32))); err != nil || got != 1 {
		t.Errorf("the call after it = %d, %v; want a read", got, err)
	}
}

// tableLen is how many memos a keyed memo holds.
func tableLen[T any](k *keyed[T]) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.memos)
}

// A read that panics ends like one that failed: its memo leaves the table, so
// keys that make a read panic cannot fill it past maxKeys (a memo with no answer
// is never evicted).
func TestKeyedMemoPanicInAReadLeavesNothingBehind(t *testing.T) {
	k, _ := newClockedKeyed(time.Hour, nil)
	for i := range maxKeys + 50 {
		_, err := k.get(t.Context(), fmt.Sprint("panics-", i), func(context.Context) (int, error) { panic("no such column") })
		if err == nil {
			t.Fatalf("key %d: a read that panicked answered", i)
		}
	}
	if n := tableLen(k); n != 0 {
		t.Errorf("%d memos after %d reads that panicked, want none", n, maxKeys+50)
	}
}

// The caller who started the read of a key may hang up while it runs. Its memo
// stays the key's, so the next caller for the key joins the read and the answer
// is kept: it is not a second read of the same key.
func TestKeyedMemoReadOfACallerThatHungUpIsJoinedAndKept(t *testing.T) {
	k, _ := newClockedKeyed(time.Hour, nil)
	h := newHeld(t, 7)
	get := func(ctx context.Context) (int, error) { return k.get(ctx, "page", h.load) }
	ctx, cancel := context.WithCancel(t.Context())
	a := ask(ctx, get)
	<-h.started
	cancel()
	if r := within(t, "the caller that hung up", a); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("the caller that hung up got %v, want Canceled", r.err)
	}
	second := ask(t.Context(), get)
	h.free()
	if r := within(t, "the second caller", second); r.err != nil || r.v != 7 {
		t.Errorf("the second caller = %d, %v; want the answer of the one read", r.v, r.err)
	}
	if got, err := get(t.Context()); err != nil || got != 7 {
		t.Errorf("a call inside the ttl = %d, %v; want the answer kept", got, err)
	}
	if n := h.reads.Load(); n != 1 {
		t.Errorf("%d reads of the key, want 1", n)
	}
	if n := tableLen(k); n != 1 {
		t.Errorf("%d memos, want the one of the key", n)
	}
}

// A read that finds nothing worth keeping leaves no memo behind, though the only
// caller that waited for it hung up: the read still ends, and a flood of made-up
// keys from callers that hang up must not fill the table.
func TestKeyedMemoReadOfACallerThatHungUpLeavesNothingWhenItFindsNothing(t *testing.T) {
	k, _ := newClockedKeyed(time.Hour, nil)
	h := newHeld(t, 0) // a miss
	ctx, cancel := context.WithCancel(t.Context())
	a := ask(ctx, func(ctx context.Context) (int, error) { return k.get(ctx, "made-up", h.load) })
	<-h.started
	cancel()
	within(t, "the caller that hung up", a)
	h.free()
	eventually(t, "the miss to leave the table", func() bool { return tableLen(k) == 0 })
}

// found is what the keyed tests read: 0 is a miss, anything else a real answer.
func found0(v int) bool { return v != 0 }

// A table whose clock the test moves, so the order of the reads is known.
func newClockedKeyed(ttl time.Duration, g *gate) (*keyed[int], *clock) {
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	k := newKeyed(ttl, g, found0)
	k.now = c.now
	return k, c
}

// Each key has a memo of its own: an answer kept for one slug is not another's.
func TestKeyedMemoKeepsEachKey(t *testing.T) {
	k, _ := newClockedKeyed(time.Hour, nil)
	var reads atomic.Int32
	for _, key := range []string{"a", "b", "a", "b"} {
		if _, err := k.get(t.Context(), key, counter(&reads)); err != nil {
			t.Fatal(err)
		}
	}
	if reads.Load() != 2 {
		t.Errorf("%d reads for two keys asked twice, want 2", reads.Load())
	}
}

// What is kept never passes maxKeys, however many real keys are asked: when the
// table is full the oldest answer goes, and an answer past its ttl goes before
// that.
func TestKeyedMemoHoldsNoMoreThanMaxKeysAndDropsTheOldestFirst(t *testing.T) {
	k, c := newClockedKeyed(time.Hour, nil)
	var reads atomic.Int32
	read := func(key string) {
		t.Helper()
		if _, err := k.get(t.Context(), key, counter(&reads)); err != nil {
			t.Fatal(err)
		}
		c.advance(time.Second)
	}
	for i := range maxKeys + 10 {
		read(fmt.Sprint("key", i))
		if n := len(k.memos); n > maxKeys {
			t.Fatalf("%d memos after %d keys, want at most %d", n, i+1, maxKeys)
		}
	}
	before := reads.Load()
	read(fmt.Sprint("key", maxKeys+9)) // the newest is still there
	if reads.Load() != before {
		t.Error("the newest answer was dropped")
	}
	read("key0") // the oldest is not
	if reads.Load() != before+1 {
		t.Error("the oldest answer was kept")
	}
}

// A full table drops the answers past their ttl before it drops one still good,
// even an older one than any of the good ones.
func TestKeyedMemoDropsAnswersPastTheirTTLBeforeTheOldestGoodOne(t *testing.T) {
	k, c := newClockedKeyed(time.Hour, nil)
	var reads atomic.Int32
	read := func(key string) {
		t.Helper()
		if _, err := k.get(t.Context(), key, counter(&reads)); err != nil {
			t.Fatal(err)
		}
		c.advance(time.Second)
	}
	for i := range maxKeys / 2 {
		read(fmt.Sprint("old", i))
	}
	c.advance(2 * time.Hour)
	for i := range maxKeys / 2 {
		read(fmt.Sprint("good", i))
	}
	if n := len(k.memos); n != maxKeys {
		t.Fatalf("%d memos, want the table full", n)
	}
	read("one-more")
	if n := len(k.memos); n != maxKeys/2+1 {
		t.Errorf("%d memos, want the expired half gone and the good half and the new one kept", n)
	}
	for i := range maxKeys / 2 {
		if _, ok := k.memos[fmt.Sprint("good", i)]; !ok {
			t.Fatalf("good%d was dropped while expired answers could go", i)
		}
	}
}

// A miss is a key a caller made up: it is not kept, so a thousand of them leave a
// real answer where it was, and neither is an error.
func TestKeyedMemoDoesNotKeepAMissOrAnError(t *testing.T) {
	k, _ := newClockedKeyed(time.Hour, nil)
	var realReads atomic.Int32
	if got, err := k.get(t.Context(), "real", counter(&realReads)); err != nil || got != 1 {
		t.Fatalf("real = %d, %v", got, err)
	}
	for i := range 1000 {
		got, err := k.get(t.Context(), fmt.Sprint("made-up-", i), func(context.Context) (int, error) { return 0, nil })
		if err != nil || got != 0 {
			t.Fatalf("a miss = %d, %v", got, err)
		}
	}
	down := errors.New("connection refused")
	if _, err := k.get(t.Context(), "failing", func(context.Context) (int, error) { return 0, down }); !errors.Is(err, down) {
		t.Fatalf("err = %v, want the read's own", err)
	}
	if n := len(k.memos); n != 1 {
		t.Errorf("%d memos after 1000 misses and an error, want only the real one", n)
	}
	if got, err := k.get(t.Context(), "real", counter(&realReads)); err != nil || got != 1 || realReads.Load() != 1 {
		t.Errorf("real again = %d, %v after %d reads, want the answer kept", got, err, realReads.Load())
	}
}

// However many reads ask at once, no more than a waiting gate's slots run, and
// one that waits for a slot past its deadline is refused as busy and does not run.
func TestGateBoundsHowManyReadsRunAtOnce(t *testing.T) {
	const slots = 2
	g := newGate(slots, queryTimeout, 0)
	var running, peak atomic.Int32
	release := make(chan struct{})
	load := func(context.Context) (int, error) {
		n := running.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		<-release
		running.Add(-1)
		return 1, nil
	}
	var wg sync.WaitGroup
	for range 3 * slots {
		m := newGated[int](0, g)
		wg.Go(func() { _, _ = m.get(t.Context(), load) })
	}
	deadline := time.Now().Add(5 * time.Second)
	for running.Load() < slots && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // the rest are queued by now
	if got := running.Load(); got != slots {
		t.Errorf("%d reads running with %d slots", got, slots)
	}

	// Every slot is taken: a read with a deadline of its own is refused.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	rpctest.Refused(t, "enter with no slot free", g.enter(ctx), connect.CodeResourceExhausted, "Too many requests. Try again shortly.")

	close(release)
	wg.Wait()
	if peak.Load() > slots {
		t.Errorf("peak of %d reads at once, want at most %d", peak.Load(), slots)
	}
}

// The timeout of a query starts when the read holds its slot. A read that waited
// at the end of a line, most of the gate's wait, has all of it for its query, as
// one that found a slot free has, and does not have what the wait left: the three
// queries of the board were left with a few hundred milliseconds that way.
func TestAMemoReadHasItsWholeQueryTimeoutAfterWaitingForItsSlot(t *testing.T) {
	const (
		timeout = 2 * time.Second
		waited  = 500 * time.Millisecond
	)
	g := newGate(1, time.Minute, 4) // a line, so that the test can see the read in it
	if err := g.enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	m := newGated[int](0, g)
	m.timeout = timeout
	left := make(chan time.Duration, 1)
	go func() {
		_, _ = m.get(t.Context(), func(ctx context.Context) (int, error) {
			d, ok := ctx.Deadline()
			if !ok {
				t.Error("the query has no deadline")
			}
			left <- time.Until(d)
			return 1, nil
		})
	}()
	eventually(t, "the read to wait for its slot", func() bool { return len(g.line) == 1 })
	time.Sleep(waited) // the wait the read has already spent when the slot is freed
	g.leave()

	// With the timeout started before the wait, no more than timeout - waited is left.
	select {
	case got := <-left:
		if got < timeout-waited/2 {
			t.Errorf("the query has %v left after a wait of %v, want about the whole %v", got, waited, timeout)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read never reached its query after the slot was freed")
	}
}

// eventually polls until ok, and fails the test when it does not come true.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// A read that finds every slot taken waits for one in a line of a few places, and
// a read that finds the line full is refused at once, however many come: a flood
// of keys parks a few reads and answers the rest with nothing waiting behind
// them. The reads in the line are answered when the slots come free.
func TestAKeyedReadFindingTheLineFullIsRefusedAtOnce(t *testing.T) {
	g := newGate(keyedSlots, time.Minute, keyedLine)
	k, _ := newClockedKeyed(time.Hour, g)
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	var running atomic.Int32
	hold := func(context.Context) (int, error) {
		running.Add(1)
		<-release
		return 1, nil
	}
	answers := make(chan error, keyedSlots+keyedLine)
	ask := func(key string) {
		go func() {
			_, err := k.get(t.Context(), key, hold)
			answers <- err
		}()
	}
	for i := range keyedSlots {
		ask(fmt.Sprint("holder", i))
	}
	eventually(t, "the slots to be taken", func() bool { return int(running.Load()) == keyedSlots })
	for i := range keyedLine {
		ask(fmt.Sprint("waiter", i))
	}
	eventually(t, "the line to fill", func() bool { return len(g.line) == keyedLine })

	begun := time.Now()
	for i := range 1000 {
		_, err := k.get(t.Context(), fmt.Sprint("flood", i), func(context.Context) (int, error) {
			t.Error("a read ran with every slot taken and the line full")
			return 0, nil
		})
		rpctest.Refused(t, "a keyed read with the slots taken and the line full", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	}
	if took := time.Since(begun); took > time.Second {
		t.Errorf("1000 refused reads took %v, want them answered at once", took)
	}
	if n := len(k.memos); n != keyedSlots+keyedLine {
		t.Errorf("%d memos with the gate full, want only those of the reads that hold a slot or a place: a refused read leaves nothing", n)
	}
	if n := len(answers); n != 0 {
		t.Fatalf("%d of the reads that hold a slot or a place were answered before the slots came free", n)
	}

	free()
	for range keyedSlots + keyedLine {
		if err := <-answers; err != nil {
			t.Errorf("a read in the line = %v, want it answered once a slot came free", err)
		}
	}
	if got, err := k.get(t.Context(), "after", counter(new(atomic.Int32))); err != nil || got != 1 {
		t.Errorf("after the slots were freed = %d, %v; want an answer", got, err)
	}
}

// A read that waits takes the slot that comes free, and gives up when none does
// within the gate's wait.
func TestAKeyedReadWaitsForASlotAndGivesUpAfterTheWait(t *testing.T) {
	g := newGate(1, time.Minute, 1)
	if err := g.enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() { waiting <- g.enter(t.Context()) }()
	eventually(t, "a read to wait", func() bool { return len(g.line) == 1 })
	g.leave()
	if err := <-waiting; err != nil {
		t.Errorf("a read that waited while a slot came free = %v, want the slot", err)
	}

	const wait = 40 * time.Millisecond
	g = newGate(1, wait, 1)
	if err := g.enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	begun := time.Now()
	err := g.enter(t.Context())
	rpctest.Refused(t, "a read that waited and no slot came free", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if took := time.Since(begun); took < wait || took > 2*time.Second {
		t.Errorf("the read gave up after %v, want about %v", took, wait)
	}
	if n := len(g.line); n != 0 {
		t.Errorf("%d places of the line taken by a read that gave up, want it freed", n)
	}
}
