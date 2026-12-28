// ports: tests/integration/rsvp.integration.test.ts (the RSVP, the calendar
// emails, the refusals), the "capacity and the waitlist" and "a preview running
// ahead of migration 0018" cases of tests/integration/events-v2b.integration.test.ts,
// and "stays in step with event.rsvp and event.cancelRsvp" of
// rsvp-status.integration.test.ts.
package event

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func rsvp(c buzzv1connect.EventServiceClient, eventID string) (*buzzv1.EventServiceRsvpResponse, error) {
	res, err := c.Rsvp(context.Background(), req(&buzzv1.EventServiceRsvpRequest{EventId: eventID}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func cancelRsvp(c buzzv1connect.EventServiceClient, eventID string) (*buzzv1.EventServiceCancelRsvpResponse, error) {
	res, err := c.CancelRsvp(context.Background(), req(&buzzv1.EventServiceCancelRsvpRequest{EventId: eventID}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func mustRsvp(t *testing.T, c buzzv1connect.EventServiceClient, eventID string) *buzzv1.EventServiceRsvpResponse {
	t.Helper()
	res, err := rsvp(c, eventID)
	if err != nil {
		t.Fatalf("rsvp to %s: %v", eventID, err)
	}
	return res
}

func mustCancel(t *testing.T, c buzzv1connect.EventServiceClient, eventID string) *buzzv1.EventServiceCancelRsvpResponse {
	t.Helper()
	res, err := cancelRsvp(c, eventID)
	if err != nil {
		t.Fatalf("cancel %s: %v", eventID, err)
	}
	return res
}

// ticking is a clock that moves on 10 ms each time it is read, so members who
// take a place in a line one after the other are in it in that order. Under one
// frozen instant they would all join at once.
func (f *fixture) ticking() {
	var n atomic.Int64
	f.svc.clock = func() time.Time { return clock.Add(time.Duration(n.Add(1)) * 10 * time.Millisecond) }
}

func (m *fakeMail) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent, m.seen = nil, nil
}

// holds says whether the member has a seat at the event right now, as the
// database stands.
func (f *fixture) holds(eventID, userID string) bool {
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2`, eventID, userID).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func icsLine(content, prefix string) string {
	for line := range strings.SplitSeq(content, "\r\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func upcomingBy(t *testing.T, c buzzv1connect.EventServiceClient, id string) *buzzv1.EventUpcoming {
	t.Helper()
	for _, e := range upcoming(t, c) {
		if e.Id == id {
			return e
		}
	}
	t.Fatalf("%s is not in the upcoming list", id)
	return nil
}

// --------------------------------------------------------------------- rsvp

func TestRsvpRecordsOnceShowsItToTheMemberAndTheOfficerAndCancelsIt(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "future", startsAt: clock.Add(48 * hour)})
	ada := f.as("ada")

	first := mustRsvp(t, ada, "future")
	if first.EventId != "future" || !first.Rsvped || first.Waitlisted || first.WaitlistPosition != nil {
		t.Errorf("answer = %v", first)
	}
	mustRsvp(t, ada, "future") // a repeat changes nothing

	if got := f.going("future"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v", got)
	}
	if e := upcomingBy(t, ada, "future"); e.RsvpedAt == nil {
		t.Error("upcoming does not show the RSVP")
	}
	var seen bool
	for _, e := range home(t, ada).Upcoming {
		seen = seen || (e.Id == "future" && e.RsvpedAt != nil)
	}
	if !seen {
		t.Error("home does not show the RSVP")
	}
	if got := getByID(t, f.as("officer"), "future").Rsvps; len(got) != 1 || got[0].UserId != "ada" {
		t.Errorf("the officer sees %v", got)
	}

	if res := mustCancel(t, ada, "future"); res.EventId != "future" || res.Rsvped {
		t.Errorf("cancel answered %v", res)
	}
	if e := upcomingBy(t, ada, "future"); e.RsvpedAt != nil {
		t.Error("upcoming still shows the RSVP after the cancel")
	}
}

// ports: rsvp-status "stays in step with event.rsvp and event.cancelRsvp"
func TestMyRsvpsStaysInStepWithRsvpAndCancelRsvp(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "notGoing", startsAt: clock.Add(day)})
	ada := f.as("ada")
	mustRsvp(t, ada, "notGoing")
	if got := myRsvps(t, ada, "notGoing"); !slices.Equal(got, []string{"notGoing"}) {
		t.Errorf("after rsvp: %v", got)
	}
	mustCancel(t, ada, "notGoing")
	if got := myRsvps(t, ada, "notGoing"); len(got) != 0 {
		t.Errorf("after cancel: %v", got)
	}
}

func TestRsvpSendsOneInviteAndCancelOneCancellationForTheSameEntry(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "future", title: "GBM 6", startsAt: clock.Add(48 * hour), location: "Klaus 1456", description: "Come, eat"})
	ada := f.as("ada")

	if res := mustRsvp(t, ada, "future"); !res.Invited || !res.Rsvped {
		t.Errorf("rsvp answered %v", res)
	}
	if res := mustRsvp(t, ada, "future"); res.Invited {
		t.Error("a repeat RSVP sent a second invite")
	}
	if res := mustCancel(t, ada, "future"); !res.Uninvited {
		t.Errorf("cancel answered %v", res)
	}
	if res := mustCancel(t, ada, "future"); res.Uninvited {
		t.Error("a second cancel sent a second cancellation")
	}

	sent := f.mail.messages()
	if len(sent) != 2 {
		t.Fatalf("sent %d messages, want a REQUEST and a CANCEL: %+v", len(sent), sent)
	}
	invite, cancel := sent[0], sent[1]
	if invite.To != "ada@gatech.edu" || cancel.To != "ada@gatech.edu" {
		t.Errorf("sent to %s and %s", invite.To, cancel.To)
	}
	if invite.Invite.Method != "REQUEST" || invite.Subject != "You're going: GBM 6" || invite.Text != "See you at GBM 6. It's on your calendar." {
		t.Errorf("the invite: %s %q %q", invite.Invite.Method, invite.Subject, invite.Text)
	}
	if cancel.Invite.Method != "CANCEL" || cancel.Subject != "Cancelled: GBM 6" || cancel.Text != "Your RSVP for GBM 6 is cancelled." {
		t.Errorf("the cancellation: %s %q %q", cancel.Invite.Method, cancel.Subject, cancel.Text)
	}
	if uid := icsLine(invite.Invite.Content, "UID:"); uid == "" || uid != icsLine(cancel.Invite.Content, "UID:") {
		t.Errorf("the entries differ: %q and %q", uid, icsLine(cancel.Invite.Content, "UID:"))
	}
	for _, line := range []string{"SUMMARY:GBM 6", "LOCATION:Klaus 1456", `DESCRIPTION:Come\, eat`, "STATUS:CONFIRMED"} {
		if !strings.Contains(invite.Invite.Content, line) {
			t.Errorf("the invite lacks %q:\n%s", line, invite.Invite.Content)
		}
	}
	if !strings.Contains(cancel.Invite.Content, "STATUS:CANCELLED") {
		t.Errorf("the cancellation is not cancelled:\n%s", cancel.Invite.Content)
	}
}

func TestRsvpStillSavesTheSeatWhenNoMailAccountIsSet(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "future", startsAt: clock.Add(48 * hour)})
	f.svc.notify.Mail = nil
	ada := f.as("ada")

	if res := mustRsvp(t, ada, "future"); !res.Rsvped || res.Invited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("future"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v", got)
	}
	if res := mustCancel(t, ada, "future"); res.Uninvited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("future"); len(got) != 0 {
		t.Errorf("going = %v", got)
	}
}

// A service with no notifier holds the zero one, which counts every email as not
// sent and never panics.
func TestRsvpAndCancelOnAServiceWithNoNotifierSendNothing(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "future", startsAt: clock.Add(48 * hour), seats: 1})
	f.svc.notify = &notify.Notifier{}
	mustRsvp(t, f.as("ada"), "future")
	mustRsvp(t, f.as("bob"), "future")
	if res := mustCancel(t, f.as("ada"), "future"); res.Uninvited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("future"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v: the promotion still happens, its notice does not", got)
	}
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

func TestRsvpRefusesACampusListingButKeepsAndCancelsOneAlreadyMade(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "fair", startsAt: clock.Add(48 * hour), disabled: true})
	f.exec(`UPDATE buzz_event SET "pointsValue" = 0 WHERE id = 'fair'`)
	f.rsvp("fair", "bob", clock.Add(-hour))
	ada, bob := f.as("ada"), f.as("bob")

	if e := upcomingBy(t, ada, "fair"); e.RsvpOpen {
		t.Error("a listing is open to RSVPs")
	}
	_, err := rsvp(ada, "fair")
	rpctest.Refused(t, "listing", err, connect.CodeInvalidArgument, "This event takes no RSVPs.")
	// A repeat is still a no-op, and the seat can still be given up.
	mustRsvp(t, bob, "fair")
	if e := upcomingBy(t, bob, "fair"); e.RsvpedAt == nil {
		t.Error("an RSVP made before is not shown")
	}
	mustCancel(t, bob, "fair")
	if got := f.going("fair"); len(got) != 0 {
		t.Errorf("going = %v", got)
	}

	// Somebody came, so it was SASE's own event.
	f.checkInBy("fair", "cy", "manual", 0, clock)
	mustRsvp(t, ada, "fair")
}

func TestRsvpRefusesAnEventThatHasStartedIsArchivedOrIsNotThereAndASignedOutCaller(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "future", startsAt: clock.Add(48 * hour)})
	f.event(spec{id: "started", startsAt: clock.Add(-hour), seats: 1})
	f.event(spec{id: "archived", startsAt: clock.Add(48 * hour), seats: 1, archived: true})
	ada := f.as("ada")

	if e := upcomingBy(t, ada, "future"); !e.RsvpOpen {
		t.Error("an event ahead is not open to RSVPs")
	}
	if e := upcomingBy(t, ada, "started"); e.RsvpOpen {
		t.Error("an event that has started is open to RSVPs")
	}
	_, err := rsvp(ada, "started")
	rpctest.Refused(t, "started", err, connect.CodeInvalidArgument, "This event has already started.")
	_, err = rsvp(ada, "archived")
	rpctest.Refused(t, "archived", err, connect.CodeNotFound, "Event not found.")
	_, err = rsvp(ada, "nonesuch")
	rpctest.Refused(t, "nonesuch", err, connect.CodeNotFound, "Event not found.")
	_, err = rsvp(f.anonymous(), "future")
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a signed-out caller got %v", err)
	}
	_, err = rsvp(ada, "")
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty id got %v", err)
	}
	// Refused, with or without a waitlist to join.
	for _, id := range []string{"started", "archived"} {
		if got := len(f.going(id)) + len(f.waiting(id)); got != 0 {
			t.Errorf("%s: %d rows written by refused RSVPs", id, got)
		}
	}
}

// RSVPs close at the start, to the millisecond: an event that starts this very
// millisecond has started.
func TestRsvpClosesAtTheStartInWholeMilliseconds(t *testing.T) {
	f := setup(t)
	f.at(clock.Add(500 * time.Microsecond))
	f.event(spec{id: "now", startsAt: clock})
	f.event(spec{id: "next", startsAt: clock.Add(time.Millisecond)})
	_, err := rsvp(f.as("ada"), "now")
	failedWith(t, "an event that starts this millisecond", err, connect.CodeInvalidArgument, "This event has already started.")
	mustRsvp(t, f.as("ada"), "next")
}

// ----------------------------------------------------- capacity and the waitlist

func TestRsvpSeatsMembersUpToCapacityThenQueuesThemInOrder(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(2)
	f.event(spec{id: "e", startsAt: clock.Add(2 * day), seats: 2})

	for _, who := range []string{"ada", "bob"} {
		if res := mustRsvp(t, f.as(who), "e"); !res.Rsvped || res.Waitlisted {
			t.Errorf("%s: %v", who, res)
		}
	}
	cy := mustRsvp(t, f.as("cy"), "e")
	if cy.Rsvped || !cy.Waitlisted || cy.GetWaitlistPosition() != 1 || cy.Invited {
		t.Errorf("cy: %v", cy)
	}
	if first := mustRsvp(t, f.as(u[0]), "e"); !first.Waitlisted || first.GetWaitlistPosition() != 2 {
		t.Errorf("%s: %v", u[0], first)
	}
	// Asking again changes nothing and keeps the place.
	if again := mustRsvp(t, f.as("cy"), "e"); !again.Waitlisted || again.GetWaitlistPosition() != 1 {
		t.Errorf("cy again: %v", again)
	}
	if got := f.going("e"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("e"); !slices.Equal(got, []string{"cy", u[0]}) {
		t.Errorf("waiting = %v", got)
	}

	if got := rsvpState(t, f.as("cy"), "e"); len(got.Going) != 0 || len(got.Full) != 0 || len(got.Waitlisted) != 1 || got.Waitlisted[0].Position != 1 {
		t.Errorf("state of cy: %v", got)
	}
	if got := rsvpState(t, f.as(u[1]), "e"); !slices.Equal(got.Full, []string{"e"}) {
		t.Errorf("state of a member with no place: %v", got)
	}
	if got := rsvpState(t, f.as("ada"), "e"); !slices.Equal(got.Going, []string{"e"}) || len(got.Waitlisted) != 0 || len(got.Full) != 0 {
		t.Errorf("state of ada: %v", got)
	}
	if e := upcomingBy(t, f.as("cy"), "e"); e.GetSeatsLeft() != 0 || !e.Full || e.GetWaitlistPosition() != 1 {
		t.Errorf("upcoming for cy: seats left %v, full %v, place %v", e.SeatsLeft, e.Full, e.WaitlistPosition)
	}
	wl := getByID(t, f.as("officer"), "e").Waitlist
	if got := idsOf(wl, (*buzzv1.EventSignup).GetUserId); !slices.Equal(got, []string{"cy", u[0]}) {
		t.Errorf("the officer's waitlist = %v", got)
	}
}

// ports: events-v2b "promotes the first waiter when a seat is freed, and tells
// them even if event emails are off"
func TestCancelPromotesTheFirstWaiterAndTellsThemAfterTheCommitWhateverTheyChose(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day), seats: 2})
	// cy has event emails switched off: a promotion still has to reach them.
	f.optOut("cy")
	for _, who := range []string{"ada", "bob", "cy", u[0]} {
		mustRsvp(t, f.as(who), "e")
	}
	f.mail.reset()
	// At the moment each message goes out the database must already say what the
	// cancel did: ada has no seat and cy has one. A message sent inside the
	// transaction would see neither from another connection.
	f.mail.probe = func() any { return [2]bool{f.holds("e", "ada"), f.holds("e", "cy")} }

	res := mustCancel(t, f.as("ada"), "e")
	if !res.Uninvited {
		t.Errorf("answer = %v", res)
	}

	if got := f.going("e"); !slices.Equal(got, []string{"bob", "cy"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("e"); !slices.Equal(got, []string{u[0]}) {
		t.Errorf("waiting = %v", got)
	}
	var toCy, toWaiter, toAda []string
	for _, m := range f.mail.messages() {
		switch m.To {
		case "cy@gatech.edu":
			toCy = append(toCy, m.Invite.Method+" "+m.Subject)
		case u[0] + "@gatech.edu":
			toWaiter = append(toWaiter, m.Subject)
		case "ada@gatech.edu":
			toAda = append(toAda, m.Invite.Method)
		}
	}
	if !slices.Equal(toCy, []string{"REQUEST A seat opened: you're going to Dinner"}) {
		t.Errorf("sent to cy: %v", toCy)
	}
	if len(toWaiter) != 0 {
		t.Errorf("the member still waiting was mailed %v", toWaiter)
	}
	if !slices.Equal(toAda, []string{"CANCEL"}) {
		t.Errorf("sent to ada: %v", toAda)
	}
	if len(f.mail.seen) != 2 {
		t.Fatalf("%d messages went out, want 2", len(f.mail.seen))
	}
	for _, seen := range f.mail.seen {
		if seen != [2]bool{false, true} {
			t.Errorf("a message went out while ada held a seat: %v, cy held one: %v", seen.([2]bool)[0], seen.([2]bool)[1])
		}
	}
	// Nothing for the channel: a promotion concerns one member.
	if len(f.web.posts) != 0 {
		t.Errorf("posted %v", f.web.posts)
	}

	// Cancelling again frees nothing and promotes nobody.
	f.mail.reset()
	if again := mustCancel(t, f.as("ada"), "e"); again.Uninvited {
		t.Errorf("a second cancel answered %v", again)
	}
	if got := f.going("e"); !slices.Equal(got, []string{"bob", "cy"}) {
		t.Errorf("going after a second cancel = %v", got)
	}
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("a second cancel sent %v", got)
	}
}

func TestCancelPromotesInLineOrderAndAPromotionDoesNotFailTheCancelWhenItsMailBounces(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", startsAt: clock.Add(2 * day), seats: 1})
	for _, who := range []string{"ada", "bob", "cy"} {
		mustRsvp(t, f.as(who), "e")
	}
	f.mail.rejected["bob@gatech.edu"] = true
	if res := mustCancel(t, f.as("ada"), "e"); !res.Uninvited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("e"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v, want the first in line, whose mail bounced", got)
	}
	if got := f.waiting("e"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("waiting = %v", got)
	}
}

// A member can leave the line without freeing or taking a seat.
func TestCancelLetsAWaitingMemberLeaveTheLineWithoutFreeingASeat(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", startsAt: clock.Add(2 * day), seats: 1})
	for _, who := range []string{"ada", "bob", "cy"} {
		mustRsvp(t, f.as(who), "e")
	}
	f.mail.reset()
	res := mustCancel(t, f.as("bob"), "e")
	if res.Uninvited {
		t.Errorf("a waiting member was sent a cancellation of an entry they never had: %v", res)
	}
	if got := f.going("e"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("e"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("waiting = %v", got)
	}
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// ports: events-v2b "gives two simultaneous cancels two different waiters, none
// lost or doubled"
func TestTwoSimultaneousCancelsGiveTwoDifferentWaitersTheirSeatsNoneLostOrDoubled(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(2)
	for round, id := range []string{"r0", "r1", "r2", "r3", "r4"} {
		f.event(spec{id: id, startsAt: clock.Add(2 * day), seats: 2})
		who := []string{"ada", "bob", "cy", u[0], u[1]}
		for _, w := range who {
			mustRsvp(t, f.as(w), id)
		}
		var wg sync.WaitGroup
		for _, w := range who[:2] {
			wg.Go(func() {
				if _, err := cancelRsvp(f.as(w), id); err != nil {
					t.Errorf("round %d: %s: %v", round, w, err)
				}
			})
		}
		wg.Wait()
		if got := f.going(id); !slices.Equal(got, []string{"cy", u[0]}) {
			t.Fatalf("round %d: going = %v", round, got)
		}
		if got := f.waiting(id); !slices.Equal(got, []string{u[1]}) {
			t.Fatalf("round %d: waiting = %v", round, got)
		}
	}
}

// ports: events-v2b "settles a cancel racing a new RSVP the same way whichever
// lands first"
func TestACancelRacingANewRsvpSettlesTheSameWayWhicheverLandsFirst(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	for round := range 20 {
		f.exec(`DELETE FROM buzz_rate_limit`) // ada takes two tokens a round, 20 are allowed a minute
		id := "race" + string(rune('a'+round))
		f.event(spec{id: id, startsAt: clock.Add(2 * day), seats: 2})
		for _, who := range []string{"ada", "bob", "cy"} {
			mustRsvp(t, f.as(who), id)
		}
		// cy waits. ada leaves while the newcomer arrives.
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := cancelRsvp(f.as("ada"), id); err != nil {
				t.Errorf("round %d: cancel: %v", round, err)
			}
		})
		wg.Go(func() {
			if _, err := rsvp(f.as(u[0]), id); err != nil {
				t.Errorf("round %d: rsvp: %v", round, err)
			}
		})
		wg.Wait()
		if got := f.going(id); !slices.Equal(got, []string{"bob", "cy"}) {
			t.Fatalf("round %d: going = %v", round, got)
		}
		if got := f.waiting(id); !slices.Equal(got, []string{u[0]}) {
			t.Fatalf("round %d: waiting = %v", round, got)
		}
	}
}

// ports: events-v2b "never oversells the last seats under a rush of RSVPs"
func TestARushOfRsvpsNeverOversellsTheSeatsAndNumbersTheLineOneToN(t *testing.T) {
	f := setup(t)
	f.ticking()
	people := f.users(6)
	for round, id := range []string{"rush1", "rush2", "rush3"} {
		f.event(spec{id: id, startsAt: clock.Add(2 * day), seats: 2})
		results := make([]*buzzv1.EventServiceRsvpResponse, len(people))
		var wg sync.WaitGroup
		for i, who := range people {
			wg.Go(func() { results[i], _ = rsvp(f.as(who), id) })
		}
		wg.Wait()

		var seated int
		var places []int
		for _, r := range results {
			if r == nil {
				t.Fatalf("round %d: a call failed", round)
			}
			if r.Rsvped {
				seated++
			}
			if r.Waitlisted {
				places = append(places, int(r.GetWaitlistPosition()))
			}
		}
		slices.Sort(places)
		if seated != 2 || !slices.Equal(places, []int{1, 2, 3, 4}) {
			t.Fatalf("round %d: %d seated, places %v; want 2 seated and 1 to 4 in line", round, seated, places)
		}
		if got := len(f.going(id)); got != 2 {
			t.Fatalf("round %d: %d rows hold a seat", round, got)
		}
		if got := len(f.waiting(id)); got != 4 {
			t.Fatalf("round %d: %d rows wait", round, got)
		}
	}
}

// ports: events-v2b "refuses RSVPs for an archived or started event, waitlist or
// not"
func TestRsvpRefusesAnArchivedOrStartedEventWhoseSeatsAreAllTaken(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "closed", startsAt: clock.Add(day), seats: 1})
	f.event(spec{id: "begun", startsAt: clock.Add(-hour), seats: 1})
	f.rsvp("closed", "ada", clock.Add(-hour))
	f.rsvp("begun", "ada", clock.Add(-2*hour))
	f.exec(`UPDATE buzz_event SET "archivedAt" = $1 WHERE id = 'closed'`, clock)

	_, err := rsvp(f.as("bob"), "closed")
	failedWith(t, "archived", err, connect.CodeNotFound, "Event not found.")
	_, err = rsvp(f.as("bob"), "begun")
	failedWith(t, "started", err, connect.CodeInvalidArgument, "This event has already started.")
	for _, id := range []string{"closed", "begun"} {
		if got := f.waiting(id); len(got) != 0 {
			t.Errorf("%s: waiting = %v", id, got)
		}
	}
}

// ports: events-v2b "keeps RSVPs, cancels and the officer pages working when the
// new tables are absent": a preview runs this build before its migration.
func TestRsvpAndCancelKeepWorkingWhenTheWaitlistTableIsAbsent(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "ahead", startsAt: clock.Add(day), seats: 1})
	mustRsvp(t, f.as("ada"), "ahead")
	f.exec(`DROP TABLE buzz_event_waitlist`)

	// Full, and no waitlist to join: the member is seated as before the feature.
	if res := mustRsvp(t, f.as("bob"), "ahead"); !res.Rsvped || res.Waitlisted {
		t.Errorf("bob: %v", res)
	}
	mustCancel(t, f.as("bob"), "ahead")
	mustCancel(t, f.as("ada"), "ahead")
	if got := f.going("ahead"); len(got) != 0 {
		t.Errorf("going = %v", got)
	}
}

// ------------------------------------------------------------ the millisecond

// A JavaScript Date holds milliseconds, so the TypeScript's waitlist counts a
// row stored with microseconds one place short. Every row an RSVP, a waitlist
// join or a promotion writes is a whole millisecond, the one the call read.
func TestRsvpWaitlistAndPromotionStoreWholeMilliseconds(t *testing.T) {
	f := setup(t)
	at := clock.Add(123456 * time.Nanosecond) // 0.123456 ms past the second
	f.at(at)
	f.event(spec{id: "ms", startsAt: clock.Add(day), seats: 1})
	mustRsvp(t, f.as("ada"), "ms")
	if res := mustRsvp(t, f.as("bob"), "ms"); !res.Waitlisted || res.GetWaitlistPosition() != 1 {
		t.Fatalf("bob: %v", res)
	}
	whole := func(table, user string) (ok bool, got time.Time) {
		f.scan(`SELECT "createdAt" = date_trunc('milliseconds', "createdAt"), "createdAt" FROM `+table+` WHERE "eventId" = 'ms' AND "userId" = $1`, []any{user}, &ok, &got)
		return ok, got
	}
	if ok, got := whole("buzz_event_rsvp", "ada"); !ok || !got.Equal(clock) {
		t.Errorf("the RSVP was stored at %v, want %v exactly", got, clock)
	}
	if ok, got := whole("buzz_event_waitlist", "bob"); !ok || !got.Equal(clock) {
		t.Errorf("the place in line was stored at %v, want %v exactly", got, clock)
	}

	mustCancel(t, f.as("ada"), "ms")
	if ok, got := whole("buzz_event_rsvp", "bob"); !ok || !got.Equal(clock) {
		t.Errorf("the promoted seat was stored at %v, want %v exactly", got, clock)
	}
}

// A line made of rows the TypeScript wrote and rows Go wrote is numbered by when
// each joined, to the millisecond.
func TestTheWaitlistPlaceCountsRowsOfBothBackendsAlike(t *testing.T) {
	f := setup(t)
	f.users(1)
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 1})
	f.rsvp("e", "ada", clock.Add(-hour))
	// What a TypeScript RSVP stores: a Date, to the millisecond.
	f.wait("e", "bob", clock.Add(1*time.Millisecond))
	f.wait("e", "cy", clock.Add(2*time.Millisecond))
	f.at(clock.Add(10*time.Millisecond + 400*time.Microsecond))

	res := mustRsvp(t, f.as("u1"), "e")
	if !res.Waitlisted || res.GetWaitlistPosition() != 3 {
		t.Errorf("u1: %v", res)
	}
	for who, want := range map[string]int32{"bob": 1, "cy": 2, "u1": 3} {
		if got := rsvpState(t, f.as(who), "e"); len(got.Waitlisted) != 1 || got.Waitlisted[0].Position != want {
			t.Errorf("%s: %v, want place %d", who, got, want)
		}
	}
}

// ---------------------------------------------------------- the edges of a cancel

func TestCancelOfAnEventThatIsNotThereOrAnEventTheMemberIsNotInChangesNothing(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	f.rsvp("e", "ada", clock)
	for _, id := range []string{"nonesuch", "e"} {
		res := mustCancel(t, f.as("bob"), id)
		if res.EventId != id || res.Rsvped || res.Uninvited {
			t.Errorf("%s: %v", id, res)
		}
	}
	if got := f.going("e"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v: bob cancelled ada's RSVP", got)
	}
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

func TestCancelLeavesAnArchivedEventAndTellsTheMember(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "off", startsAt: clock.Add(day), archived: true})
	f.rsvp("off", "ada", clock)
	if res := mustCancel(t, f.as("ada"), "off"); !res.Uninvited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("off"); len(got) != 0 {
		t.Errorf("going = %v", got)
	}
}

// Nobody can RSVP to an event that has started, so nobody is moved onto a seat
// to one.
func TestCancelPromotesNobodyForAnEventThatHasStarted(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "begun", startsAt: clock.Add(-hour), seats: 1})
	f.rsvp("begun", "ada", clock.Add(-day))
	f.wait("begun", "bob", clock.Add(-day))
	mustCancel(t, f.as("ada"), "begun")
	if got := f.going("begun"); len(got) != 0 {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("begun"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("waiting = %v", got)
	}
}

// With the limit lifted everybody waiting has a seat, so a cancel moves them all.
func TestCancelOnAnEventWhoseLimitWasLiftedMovesEveryoneWaitingUp(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "free", startsAt: clock.Add(day)})
	f.rsvp("free", "ada", clock.Add(-3*hour))
	f.wait("free", "bob", clock.Add(-2*hour))
	f.wait("free", "cy", clock.Add(-hour))
	mustCancel(t, f.as("ada"), "free")
	if got := f.going("free"); !slices.Equal(got, []string{"bob", "cy"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("free"); len(got) != 0 {
		t.Errorf("waiting = %v", got)
	}
}

// ---------------------------------------------------- limits and who is who

// ports: rate-limit keys of rate-limit.ts: rsvp:<id>, 20 a minute, which rsvp and
// cancelRsvp share.
func TestRsvpAndCancelShareTheCallersTwentyTokensUnderTheTypeScriptsKey(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	ada := f.as("ada")
	for i := range 10 {
		if _, err := rsvp(ada, "e"); err != nil {
			t.Fatalf("rsvp %d: %v", i+1, err)
		}
		if _, err := cancelRsvp(ada, "e"); err != nil {
			t.Fatalf("cancel %d: %v", i+1, err)
		}
	}
	_, err := rsvp(ada, "e")
	rpctest.Refused(t, "the 21st call in a minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	_, err = cancelRsvp(ada, "e")
	rpctest.Refused(t, "the 22nd, a cancel", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	var n int
	f.scan(`SELECT sum(count) FROM buzz_rate_limit WHERE key = 'rsvp:ada'`, nil, &n)
	if n != 22 {
		t.Errorf("the row of rsvp:ada counts %d, want 22", n)
	}
	// The only other key is the hourly budget of the emails these actions send
	// (see TestRsvpAndCancelSendOnlyFourCalendarEmailsAnHourButKeepWorking), one hit for each of
	// the 20 that got past the first limit.
	if got := f.count(`SELECT count(*) FROM buzz_rate_limit WHERE key NOT IN ('rsvp:ada', 'invite-mail:ada')`); got != 0 {
		t.Errorf("%d rows of other keys", got)
	}
	f.scan(`SELECT sum(count) FROM buzz_rate_limit WHERE key = 'invite-mail:ada'`, nil, &n)
	if n != 20 {
		t.Errorf("the row of invite-mail:ada counts %d, want 20", n)
	}
	if got := len(f.mail.messages()); got != ratelimit.MemberInviteMail.Limit {
		t.Errorf("%d emails for 20 calls, want %d", got, ratelimit.MemberInviteMail.Limit)
	}
	// Another member has tokens of their own.
	mustRsvp(t, f.as("bob"), "e")
}

// logLines is a log a handler writes while a test reads it.
type logLines struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// cycles is n RSVPs and cancels of eventID by the member, each of which sends one
// email while the member has budget.
func cycles(t *testing.T, c buzzv1connect.EventServiceClient, eventID string, n int) {
	t.Helper()
	for range n {
		mustRsvp(t, c, eventID)
		mustCancel(t, c, eventID)
	}
}

// A member can make RSVP and cancel as often as the first limit allows, and each
// one that changes something sends the chapter's mail account to work. The emails
// have a budget of their own (ratelimit.MemberInviteMail, 4 an hour): past it the
// RSVP or cancel still happens and the answer says no email went out.
func TestRsvpAndCancelSendOnlyFourCalendarEmailsAnHourButKeepWorking(t *testing.T) {
	f := setup(t)
	logs := &logLines{}
	f.svc.notify.Log = slog.New(slog.NewTextHandler(logs, nil))
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	ada := f.as("ada")

	for i := range 2 {
		if res := mustRsvp(t, ada, "e"); !res.Rsvped || !res.Invited {
			t.Fatalf("rsvp %d answered %v, want an email", i+1, res)
		}
		if res := mustCancel(t, ada, "e"); !res.Uninvited {
			t.Fatalf("cancel %d answered %v, want an email", i+1, res)
		}
	}
	if got := len(f.mail.messages()); got != 4 {
		t.Fatalf("%d emails for two cycles, want 4", got)
	}
	if strings.Contains(logs.String(), "withheld") {
		t.Errorf("a member with budget left was logged as over it:\n%s", logs)
	}

	// The budget is spent. The seat still comes and goes, and nothing is sent.
	for i := range 3 {
		res := mustRsvp(t, ada, "e")
		if !res.Rsvped || res.Waitlisted || res.Invited {
			t.Errorf("rsvp %d past the budget answered %v, want a seat and no email", i+1, res)
		}
		if !f.holds("e", "ada") {
			t.Errorf("rsvp %d past the budget left no seat", i+1)
		}
		if res := mustCancel(t, ada, "e"); res.Uninvited {
			t.Errorf("cancel %d past the budget answered %v, want no email", i+1, res)
		}
		if f.holds("e", "ada") {
			t.Errorf("cancel %d past the budget left the seat", i+1)
		}
	}
	if got := f.mail.messages(); len(got) != 4 {
		t.Errorf("%d emails after the budget was spent, want still 4: %+v", len(got), got)
	}

	// One line for each withheld email, with who and which, and no address.
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("%d log lines for 6 withheld emails:\n%s", len(lines), logs)
	}
	for _, line := range lines {
		if !strings.Contains(line, "invite email withheld") || !strings.Contains(line, "member=ada") || strings.Contains(line, "@") || strings.Contains(line, "gatech.edu") {
			t.Errorf("log line %q", line)
		}
	}
	if !strings.Contains(lines[0], "kind=REQUEST") || !strings.Contains(lines[1], "kind=CANCEL") {
		t.Errorf("the first two lines are for a REQUEST and a CANCEL:\n%s", logs)
	}
}

// The budget is the member's own: one member spending it takes nothing from
// another, and an RSVP of theirs is not held back by it.
func TestTheCalendarEmailBudgetIsPerMember(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	cycles(t, f.as("ada"), "e", 2)
	if res := mustRsvp(t, f.as("ada"), "e"); res.Invited {
		t.Fatalf("ada's fifth email went out: %v", res)
	}

	if res := mustRsvp(t, f.as("bob"), "e"); !res.Invited {
		t.Errorf("bob's RSVP answered %v, want his email", res)
	}
	if res := mustCancel(t, f.as("bob"), "e"); !res.Uninvited {
		t.Errorf("bob's cancel answered %v, want his email", res)
	}
	sent := f.mail.messages()
	if len(sent) != 6 || sent[4].To != "bob@gatech.edu" || sent[5].To != "bob@gatech.edu" {
		t.Errorf("sent %d emails, want ada's 4 and bob's 2: %+v", len(sent), sent)
	}
}

// Only an email that would go out takes from the budget: a repeat RSVP, a
// cancel that removed nothing, joining the line and leaving it send nothing, so
// they cost nothing.
func TestOnlyAnEmailThatWouldBeSentSpendsTheCalendarEmailBudget(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "open", startsAt: clock.Add(day)})
	f.event(spec{id: "full", startsAt: clock.Add(day), seats: 1})
	f.rsvp("full", "cy", clock.Add(-hour))
	ada := f.as("ada")

	mustRsvp(t, ada, "open")
	mustRsvp(t, ada, "open")   // a repeat
	mustCancel(t, ada, "open") // sends the cancellation
	mustCancel(t, ada, "open") // removes nothing
	if res := mustRsvp(t, ada, "full"); !res.Waitlisted {
		t.Fatalf("answer = %v, want a place in line", res)
	}
	mustCancel(t, ada, "full") // leaves the line
	mustCancel(t, ada, "nowhere")

	var n int
	f.scan(`SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'invite-mail:ada'`, nil, &n)
	if n != 2 {
		t.Errorf("the budget of ada was hit %d times, want 2 for her two emails", n)
	}
}

// spend uses up the member's budget of that kind for the hour, as that many emails
// would have.
func (f *fixture) spend(b mailBudget, memberID string) {
	f.t.Helper()
	for range b.limit.Limit {
		if ok, err := f.svc.limit.Take(f.t.Context(), b.prefix+memberID, b.limit); err != nil || !ok {
			f.t.Fatalf("spending %s%s: %v %v", b.prefix, memberID, ok, err)
		}
	}
}

// to is the messages sent to the member.
func (f *fixture) to(memberID string) []mail.Message {
	var out []mail.Message
	for _, m := range f.mail.messages() {
		if m.To == memberID+"@gatech.edu" {
			out = append(out, m)
		}
	}
	return out
}

// A member who asks for a seat that the line gives them is told by the notice of
// the promotion, which has the budget of those and not the one for RSVPs. Another
// member waits behind bob, as in TestRsvpFromTheHeadOfTheLineTakesAFreeSeat, so the
// line gives bob the seat and the message is the notice of it, not a plain RSVP's.
func TestASeatTheLineGivesTheCallerIsUnderThePromotionBudget(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "head", startsAt: clock.Add(day), seats: 2})
	f.rsvp("head", "ada", clock.Add(-3*hour))
	f.wait("head", "bob", clock.Add(-2*hour))
	f.wait("head", "cy", clock.Add(-hour))
	f.spend(promotionMail, "bob")
	f.mail.reset()

	res := mustRsvp(t, f.as("bob"), "head")
	if !res.Rsvped || res.Waitlisted || res.Invited {
		t.Errorf("answer = %v, want a seat and no email", res)
	}
	if got := f.going("head"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("head"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("waiting = %v", got)
	}
	if got := f.mail.messages(); len(got) != 0 {
		t.Errorf("sent %+v, want nothing", got)
	}
}

// A member's own RSVPs and cancels never use up the budget that tells them a seat
// opened, however many they make: that notice is the only way they learn the seat
// is theirs, and the members behind them lose it if they never claim it. Here bob
// spends all of his own, and is promoted by another member's cancel and then by
// his own RSVP, and is told both times.
func TestAMembersOwnEmailsNeverSilenceTheNoticeThatTheLineGaveThemASeat(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "other", startsAt: clock.Add(day)})
	f.event(spec{id: "full", startsAt: clock.Add(day), seats: 1})
	f.event(spec{id: "head", startsAt: clock.Add(day), seats: 2})
	f.rsvp("head", "ada", clock.Add(-3*hour))
	f.wait("head", "bob", clock.Add(-2*hour))
	f.wait("head", "cy", clock.Add(-hour))
	mustRsvp(t, f.as("ada"), "full")
	mustRsvp(t, f.as("bob"), "full") // in line
	cycles(t, f.as("bob"), "other", 2)
	if res := mustRsvp(t, f.as("bob"), "other"); res.Invited {
		t.Fatalf("bob's own budget is not spent: %v", res)
	}
	f.mail.reset()

	mustCancel(t, f.as("ada"), "full")
	if got := f.to("bob"); len(got) != 1 || !strings.Contains(got[0].Subject, "A seat opened") {
		t.Errorf("bob was sent %+v after another member's cancel, want the notice of his seat", got)
	}

	f.mail.reset()
	if res := mustRsvp(t, f.as("bob"), "head"); !res.Rsvped || res.Waitlisted || !res.Invited {
		t.Errorf("answer = %v, want a seat and the notice of it", res)
	}
	if got := f.to("bob"); len(got) != 1 || !strings.Contains(got[0].Subject, "A seat opened") {
		t.Errorf("bob was sent %+v after his own RSVP, want the notice of his seat", got)
	}
}

// A member whose budget for the notice of a seat is spent still gets the seat, only
// the email is skipped, and the one who cancelled is told of their own cancel.
func TestASpentPromotionBudgetSkipsTheNoticeAndNeverTheSeat(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "full", startsAt: clock.Add(day), seats: 1})
	mustRsvp(t, f.as("ada"), "full")
	mustRsvp(t, f.as("bob"), "full") // in line
	f.spend(promotionMail, "bob")
	f.mail.reset()

	mustCancel(t, f.as("ada"), "full")
	if got := f.going("full"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v, want the seat with bob", got)
	}
	if got := f.to("bob"); len(got) != 0 {
		t.Errorf("bob was sent %+v, want nothing", got)
	}
	if got := f.to("ada"); len(got) != 1 {
		t.Errorf("ada was sent %+v, want the cancellation", got)
	}
}

// The budget a promotion draws on is the promoted member's, not the one who
// caused it. A cancel by a member with none left still moves the next in line onto
// the seat and tells them, because the one who waits did nothing to deserve silence.
func TestACancelWithoutBudgetStillTellsTheWaiterItPromotes(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "other", startsAt: clock.Add(day)})
	f.event(spec{id: "full", startsAt: clock.Add(day), seats: 1})
	cycles(t, f.as("ada"), "other", 2)
	mustRsvp(t, f.as("ada"), "full")
	mustRsvp(t, f.as("bob"), "full") // in line
	f.mail.reset()

	if res := mustCancel(t, f.as("ada"), "full"); res.Uninvited {
		t.Errorf("answer = %v, want no email to ada", res)
	}
	if got := f.going("full"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.mail.messages(); len(got) != 1 || got[0].To != "bob@gatech.edu" || !strings.Contains(got[0].Subject, "A seat opened") {
		t.Errorf("sent %+v, want only the notice of the seat to bob", got)
	}
}

// Two accounts can pass one seat back and forth: each cancel promotes the other,
// who is told, and each RSVP into the full event joins the line and sends nothing.
// With the notice of a seat outside the budget that is an email for every call at
// the first limit, the rate the budget was made to end. Charged to the member it
// goes to, the two send no more than their budgets together (each account's own
// emails and its notices of a seat), and the seat still changes hands every time.
func TestTwoAccountsPassingASeatBackAndForthSendNoMoreThanTheirBudgets(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "one", startsAt: clock.Add(day), seats: 1})
	holder, waiter := "ada", "bob"
	mustRsvp(t, f.as(holder), "one")
	mustRsvp(t, f.as(waiter), "one") // in line

	for round := range 16 { // 17 calls each at most, under the 20 a minute
		mustCancel(t, f.as(holder), "one")
		if got := f.going("one"); !slices.Equal(got, []string{waiter}) {
			t.Fatalf("round %d: going = %v, want the seat with %s", round, got, waiter)
		}
		if res := mustRsvp(t, f.as(holder), "one"); !res.Waitlisted {
			t.Fatalf("round %d: %s's RSVP answered %v, want a place in line", round, holder, res)
		}
		holder, waiter = waiter, holder
	}

	perAccount := ratelimit.MemberInviteMail.Limit + ratelimit.MemberPromotionMail.Limit
	if sent := f.mail.messages(); len(sent) > 2*perAccount {
		t.Errorf("%d emails in the hour, want at most %d", len(sent), 2*perAccount)
	}
	for _, id := range []string{"ada", "bob"} {
		if got := len(f.to(id)); got > perAccount {
			t.Errorf("%s got %d emails, want at most %d", id, got, perAccount)
		}
	}
}

// A member's RSVP is theirs: no request names anyone else, so what the caller
// does cannot reach another member's seat or place in line.
func TestRsvpAndCancelActOnTheCallerAlone(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 1})
	mustRsvp(t, f.as("ada"), "e")
	mustRsvp(t, f.as("bob"), "e") // waitlisted
	mustCancel(t, f.as("cy"), "e")
	if got := f.going("e"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("e"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("waiting = %v", got)
	}
	if _, err := cancelRsvp(f.anonymous(), "e"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a signed-out cancel got %v", err)
	}
}

// ------------------------------------------- a free seat while members wait

// A seat can be free while members wait: an event is cancelled, a member leaves
// it, and it is restored; or it is moved to a later time after it started. Nobody
// takes such a seat ahead of the line, and the next RSVP gives the line its seats
// first, so an event in that state heals itself.
func TestRsvpGivesFreeSeatsToTheLineFirstAndQueuesTheNewcomerBehindIt(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "gap", startsAt: clock.Add(day), seats: 3})
	f.rsvp("gap", "ada", clock.Add(-3*hour))
	f.wait("gap", "bob", clock.Add(-2*hour))
	f.wait("gap", "cy", clock.Add(-hour))
	f.mail.reset()

	// Two seats are free and two members wait for them: they have them, and the
	// newcomer finds the event full.
	res := mustRsvp(t, f.as(u[0]), "gap")
	if res.Rsvped || !res.Waitlisted || res.GetWaitlistPosition() != 1 {
		t.Errorf("a newcomer to an event the line has filled: %v", res)
	}
	if got := f.going("gap"); !slices.Equal(got, []string{"ada", "bob", "cy"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("gap"); !slices.Equal(got, []string{u[0]}) {
		t.Errorf("waiting = %v", got)
	}
	var told []string
	for _, m := range f.mail.messages() {
		told = append(told, m.To)
	}
	slices.Sort(told)
	if !slices.Equal(told, []string{"bob@gatech.edu", "cy@gatech.edu"}) {
		t.Errorf("told %v: the two moved up, and nobody else", told)
	}
}

// With seats to spare after the line has had its share, the newcomer is seated.
func TestRsvpSeatsTheNewcomerWhenTheLineHasHadItsSeatsAndOneIsLeft(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "stuck", startsAt: clock.Add(day), seats: 4})
	f.rsvp("stuck", "ada", clock.Add(-3*hour))
	f.wait("stuck", "bob", clock.Add(-2*hour))
	f.wait("stuck", "cy", clock.Add(-hour))
	f.mail.reset()

	res := mustRsvp(t, f.as(u[0]), "stuck")
	if !res.Rsvped || res.Waitlisted || !res.Invited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("stuck"); !slices.Equal(got, []string{"ada", "bob", "cy", u[0]}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("stuck"); len(got) != 0 {
		t.Errorf("waiting = %v", got)
	}
}

// The head of the line asking for a seat that is free gets it: the answer is a
// seat, and they are told once, by the notice of the promotion.
func TestRsvpFromTheHeadOfTheLineTakesAFreeSeat(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "head", title: "Dinner", startsAt: clock.Add(day), seats: 2})
	f.rsvp("head", "ada", clock.Add(-3*hour))
	f.wait("head", "bob", clock.Add(-2*hour))
	f.wait("head", "cy", clock.Add(-hour))
	f.mail.reset()

	res := mustRsvp(t, f.as("bob"), "head")
	if !res.Rsvped || res.Waitlisted || !res.Invited {
		t.Errorf("answer = %v, want a seat and the calendar entry sent", res)
	}
	if got := f.going("head"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("head"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("waiting = %v", got)
	}
	if got := f.mail.messages(); len(got) != 1 || got[0].To != "bob@gatech.edu" || !strings.Contains(got[0].Subject, "A seat opened") {
		t.Errorf("sent %+v, want one notice of the seat to bob", got)
	}
}

// A row of a member who holds a seat is inert: it is not counted as waiting and it
// is not promoted, so it neither keeps a newcomer out of a free seat nor takes a
// seat that someone who is waiting should have.
func TestAWaitingRowOfAMemberWhoHoldsASeatIsInert(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "stale", startsAt: clock.Add(day), seats: 2})
	f.rsvp("stale", "ada", clock.Add(-4*hour))
	f.rsvp("stale", "cy", clock.Add(-4*hour))
	f.wait("stale", "cy", clock.Add(-3*hour)) // left by an RSVP that did not take it away
	f.wait("stale", "bob", clock.Add(-hour))

	// The seat ada gives up goes to bob, not to cy's stale row ahead of his.
	mustCancel(t, f.as("ada"), "stale")
	if got := f.going("stale"); !slices.Equal(got, []string{"bob", "cy"}) {
		t.Errorf("going = %v, want bob in ada's seat", got)
	}

	// And with only the stale row left, nobody is waiting: a free seat is the newcomer's.
	f.event(spec{id: "alone", startsAt: clock.Add(day), seats: 3})
	f.rsvp("alone", "ada", clock.Add(-4*hour))
	f.rsvp("alone", "cy", clock.Add(-4*hour))
	f.wait("alone", "cy", clock.Add(-3*hour))
	if res := mustRsvp(t, f.as(u[0]), "alone"); !res.Rsvped || res.Waitlisted {
		t.Errorf("a newcomer behind a stale row: %v", res)
	}
}

// The places read back are the same ones the writes use: a row left behind by a
// member who holds a seat is neither shown as a place in line, nor counted in
// anyone's place, nor listed on the officer's roster of those waiting.
func TestAStaleWaitingRowIsNotShownCountedOrListed(t *testing.T) {
	f := setup(t)
	u := f.users(1)
	f.event(spec{id: "stale", startsAt: clock.Add(day), seats: 2})
	f.rsvp("stale", "ada", clock.Add(-4*hour))
	f.rsvp("stale", "bob", clock.Add(-4*hour))
	f.wait("stale", "bob", clock.Add(-3*hour)) // ahead of cy, and bob is going
	f.wait("stale", "cy", clock.Add(-hour))

	if got := rsvpState(t, f.as("bob"), "stale"); !slices.Equal(got.Going, []string{"stale"}) || len(got.Waitlisted) != 0 {
		t.Errorf("bob is going, and is not also waiting: %v", got)
	}
	if got := rsvpState(t, f.as("cy"), "stale"); len(got.Waitlisted) != 1 || got.Waitlisted[0].Position != 1 {
		t.Errorf("cy is first in line, the stale row not counted: %v", got.Waitlisted)
	}
	if e := upcomingBy(t, f.as("bob"), "stale"); e.WaitlistPosition != nil {
		t.Errorf("upcoming for bob has a place in line: %v", e.GetWaitlistPosition())
	}
	if res := mustRsvp(t, f.as(u[0]), "stale"); !res.Waitlisted || res.GetWaitlistPosition() != 2 {
		t.Errorf("a newcomer behind cy: %v", res)
	}
	d := getByID(t, f.as("officer"), "stale")
	if got, want := idsOf(d.Waitlist, (*buzzv1.EventSignup).GetUserId), []string{"cy", u[0]}; !slices.Equal(got, want) {
		t.Errorf("waitlist = %v, want %v", got, want)
	}
}

// An event with no limit has no waitlist, but a row can be left behind (the limit
// was lifted before this member was moved up): taking the seat takes it away.
func TestRsvpClearsAWaitingRowOfAnEventWithNoLimit(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "open", startsAt: clock.Add(day)})
	f.wait("open", "bob", clock.Add(-hour))
	if res := mustRsvp(t, f.as("bob"), "open"); !res.Rsvped {
		t.Fatalf("answer = %v", res)
	}
	if got := f.waiting("open"); len(got) != 0 {
		t.Errorf("waiting = %v", got)
	}
}

// With nobody else waiting a free seat is the newcomer's, as before.
func TestRsvpSeatsAMemberWhenASeatIsFreeAndNobodyElseWaits(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "free", startsAt: clock.Add(day), seats: 2})
	f.rsvp("free", "ada", clock.Add(-hour))
	if res := mustRsvp(t, f.as("bob"), "free"); !res.Rsvped || res.Waitlisted {
		t.Errorf("answer = %v", res)
	}
}

// A member who waits alone while a seat is free is seated, and their place in line
// goes: left behind, a later promotion would pick them again and tell them a seat
// opened.
func TestRsvpClearsTheMembersOwnPlaceInLineWhenItSeatsThem(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "alone", startsAt: clock.Add(day), seats: 2})
	f.rsvp("alone", "ada", clock.Add(-2*hour))
	f.wait("alone", "bob", clock.Add(-hour))

	if res := mustRsvp(t, f.as("bob"), "alone"); !res.Rsvped || res.Waitlisted {
		t.Fatalf("answer = %v", res)
	}
	if got := f.waiting("alone"); len(got) != 0 {
		t.Errorf("waiting = %v, want nobody: bob has a seat", got)
	}
	f.mail.reset()
	mustCancel(t, f.as("ada"), "alone")
	for _, m := range f.mail.messages() {
		if strings.Contains(m.Subject, "A seat opened") {
			t.Errorf("a seated member was told a seat opened: %q to %s", m.Subject, m.To)
		}
	}
	if got := f.going("alone"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v", got)
	}
}

// A member second in line who asks again while a seat is free does not pass the
// one ahead of them: the seat goes to bob, and cy keeps the first place.
func TestRsvpAgainDoesNotPassTheMemberAhead(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "line", startsAt: clock.Add(day), seats: 2})
	f.rsvp("line", "ada", clock.Add(-3*hour))
	f.wait("line", "bob", clock.Add(-2*hour))
	f.wait("line", "cy", clock.Add(-hour))
	if res := mustRsvp(t, f.as("cy"), "line"); !res.Waitlisted || res.GetWaitlistPosition() != 1 {
		t.Errorf("cy asking again with bob ahead: %v", res)
	}
	if got := f.going("line"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("going = %v", got)
	}
}

// ports: events-v2b "promotes the first waiter when a seat is freed", for the case
// an archive makes: a seat given up while the event is cancelled cannot be given
// away, and a restore gives it to the first in line.
func TestRestoreMovesTheWaitlistOntoSeatsFreedWhileTheEventWasCancelled(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "back", title: "Dinner", startsAt: clock.Add(2 * day), seats: 1})
	mustRsvp(t, f.as("ada"), "back")
	mustRsvp(t, f.as("bob"), "back") // waitlisted
	setArchived(t, f.as("officer"), "back", true, 0)
	mustCancel(t, f.as("ada"), "back") // the seat is free, and nobody can have it
	if got := f.waiting("back"); !slices.Equal(got, []string{"bob"}) {
		t.Fatalf("waiting while cancelled = %v", got)
	}
	f.mail.reset()

	setArchived(t, f.as("officer"), "back", false, 0)

	if got := f.going("back"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going after the restore = %v", got)
	}
	if got := f.waiting("back"); len(got) != 0 {
		t.Errorf("waiting after the restore = %v", got)
	}
	// Told once: by the notice of his seat, and not again by the notice that the
	// event is back on, which is for the members who already had one.
	var told []string
	for _, m := range f.mail.messages() {
		told = append(told, m.To+" "+m.Subject)
	}
	if !slices.Equal(told, []string{"bob@gatech.edu A seat opened: you're going to Dinner"}) {
		t.Errorf("told %v, want bob once, by the notice of his seat", told)
	}
}

// A restore of an event with no waitlist, or none free, moves nobody.
func TestRestoreMovesNobodyWhenNoSeatIsFree(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "full", startsAt: clock.Add(day), seats: 1, archived: true})
	f.rsvp("full", "ada", clock.Add(-2*hour))
	f.wait("full", "bob", clock.Add(-hour))
	setArchived(t, f.as("officer"), "full", false, 0)
	if got := f.waiting("full"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("waiting = %v", got)
	}
}

// ports: events-v2b "promotes from the waitlist when an officer raises the seats",
// for an event that had started and is moved to a time that has not.
func TestMovingAStartedEventToTheFuturePromotesTheWaitlist(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "late", title: "Social", startsAt: clock.Add(-hour), seats: 2})
	f.rsvp("late", "ada", clock.Add(-day))
	f.wait("late", "bob", clock.Add(-day))
	f.mail.reset()

	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "late", Title: "Social", StartsAt: stamp(clock.Add(2 * day)), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(2))})

	if res.Promoted != 1 {
		t.Errorf("promoted %d, want 1", res.Promoted)
	}
	if got := f.going("late"); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("going = %v", got)
	}
	if got := f.waiting("late"); len(got) != 0 {
		t.Errorf("waiting = %v", got)
	}
	// ada's calendar entry moves; bob, moved up by the same edit, is told of his seat
	// and not also that the time changed.
	var told []string
	for _, m := range f.mail.messages() {
		told = append(told, m.To+" "+m.Subject)
	}
	slices.Sort(told)
	want := []string{"ada@gatech.edu Updated: Social", "bob@gatech.edu A seat opened: you're going to Social"}
	if !slices.Equal(told, want) {
		t.Errorf("told %v, want %v", told, want)
	}
}

// Any edit of an event that has not started asks the line for the free seats, with
// or without a limit: an event whose limit was lifted before a waiting member was
// moved up (older code left them there) is healed by the next edit.
func TestAnyEditOfAFutureEventGivesFreeSeatsToTheLine(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "open", title: "Social", startsAt: clock.Add(day)})
	f.wait("open", "bob", clock.Add(-hour))
	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "open", Title: "Social, renamed", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10))})
	if res.Promoted != 1 {
		t.Errorf("promoted %d, want 1", res.Promoted)
	}
	if got := f.going("open"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v", got)
	}
}

// Lifting the limit moves everyone up; the edits after it, a move of the start and a
// new limit below the number going, move nobody and evict nobody.
func TestLiftingTheLimitThenMovingThenLimitingAgainLeavesNobodyWaiting(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "cycle", title: "Social", startsAt: clock.Add(day), seats: 1})
	f.rsvp("cycle", "ada", clock.Add(-3*hour))
	f.wait("cycle", "bob", clock.Add(-2*hour))
	f.wait("cycle", "cy", clock.Add(-hour))
	officer := f.as("officer")
	edit := func(startsAt time.Time, seats *int32) *buzzv1.EventServiceUpdateResponse {
		return update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "cycle", Title: "Social", StartsAt: stamp(startsAt), PointsValue: ptr(int32(10)), MaxCheckIns: seats})
	}

	if res := edit(clock.Add(day), nil); res.Promoted != 2 {
		t.Errorf("lifting the limit promoted %d, want 2", res.Promoted)
	}
	if res := edit(clock.Add(2*day), nil); res.Promoted != 0 {
		t.Errorf("moving it promoted %d, want 0", res.Promoted)
	}
	if res := edit(clock.Add(2*day), ptr(int32(2))); res.Promoted != 0 {
		t.Errorf("limiting it again promoted %d, want 0", res.Promoted)
	}
	if got := f.going("cycle"); !slices.Equal(got, []string{"ada", "bob", "cy"}) {
		t.Errorf("going = %v: nobody is evicted by a new limit", got)
	}
	if got := f.waiting("cycle"); len(got) != 0 {
		t.Errorf("waiting = %v", got)
	}
}
