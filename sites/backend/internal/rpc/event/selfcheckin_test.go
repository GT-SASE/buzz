// ports: tests/integration/check-in.integration.test.ts (the points snapshot,
// double check-in, the 24 hour window, a closed door, capacity, the capacity
// counter, the code itself), the "rotating check-in codes through the router"
// cases of tests/integration/events-v2b.integration.test.ts, the scan cases of
// audit-log.integration.test.ts and points-rules.integration.test.ts, and
// tests/api/event-router.test.ts "normalizeCode (through event.checkIn)".
package event

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func checkIn(c buzzv1connect.EventServiceClient, code string) (*buzzv1.EventServiceCheckInResponse, error) {
	res, err := c.CheckIn(context.Background(), req(&buzzv1.EventServiceCheckInRequest{Code: code}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// keyOf is a stored key of the eight characters of the alphabet that a code needs,
// made from an event's id.
func keyOf(id string) string { return strings.ToUpper((id + "22222222")[:8]) }

// door inserts an event whose door can be scanned: its key is keyOf(id) unless the
// spec gives one. It returns the id.
func (f *fixture) door(s spec) string {
	f.t.Helper()
	if s.key == "" {
		s.key = keyOf(s.id)
	}
	return f.event(s)
}

// shown is the code the projector shows for the event now, by the fixture's clock.
func (f *fixture) shown(id string) string {
	f.t.Helper()
	return live(f.t, id, f.storedKey(id), f.svc.clock())
}

func (f *fixture) at(t time.Time) { f.svc.clock = func() time.Time { return t } }

func mustCheckIn(t *testing.T, c buzzv1connect.EventServiceClient, code string) *buzzv1.EventServiceCheckInResponse {
	t.Helper()
	res, err := checkIn(c, code)
	if err != nil {
		t.Fatalf("check in with %q: %v", code, err)
	}
	return res
}

// ------------------------------------------------------ the points snapshot

func TestCheckInStampsTheEventsValueOntoTheRowAndIntoTheMembersTotal(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "snapshot", title: "GBM 5", startsAt: clock, points: 10})

	res := mustCheckIn(t, f.as("ada"), f.shown("snapshot"))
	if res.EventTitle != "GBM 5" || res.PointsEarned != 10 || res.TotalPoints != 10 || res.TotalEvents != 1 {
		t.Errorf("answer = %v", res)
	}

	// The row is the member's own, a code check-in, with no officer behind it, and
	// the ledger takes the grant in the same transaction. A scan writes no audit
	// row: only an officer's act is audited.
	var method string
	var points int
	var by *string
	f.scan(`SELECT method, "pointsEarned", "actedByUserId" FROM buzz_event_check_in WHERE "eventId" = 'snapshot' AND "userId" = 'ada'`, nil, &method, &points, &by)
	if method != "code" || points != 10 || by != nil {
		t.Errorf("row: method %q, %d points, acted by %v", method, points, by)
	}
	if got, want := f.ledgerOf("ada"), []ledgerRow{{Source: "check_in", Reason: "Checked in: GBM 5", Event: "snapshot", Delta: 10}}; !slices.Equal(got, want) {
		t.Errorf("ledger = %+v, want %+v", got, want)
	}
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows after a member's own scan", n)
	}
}

func TestCheckInLeavesAnExistingRowAndTotalUntouchedWhenTheEventIsRepricedAndPaysTheNextMemberTheNewValue(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "snapshot", startsAt: clock, points: 10})
	mustCheckIn(t, f.as("ada"), f.shown("snapshot"))

	update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "snapshot", Title: "Event snapshot", StartsAt: stamp(clock), PointsValue: ptr(int32(50))})

	if got := stats(t, f.as("ada")); got.TotalPoints != 10 || got.TotalEvents != 1 {
		t.Errorf("ada after the re-pricing: %v", got)
	}
	if got := myEvents(t, f.as("ada")); len(got) != 1 || got[0].PointsEarned != 10 {
		t.Errorf("ada's events after the re-pricing: %v", got)
	}
	if got := mustCheckIn(t, f.as("bob"), f.shown("snapshot")); got.PointsEarned != 50 || got.TotalPoints != 50 {
		t.Errorf("bob, after the re-pricing: %v", got)
	}
}

// ports: points-rules "checks an officer in by scanning the code, like a member"
func TestCheckInChecksAnOfficerInLikeAMember(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock, points: 10})
	mustCheckIn(t, f.as("officer"), f.shown("gbm"))

	var method string
	var by *string
	f.scan(`SELECT method, "actedByUserId" FROM buzz_event_check_in WHERE "userId" = 'officer'`, nil, &method, &by)
	if method != "code" || by != nil {
		t.Errorf("an officer's scan: method %q, acted by %v", method, by)
	}
	_, err := checkIn(f.as("officer"), f.shown("gbm"))
	rpctest.Refused(t, "the officer's second scan", err, connect.CodeAlreadyExists, "You are already checked in to this event.")
}

// ports: audit-log "a member's own scan writes its ledger row with the attendance
// row", for an event worth nothing: it still gets its row.
func TestCheckInOfAnEventWorthNothingStillWritesItsLedgerRow(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInCode", "createdById") VALUES ('free', 'Social', $1, 0, 'FREE2345', 'officer')`, clock)
	res := mustCheckIn(t, f.as("ada"), f.shown("free"))
	if res.PointsEarned != 0 || res.TotalEvents != 1 {
		t.Errorf("answer = %v", res)
	}
	if got := f.ledgerOf("ada"); len(got) != 1 || got[0].Delta != 0 {
		t.Errorf("ledger = %+v, want one row of 0 points", got)
	}
}

// ports: audit-log "a scan whose ledger row cannot be written does not check the
// member in"
func TestCheckInDoesNotHappenWhenItsLedgerRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock, seats: 5})
	f.refuse("buzz_points_ledger", `source = 'check_in'`)
	if _, err := checkIn(f.as("ada"), f.shown("gbm")); err == nil {
		t.Fatal("the check-in went through")
	}
	f.allow("buzz_points_ledger")
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
	if got := f.current("gbm"); got != 0 {
		t.Errorf("the counter moved to %d", got)
	}
	// The member can try again once it can be written.
	mustCheckIn(t, f.as("ada"), f.shown("gbm"))
}

// -------------------------------------------------------- double check-in

func TestCheckInRefusesTheSecondTapWithoutWritingARowOrMovingTheCounter(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "dup", startsAt: clock, points: 5})
	bob := f.as("bob")
	if first := mustCheckIn(t, bob, f.shown("dup")); first.PointsEarned != 5 {
		t.Errorf("first = %v", first)
	}

	_, err := checkIn(bob, f.shown("dup"))
	rpctest.Refused(t, "the second tap", err, connect.CodeAlreadyExists, "You are already checked in to this event.")

	if got := f.checkedIn("dup"); len(got) != 1 {
		t.Errorf("checked in = %v", got)
	}
	// The event has no seats limit, so its counter is deliberately never touched:
	// it exists only to settle capacity, and keeping it would make every scanner
	// queue on one row. Attendance is the row count.
	if got := f.current("dup"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
	}
	if got := f.ledgerOf("bob"); len(got) != 1 {
		t.Errorf("%d ledger rows, want one: points are paid once", len(got))
	}
	if got := stats(t, bob); got.TotalPoints != 5 || got.TotalEvents != 1 {
		t.Errorf("stats = %v", got)
	}
}

// ---------------------------------------------------------- the 24 hour window

func TestCheckInRefusesAnEventPastTheDoorAndAdmitsOneInsideIt(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "stale", startsAt: clock.Add(-25 * hour)})
	f.door(spec{id: "fresh", startsAt: clock.Add(-23 * hour)})
	// The edges are the TypeScript's, to the millisecond: a start exactly 24 hours
	// ago is still inside, and one a millisecond older is not. The door opens two
	// hours before the start, exactly.
	f.door(spec{id: "edge", startsAt: clock.Add(-day)})
	f.door(spec{id: "late", startsAt: clock.Add(-day - time.Millisecond)})
	f.door(spec{id: "early", startsAt: clock.Add(2 * hour)})
	f.door(spec{id: "toosoon", startsAt: clock.Add(2*hour + time.Millisecond)})
	ada := f.as("ada")

	for id, want := range map[string]string{
		"stale":   "Check-in for this event has closed.",
		"late":    "Check-in for this event has closed.",
		"toosoon": "Check-in has not opened yet.",
	} {
		_, err := checkIn(ada, f.shown(id))
		rpctest.Refused(t, id, err, connect.CodeInvalidArgument, want)
		if got := f.checkedIn(id); len(got) != 0 {
			t.Errorf("%s: checked in = %v", id, got)
		}
	}
	for _, id := range []string{"fresh", "edge", "early"} {
		if res := mustCheckIn(t, ada, f.shown(id)); res.PointsEarned != 10 {
			t.Errorf("%s: %v", id, res)
		}
	}
}

// The clock may read a fraction of a millisecond, which JavaScript's Date.now()
// never does: the door compares whole milliseconds.
func TestCheckInComparesTheWindowInWholeMilliseconds(t *testing.T) {
	f := setup(t)
	f.at(clock.Add(900 * time.Microsecond))
	f.door(spec{id: "edge", startsAt: clock.Add(-day + 100*time.Microsecond)})
	f.door(spec{id: "late", startsAt: clock.Add(-day - 100*time.Microsecond)})
	if _, err := checkIn(f.as("ada"), f.shown("edge")); err != nil {
		t.Errorf("an event whose start is in the millisecond the door closes in: %v", err)
	}
	_, err := checkIn(f.as("ada"), f.shown("late"))
	failedWith(t, "an event a millisecond older", err, connect.CodeInvalidArgument, "Check-in for this event has closed.")
}

// ---------------------------------------------------------------- a closed door

func TestCheckInRefusesADisabledDoorAndAnArchivedEvent(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "off", startsAt: clock, disabled: true})
	f.door(spec{id: "gone", startsAt: clock, archived: true})
	for _, id := range []string{"off", "gone"} {
		_, err := checkIn(f.as("ada"), f.shown(id))
		rpctest.Refused(t, id, err, connect.CodeInvalidArgument, "Check-in is closed for this event.")
		if got := f.checkedIn(id); len(got) != 0 {
			t.Errorf("%s: checked in = %v", id, got)
		}
	}
}

// What the officer's switch or the archive does between the lookup and the lock
// is read under the lock: the lookup found the event open.
func TestCheckInReadsTheDoorAgainOnceTheEventRowIsLocked(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock, seats: 3})
	code := f.shown("gbm")
	held := f.holdEvent("gbm")

	errc := make(chan error, 1)
	go func() { _, err := checkIn(f.as("ada"), code); errc <- err }()
	f.waitForLockWaiter()
	// An officer closes the door and the transaction that held the row commits.
	if _, err := held.Exec(f.t.Context(), `UPDATE buzz_event SET "checkInEnabled" = false WHERE id = 'gbm'`); err != nil {
		t.Fatal(err)
	}
	if err := held.Commit(f.t.Context()); err != nil {
		t.Fatal(err)
	}

	rpctest.Refused(t, "a scan that was waiting for the lock", <-errc, connect.CodeInvalidArgument, "Check-in is closed for this event.")
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

// ------------------------------------------------------------------- capacity

func TestCheckInAdmitsUpToTheSeatsAndRefusesTheNextMember(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "capped", startsAt: clock, seats: 1})
	mustCheckIn(t, f.as("ada"), f.shown("capped"))

	_, err := checkIn(f.as("bob"), f.shown("capped"))
	rpctest.Refused(t, "a second member", err, connect.CodeInvalidArgument, "This event is full.")
	if got := f.checkedIn("capped"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("checked in = %v", got)
	}
	if got := f.current("capped"); got != 1 {
		t.Errorf("counter = %d, want 1", got)
	}
	if got := f.ledgerOf("bob"); len(got) != 0 {
		t.Errorf("bob was refused and paid: %+v", got)
	}
}

// Somebody already inside is a duplicate, not an extra body, so a member who taps
// again at a full event is told they are in rather than that it is full.
func TestCheckInTellsAMemberWhoIsInsideAFullEventSoNotThatItIsFull(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "full", startsAt: clock, seats: 1})
	mustCheckIn(t, f.as("ada"), f.shown("full"))
	_, err := checkIn(f.as("ada"), f.shown("full"))
	rpctest.Refused(t, "ada again", err, connect.CodeAlreadyExists, "You are already checked in to this event.")
}

// ports: check-in.integration "admits exactly one of two simultaneous taps on a
// one-seat event". Sequential tests pass either way; only overlapping
// transactions tell a lock from no lock.
func TestCheckInAdmitsExactlyOneOfTwoSimultaneousTapsOnAOneSeatEvent(t *testing.T) {
	f := setup(t)
	for round := range 10 {
		id := fmt.Sprintf("race%d", round)
		f.door(spec{id: id, startsAt: clock, seats: 1})
		code := f.shown(id)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, who := range []string{"ada", "bob"} {
			wg.Go(func() { _, errs[i] = checkIn(f.as(who), code) })
		}
		wg.Wait()

		var full, ok int
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case connect.CodeOf(err) == connect.CodeInvalidArgument && strings.Contains(err.Error(), "This event is full."):
				full++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if ok != 1 || full != 1 {
			t.Fatalf("round %d: %d admitted, %d told it was full: %v", round, ok, full, errs)
		}
		if n, c := len(f.checkedIn(id)), f.current(id); n != 1 || c != 1 {
			t.Fatalf("round %d: %d rows, counter %d, want 1 and 1", round, n, c)
		}
	}
}

// ports: check-in.integration "writes one row and one member's points for two
// simultaneous taps". The loser reads as the same conflict a sequential retry
// gets, not as an unexplained failure of something the member already did.
func TestCheckInWritesOneRowAndOneMembersPointsForSimultaneousTapsOfOneMember(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "twice", startsAt: clock, points: 7})
	code := f.shown("twice")
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = checkIn(f.as("cy"), code) })
	}
	wg.Wait()

	var ok int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case connect.CodeOf(err) != connect.CodeAlreadyExists:
			t.Errorf("a loser was told %v, want already checked in", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d taps succeeded, want 1", ok)
	}
	if got := f.checkedIn("twice"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("checked in = %v", got)
	}
	if got := f.ledgerOf("cy"); len(got) != 1 || got[0].Delta != 7 {
		t.Errorf("ledger = %+v, want one row of 7", got)
	}
	// Uncapped: the counter is untouched by design, and the row count is the truth.
	if got := f.current("twice"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
	}
}

// ports: check-in.integration "the capacity counter": is left alone on an
// uncapped event and tracks the rows on a capped one, through the member's scan,
// the officer's check-in and the officer's removal.
func TestCheckInKeepsTheCounterOnlyOfAnEventWithSeats(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "uncapped", startsAt: clock})
	f.door(spec{id: "capped", startsAt: clock, seats: 50})
	officer := f.as("officer")

	for id, want := range map[string][3][2]int{
		"uncapped": {{1, 0}, {2, 0}, {1, 0}},
		"capped":   {{1, 1}, {2, 2}, {1, 1}},
	} {
		var got [3][2]int
		mustCheckIn(t, f.as("cy"), f.shown(id))
		got[0] = [2]int{len(f.checkedIn(id)), f.current(id)}
		if _, err := manualCheckIn(officer, id, "bob@gatech.edu"); err != nil {
			t.Fatal(err)
		}
		got[1] = [2]int{len(f.checkedIn(id)), f.current(id)}
		if _, err := removeCheckIn(officer, id, "cy"); err != nil {
			t.Fatal(err)
		}
		got[2] = [2]int{len(f.checkedIn(id)), f.current(id)}
		if got != want {
			t.Errorf("%s: (rows, counter) after scan, manual, removal = %v, want %v", id, got, want)
		}
	}
}

// ports: check-in.integration "puts a scan on the capacity path when a cap lands
// before it takes the lock". The scan finds the event without a lock, so what it
// saw there can be stale by the time it holds the row: an officer adding a
// capacity in that gap has to put the scan on the capacity path, counted, and
// refused if the event is already full.
func TestCheckInPutsAScanOnTheCapacityPathWhenACapLandsBeforeItTakesTheLock(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "late", startsAt: clock})
	if _, err := manualCheckIn(f.as("officer"), "late", "bob@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	code := f.shown("late")
	held := f.holdEvent("late")

	errc := make(chan error, 1)
	go func() { _, err := checkIn(f.as("cy"), code); errc <- err }()
	f.waitForLockWaiter()
	// What event.update does when an officer sets a capacity: the counter is
	// recounted from the rows that exist right now.
	if _, err := held.Exec(f.t.Context(), `UPDATE buzz_event SET "maxCheckIns" = 1, "currentCheckIns" = (SELECT count(*) FROM buzz_event_check_in WHERE "eventId" = 'late') WHERE id = 'late'`); err != nil {
		t.Fatal(err)
	}
	if err := held.Commit(f.t.Context()); err != nil {
		t.Fatal(err)
	}

	rpctest.Refused(t, "the scan that waited", <-errc, connect.CodeInvalidArgument, "This event is full.")
	if got := f.checkedIn("late"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("checked in = %v", got)
	}
	if got := f.current("late"); got != 1 {
		t.Errorf("counter = %d, want 1", got)
	}
}

// holdEvent is a transaction that has the event row locked, so a call that needs
// it queues behind it until the test commits.
func (f *fixture) holdEvent(id string) pgx.Tx {
	f.t.Helper()
	tx, err := f.pool.Begin(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(f.t.Context())) })
	if _, err := tx.Exec(f.t.Context(), `SELECT 1 FROM buzz_event WHERE id = $1 FOR UPDATE`, id); err != nil {
		f.t.Fatal(err)
	}
	return tx
}

// waitForLockWaiter blocks until a statement of this database is waiting for a
// lock, which is the call the test started queueing behind the one it holds.
func (f *fixture) waitForLockWaiter() {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f.count(`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the call never reached the lock")
}

// ----------------------------------------------------------------- the code

func TestCheckInReadsACodeTypedLowerCaseWithSpacesAndDashes(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "spaced", title: "Spaced", startsAt: clock})
	full := f.shown("spaced")
	typed := strings.ToLower("  " + full[:4] + " " + full[4:10] + "-" + full[10:] + " ")
	if res := mustCheckIn(t, f.as("ada"), typed); res.EventTitle != "Spaced" {
		t.Errorf("answer = %v", res)
	}
}

func TestCheckInIsNotFoundForACodeNoEventHolds(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock})
	want := "That code is not valid or has expired. Scan the QR code on the screen again."
	for name, code := range map[string]string{
		"a code no event holds":  "ZZZZ2222ZZZZ2222",
		"the bare stored key":    keyOf("gbm"),
		"the key and a guess":    keyOf("gbm") + "22222222",
		"a code that is short":   "ABCD",
		"letters that all go":    "----====",
		"a code of any language": "éééééééééé",
	} {
		_, err := checkIn(f.as("ada"), code)
		rpctest.Refused(t, name, err, connect.CodeNotFound, want)
	}
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

// ports: events-v2b "admits the code on screen now, the previous window's, and
// nothing older", with codes the TypeScript made: the frozen vectors that
// internal/checkincode holds too.
func TestCheckInAcceptsTheCurrentAndThePreviousWindowsCodeAndNothingOlder(t *testing.T) {
	f := setup(t)
	win := checkincode.Window
	// What the TypeScript shows for event-1, key ABCD2345, in the window that starts
	// at 1795561200000 ms and in the one after it.
	t0 := time.UnixMilli(1795561200000)
	shown, next := "ABCD2345BMMFG2N8", "ABCD2345EAAMCTDZ"
	f.door(spec{id: "event-1", key: "ABCD2345", startsAt: t0.Add(-hour)})

	// Window N: the code on screen.
	f.at(t0.Add(2 * time.Second))
	mustCheckIn(t, f.as("ada"), shown)
	// Window N+1: the previous window's code still works, and the new one does.
	f.at(t0.Add(win))
	mustCheckIn(t, f.as("bob"), shown)
	mustCheckIn(t, f.as("cy"), next)
	// Window N+2: too old, and the message says why.
	f.at(t0.Add(2 * win))
	f.user("dee", "MEMBER", "Dee")
	_, err := checkIn(f.as("dee"), shown)
	failedWith(t, "the code of two windows ago", err, connect.CodeNotFound, "expired")
	// The last millisecond of N+1 still takes it; the first of N+2 does not.
	f.at(t0.Add(2*win - time.Millisecond))
	mustCheckIn(t, f.as("dee"), shown)
}

func TestCheckInRefusesAnotherEventsCodeAndACodeOfTheRightKeyAndTheWrongMAC(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "one", startsAt: clock})
	f.door(spec{id: "two", startsAt: clock})
	ada := f.as("ada")
	crossed := keyOf("one") + f.shown("two")[len(keyOf("two")):]
	for name, code := range map[string]string{"another event's MAC": crossed, "a guess at the MAC": keyOf("one") + "22222222"} {
		_, err := checkIn(ada, code)
		failedWith(t, name, err, connect.CodeNotFound, "not valid or has expired")
	}
	if got := f.checkedIn("one"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

// ports: events-v2b "serves the officer screen the same code the door accepts":
// what PresentCode shows, a member scans.
func TestCheckInAcceptsTheCodeThePresenterShows(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "present", startsAt: clock.Add(time.Hour)})
	shown, err := f.as("officer").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "present"}))
	if err != nil {
		t.Fatal(err)
	}
	if res := mustCheckIn(t, f.as("cy"), shown.Msg.Code); res.EventTitle != "Event present" {
		t.Errorf("answer = %v", res)
	}
}

// ports: events-v2b "keeps RSVPs and check-ins per occurrence": an RSVP to one
// occurrence of a series is not one to the other, and a scan checks in to the
// occurrence its code names.
func TestRsvpsAndCheckInsAreKeptPerOccurrenceOfASeries(t *testing.T) {
	f := setup(t)
	made := create(t, f.as("officer"), &buzzv1.EventServiceCreateRequest{
		Title: "Weekly", StartsAt: stamp(clock.Add(time.Hour)), PointsValue: ptr(int32(10)),
		Repeat: &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_WEEKLY, Count: ptr(int32(2))},
	})
	occ := f.occurrences(made.Id)
	if len(occ) != 2 {
		t.Fatalf("%d occurrences", len(occ))
	}
	first, second := occ[0], occ[1]

	mustRsvp(t, f.as("ada"), second.ID)
	if got := f.going(first.ID); len(got) != 0 {
		t.Errorf("going to the first = %v", got)
	}
	if got := f.going(second.ID); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going to the second = %v", got)
	}

	// The first is inside its check-in window: scan it.
	if res := mustCheckIn(t, f.as("ada"), f.shown(first.ID)); res.EventTitle != first.Title {
		t.Errorf("answer = %v", res)
	}
	if got := f.checkedIn(first.ID); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("checked in to the first = %v", got)
	}
	if got := f.checkedIn(second.ID); len(got) != 0 {
		t.Errorf("checked in to the second = %v", got)
	}
}

// ports: events-v2b "revoking kills every code issued so far at once and writes
// an audit row", from the door's side.
func TestCheckInRefusesACodeIssuedBeforeTheKeyWasRegenerated(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "revoke", startsAt: clock})
	before := f.shown("revoke")
	if _, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "revoke"})); err != nil {
		t.Fatal(err)
	}
	_, err := checkIn(f.as("ada"), before)
	failedWith(t, "the old code", err, connect.CodeNotFound, "not valid or has expired")
	mustCheckIn(t, f.as("ada"), f.shown("revoke"))
}

// Without AUTH_SECRET no code can be checked, and none is invented: a constant in
// its place would make every code forgeable.
func TestCheckInFailsClosedWithoutTheAuthSecretAndWritesNothing(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock})
	code := f.shown("gbm")
	f.svc.authSecret = func() string { return "" }
	_, err := checkIn(f.as("ada"), code)
	rpctest.Refused(t, "no secret", err, connect.CodeInternal, "Check-in is not configured on this deployment.")
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

// A secret under 32 characters is no better than none: every path that signs or
// checks a code refuses it the same way, and nothing is written.
func TestACodeFailsClosedWithAShortAuthSecret(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock})
	code := f.shown("gbm")
	f.svc.authSecret = func() string { return strings.Repeat("s", 31) }
	const refused = "Check-in is not configured on this deployment."

	_, err := checkIn(f.as("ada"), code)
	rpctest.Refused(t, "check in", err, connect.CodeInternal, refused)
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
	_, err = f.as("officer").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "gbm"}))
	rpctest.Refused(t, "present", err, connect.CodeInternal, refused)
	_, err = peek(f.as("ada"), code)
	rpctest.Refused(t, "peek", err, connect.CodeInternal, refused)
}

// ports: event-router.test.ts "normalizeCode (through event.checkIn)": the code
// is folded before the lookup, with JavaScript's case mapping.
func TestCheckInFoldsTheCodeLikeJavaScriptDoes(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "ss", key: "ABSSCD22", title: "Folded", startsAt: clock})
	// "ß" is "SS" to toUpperCase(), so this is the key ABSSCD22 and a MAC.
	code := f.shown("ss")
	typed := "abßcd22" + strings.ToLower(code[8:])
	if res := mustCheckIn(t, f.as("ada"), typed); res.EventTitle != "Folded" {
		t.Errorf("answer = %v", res)
	}
}

// ------------------------------------------------------------ the request

// zod 4 counts a string's length in code points, so an emoji is one character.
func TestCheckInCountsTheCodeInCodePointsAsZodDoes(t *testing.T) {
	f := setup(t)
	ada := f.as("ada")
	for name, c := range map[string]struct {
		code string
		want string // a message of the violation, or "" for a code that is long enough and is not found
	}{
		"3 characters":                      {"abc", "Too small: expected string to have >=4 characters"},
		"3 emoji, 6 UTF-16 units":           {strings.Repeat("\U0001F600", 3), "Too small: expected string to have >=4 characters"},
		"4 characters":                      {"abcd", ""},
		"4 emoji, 8 UTF-16 units":           {strings.Repeat("\U0001F600", 4), ""},
		"32 characters":                     {strings.Repeat("a", 32), ""},
		"32 emoji, 64 UTF-16 units":         {strings.Repeat("\U0001F600", 32), ""},
		"33 characters":                     {strings.Repeat("a", 33), "Too big: expected string to have <=32 characters"},
		"33 emoji":                          {strings.Repeat("\U0001F600", 33), "Too big: expected string to have <=32 characters"},
		"an empty code":                     {"", "Too small: expected string to have >=4 characters"},
		"31 letters and an emoji, 33 units": {strings.Repeat("a", 31) + "\U0001F600", ""},
		"3 letters and an emoji, 5 units":   {"abc\U0001F600", ""},
		"2 letters and an emoji, 4 units":   {"ab\U0001F600", "Too small: expected string to have >=4 characters"},
	} {
		_, err := checkIn(ada, c.code)
		if c.want == "" {
			failedWith(t, name, err, connect.CodeNotFound, "not valid or has expired")
			continue
		}
		failedWith(t, name, err, connect.CodeInvalidArgument, c.want)
	}
}

func TestCheckInRefusesASignedOutCaller(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock})
	_, err := checkIn(f.anonymous(), f.shown("gbm"))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a signed-out caller got %v", err)
	}
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

// The member checking in is the caller. Nobody else is named in the request, so
// nobody else can be checked in, and what the caller does is theirs alone.
func TestCheckInChecksInTheCallerAndNobodyElse(t *testing.T) {
	f := setup(t)
	f.door(spec{id: "gbm", startsAt: clock})
	mustCheckIn(t, f.as("ada"), f.shown("gbm"))
	mustCheckIn(t, f.as("bob"), f.shown("gbm"))
	if got := f.checkedIn("gbm"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("checked in = %v", got)
	}
	for _, id := range []string{"ada", "bob"} {
		if got := f.ledgerOf(id); len(got) != 1 {
			t.Errorf("%s: ledger = %+v", id, got)
		}
	}
	if got := f.ledgerOf("cy"); len(got) != 0 {
		t.Errorf("cy never scanned and was paid: %+v", got)
	}
}

// ports: rate-limit keys of rate-limit.ts: check-in:<id>, 10 a minute. A refused
// call counts too, and peek's own key is another row.
func TestCheckInTakesTheCallersTokensUnderTheTypeScriptsKey(t *testing.T) {
	f := setup(t)
	rpctest.FreshMinute(t)
	f.door(spec{id: "gbm", startsAt: clock})
	ada := f.as("ada")
	for i := range 10 {
		if _, err := checkIn(ada, "ZZZZ2222ZZZZ2222"); connect.CodeOf(err) == connect.CodeResourceExhausted {
			t.Fatalf("call %d was refused as too many: %v", i+1, err)
		}
	}
	_, err := checkIn(ada, f.shown("gbm"))
	rpctest.Refused(t, "the 11th call in a minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	var n int
	f.scan(`SELECT sum(count) FROM buzz_rate_limit WHERE key = 'check-in:ada'`, nil, &n)
	if n != 11 {
		t.Errorf("the row of check-in:ada counts %d, want 11", n)
	}
	if got := f.count(`SELECT count(*) FROM buzz_rate_limit WHERE key <> 'check-in:ada'`); got != 0 {
		t.Errorf("%d rows of other keys", got)
	}
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("a refused call checked in %v", got)
	}
	// Another member has tokens of their own.
	mustCheckIn(t, f.as("bob"), f.shown("gbm"))
}

// A request that fails the schema takes no token: the TypeScript's input parser
// runs before the limiter.
func TestCheckInTakesNoTokenForARequestTheSchemaRefuses(t *testing.T) {
	f := setup(t)
	for range 12 {
		if _, err := checkIn(f.as("ada"), "abc"); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
	if got := f.count(`SELECT count(*) FROM buzz_rate_limit`); got != 0 {
		t.Errorf("%d rate limit rows after refused requests", got)
	}
}
