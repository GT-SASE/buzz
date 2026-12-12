// ports: tests/api/event-router.test.ts ("event.setArchived", "event.setCheckInEnabled",
// "check-in code generation (through event.regenerateCode)"), tests/api/admin-actions.test.ts
// ("event.setCheckInEnabled"), tests/integration/events-v2b.integration.test.ts
// ("archives and restores one occurrence or this and all later ones", "rotating
// check-in codes through the router"), tests/integration/notifications.integration.test.ts
// ("event changes") and the event rows of tests/integration/audit-log.integration.test.ts.
package event

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func setCheckIn(c buzzv1connect.EventServiceClient, id string, enabled bool) (*buzzv1.EventServiceSetCheckInEnabledResponse, error) {
	res, err := c.SetCheckInEnabled(context.Background(), req(&buzzv1.EventServiceSetCheckInEnabledRequest{Id: id, Enabled: &enabled}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (f *fixture) doorOpen(id string) (open bool) {
	f.t.Helper()
	f.scan(`SELECT "checkInEnabled" FROM buzz_event WHERE id = $1`, []any{id}, &open)
	return open
}

func TestSetCheckInEnabledRefusesToOpenTheDoorOfAnEventThatHasEnded(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "ended", startsAt: clock.Add(-day - time.Minute), disabled: true})
	f.event(spec{id: "edge", startsAt: clock.Add(-day), disabled: true})
	f.event(spec{id: "justOver", startsAt: clock.Add(-day - time.Millisecond), disabled: true})
	officer := f.as("officer")

	_, err := setCheckIn(officer, "ended", true)
	rpctest.Refused(t, "an event that ended", err, connect.CodeInvalidArgument, "Check-in closes a day after an event starts. This one has ended.")
	if f.doorOpen("ended") || len(f.audit("event.set_check_in", "")) != 0 {
		t.Error("the refused call changed the door or wrote a row")
	}
	// The window is whole milliseconds, as the TypeScript counts it: at exactly a
	// day the door can open, a millisecond later it cannot.
	if _, err := setCheckIn(officer, "edge", true); err != nil {
		t.Errorf("at the edge of the window: %v", err)
	}
	_, err = setCheckIn(officer, "justOver", true)
	failedWith(t, "a millisecond past the window", err, connect.CodeInvalidArgument, "")
}

func TestSetCheckInEnabledClosesAPastEventAndOpensACurrentOrUpcomingOne(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "old", startsAt: clock.Add(-5 * day)})
	f.event(spec{id: "now", startsAt: clock.Add(-time.Minute), disabled: true})
	f.event(spec{id: "soon", startsAt: clock.Add(3 * day), disabled: true})
	officer := f.as("officer")

	// Closing is allowed whenever.
	if res, err := setCheckIn(officer, "old", false); err != nil || res.Id != "old" || res.CheckInEnabled {
		t.Errorf("closing a past event: %v, %v", res, err)
	}
	for _, id := range []string{"now", "soon"} {
		if res, err := setCheckIn(officer, id, true); err != nil || !res.CheckInEnabled {
			t.Errorf("opening %s: %v, %v", id, res, err)
		}
		if !f.doorOpen(id) {
			t.Errorf("%s: the door is shut", id)
		}
	}
	if f.doorOpen("old") {
		t.Error("the door of the past event is open")
	}
}

func TestSetCheckInEnabledIsNotFoundForAMissingEventAndRefusesAnOmittedSwitch(t *testing.T) {
	f := setup(t)
	officer := f.as("officer")
	for _, enabled := range []bool{true, false} {
		_, err := setCheckIn(officer, "nope", enabled)
		rpctest.Refused(t, "a missing event", err, connect.CodeNotFound, "Event not found.")
	}
	// An omitted switch is refused instead of read as off.
	_, err := officer.SetCheckInEnabled(t.Context(), req(&buzzv1.EventServiceSetCheckInEnabledRequest{Id: "nope"}))
	failedWith(t, "no switch", err, connect.CodeInvalidArgument, "")
	_, err = officer.SetCheckInEnabled(t.Context(), req(&buzzv1.EventServiceSetCheckInEnabledRequest{Enabled: ptr(true)}))
	failedWith(t, "no id", err, connect.CodeInvalidArgument, "")
}

func TestSetCheckInEnabledAuditsOpeningAndClosing(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "toggle", title: "GBM 5", startsAt: clock.Add(day)})
	officer := f.as("officer")
	if _, err := setCheckIn(officer, "toggle", false); err != nil {
		t.Fatal(err)
	}
	if _, err := setCheckIn(officer, "toggle", true); err != nil {
		t.Fatal(err)
	}
	logged := f.audit("event.set_check_in", "toggle")
	if len(logged) != 2 || logged[0].Actor != "officer" || logged[0].TargetType != "event" || logged[0].Label != "GBM 5" ||
		logged[0].After["checkInEnabled"] != false || logged[1].After["checkInEnabled"] != true || len(logged[0].After) != 1 {
		t.Errorf("audit rows = %+v", logged)
	}
}

func TestSetArchivedStampsADateAndClearsItWithANull(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	officer := f.as("officer")

	res := setArchived(t, officer, "e", true, 0)
	if res.Id != "e" || res.Occurrences != 1 || res.ArchivedAt == nil || !res.ArchivedAt.AsTime().Equal(clock) {
		t.Errorf("archiving: %v", res)
	}
	var at time.Time
	f.scan(`SELECT "archivedAt" FROM buzz_event WHERE id = 'e'`, nil, &at)
	if !at.Equal(clock) {
		t.Errorf("archivedAt = %v, want the moment of the call", at)
	}

	// The same `undefined` trap as an update: restoring has to send a null.
	res = setArchived(t, officer, "e", false, 0)
	if res.ArchivedAt != nil || res.Occurrences != 1 {
		t.Errorf("restoring: %v", res)
	}
	var cleared bool
	f.scan(`SELECT "archivedAt" IS NULL FROM buzz_event WHERE id = 'e'`, nil, &cleared)
	if !cleared {
		t.Error("archivedAt was not cleared")
	}
}

// The moment of the archive, and whether the event has started, are read when the
// call has the row, after the wait for another officer's lock.
func TestSetArchivedReadsTheClockAfterTheLockWait(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "wait", startsAt: clock.Add(10 * time.Minute)})
	f.rsvp("wait", "ada", clock)
	later := clock.Add(20 * time.Minute)

	f.whileLocked("wait", later, func() {
		if _, err := f.as("officer").SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: "wait", Archived: ptr(true)})); err != nil {
			t.Error(err)
		}
	})
	var at time.Time
	f.scan(`SELECT "archivedAt" FROM buzz_event WHERE id = 'wait'`, nil, &at)
	if !at.Equal(later) {
		t.Errorf("archivedAt = %v, want %v, the moment the call had the row", at, later)
	}
	// By then the event had started, so nobody is told it is off.
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("sent %d messages for an event that had started", len(got))
	}
}

func TestSetArchivedRepeatedChangesNothingAndTellsNobody(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(48 * hour)})
	f.rsvp("e", "ada", clock)
	officer := f.as("officer")

	first := setArchived(t, officer, "e", true, 0)
	again := setArchived(t, officer, "e", true, 0)

	if first.Occurrences != 1 || first.Invites.Sent != 1 {
		t.Errorf("first call: %v", first)
	}
	if again.Occurrences != 0 || again.Invites.Sent != 0 || again.Invites.Failed != 0 {
		t.Errorf("second call: %v, want nothing changed and nobody told", again)
	}
	// And what it still reads is the state asked for, as it was.
	if again.ArchivedAt == nil || !again.ArchivedAt.AsTime().Equal(clock) {
		t.Errorf("archivedAt = %v", again.ArchivedAt)
	}
	if n := len(f.audit("event.archive", "e")); n != 1 {
		t.Errorf("%d audit rows, want one", n)
	}
	if n := len(f.mail.messages()); n != 1 {
		t.Errorf("%d messages, want one", n)
	}
}

// ports: events-v2b "archives and restores one occurrence or this and all later
// ones, with audit rows"
func TestSetArchivedArchivesAndRestoresOneOccurrenceOrThisAndAllLaterOnes(t *testing.T) {
	f := setup(t)
	rows := f.series("arch", 4)
	a, b, c := rows[0], rows[1], rows[2]
	officer := f.as("officer")
	states := func() []bool {
		var out []bool
		for _, o := range f.occurrences(a.ID) {
			out = append(out, o.Archived)
		}
		return out
	}

	if got := setArchived(t, officer, a.ID, true, one); got.Occurrences != 1 {
		t.Errorf("one: occurrences = %d", got.Occurrences)
	}
	if got, want := states(), []bool{true, false, false, false}; !slices.Equal(got, want) {
		t.Errorf("archived = %v, want %v", got, want)
	}
	if n := len(f.audit("event.archive", a.ID)); n != 1 {
		t.Errorf("%d event.archive rows", n)
	}

	if got := setArchived(t, officer, c.ID, true, future); got.Occurrences != 2 {
		t.Errorf("future: occurrences = %d", got.Occurrences)
	}
	if got, want := states(), []bool{true, false, true, true}; !slices.Equal(got, want) {
		t.Errorf("archived = %v, want %v", got, want)
	}
	if logged := f.audit("event.archive_series", c.ID); len(logged) != 1 || logged[0].After["archived"] != true || logged[0].After["occurrences"] != float64(2) || len(logged[0].After) != 2 {
		t.Errorf("event.archive_series rows = %+v", logged)
	}

	// Restoring from the second on skips what is already live.
	if got := setArchived(t, officer, b.ID, false, future); got.Occurrences != 2 {
		t.Errorf("restore: occurrences = %d", got.Occurrences)
	}
	if got, want := states(), []bool{true, false, false, false}; !slices.Equal(got, want) {
		t.Errorf("archived = %v, want %v", got, want)
	}
}

func TestSetArchivedIsNotFoundForAMissingEventAndWritesNothing(t *testing.T) {
	f := setup(t)
	_, err := f.as("officer").SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: "nope", Archived: ptr(true)}))
	rpctest.Refused(t, "a missing event", err, connect.CodeNotFound, "Event not found.")
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows", n)
	}
	_, err = f.as("officer").SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: "nope"}))
	failedWith(t, "no switch", err, connect.CodeInvalidArgument, "")
}

// archivedProbe is what a message asks the database as it goes out: whether the
// event is archived.
func (f *fixture) archivedProbe(id string) func() any {
	return func() any {
		var archived bool
		if err := f.pool.QueryRow(context.Background(), `SELECT "archivedAt" IS NOT NULL FROM buzz_event WHERE id = $1`, id).Scan(&archived); err != nil {
			return err.Error()
		}
		return archived
	}
}

func TestSetArchivedCancelsTheCalendarEntryOfWhoeverRSVPedAfterTheCommit(t *testing.T) {
	f := setup(t)
	u := f.users(3)
	f.event(spec{id: "cancel", title: "GBM 6", startsAt: clock.Add(48 * hour)})
	for _, id := range u {
		f.rsvp("cancel", id, clock)
	}
	f.optOut(u[1])
	f.mail.probe = f.archivedProbe("cancel")

	res := setArchived(t, f.as("officer"), "cancel", true, 0)
	if got := res.Invites; got.Sent != 2 || got.Skipped != 1 || got.Failed != 0 {
		t.Errorf("invites = %v", got)
	}
	sent := f.mail.messages()
	if len(sent) != 2 {
		t.Fatalf("sent %d messages, want 2", len(sent))
	}
	for _, m := range sent {
		if m.Invite.Method != "CANCEL" || !strings.HasPrefix(m.Subject, "Cancelled:") || m.Text != "GBM 6 is cancelled. It is off your calendar." {
			t.Errorf("message to %s: %q, %q, %s", m.To, m.Subject, m.Text, m.Invite.Method)
		}
	}
	for _, seen := range f.mail.seen {
		if seen != true {
			t.Errorf("a message went out while the database said archived = %v", seen)
		}
	}
}

func TestSetArchivedPutsTheEntryBackOnARestore(t *testing.T) {
	f := setup(t)
	f.users(2)
	f.event(spec{id: "back", startsAt: clock.Add(48 * hour), archived: true})
	f.rsvp("back", "u1", clock)
	f.rsvp("back", "u2", clock)
	f.mail.probe = f.archivedProbe("back")

	res := setArchived(t, f.as("officer"), "back", false, 0)
	if res.Invites.Sent != 2 {
		t.Errorf("invites = %v", res.Invites)
	}
	for _, m := range f.mail.messages() {
		if m.Invite.Method != "REQUEST" || !strings.HasPrefix(m.Subject, "Back on:") {
			t.Errorf("message to %s: %q, %s", m.To, m.Subject, m.Invite.Method)
		}
	}
	for _, seen := range f.mail.seen {
		if seen != false {
			t.Errorf("a message went out while the database said archived = %v", seen)
		}
	}
}

func TestSetArchivedLeavesAPastEventAlone(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "past", startsAt: clock.Add(-72 * hour)})
	f.rsvp("past", "ada", clock.Add(-day))
	f.svc.notify.Webhook = webhook
	res := setArchived(t, f.as("officer"), "past", true, 0)
	if res.Occurrences != 1 || res.Invites.Sent != 0 || res.Invites.Failed != 0 || res.Invites.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
		t.Errorf("answer = %v", res)
	}
	if len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("sent %v, posted %v", f.mail.messages(), f.web.posts)
	}
}

func TestSetArchivedPostsACancellationToTheChannelAfterTheCommit(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "chan", title: "Cookout", startsAt: clock.Add(48 * hour)})
	f.svc.notify.Webhook = webhook
	f.web.probe = f.archivedProbe("chan")

	res := setArchived(t, f.as("officer"), "chan", true, 0)
	if res.Invites.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("invites = %v", res.Invites)
	}
	if len(f.web.posts) != 1 || !strings.HasPrefix(f.web.posts[0], "Cancelled: Cookout (") || len(f.web.seen) != 1 || f.web.seen[0] != true {
		t.Errorf("posts %q, seen %v", f.web.posts, f.web.seen)
	}
}

func TestSetArchivedOfASeriesPostsOnceAndAddsUpWhatItSent(t *testing.T) {
	f := setup(t)
	rows := f.series("cancelled series", 3)
	f.rsvp(rows[0].ID, "ada", clock)
	f.rsvp(rows[1].ID, "ada", clock)
	f.rsvp(rows[2].ID, "bob", clock)
	f.svc.notify.Webhook = webhook

	res := setArchived(t, f.as("officer"), rows[0].ID, true, future)
	if res.Occurrences != 3 || res.Invites.Sent != 3 || res.Invites.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("answer = %v", res)
	}
	if len(f.web.posts) != 1 {
		t.Errorf("%d posts, want one", len(f.web.posts))
	}
}

func TestSetArchivedSendsNothingWhenTheAuditRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "rb", startsAt: clock.Add(48 * hour)})
	f.rsvp("rb", "ada", clock)
	f.svc.notify.Webhook = webhook
	f.refuse("buzz_audit_log", `action = 'event.archive'`)

	_, err := f.as("officer").SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: "rb", Archived: ptr(true)}))
	if err == nil {
		t.Fatal("the archive went through")
	}
	var archived bool
	f.scan(`SELECT "archivedAt" IS NOT NULL FROM buzz_event WHERE id = 'rb'`, nil, &archived)
	if archived || len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("archived %v, sent %v, posted %v", archived, f.mail.messages(), f.web.posts)
	}
}

// ports: events-v2b "revoking kills every code issued so far at once and writes an
// audit row"
func TestRegenerateCodeKillsEveryCodeIssuedSoFarAndWritesAnAuditRow(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "gbm", title: "GBM 7", key: "OLDKEY23", startsAt: clock.Add(-hour)})
	f.user("late", "MEMBER", "Late")
	old := live(t, "gbm", "OLDKEY23")
	if mustPeek(t, f.as("ada"), old) == nil {
		t.Fatal("the code was not accepted before it was revoked, so this checks nothing")
	}

	res, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "gbm"}))
	if err != nil || res.Msg.Id != "gbm" {
		t.Fatalf("regenerate: %v, %v", res, err)
	}

	if got := mustPeek(t, f.as("late"), old); got != nil {
		t.Errorf("a code issued before the revocation still names %v", got)
	}
	key := f.storedKey("gbm")
	if key == "OLDKEY23" {
		t.Fatal("the stored key did not change")
	}
	if got := mustPeek(t, f.as("late"), live(t, "gbm", key)); got == nil || got.Title != "GBM 7" {
		t.Errorf("the new code names %v", got)
	}
	logged := f.audit("event.revoke_codes", "gbm")
	if len(logged) != 1 || logged[0].Actor != "officer" || logged[0].Label != "GBM 7" || logged[0].Before != nil || logged[0].After != nil {
		t.Errorf("audit rows = %+v", logged)
	}
	if strings.Contains(res.Msg.String(), key) {
		t.Errorf("the answer holds the key: %v", res.Msg)
	}
}

// ports: event-router.test.ts "check-in code generation (through event.regenerateCode)"
func TestRegenerateCodeDrawsAFreshKeyOfTheAlphabetEveryTime(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	seen := map[string]bool{}
	for i := range 12 {
		// The limit is per minute; the key is what is under test.
		f.exec(`DELETE FROM buzz_rate_limit`)
		if _, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "e"})); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		key := f.storedKey("e")
		if len(key) != checkincode.KeyLength || strings.Trim(key, checkincode.Alphabet) != "" {
			t.Fatalf("key %q is not %d characters of the alphabet", key, checkincode.KeyLength)
		}
		seen[key] = true
	}
	if len(seen) != 12 {
		t.Errorf("%d distinct keys of 12 calls: regenerating has to draw a new key", len(seen))
	}
}

func TestRegenerateCodeTakesTheOfficersTokensUnderTheTypeScriptsKey(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	officer := f.as("officer")
	call := func() error {
		_, err := officer.RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "e"}))
		return err
	}
	for i := range 10 {
		if err := call(); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	rpctest.Refused(t, "the 11th call in a minute", call(), connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	var n int
	f.scan(`SELECT sum(count) FROM buzz_rate_limit WHERE key = 'regenerate-code:officer'`, nil, &n)
	if n != 11 {
		t.Errorf("the row of regenerate-code:officer counts %d, want 11 (a refused hit stays counted)", n)
	}
	if got := f.count(`SELECT count(*) FROM buzz_rate_limit WHERE key <> 'regenerate-code:officer'`); got != 0 {
		t.Errorf("%d rows of other keys", got)
	}
}

func TestRegenerateCodeIsNotFoundForAMissingEvent(t *testing.T) {
	f := setup(t)
	_, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "nope"}))
	rpctest.Refused(t, "a missing event", err, connect.CodeNotFound, "Event not found.")
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows", n)
	}
}

func TestRegenerateCodeDrawsAgainWhenTheKeyIsTakenAndGivesUpAfterFive(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", key: "MINE2345", startsAt: clock.Add(day)})
	f.event(spec{id: "other", key: "TAKEN234", startsAt: clock.Add(day)})
	draws := []string{"TAKEN234", "TAKEN234", "FREE2345"}
	f.svc.newKey = func() (string, error) {
		k := draws[0]
		if len(draws) > 1 {
			draws = draws[1:]
		}
		return k, nil
	}
	if _, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "e"})); err != nil {
		t.Fatal(err)
	}
	if got := f.storedKey("e"); got != "FREE2345" {
		t.Errorf("key = %q, want the third draw", got)
	}
	// A taken key rolled its attempt back, audit row included: one row, not three.
	if n := len(f.audit("event.revoke_codes", "e")); n != 1 {
		t.Errorf("%d audit rows, want one", n)
	}

	f.svc.newKey = func() (string, error) { return "TAKEN234", nil }
	_, err := f.as("officer").RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "e"}))
	rpctest.Refused(t, "five taken keys", err, connect.CodeInternal, "Could not revoke that code.")
	if got := f.storedKey("e"); got != "FREE2345" {
		t.Errorf("key = %q: a call that gave up changed it", got)
	}
}

// ports: events-v2b "serves the officer screen the same code the door accepts, and
// officers only"
func TestPresentCodeIsTheCodeTheDoorAccepts(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "present", title: "GBM 8", key: "PRESENT2", startsAt: clock.Add(-hour)})
	res, err := f.as("officer").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "present"}))
	if err != nil {
		t.Fatal(err)
	}
	shown := res.Msg
	if want := live(t, "present", "PRESENT2"); shown.Code != want {
		t.Errorf("code = %q, want %q", shown.Code, want)
	}
	if got := mustPeek(t, f.as("ada"), shown.Code); got == nil || got.Title != "GBM 8" || !got.CheckInOpen {
		t.Errorf("the door answers %v for the code on the screen", got)
	}

}

// The deprecated fields of PresentCode still answer, for a portal tab opened
// before the code went static: it asks again when windowEndsAt comes, so a zero
// there would make it ask every 400 ms for as long as the tab stays open.
//
//nolint:staticcheck // SA1019: reads the deprecated fields, which is the point.
func TestPresentCodeStillAnswersTheDeprecatedWindowFieldsForAnOldTab(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "present", key: "PRESENT2", startsAt: clock})
	res, err := f.as("officer").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "present"}))
	if err != nil {
		t.Fatal(err)
	}
	shown := res.Msg
	now := float64(clock.UnixMilli())
	if shown.ServerNow != now || shown.WindowMs != 30000 || shown.WindowEndsAt != now+30000 {
		t.Errorf("serverNow %v, windowEndsAt %v, windowMs %d; want the clock %v, 30 s after it, and 30000", shown.ServerNow, shown.WindowEndsAt, shown.WindowMs, now)
	}
}

// The code Go shows is static: the same MAC whatever the time, until the key is
// regenerated. The vectors are the ones the TypeScript returned, frozen.
func TestPresentCodeIsWhatTheTypeScriptShowed(t *testing.T) {
	f := setup(t)
	officer := f.as("officer")
	for _, v := range []struct {
		eventID, key string
		at           int64
		want         string
	}{
		{"event-1", "ABCD2345", 1795561200000, "ABCD23452362MKB6"},
		{"event-1", "ABCD2345", 1795561230000, "ABCD23452362MKB6"},
		{"event-2", "ABCD2345", 1795561200000, "ABCD2345MC3E3K83"},
		{"5b1c3e0a-7f4d-4a8e-9a53-0d2f6c1b9e77", "SASEGT26", 1800037829999, "SASEGT2624BMESFE"},
		{"5b1c3e0a-7f4d-4a8e-9a53-0d2f6c1b9e77", "SASEGT26", 1800037830000, "SASEGT2624BMESFE"},
		{"e", "K", 0, "K7PQCHEKV"},
	} {
		f.exec(`DELETE FROM buzz_event`)
		f.event(spec{id: v.eventID, key: v.key, startsAt: clock})
		f.svc.clock = func() time.Time { return time.UnixMilli(v.at) }
		res, err := officer.PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: v.eventID}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.Code != v.want {
			t.Errorf("PresentCode(%s, %s, %d) = %q, want %q", v.eventID, v.key, v.at, res.Msg.Code, v.want)
		}
	}
}

func TestPresentCodeIsNotFoundForAMissingEventAndFailsClosedWithoutASecret(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock})
	officer := f.as("officer")

	_, err := officer.PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "nope"}))
	rpctest.Refused(t, "a missing event", err, connect.CodeNotFound, "Event not found.")

	// Falling back to a constant would make every code forgeable.
	f.svc.authSecret = func() string { return "" }
	res, err := officer.PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "e"}))
	rpctest.Refused(t, "no AUTH_SECRET", err, connect.CodeInternal, "Check-in is not configured on this deployment.")
	if res != nil {
		t.Errorf("answered %v", res)
	}
}
