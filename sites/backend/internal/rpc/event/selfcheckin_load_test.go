// ports: tests/integration/check-in.load.test.ts "a room scanning at once". A door
// that works for one person and falls over for thirty is not a door, so these fire
// a real burst of concurrent check-ins at the real database and assert correctness
// (one row each, the totals right) and throughput, which are in tension: the safest
// implementation queues everybody behind one row lock.
package event

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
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

func TestARoomOfThirtyScanningAtOnceIsAdmittedOnceEachOnAnEventWithNoLimit(t *testing.T) {
	f := setup(t)
	members := f.users(room)
	f.door(spec{id: "uncapped", startsAt: clock.Add(time.Hour), points: 7})
	// The door opens two hours ahead of the start, so an event an hour out is open.

	errs, elapsed := f.scanAll(members, f.shown("uncapped"))
	for i, err := range errs {
		// Every scan must succeed: the event has no limit and each member is
		// distinct, so there is no reason to turn anyone away.
		if err != nil {
			t.Errorf("%s: %v", members[i], err)
		}
	}
	if got := len(f.checkedIn("uncapped")); got != room {
		t.Errorf("%d rows, want %d", got, room)
	}
	// The counter is deliberately not kept on an event with no limit: a shared
	// counter would bring back the queue this path removes.
	if got := f.current("uncapped"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
	}
	if got := f.count(`SELECT count(*) FROM buzz_points_ledger WHERE "eventId" = 'uncapped' AND source = 'check_in' AND delta = 7`); got != room {
		t.Errorf("%d ledger rows, want %d", got, room)
	}

	// Throughput is recorded, not asserted tightly: the number is mostly the
	// machine. It is written to the file BENCH_JSON names, and only then, like the
	// TypeScript's, so a regression into serial execution shows as a multiple.
	t.Logf("%d scans in %v, %v each", room, elapsed, elapsed/room)
	if path := os.Getenv("BENCH_JSON"); path != "" {
		out, err := json.MarshalIndent(map[string]any{"room": room, "elapsedMs": elapsed.Milliseconds(), "perScanMs": float64(elapsed.Microseconds()) / 1000 / room}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed > 30*time.Second {
		t.Errorf("the room took %v", elapsed)
	}
}

func TestARushNeverOversellsACappedEvent(t *testing.T) {
	f := setup(t)
	members := f.users(room)
	const seats = 5
	f.door(spec{id: "capped", startsAt: clock.Add(time.Hour), seats: seats})

	errs, _ := f.scanAll(members, f.shown("capped"))
	var ok int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case connect.CodeOf(err) != connect.CodeInvalidArgument:
			t.Errorf("a scan failed with %v, not with a full event", err)
		}
	}
	if ok != seats {
		t.Errorf("%d scans succeeded, want %d", ok, seats)
	}
	if got := len(f.checkedIn("capped")); got != seats {
		t.Errorf("%d rows, want %d", got, seats)
	}
	if got := f.current("capped"); got != seats {
		t.Errorf("counter = %d, want %d", got, seats)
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

// A jittery scanner fires the same code several times before the first response
// lands: one row, one payment.
func TestOneMembersPhoneFiringRepeatedlyCountsOneRow(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "uncapped", startsAt: clock.Add(time.Hour), points: 7})
	member := "ada"

	errs, _ := f.scanAll([]string{member, member, member, member, member, member, member, member}, f.shown("uncapped"))
	var ok int
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("%d of 8 taps succeeded, want 1: %v", ok, errs)
	}
	if got := f.checkedIn("uncapped"); len(got) != 1 {
		t.Errorf("checked in = %v", got)
	}
	if got := len(f.ledgerOf(member)); got != 1 {
		t.Errorf("%d ledger rows, want 1", got)
	}
	if got := f.current("uncapped"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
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
