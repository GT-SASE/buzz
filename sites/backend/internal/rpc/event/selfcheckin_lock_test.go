// What the door's row lock does and does not hold. An event with no seats is
// scanned under a shared lock, so a crowd is admitted side by side while an
// officer's write still waits for the scans in flight; an event with seats is
// scanned under an exclusive one, so the counter cannot be oversold.
package event

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// waitersAtLeast waits until n backends of the fixture's database are waiting on a
// lock, which is how a test knows a call has reached the lock it is held at.
func (f *fixture) waitersAtLeast(n int) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := f.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`)
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%d backends wait on a lock, want %d", got, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// hold opens a transaction that runs sql, and returns the function that ends it.
// A test that fails with the transaction open still ends it, so no call stays
// blocked behind it.
func (f *fixture) hold(sql string, args ...any) (release func(commit bool)) {
	f.t.Helper()
	tx, err := f.pool.Begin(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	var once sync.Once
	end := func(commit bool) {
		once.Do(func() {
			finish := tx.Rollback
			if commit {
				finish = tx.Commit
			}
			if err := finish(context.WithoutCancel(f.t.Context())); err != nil {
				f.t.Error(err)
			}
		})
	}
	f.t.Cleanup(func() { end(false) })
	if _, err := tx.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
	return end
}

// call is a request in flight: wait gives its answer, and finished says whether
// it has one.
type call[T any] struct {
	done chan struct{}
	res  T
	err  error
}

func inBackground[T any](do func() (T, error)) *call[T] {
	c := &call[T]{done: make(chan struct{})}
	go func() { defer close(c.done); c.res, c.err = do() }()
	return c
}

func (c *call[T]) wait() (T, error) { <-c.done; return c.res, c.err }

func (c *call[T]) finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// A scan holds the row FOR SHARE, so another scan finds it taken by a scan in
// flight and goes ahead. If scans took it exclusively this one would wait for the
// holder, and the burst would be a queue.
func TestScansOfAnEventWithNoSeatsDoNotWaitOnEachOther(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "free", startsAt: clock.Add(time.Hour), points: 7})
	code := f.shown("free")
	f.hold(`SELECT 1 FROM buzz_event WHERE id = 'free' FOR SHARE`)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	res, err := f.as("ada").CheckIn(ctx, req(&buzzv1.EventServiceCheckInRequest{Code: code}))
	if err != nil {
		t.Fatalf("a scan beside another scan in flight: %v", err)
	}
	if res.Msg.PointsEarned != 7 {
		t.Errorf("points = %d, want 7", res.Msg.PointsEarned)
	}
}

// An event with seats is the other half: its counter is read, tested and written,
// so a second scan waits for the first, and is admitted or refused on what the
// first left.
func TestScansOfAnEventWithSeatsWaitForEachOther(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "capped", startsAt: clock.Add(time.Hour), seats: 1})
	code := f.shown("capped")
	release := f.hold(`SELECT 1 FROM buzz_event WHERE id = 'capped' FOR SHARE`)

	scan := inBackground(func() (*buzzv1.EventServiceCheckInResponse, error) { return checkIn(f.as("ada"), code) })
	f.waitersAtLeast(1)
	time.Sleep(50 * time.Millisecond) // a wrongly admitted scan would be through by now
	if scan.finished() {
		t.Fatal("the scan did not wait for the holder of the row")
	}
	release(true)
	if _, err := scan.wait(); err != nil {
		t.Fatal(err)
	}
	if got := f.current("capped"); got != 1 {
		t.Errorf("counter = %d, want 1", got)
	}
}

// What the lock is for at an event with no seats: an officer who closes the door
// waits for the scans in flight, so a scan that read an open door cannot land
// after the close. Ada's scan is held at its insert by a row of the same key that
// a transaction has not decided, while the officer's close queues behind her.
func TestAnOfficersCloseOfTheDoorWaitsForAScanInFlight(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "free", startsAt: clock.Add(time.Hour)})
	code := f.shown("free")
	release := f.hold(`INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned") VALUES ('free', 'ada', 'code', 10)`)

	scan := inBackground(func() (*buzzv1.EventServiceCheckInResponse, error) { return checkIn(f.as("ada"), code) })
	f.waitersAtLeast(1) // ada holds the event row FOR SHARE and waits for the held key
	closing := inBackground(func() (*buzzv1.EventServiceSetCheckInEnabledResponse, error) {
		return setCheckIn(f.as("officer"), "free", false)
	})
	f.waitersAtLeast(2) // the close waits for ada's lock
	if closing.finished() || !f.doorOpen("free") {
		t.Fatal("the door closed while a scan was in flight")
	}

	release(false) // ada's insert goes ahead
	if _, err := scan.wait(); err != nil {
		t.Fatalf("the scan in flight: %v", err)
	}
	if _, err := closing.wait(); err != nil {
		t.Fatalf("the close: %v", err)
	}
	if f.doorOpen("free") {
		t.Error("the door is still open")
	}
	if got := f.checkedIn("free"); len(got) != 1 || got[0] != "ada" {
		t.Errorf("checked in = %v, want [ada]", got)
	}
}

// An officer who adds seats while scans wait for the row: they found the event
// without seats, and under the shared lock they would all read the same counter.
// Each starts again with the exclusive lock instead, one at a time, and answers
// by the counter the officer left.
func TestSeatsAddedWhileScansWaitForTheRowAreNotOversold(t *testing.T) {
	for _, c := range []struct {
		name     string
		current  int
		admitted int
	}{
		{"the seats are taken", 1, 0},
		{"one seat is left", 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setup(t)
			f.door(spec{id: "free", startsAt: clock.Add(time.Hour)})
			code := f.shown("free")
			release := f.hold(`UPDATE buzz_event SET "maxCheckIns" = 1, "currentCheckIns" = $1 WHERE id = 'free'`, c.current)

			scans := []*call[*buzzv1.EventServiceCheckInResponse]{
				inBackground(func() (*buzzv1.EventServiceCheckInResponse, error) { return checkIn(f.as("ada"), code) }),
				inBackground(func() (*buzzv1.EventServiceCheckInResponse, error) { return checkIn(f.as("bob"), code) }),
			}
			f.waitersAtLeast(2)
			release(true)
			var ok int
			for _, scan := range scans {
				_, err := scan.wait()
				if err == nil {
					ok++
				} else {
					rpctest.Refused(t, "a full event", err, connect.CodeInvalidArgument, "This event is full.")
				}
			}
			if ok != c.admitted {
				t.Errorf("%d scans admitted, want %d", ok, c.admitted)
			}
			if got := len(f.checkedIn("free")); got != c.admitted {
				t.Errorf("%d rows, want %d", got, c.admitted)
			}
			if got := f.current("free"); got != c.current+c.admitted {
				t.Errorf("counter = %d, want %d", got, c.current+c.admitted)
			}
		})
	}
}

// A rush larger than the seats: exactly the seats are admitted, and everyone else
// is told the event is full, with a row and a ledger entry for each seat and none
// for the rest.
func TestARushLargerThanTheSeatsAdmitsExactlyTheSeats(t *testing.T) {
	f := setup(t)
	const members, seats = 60, 25
	f.door(spec{id: "capped", startsAt: clock.Add(time.Hour), points: 7, seats: seats})

	errs, _ := f.scanAll(f.users(members), f.shown("capped"))
	var ok, full int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case connect.CodeOf(err) == connect.CodeInvalidArgument && err.Error() == "invalid_argument: This event is full.":
			full++
		default:
			t.Errorf("a scan failed with %v", err)
		}
	}
	if ok != seats || full != members-seats {
		t.Errorf("%d admitted and %d turned away, want %d and %d", ok, full, seats, members-seats)
	}
	if got := len(f.checkedIn("capped")); got != seats {
		t.Errorf("%d rows, want %d", got, seats)
	}
	if got := f.current("capped"); got != seats {
		t.Errorf("counter = %d, want %d", got, seats)
	}
	if got := f.count(`SELECT count(*) FROM buzz_points_ledger WHERE "eventId" = 'capped' AND source = 'check_in'`); got != seats {
		t.Errorf("%d ledger rows, want %d", got, seats)
	}
}

// The jittery phone of TestOneMembersPhoneFiringRepeatedlyCountsOneRow, at an
// event with seats: one row, one payment, one seat.
func TestOneMembersPhoneFiringRepeatedlyAtAnEventWithSeatsTakesOneSeat(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "capped", startsAt: clock.Add(time.Hour), points: 7, seats: 5})

	taps := make([]string, 8)
	for i := range taps {
		taps[i] = "ada"
	}
	errs, _ := f.scanAll(taps, f.shown("capped"))
	var ok int
	for _, err := range errs {
		if err == nil {
			ok++
		} else if connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Errorf("a tap failed with %v, not with a duplicate", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d of 8 taps succeeded, want 1", ok)
	}
	if got := f.checkedIn("capped"); len(got) != 1 {
		t.Errorf("checked in = %v", got)
	}
	if got := len(f.ledgerOf("ada")); got != 1 {
		t.Errorf("%d ledger rows, want 1", got)
	}
	if got := f.current("capped"); got != 1 {
		t.Errorf("counter = %d, want 1", got)
	}
}
