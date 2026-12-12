// ports: tests/api/event-router.test.ts ("event.manualCheckIn writes",
// "isUniqueViolation (through event.manualCheckIn)"), tests/api/admin-actions.test.ts
// ("event.removeCheckIn"), and the "check-ins" cases of tests/integration/
// audit-log.integration.test.ts.
package event

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgconn"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func manualCheckIn(c buzzv1connect.EventServiceClient, eventID, email string) (*buzzv1.EventServiceManualCheckInResponse, error) {
	res, err := c.ManualCheckIn(context.Background(), req(&buzzv1.EventServiceManualCheckInRequest{EventId: eventID, Email: email}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func removeCheckIn(c buzzv1connect.EventServiceClient, eventID, userID string) (*buzzv1.EventServiceRemoveCheckInResponse, error) {
	res, err := c.RemoveCheckIn(context.Background(), req(&buzzv1.EventServiceRemoveCheckInRequest{EventId: eventID, UserId: userID}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// current is the check-in counter of an event.
func (f *fixture) current(id string) (n int) {
	f.t.Helper()
	f.scan(`SELECT "currentCheckIns" FROM buzz_event WHERE id = $1`, []any{id}, &n)
	return n
}

// checkedIn is who is on the door list of an event, by id.
func (f *fixture) checkedIn(id string) []string {
	return f.ids(`SELECT "userId" FROM buzz_event_check_in WHERE "eventId" = $1 ORDER BY "userId"`, id)
}

func TestManualCheckInWritesTheCheckInTheLedgerRowAndTheAuditRowTogether(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", title: "GBM 3", startsAt: clock.Add(-hour), points: 5})

	res, err := manualCheckIn(f.as("officer"), "gbm", "ada@gatech.edu")
	if err != nil {
		t.Fatal(err)
	}
	if res.GetName() != "Ada Lovelace" || res.Email != "ada@gatech.edu" {
		t.Errorf("answer = %v", res)
	}

	var method string
	var points int
	var by string
	f.scan(`SELECT method, "pointsEarned", coalesce("actedByUserId", '') FROM buzz_event_check_in WHERE "eventId" = 'gbm' AND "userId" = 'ada'`, nil, &method, &points, &by)
	if method != "manual" || points != 5 || by != "officer" {
		t.Errorf("check-in: method %q, %d points, by %q", method, points, by)
	}
	if got, want := f.ledgerOf("ada"), []ledgerRow{{Source: "manual_check_in", Reason: "Checked in by an officer: GBM 3", Event: "gbm", ActedBy: "officer", Delta: 5}}; !slices.Equal(got, want) {
		t.Errorf("ledger = %+v, want %+v", got, want)
	}
	logged := f.audit("event.manual_check_in", "ada")
	if len(logged) != 1 {
		t.Fatalf("audit rows = %+v", logged)
	}
	if a := logged[0]; a.Actor != "officer" || a.TargetType != "member" || a.Label != "ada@gatech.edu" || a.Before != nil ||
		a.After["eventId"] != "gbm" || a.After["event"] != "GBM 3" || a.After["points"] != float64(5) || len(a.After) != 3 {
		t.Errorf("audit row = %+v", a)
	}
}

func TestManualCheckInAnswersWithoutANameForAMemberWhoHasNone(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	res, err := manualCheckIn(f.as("officer"), "gbm", "bob@gatech.edu")
	if err != nil || res.Name != nil || res.Email != "bob@gatech.edu" {
		t.Errorf("answer = %v, %v", res, err)
	}
}

func TestManualCheckInReadsTheEmailAsZodDoes(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	officer := f.as("officer")

	for _, bad := range []string{"", "ada", "ada@", "@gatech.edu", "ada@gatech", "a b@gatech.edu", " ada@gatech.edu", "ada@gatech.edu\n", ".ada@gatech.edu", "ada..b@gatech.edu", "ada@-gatech.edu", "ada@gatech.e"} {
		_, err := manualCheckIn(officer, "gbm", bad)
		failedWith(t, fmt.Sprintf("%q", bad), err, connect.CodeInvalidArgument, "Invalid email address")
	}
	// Valid, and the lookup is on the lower-cased address.
	if res, err := manualCheckIn(officer, "gbm", "ADA@GaTech.EDU"); err != nil || res.Email != "ada@gatech.edu" {
		t.Errorf("an upper-case address: %v, %v", res, err)
	}
	f.user("o'brien+x", "MEMBER", "Obrien")
	if _, err := manualCheckIn(officer, "gbm", "o'brien+x@gatech.edu"); err != nil {
		t.Errorf("an address with an apostrophe and a plus: %v", err)
	}
	// The refused ones took no token and wrote nothing.
	if got := f.checkedIn("gbm"); len(got) != 2 {
		t.Errorf("checked in = %v, want the two valid ones", got)
	}
}

// buzz_user_email_lower_idx makes an address unique by its lower-case form, and the
// lookup uses it: a member stored with capitals (the sign-in that stores it
// lower-case runs after the row exists) is the one the officer typed.
func TestManualCheckInFindsAMemberStoredWithCapitals(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	f.exec(`INSERT INTO buzz_user (id, email, role, name) VALUES ('grace', 'Grace.Hopper@GaTech.edu', 'MEMBER', 'Grace Hopper')`)

	res, err := manualCheckIn(f.as("officer"), "gbm", "grace.hopper@gatech.edu")
	if err != nil || res.GetName() != "Grace Hopper" {
		t.Fatalf("manual check-in of a stored-in-capitals address: %v, %v", res, err)
	}
	if got := f.checkedIn("gbm"); len(got) != 1 || got[0] != "grace" {
		t.Errorf("checked in = %v, want grace", got)
	}
}

func TestManualCheckInRefusesADuplicateAndLeavesNoSecondRowOfAnyKind(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "twice", startsAt: clock, seats: 5})
	officer := f.as("officer")
	if _, err := manualCheckIn(officer, "twice", "ada@gatech.edu"); err != nil {
		t.Fatal(err)
	}

	_, err := manualCheckIn(officer, "twice", "ada@gatech.edu")
	rpctest.Refused(t, "a duplicate", err, connect.CodeAlreadyExists, "Ada Lovelace is already checked in.")
	// A member with no name is called by their address.
	if _, err := manualCheckIn(officer, "twice", "bob@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	_, err = manualCheckIn(officer, "twice", "bob@gatech.edu")
	rpctest.Refused(t, "a duplicate of a member with no name", err, connect.CodeAlreadyExists, "bob@gatech.edu is already checked in.")

	if got := len(f.ledgerOf("ada")); got != 1 {
		t.Errorf("%d ledger rows for ada", got)
	}
	if got := len(f.audit("event.manual_check_in", "ada")); got != 1 {
		t.Errorf("%d audit rows for ada", got)
	}
	// The counter counts the two people, not the four calls.
	if got := f.current("twice"); got != 2 {
		t.Errorf("counter = %d, want 2", got)
	}
}

func TestManualCheckInRefusesAnArchivedEventAndWritesNeitherRow(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "off", startsAt: clock, archived: true})
	_, err := manualCheckIn(f.as("officer"), "off", "ada@gatech.edu")
	rpctest.Refused(t, "an archived event", err, connect.CodeInvalidArgument, "Restore this event before adding check-ins.")
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`) + f.count(`SELECT count(*) FROM buzz_points_ledger`) + f.count(`SELECT count(*) FROM buzz_event_check_in`); n != 0 {
		t.Errorf("%d rows written", n)
	}
}

func TestManualCheckInIsNotFoundForAnEmailNobodyHasSignedInWithAndAMissingEvent(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	officer := f.as("officer")

	_, err := manualCheckIn(officer, "gbm", "nobody@gatech.edu")
	rpctest.Refused(t, "an unknown email", err, connect.CodeNotFound, "Nobody has signed in with that email yet.")
	_, err = manualCheckIn(officer, "missing", "ada@gatech.edu")
	rpctest.Refused(t, "an unknown event", err, connect.CodeNotFound, "Event not found.")
	// The member is looked up first, as the TypeScript does.
	_, err = manualCheckIn(officer, "missing", "nobody@gatech.edu")
	rpctest.Refused(t, "both unknown", err, connect.CodeNotFound, "Nobody has signed in with that email yet.")
}

func TestManualCheckInRefusesAnOfficerCheckingThemselvesIn(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	_, err := manualCheckIn(f.as("officer"), "gbm", "officer@gatech.edu")
	// Officers scan like everyone else; this path is for someone else's phone.
	rpctest.Refused(t, "themselves", err, connect.CodePermissionDenied, "Scan the QR to check yourself in.")
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
}

func TestManualCheckInKeepsTheCounterOfAnEventWithSeatsEvenPastThemAndSkipsOneWithout(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "capped", startsAt: clock, seats: 1})
	f.event(spec{id: "open", startsAt: clock})
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 1 WHERE id = 'capped'`)
	officer := f.as("officer")

	// Officers may exceed capacity, and the counter still tracks every body in the room.
	if _, err := manualCheckIn(officer, "capped", "ada@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	if got := f.current("capped"); got != 2 {
		t.Errorf("counter of the capped event = %d, want 2", got)
	}
	// An uncapped event has no counter to keep: the code path skips it, so this does too.
	if _, err := manualCheckIn(officer, "open", "ada@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	if got := f.current("open"); got != 0 {
		t.Errorf("counter of the event without seats = %d, want 0", got)
	}
}

func TestManualCheckInOfAFreeEventStillWritesItsLedgerRow(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInCode", "createdById") VALUES ('free', 'Social', $1, 0, 'FREE2345', 'officer')`, clock)
	if _, err := manualCheckIn(f.as("officer"), "free", "ada@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	if got := f.ledgerOf("ada"); len(got) != 1 || got[0].Delta != 0 {
		t.Errorf("ledger = %+v, want one row of 0 points", got)
	}
}

func TestManualCheckInTakesTheOfficersTokensUnderTheTypeScriptsKey(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	officer := f.as("officer")
	// The token is taken before anything is looked up, so a refused call counts too.
	for i := range 30 {
		if _, err := manualCheckIn(officer, "gbm", "ada@gatech.edu"); err != nil && connect.CodeOf(err) == connect.CodeResourceExhausted {
			t.Fatalf("call %d was refused as too many: %v", i+1, err)
		}
	}
	_, err := manualCheckIn(officer, "gbm", "ada@gatech.edu")
	rpctest.Refused(t, "the 31st call in a minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	var n int
	f.scan(`SELECT sum(count) FROM buzz_rate_limit WHERE key = 'manual-check-in:officer'`, nil, &n)
	if n != 31 {
		t.Errorf("the row of manual-check-in:officer counts %d, want 31", n)
	}
	if got := f.count(`SELECT count(*) FROM buzz_rate_limit WHERE key <> 'manual-check-in:officer'`); got != 0 {
		t.Errorf("%d rows of other keys", got)
	}
}

// ports: audit-log "a manual check-in whose ledger or log row cannot be written
// does not happen"
func TestManualCheckInDoesNotHappenWhenTheLedgerOrTheLogRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 5})
	for _, c := range []struct{ table, cond string }{
		{"buzz_points_ledger", `source = 'manual_check_in'`},
		{"buzz_audit_log", `action = 'event.manual_check_in'`},
	} {
		f.refuse(c.table, c.cond)
		if _, err := manualCheckIn(f.as("officer"), "gbm", "ada@gatech.edu"); err == nil {
			t.Fatalf("%s: the check-in went through", c.table)
		}
		f.allow(c.table)
		if got := f.checkedIn("gbm"); len(got) != 0 {
			t.Errorf("%s: checked in = %v", c.table, got)
		}
		if n := len(f.ledgerOf("ada")) + len(f.audit("event.manual_check_in", "")); n != 0 {
			t.Errorf("%s: %d rows left behind", c.table, n)
		}
		if got := f.current("gbm"); got != 0 {
			t.Errorf("%s: the counter moved to %d", c.table, got)
		}
	}
}

// Two officers scan the same member at once: the event row's lock makes one of
// them the duplicate, and the member is checked in, paid and counted once.
func TestManualCheckInByTwoOfficersAtOnceChecksTheMemberInOnce(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 5})
	f.user("officer2", "ADMIN", "Second")

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, who := range []string{"officer", "officer2"} {
		wg.Go(func() { _, errs[i] = manualCheckIn(f.as(who), "gbm", "ada@gatech.edu") })
	}
	wg.Wait()

	var failed []error
	for _, err := range errs {
		if err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) != 1 || connect.CodeOf(failed[0]) != connect.CodeAlreadyExists {
		t.Fatalf("errors = %v, want exactly one already checked in", errs)
	}
	if got := len(f.ledgerOf("ada")); got != 1 {
		t.Errorf("%d ledger rows", got)
	}
	if got := f.current("gbm"); got != 1 {
		t.Errorf("counter = %d, want 1", got)
	}
}

// ports: admin-actions "event.removeCheckIn" > "removes the row and gives the seat back"
func TestRemoveCheckInRemovesTheRowAndGivesTheSeatBack(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 10})
	f.checkIn("gbm", "ada", 10, clock)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 4 WHERE id = 'gbm'`)

	res, err := removeCheckIn(f.as("officer"), "gbm", "ada")
	if err != nil || !res.Success {
		t.Fatalf("answer = %v, %v", res, err)
	}
	if got := f.checkedIn("gbm"); len(got) != 0 {
		t.Errorf("checked in = %v", got)
	}
	if got := f.current("gbm"); got != 3 {
		t.Errorf("counter = %d, want 3", got)
	}
}

// ports: admin-actions "takes the points back in the ledger and logs who removed
// what", and audit-log "removing a check-in takes the points back in the ledger and
// logs what was removed"
func TestRemoveCheckInTakesThePointsBackInTheLedgerAndLogsWhatWasRemoved(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", title: "GBM 3", startsAt: clock, points: 9})
	officer := f.as("officer")
	if _, err := manualCheckIn(officer, "gbm", "ada@gatech.edu"); err != nil {
		t.Fatal(err)
	}

	if _, err := removeCheckIn(officer, "gbm", "ada"); err != nil {
		t.Fatal(err)
	}

	// The ledger is append-only: the grant stays and the pair nets to zero.
	want := []ledgerRow{
		{Source: "manual_check_in", Reason: "Checked in by an officer: GBM 3", Event: "gbm", ActedBy: "officer", Delta: 9},
		{Source: "check_in_removed", Reason: "Check-in removed: GBM 3", Event: "gbm", ActedBy: "officer", Delta: -9},
	}
	if got := f.ledgerOf("ada"); !slices.Equal(got, want) {
		t.Errorf("ledger = %+v, want %+v", got, want)
	}
	var live int
	f.scan(`SELECT coalesce(sum(delta), 0) FROM buzz_points_ledger WHERE "userId" = 'ada'`, nil, &live)
	if live != 0 {
		t.Errorf("live points = %d, want 0", live)
	}

	logged := f.audit("event.remove_check_in", "ada")
	if len(logged) != 1 {
		t.Fatalf("audit rows = %+v", logged)
	}
	if a := logged[0]; a.Actor != "officer" || a.TargetType != "member" || a.Label != "ada@gatech.edu" || a.After != nil ||
		a.Before["eventId"] != "gbm" || a.Before["event"] != "GBM 3" || a.Before["method"] != "manual" || a.Before["points"] != float64(9) || len(a.Before) != 4 {
		t.Errorf("audit row = %+v", a)
	}
}

// Removing what is not there is not an error, and it leaves no row of any kind.
func TestRemoveCheckInOfAMemberWhoIsNotCheckedInChangesNothingAndCanBeRepeated(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 10, points: 9})
	f.checkIn("gbm", "ada", 9, clock)
	f.ledger("ada", "gbm", "check_in", 9)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 4 WHERE id = 'gbm'`)
	officer := f.as("officer")

	if res, err := removeCheckIn(officer, "gbm", "never-came"); err != nil || !res.Success {
		t.Errorf("nobody to remove: %v, %v", res, err)
	}
	if _, err := removeCheckIn(officer, "gbm", "ada"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res, err := removeCheckIn(officer, "gbm", "ada"); err != nil || !res.Success {
			t.Errorf("repeated: %v, %v", res, err)
		}
	}

	if got := len(f.ledgerOf("ada")); got != 2 {
		t.Errorf("%d ledger rows, want the grant and one removal", got)
	}
	if got := len(f.audit("event.remove_check_in", "")); got != 1 {
		t.Errorf("%d audit rows, want one", got)
	}
	if got := f.current("gbm"); got != 3 {
		t.Errorf("counter = %d, want 3: one seat given back, once", got)
	}
}

func TestRemoveCheckInLeavesTheCounterOfAnEventWithoutSeatsAloneAndFloorsOtherwiseAtZero(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "open", startsAt: clock})
	f.event(spec{id: "capped", startsAt: clock, seats: 10})
	f.checkIn("open", "ada", 10, clock)
	f.checkIn("capped", "ada", 10, clock)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 7 WHERE id = 'open'`)
	officer := f.as("officer")

	for _, id := range []string{"open", "capped"} {
		if _, err := removeCheckIn(officer, id, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.current("open"); got != 7 {
		t.Errorf("counter of the event without seats = %d, want it left at 7", got)
	}
	// The counter was 0 already: it does not go negative.
	if got := f.current("capped"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
	}
}

func TestRemoveCheckInIsNotFoundForAnEventThatDoesNotExist(t *testing.T) {
	f := setup(t)
	_, err := removeCheckIn(f.as("officer"), "missing", "ada")
	rpctest.Refused(t, "a missing event", err, connect.CodeNotFound, "Event not found.")
	for _, r := range []*buzzv1.EventServiceRemoveCheckInRequest{{UserId: "ada"}, {EventId: "gbm"}} {
		_, err := f.as("officer").RemoveCheckIn(context.Background(), req(r))
		failedWith(t, fmt.Sprint(r), err, connect.CodeInvalidArgument, "")
	}
}

func TestRemoveCheckInDoesNotHappenWhenTheLedgerOrTheLogRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 5})
	f.checkIn("gbm", "ada", 10, clock)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 1 WHERE id = 'gbm'`)
	for _, c := range []struct{ table, cond string }{
		{"buzz_points_ledger", `source = 'check_in_removed'`},
		{"buzz_audit_log", `action = 'event.remove_check_in'`},
	} {
		f.refuse(c.table, c.cond)
		if _, err := removeCheckIn(f.as("officer"), "gbm", "ada"); err == nil {
			t.Fatalf("%s: the removal went through", c.table)
		}
		f.allow(c.table)
		if got := f.checkedIn("gbm"); !slices.Equal(got, []string{"ada"}) {
			t.Errorf("%s: checked in = %v, want the check-in kept", c.table, got)
		}
		if got := f.current("gbm"); got != 1 {
			t.Errorf("%s: the counter moved to %d", c.table, got)
		}
	}
}

// Two officers undo the same mis-scan at once: the member is paid back once.
func TestRemoveCheckInByTwoOfficersAtOnceTakesThePointsBackOnce(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock, seats: 5})
	f.checkIn("gbm", "ada", 10, clock)
	f.ledger("ada", "gbm", "check_in", 10)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 1 WHERE id = 'gbm'`)
	f.user("officer2", "ADMIN", "Second")

	var wg sync.WaitGroup
	for _, who := range []string{"officer", "officer2"} {
		wg.Go(func() {
			if _, err := removeCheckIn(f.as(who), "gbm", "ada"); err != nil {
				t.Errorf("%s: %v", who, err)
			}
		})
	}
	wg.Wait()

	if got := len(f.ledgerOf("ada")); got != 2 {
		t.Errorf("%d ledger rows, want the grant and one removal", got)
	}
	if got := f.current("gbm"); got != 0 {
		t.Errorf("counter = %d, want 0", got)
	}
}

// ports: event-router.test.ts "isUniqueViolation (through event.manualCheckIn)": the
// driver's error is found however it is wrapped, and only 23505 is a duplicate.
func TestUniqueViolationIsFoundHoweverTheDriverErrorIsWrapped(t *testing.T) {
	duplicate := &pgconn.PgError{Code: "23505"}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"the driver's error":        {duplicate, true},
		"wrapped once":              {fmt.Errorf("insert: %w", duplicate), true},
		"wrapped twice":             {fmt.Errorf("tx: %w", fmt.Errorf("insert: %w", duplicate)), true},
		"joined with another error": {errors.Join(errors.New("rollback failed"), duplicate), true},
		"a foreign key violation":   {&pgconn.PgError{Code: "23503"}, false},
		"a plain error":             {errors.New("connection terminated"), false},
		"the code only as text":     {fmt.Errorf("code 23505: %w", errors.New("23505")), false},
		"no error":                  {nil, false},
	} {
		if got := uniqueViolation(c.err); got != c.want {
			t.Errorf("%s: uniqueViolation = %v, want %v", name, got, c.want)
		}
	}
}

// A failure that is not the duplicate (here a CHECK, SQLSTATE 23514) stays an internal
// error, where reporting it as "already checked in" would hide it from whoever
// has to fix it.
func TestAnErrorThatIsNotADuplicateIsNotReportedAsOne(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", startsAt: clock})
	f.exec(`ALTER TABLE buzz_event_check_in ADD CONSTRAINT test_refuses CHECK (false)`)
	_, err := manualCheckIn(f.as("officer"), "gbm", "ada@gatech.edu")
	failedWith(t, "a check that fails", err, connect.CodeInternal, "Internal server error.")
}
