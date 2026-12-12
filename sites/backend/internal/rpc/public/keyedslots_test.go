package public

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// holder is the query of a read that stays in it until the test lets the reads
// go, and counts how many are in their query at once.
type holder struct {
	release       chan struct{}
	once          sync.Once
	running, peak atomic.Int32
}

func newHolder(t *testing.T) *holder {
	h := &holder{release: make(chan struct{})}
	t.Cleanup(h.free)
	return h
}

func (h *holder) free() { h.once.Do(func() { close(h.release) }) }

func holding[T any](h *holder) func(context.Context) (T, error) {
	return func(ctx context.Context) (T, error) {
		n := h.running.Add(1)
		for p := h.peak.Load(); n > p && !h.peak.CompareAndSwap(p, n); p = h.peak.Load() {
		}
		defer h.running.Add(-1)
		var none T
		select {
		case <-h.release:
			return none, nil
		case <-ctx.Done():
			return none, ctx.Err()
		}
	}
}

// Two visitors open two pages that nobody has read lately, at the same moment:
// both get theirs. One of them used to be refused, "Too many requests. Try again
// shortly.", because every keyed read shared one slot.
func TestTwoColdKeysAskedAtOnceAreBothAnswered(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	answers := make(chan error, 2)
	go func() {
		_, err := s.page.get(t.Context(), "about-us", holding[found[buzz.PublicPageRow]](h))
		answers <- err
	}()
	go func() {
		_, err := s.event.get(t.Context(), "spring-mixer", holding[found[buzz.PublicEventRow]](h))
		answers <- err
	}()
	// Both in their query at once, or one was refused and answered already.
	for end := time.Now().Add(5 * time.Second); h.running.Load() < 2 && len(answers) == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	h.free()
	for range 2 {
		if err := <-answers; err != nil {
			t.Errorf("a cold key asked with another at once = %v, want it answered", err)
		}
	}
	if got := h.peak.Load(); got != 2 {
		t.Errorf("%d reads in their query at once, want the two keys read side by side", got)
	}
}

// A burst of more cold keys than there are keyed slots is answered too: the
// extra one waits for a slot to come free.
func TestABurstOfColdKeysPastTheSlotsIsAnswered(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	const keys = keyedSlots + 1
	answers := make(chan error, keys)
	ask := func(i int) {
		go func() {
			_, err := s.page.get(t.Context(), fmt.Sprint("page-", i), holding[found[buzz.PublicPageRow]](h))
			answers <- err
		}()
	}
	for i := range keyedSlots {
		ask(i)
	}
	eventually(t, "the slots to be taken", func() bool { return int(h.running.Load()) == keyedSlots })
	ask(keyedSlots)
	// The extra key waits for a slot, so nothing is answered while they are taken.
	select {
	case err := <-answers:
		t.Fatalf("a cold key in a burst of %d = %v with every slot taken, want it to wait for one", keys, err)
	case <-time.After(20 * time.Millisecond):
	}
	h.free()
	for range keys {
		if err := <-answers; err != nil {
			t.Errorf("a cold key in a burst of %d = %v, want it answered", keys, err)
		}
	}
}

// A flood of made-up keys, with every keyed slot taken, never holds up a fixed
// read: the banner is read and answered at once, and the reads of the flood that
// get no place in the line are refused without a query.
func TestAFloodOfKeyedReadsDoesNotHoldUpAFixedRead(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	for i := range keyedSlots {
		go func() {
			_, _ = s.event.get(t.Context(), fmt.Sprint("holder", i), holding[found[buzz.PublicEventRow]](h))
		}()
	}
	eventually(t, "the keyed slots to be taken", func() bool { return int(h.running.Load()) == keyedSlots })

	const flood = 1000
	var wg sync.WaitGroup
	var answered atomic.Int32
	for i := range flood {
		wg.Go(func() {
			_, err := s.event.get(t.Context(), fmt.Sprint("key", i), func(context.Context) (found[buzz.PublicEventRow], error) {
				t.Error("a keyed read ran with every keyed slot taken")
				return found[buzz.PublicEventRow]{}, nil
			})
			if err == nil {
				answered.Add(1)
			}
		})
	}
	begun := time.Now()
	got, err := s.board.get(t.Context(), func(context.Context) (board, error) { return board{published: true}, nil })
	if err != nil || !got.published {
		t.Errorf("a fixed read in the flood = %v, %v; want it answered", got, err)
	}
	if took := time.Since(begun); took > keyedWait {
		t.Errorf("the fixed read took %v, longer than a keyed read waits", took)
	}
	wg.Wait()
	if n := answered.Load(); n != 0 {
		t.Errorf("%d reads of the flood were answered with every keyed slot taken", n)
	}
}

// However many reads ask, fixed and keyed, the package has no more queries in
// flight than it has slots, and that leaves /rpc a share of the pool.
func TestThePackageHoldsFewConnectionsAndLeavesTheRestOfThePoolToRPC(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	var wg sync.WaitGroup
	// The keyed reads of three methods, each of many keys, and every fixed read.
	for i := range 20 {
		key := fmt.Sprint("key-", i)
		wg.Go(func() { _, _ = s.page.get(t.Context(), key, holding[found[buzz.PublicPageRow]](h)) })
		wg.Go(func() { _, _ = s.redirect.get(t.Context(), key, holding[string](h)) })
		wg.Go(func() { _, _ = s.event.get(t.Context(), key, holding[found[buzz.PublicEventRow]](h)) })
	}
	wg.Go(func() { _, _ = s.announcement.get(t.Context(), holding[found[buzz.GetAnnouncementRow]](h)) })
	wg.Go(func() { _, _ = s.pageList.get(t.Context(), holding[[]buzz.PublicPageListRow](h)) })
	wg.Go(func() { _, _ = s.calendar.get(t.Context(), holding[calendar](h)) })
	wg.Go(func() { _, _ = s.cycles.get(t.Context(), holding[[]buzz.PublicRecentCommitteeCyclesRow](h)) })
	wg.Go(func() { _, _ = s.board.get(t.Context(), holding[board](h)) })
	// The lookups of the routes that take an id, and SeatedNow's read of the board,
	// of many ids.
	for i := range 20 {
		wg.Go(func() {
			_ = s.Lookup(t.Context(), func(ctx context.Context) error { _, err := holding[bool](h)(ctx); return err })
		})
		wg.Go(func() { _, _ = s.recent.get(t.Context(), fmt.Sprint("id-", i), holding[bool](h)) })
	}

	const budget = fixedSlots + keyedSlots
	eventually(t, "every slot to be taken", func() bool { return int(h.running.Load()) == budget })
	time.Sleep(100 * time.Millisecond) // a read past the budget would have started by now
	if got := h.running.Load(); got != budget {
		t.Errorf("%d queries in flight, want %d: a slot for the fixed reads and %d for the keyed", got, budget, keyedSlots)
	}
	h.free()
	wg.Wait()
	if got := h.peak.Load(); got != budget {
		t.Errorf("peak of %d queries in flight, want at most %d", got, budget)
	}

	// Connect does not dial, so the pool's size can be read without a server.
	pool, err := db.Connect(t.Context(), "postgres://u:p@localhost:1/buzz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	const rpcKeeps = 2
	if left := int(pool.Config().MaxConns) - budget; left < rpcKeeps {
		t.Errorf("the pool of %d has %d left for /rpc with the package holding %d, want at least %d", pool.Config().MaxConns, left, budget, rpcKeeps)
	}
}

// The lookups of the routes that take an id (images, an event's calendar file)
// wait for a place in a line of lookupLine, and a lookup that finds the line full
// is refused at once (IsBusy) without running: a flood of ids parks a few reads
// and answers the rest with nothing waiting behind them. The line holds a page's
// worth of images, which the keyed reads' line of four would not, and only
// lookupSlots of them run at a time.
func TestLookupsWaitInALineAndAreRefusedPastIt(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	var ran atomic.Int32
	read := func(ctx context.Context) error {
		ran.Add(1)
		_, err := holding[bool](h)(ctx)
		return err
	}
	var wg sync.WaitGroup
	for range lookupSlots {
		wg.Go(func() { _ = s.Lookup(t.Context(), read) })
	}
	eventually(t, "the lookup slots to be taken", func() bool { return int(h.running.Load()) == lookupSlots })
	for range lookupLine {
		wg.Go(func() { _ = s.Lookup(t.Context(), read) })
	}
	eventually(t, "the line to fill", func() bool { return len(s.lookups.line) == lookupLine })

	begun := time.Now()
	err := s.Lookup(t.Context(), func(context.Context) error {
		t.Error("a read ran with every slot taken and the line full")
		return nil
	})
	if !IsBusy(err) || time.Since(begun) > lookupWait/2 {
		t.Errorf("a read past the line = %v after %v, want it refused at once", err, time.Since(begun))
	}
	if got := ran.Load(); int(got) != lookupSlots {
		t.Errorf("%d reads ran with every slot taken, want %d", got, lookupSlots)
	}

	h.free()
	wg.Wait()
	if got := ran.Load(); int(got) != lookupSlots+lookupLine {
		t.Errorf("%d reads ran once the slots came free, want the %d that held a place", got, lookupSlots+lookupLine)
	}
}

// The photos of a whole new board are asked for at once, and each asks the seats
// again for its own id while the shared answer is old (SeatedNow). A board has a
// dozen seats and a read of it is slow enough to hold a slot, so a dozen ids wait
// in the line of the lookups and are all answered, where the keyed reads' line of
// four refused the ones past the first six.
func TestSeatedNowOfAWholeBoardWaitsInTheLookupLine(t *testing.T) {
	s := New(nil, time.Hour)
	h := newHolder(t)
	const ids = 12
	var wg sync.WaitGroup
	answers := make(chan error, ids)
	for i := range ids {
		wg.Go(func() {
			_, err := s.recent.get(t.Context(), fmt.Sprint("officer-", i), holding[bool](h))
			answers <- err
		})
	}
	eventually(t, "the first read to run and the rest to wait", func() bool {
		return int(h.running.Load()) == lookupSlots && len(s.lookups.line) == ids-lookupSlots
	})
	h.free()
	wg.Wait()
	for range ids {
		if err := <-answers; err != nil {
			t.Errorf("the read of one of %d seats asked for at once = %v, want it answered", ids, err)
		}
	}
}

// A lookup that is refused at the keyed slots gives back the place it took in the
// lookups first. Were it kept, the one place would be lost to the first refusal
// and every lookup after it would wait in the line to be refused, for good.
func TestALookupRefusedAtTheKeyedSlotsGivesBackItsPlace(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	var wg sync.WaitGroup
	// Memo reads hold both keyed slots, and more wait behind them.
	for i := range keyedSlots + keyedLine {
		wg.Go(func() { _, _ = s.page.get(t.Context(), fmt.Sprint("held-", i), holding[found[buzz.PublicPageRow]](h)) })
		if i == keyedSlots-1 {
			eventually(t, "the keyed slots to be taken", func() bool { return int(h.running.Load()) == keyedSlots })
		}
	}
	err := s.Lookup(t.Context(), func(context.Context) error {
		t.Error("a lookup ran with every keyed slot taken")
		return nil
	})
	if !IsBusy(err) {
		t.Errorf("a lookup with every keyed slot taken = %v, want it refused", err)
	}
	if n := len(s.lookups.slots); n != 0 {
		t.Errorf("%d places of the lookups still taken after the refusal, want none", n)
	}

	h.free()
	wg.Wait()
	var ran bool
	if err := s.Lookup(t.Context(), func(context.Context) error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("a lookup once the keyed slots are free = %v (ran %v), want it to run", err, ran)
	}
}

// A line of lookups, however long, leaves a keyed slot to the memo reads: a cold
// page and a cold event asked for while the line is full are answered at once,
// where they used to wait for a slot behind the lookups, in a queue the lookups
// kept full, and were refused after keyedWait.
func TestColdKeyedReadsAreAnsweredWhileTheLookupLineIsFull(t *testing.T) {
	s := New(nil, 0)
	h := newHolder(t)
	var wg sync.WaitGroup
	for range lookupSlots + lookupLine {
		wg.Go(func() {
			_ = s.Lookup(t.Context(), func(ctx context.Context) error { _, err := holding[bool](h)(ctx); return err })
		})
	}
	eventually(t, "the lookup slots to be taken", func() bool { return int(h.running.Load()) == lookupSlots })
	eventually(t, "the line to fill", func() bool { return len(s.lookups.line) == lookupLine })

	answers := make(chan error, 2)
	begun := time.Now()
	go func() {
		_, err := s.page.get(t.Context(), "cold-page", func(context.Context) (found[buzz.PublicPageRow], error) {
			return found[buzz.PublicPageRow]{ok: true}, nil
		})
		answers <- err
	}()
	go func() {
		_, err := s.event.get(t.Context(), "cold-event", func(context.Context) (found[buzz.PublicEventRow], error) {
			return found[buzz.PublicEventRow]{ok: true}, nil
		})
		answers <- err
	}()
	for range 2 {
		if err := <-answers; err != nil {
			t.Errorf("a cold read with the lookup line full = %v, want it answered", err)
		}
	}
	if took := time.Since(begun); took > keyedWait {
		t.Errorf("the cold reads took %v, longer than a keyed read waits for a slot", took)
	}
	h.free()
	wg.Wait()
}

// SeatedNow keeps a "no" for a moment, so the same id asked for again and again
// is one read of the board, and does not keep a "yes": a seat just given is read
// as it is each time, as the photo route has always had it.
func TestSeatedNowKeepsANoAndNotAYes(t *testing.T) {
	s := New(nil, time.Hour)
	var reads atomic.Int32
	read := func(seated bool) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) {
			reads.Add(1)
			return seated, nil
		}
	}
	for range 3 {
		if got, err := s.recent.get(t.Context(), "former", read(false)); err != nil || got {
			t.Fatalf("a member with no seat = %v, %v", got, err)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Errorf("a no asked for three times was read %d times, want once", got)
	}
	for range 3 {
		if got, err := s.recent.get(t.Context(), "chair", read(true)); err != nil || !got {
			t.Fatalf("a member with a seat = %v, %v", got, err)
		}
	}
	if got := reads.Load(); got != 4 {
		t.Errorf("a yes asked for three times was read %d times, want each time (3 more than the no)", got-1)
	}
}

// routeBudget is the time a request to the image routes and the calendar file has:
// imageTimeout and eventICSTimeout in cmd/server, which a test there holds to it.
const routeBudget = 10 * time.Second

// The shared read of the board is the first step of a board photo, and the request
// has the rest of its budget to ask the seats again for its own id when that read
// fails (SeatedNow) and then to read the photo. The read can take its wait for the
// fixed slot and then its query timeout, so the wait is what keeps that room: with
// the wait of queryTimeout it was, and the one read could take the whole request.
// What the Service was built with is read, not the constants.
func TestTheSharedBoardReadLeavesTheRequestRoomToAskAgain(t *testing.T) {
	s := New(nil, 0)
	// Every read of a fixed answer shares the one gate.
	for name, g := range map[string]*gate{
		"announcement": s.announcement.gate, "pageList": s.pageList.gate, "calendar": s.calendar.gate, "cycles": s.cycles.gate,
	} {
		if g != s.board.gate {
			t.Errorf("the %s is not read at the gate of the board", name)
		}
	}
	shared := s.board.gate.wait + s.board.timeout
	// The seats asked again for the id, and the row read after: the board is three
	// queries and the row one, each well inside a second when the slots are free.
	const room = 2 * time.Second
	if left := routeBudget - shared; left < room {
		t.Errorf("the shared board read takes up to %v (a wait of %v and a query of %v) of the %v of a request, leaving %v, want at least %v to ask the seats again",
			shared, s.board.gate.wait, s.board.timeout, routeBudget, left, room)
	}
}
