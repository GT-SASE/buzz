// ports: tests/integration/check-in.load.test.ts "a room scanning at once". A door
// that works for one person and falls over for thirty is not a door, so these fire
// a real burst of concurrent check-ins at the real database and assert correctness
// (one row each, the totals right) and throughput, which are in tension: the safest
// implementation queues everybody behind one row lock.
package event

import (
	"sync"
	"testing"
	"time"
)

const room = 30

// scanAll has each of the members check in with the code at the same moment and
// says how each did, and how long the whole burst took.
func (f *fixture) scanAll(members []string, code string) (errs []error, elapsed time.Duration) {
	errs = make([]error, len(members))
	var wg sync.WaitGroup
	start := time.Now()
	for i, who := range members {
		wg.Go(func() { _, errs[i] = checkIn(f.as(who), code) })
	}
	wg.Wait()
	return errs, time.Since(start)
}

func TestARoomOfThirtyScanningAtOnceIsAdmittedOnceEachWhateverLimitIsStored(t *testing.T) {
	f := setup(t)
	members := f.users(room)
	f.door(spec{id: "gbm", startsAt: clock.Add(time.Hour), points: 7, seats: 5})
	// The door opens two hours ahead of the start, so an event an hour out is open.

	errs, elapsed := f.scanAll(members, f.shown("gbm"))
	for i, err := range errs {
		// Every scan must succeed: no event has a limit and each member is
		// distinct, so there is no reason to turn anyone away.
		if err != nil {
			t.Errorf("%s: %v", members[i], err)
		}
	}
	if got := len(f.checkedIn("gbm")); got != room {
		t.Errorf("%d rows, want %d", got, room)
	}
	if got := f.count(`SELECT count(*) FROM buzz_points_ledger WHERE "eventId" = 'gbm' AND source = 'check_in' AND delta = 7`); got != room {
		t.Errorf("%d ledger rows, want %d", got, room)
	}

	// Throughput is recorded, not asserted tightly: the number is mostly the
	// machine, so it is logged (go test -v) and a regression into serial execution
	// shows as a multiple.
	t.Logf("%d scans in %v, %v each", room, elapsed, elapsed/room)
	if elapsed > 30*time.Second {
		t.Errorf("the room took %v", elapsed)
	}
}

func TestEveryScanOfABurstStampsTheEventsPoints(t *testing.T) {
	f := setup(t)
	members := f.users(room)
	f.door(spec{id: "late", startsAt: clock.Add(-time.Hour), points: 7})

	if errs, _ := f.scanAll(members, f.shown("late")); slicesHasError(errs) {
		t.Fatalf("a scan failed: %v", errs)
	}
	if got := f.count(`SELECT count(*) FROM buzz_event_check_in WHERE "eventId" = 'late'`); got != room {
		t.Errorf("%d rows, want %d", got, room)
	}
	if got := f.count(`SELECT count(*) FROM buzz_event_check_in WHERE "eventId" = 'late' AND "pointsEarned" <> 7`); got != 0 {
		t.Errorf("%d rows were stamped with another value", got)
	}
}

func slicesHasError(errs []error) bool {
	for _, err := range errs {
		if err != nil {
			return true
		}
	}
	return false
}
