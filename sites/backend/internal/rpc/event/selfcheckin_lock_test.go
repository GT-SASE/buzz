// What the door's row lock does and does not hold. A scan takes it shared, so a
// crowd is admitted side by side while an officer's write still waits for the
// scans in flight.
package event

import (
	"context"
	"sync"
	"testing"
	"time"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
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
// holder, and the burst would be a queue. A stored seat limit changes nothing.
func TestScansOfAnEventDoNotWaitOnEachOther(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "free", startsAt: clock.Add(time.Hour), points: 7, seats: 1})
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

// What the lock is for: an officer who closes the door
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
