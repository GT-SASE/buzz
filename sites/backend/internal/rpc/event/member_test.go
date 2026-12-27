// ports: tests/integration/rsvp-status.integration.test.ts (event.myRsvps),
// tests/integration/events-v2b.integration.test.ts (the seats and the waitlist
// as a member reads them), tests/integration/check-in.integration.test.ts
// ("member-facing output", the stamped points and memberSince of myStats and
// myEvents), tests/integration/points-rules.integration.test.ts (what an
// archived event does to myStats, myEvents and home) and
// tests/integration/rsvp.integration.test.ts (upcoming and home after an RSVP).
package event

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func myRsvps(t *testing.T, c buzzv1connect.EventServiceClient, eventIDs ...string) []string {
	t.Helper()
	res, err := c.MyRsvps(t.Context(), req(&buzzv1.EventServiceMyRsvpsRequest{EventIds: eventIDs}))
	if err != nil {
		t.Fatal(err)
	}
	got := slices.Clone(res.Msg.EventIds)
	slices.Sort(got)
	return got
}

func rsvpState(t *testing.T, c buzzv1connect.EventServiceClient, eventIDs ...string) *buzzv1.EventServiceRsvpStateResponse {
	t.Helper()
	res, err := c.RsvpState(t.Context(), req(&buzzv1.EventServiceRsvpStateRequest{EventIds: eventIDs}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func upcoming(t *testing.T, c buzzv1connect.EventServiceClient) []*buzzv1.EventUpcoming {
	t.Helper()
	res, err := c.Upcoming(t.Context(), req(&buzzv1.EventServiceUpcomingRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Events
}

func home(t *testing.T, c buzzv1connect.EventServiceClient) *buzzv1.EventServiceHomeResponse {
	t.Helper()
	res, err := c.Home(t.Context(), req(&buzzv1.EventServiceHomeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func stats(t *testing.T, c buzzv1connect.EventServiceClient) *buzzv1.EventServiceMyStatsResponse {
	t.Helper()
	res, err := c.MyStats(t.Context(), req(&buzzv1.EventServiceMyStatsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func myEvents(t *testing.T, c buzzv1connect.EventServiceClient) []*buzzv1.EventAttended {
	t.Helper()
	res, err := c.MyEvents(t.Context(), req(&buzzv1.EventServiceMyEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Events
}

// ------------------------------------------------------------------ myRsvps

func rsvpDesk(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	for _, id := range []string{"going", "also", "notGoing", "theirs"} {
		f.event(spec{id: id, startsAt: clock.Add(48 * hour)})
	}
	f.rsvp("going", "ada", clock)
	f.rsvp("also", "ada", clock)
	f.rsvp("theirs", "bob", clock)
	return f
}

func TestMyRsvpsReturnsTheOnesTheMemberHasRsvpedToAndNoOneElses(t *testing.T) {
	f := rsvpDesk(t)
	if got, want := myRsvps(t, f.as("ada"), "going", "also", "notGoing", "theirs"), []string{"also", "going"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestMyRsvpsOnlyAnswersAboutTheIdsItWasAskedAbout(t *testing.T) {
	f := rsvpDesk(t)
	if got := myRsvps(t, f.as("ada"), "also", "notGoing"); !slices.Equal(got, []string{"also"}) {
		t.Errorf("got %v", got)
	}
}

func TestMyRsvpsAnswersPerMember(t *testing.T) {
	f := rsvpDesk(t)
	if got := myRsvps(t, f.as("bob"), "going", "theirs"); !slices.Equal(got, []string{"theirs"}) {
		t.Errorf("bob: got %v", got)
	}
	if got := myRsvps(t, f.as("cy"), "going", "also", "theirs"); len(got) != 0 {
		t.Errorf("cy has none, got %v", got)
	}
}

func TestMyRsvpsIsEmptyForNoIdsAndForIdsNobodyHas(t *testing.T) {
	f := rsvpDesk(t)
	if got := myRsvps(t, f.as("ada")); len(got) != 0 {
		t.Errorf("no ids: got %v", got)
	}
	if got := myRsvps(t, f.as("ada"), "no-such-event"); len(got) != 0 {
		t.Errorf("unknown id: got %v", got)
	}
}

func TestMyRsvpsIsForSignedInMembersOnly(t *testing.T) {
	f := rsvpDesk(t)
	_, err := f.anonymous().MyRsvps(t.Context(), req(&buzzv1.EventServiceMyRsvpsRequest{EventIds: []string{"going"}}))
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
}

func TestMyRsvpsRefusesAListLongerThanThePagesEverSend(t *testing.T) {
	f := rsvpDesk(t)
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("id-%d", i)
	}
	_, err := f.as("ada").MyRsvps(t.Context(), req(&buzzv1.EventServiceMyRsvpsRequest{EventIds: many}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("101 ids: %v, want invalid_argument", err)
	}
	if got := myRsvps(t, f.as("ada"), many[:100]...); len(got) != 0 {
		t.Errorf("100 ids: got %v", got)
	}
	for _, bad := range []string{"", strings.Repeat("x", 256)} {
		_, err := f.as("ada").MyRsvps(t.Context(), req(&buzzv1.EventServiceMyRsvpsRequest{EventIds: []string{bad}}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("an id of %d characters: %v, want invalid_argument", len(bad), err)
		}
	}
	if got := myRsvps(t, f.as("ada"), strings.Repeat("x", 255)); len(got) != 0 {
		t.Errorf("an id of 255 characters: got %v", got)
	}
}

// ports: "stays in step with event.rsvp and event.cancelRsvp". Those procedures
// move with their router; here the rows they write are written directly.
func TestMyRsvpsStaysInStepWithTheRsvpRows(t *testing.T) {
	f := rsvpDesk(t)
	f.rsvp("notGoing", "ada", clock)
	if got := myRsvps(t, f.as("ada"), "notGoing"); !slices.Equal(got, []string{"notGoing"}) {
		t.Errorf("after rsvp: %v", got)
	}
	f.exec(`DELETE FROM buzz_event_rsvp WHERE "eventId" = 'notGoing' AND "userId" = 'ada'`)
	if got := myRsvps(t, f.as("ada"), "notGoing"); len(got) != 0 {
		t.Errorf("after cancel: %v", got)
	}
}

// --------------------------------------------------------------- rsvpState

// ports: events-v2b "seats members up to capacity, then queues them in order"
// (what rsvpState says of each member once the line has formed).
func TestRsvpStateSaysWhoIsGoingWhoIsWaitingAndWhatIsFull(t *testing.T) {
	f := setup(t)
	f.users(2)
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 2})
	f.rsvp("e", "ada", clock.Add(-4*hour))
	f.rsvp("e", "bob", clock.Add(-3*hour))
	f.wait("e", "cy", clock.Add(-2*hour))
	f.wait("e", "u1", clock.Add(-hour))

	if got := rsvpState(t, f.as("cy"), "e"); len(got.Going) != 0 || len(got.Full) != 0 ||
		len(got.Waitlisted) != 1 || got.Waitlisted[0].EventId != "e" || got.Waitlisted[0].Position != 1 {
		t.Errorf("cy: %v", got)
	}
	if got := rsvpState(t, f.as("u1"), "e"); len(got.Waitlisted) != 1 || got.Waitlisted[0].Position != 2 {
		t.Errorf("u1 is second in line: %v", got)
	}
	if got := rsvpState(t, f.as("u2"), "e"); !slices.Equal(got.Full, []string{"e"}) || len(got.Going) != 0 || len(got.Waitlisted) != 0 {
		t.Errorf("u2 has no seat and the event is full: %v", got)
	}
	if got := rsvpState(t, f.as("ada"), "e"); !slices.Equal(got.Going, []string{"e"}) || len(got.Waitlisted) != 0 || len(got.Full) != 0 {
		t.Errorf("ada is going, so it is not full to her: %v", got)
	}
}

func TestRsvpStateIsNotFullWhileASeatIsFreeOrWhenUncapped(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "free", startsAt: clock.Add(day), seats: 3})
	f.event(spec{id: "open", startsAt: clock.Add(day)})
	f.rsvp("free", "ada", clock)
	f.rsvp("open", "ada", clock)
	f.rsvp("open", "bob", clock)
	got := rsvpState(t, f.as("cy"), "free", "open", "no-such-event")
	if len(got.Going)+len(got.Waitlisted)+len(got.Full) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestRsvpStateIsEmptyForNoIds(t *testing.T) {
	f := setup(t)
	if got := rsvpState(t, f.as("ada")); len(got.Going)+len(got.Waitlisted)+len(got.Full) != 0 {
		t.Errorf("got %v", got)
	}
}

// A place is how many joined at or before you, counting yourself, and at least
// 1; two who joined in the same instant are both counted for each other.
func TestRsvpStateNumbersTheLineByWhoJoinedAtOrBefore(t *testing.T) {
	f := setup(t)
	f.users(3)
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 1})
	f.rsvp("e", "ada", clock)
	base := clock.Add(-hour)
	f.wait("e", "bob", base.Add(100*time.Millisecond))
	f.wait("e", "cy", base.Add(200*time.Millisecond))
	f.wait("e", "u1", base.Add(200*time.Millisecond)) // the same instant as cy
	f.wait("e", "u2", base.Add(300*time.Millisecond+400*time.Microsecond))
	for id, want := range map[string]int32{"bob": 1, "cy": 3, "u1": 3, "u2": 4} {
		got := rsvpState(t, f.as(id), "e")
		if len(got.Waitlisted) != 1 || got.Waitlisted[0].Position != want {
			t.Errorf("%s: %v, want position %d", id, got.Waitlisted, want)
		}
	}
}

// -------------------------------------------------------------- upcoming

func upcomingDesk(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.event(spec{id: "far", startsAt: clock.Add(10 * day), seats: 2, description: "Dinner", location: "Tech Green", points: 5})
	f.event(spec{id: "soon", startsAt: clock.Add(day)})
	f.event(spec{id: "today", startsAt: clock.Add(-hour)})
	f.event(spec{id: "yesterday", startsAt: clock.Add(-23 * hour)})
	f.event(spec{id: "gone", startsAt: clock.Add(-25 * hour)})
	f.event(spec{id: "hidden", startsAt: clock.Add(2 * day), archived: true})
	return f
}

func TestUpcomingListsWhatIsStillOpenSoonestFirst(t *testing.T) {
	f := upcomingDesk(t)
	list := upcoming(t, f.as("ada"))
	got := idsOf(list, (*buzzv1.EventUpcoming).GetId)
	// An event stays listed for a day after it starts; archived ones never are.
	if want := []string{"yesterday", "today", "soon", "far"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	by := map[string]*buzzv1.EventUpcoming{}
	for _, e := range list {
		by[e.Id] = e
	}
	for id, c := range map[string]struct{ rsvpOpen, checkInOpen bool }{
		// RSVPs close at the start time; check-in opens two hours before it and
		// closes a day after.
		"yesterday": {false, true},
		"today":     {false, true},
		"soon":      {true, false},
		"far":       {true, false},
	} {
		if by[id].RsvpOpen != c.rsvpOpen || by[id].CheckInOpen != c.checkInOpen {
			t.Errorf("%s: rsvpOpen %v, checkInOpen %v; want %v, %v", id, by[id].RsvpOpen, by[id].CheckInOpen, c.rsvpOpen, c.checkInOpen)
		}
	}
	far := by["far"]
	if far.Title != "Event far" || far.GetDescription() != "Dinner" || far.GetLocation() != "Tech Green" ||
		far.PointsValue != 5 || !far.CheckInEnabled || far.GetMaxCheckIns() != 2 || !far.StartsAt.AsTime().Equal(clock.Add(10*day)) {
		t.Errorf("far = %v", far)
	}
	if soon := by["soon"]; soon.Description != nil || soon.Location != nil || soon.MaxCheckIns != nil || soon.SeatsLeft != nil {
		t.Errorf("soon is uncapped, with no text: %v", soon)
	}
}

func TestUpcomingKeepsAnEventExactlyADayOldAndDropsOneMillisecondOlder(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "edge", startsAt: clock.Add(-day)})
	f.event(spec{id: "past", startsAt: clock.Add(-day - time.Millisecond)})
	list := upcoming(t, f.as("ada"))
	if len(list) != 1 || list[0].Id != "edge" || !list[0].CheckInOpen {
		t.Errorf("got %v: the list and the door must agree on the 24 hours", list)
	}
}

// The clock may read a fraction of a millisecond, which JavaScript's Date.now()
// never does. The list's cutoff goes to the database as a bound, so it must be
// the whole millisecond the door compares with: an event whose start is in the
// cutoff's millisecond is listed and open, and one in the millisecond before is
// neither, on every read that makes the cut.
func TestTheListAndTheDoorAgreeOnTheMillisecondTheWindowEnds(t *testing.T) {
	f := setup(t)
	f.svc.clock = func() time.Time { return clock.Add(500 * time.Microsecond) }
	f.event(spec{id: "edge", startsAt: clock.Add(-day + 200*time.Microsecond)})
	f.event(spec{id: "before", startsAt: clock.Add(-day - 400*time.Microsecond)})

	if list := upcoming(t, f.as("ada")); len(list) != 1 || list[0].Id != "edge" || !list[0].CheckInOpen {
		t.Errorf("upcoming = %v, want edge, open", list)
	}
	if h := home(t, f.as("ada")); len(h.Upcoming) != 1 || h.Upcoming[0].Id != "edge" || !h.Upcoming[0].CheckInOpen {
		t.Errorf("home upcoming = %v, want edge, open", h.Upcoming)
	}
	past := map[string]bool{}
	for _, e := range listAll(t, f.as("officer"), nil, nil).Events {
		past[e.Id] = e.IsPast
	}
	if past["edge"] || !past["before"] {
		t.Errorf("listAll isPast = %v, want edge open and before past", past)
	}
	if d := getByID(t, f.as("officer"), "edge"); d.IsPast {
		t.Error("getById calls edge past")
	}
	if d := getByID(t, f.as("officer"), "before"); !d.IsPast {
		t.Error("getById calls before open")
	}
}

func TestUpcomingMarksOnlyTheCallersOwnAttendanceAndRsvp(t *testing.T) {
	f := upcomingDesk(t)
	f.checkIn("today", "ada", 10, clock.Add(-30*time.Minute))
	f.rsvp("soon", "ada", clock.Add(-2*hour))
	f.checkIn("yesterday", "bob", 10, clock.Add(-22*hour))
	f.rsvp("far", "bob", clock.Add(-hour))

	ada := map[string]*buzzv1.EventUpcoming{}
	for _, e := range upcoming(t, f.as("ada")) {
		ada[e.Id] = e
	}
	if ada["today"].AttendedAt == nil || !ada["today"].AttendedAt.AsTime().Equal(clock.Add(-30*time.Minute)) || ada["today"].RsvpedAt != nil {
		t.Errorf("today: attended %v, rsvped %v", ada["today"].AttendedAt, ada["today"].RsvpedAt)
	}
	if ada["soon"].RsvpedAt == nil || ada["soon"].AttendedAt != nil {
		t.Errorf("soon: attended %v, rsvped %v", ada["soon"].AttendedAt, ada["soon"].RsvpedAt)
	}
	if ada["yesterday"].AttendedAt != nil || ada["far"].RsvpedAt != nil {
		t.Errorf("bob's check-in and RSVP are not ada's: yesterday %v, far %v", ada["yesterday"].AttendedAt, ada["far"].RsvpedAt)
	}
}

// ports: events-v2b: a full event as a waiting member sees it.
func TestUpcomingShowsSeatsLeftWhetherItIsFullAndTheMembersPlaceInLine(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "wl", startsAt: clock.Add(day), seats: 2})
	f.event(spec{id: "roomy", startsAt: clock.Add(2 * day), seats: 5})
	f.rsvp("wl", "ada", clock.Add(-3*hour))
	f.rsvp("wl", "bob", clock.Add(-2*hour))
	f.rsvp("roomy", "ada", clock.Add(-hour))
	f.wait("wl", "cy", clock.Add(-hour))

	cy := map[string]*buzzv1.EventUpcoming{}
	for _, e := range upcoming(t, f.as("cy")) {
		cy[e.Id] = e
	}
	if e := cy["wl"]; e.GetSeatsLeft() != 0 || e.SeatsLeft == nil || !e.Full || e.GetWaitlistPosition() != 1 {
		t.Errorf("wl as cy: seatsLeft %v, full %v, waitlistPosition %v", e.SeatsLeft, e.Full, e.WaitlistPosition)
	}
	if e := cy["roomy"]; e.GetSeatsLeft() != 4 || e.Full || e.WaitlistPosition != nil {
		t.Errorf("roomy as cy: seatsLeft %v, full %v, waitlistPosition %v", e.SeatsLeft, e.Full, e.WaitlistPosition)
	}
	// A member with a seat is going, so the event is not full to them.
	ada := map[string]*buzzv1.EventUpcoming{}
	for _, e := range upcoming(t, f.as("ada")) {
		ada[e.Id] = e
	}
	if e := ada["wl"]; e.GetSeatsLeft() != 0 || e.Full || e.WaitlistPosition != nil || e.RsvpedAt == nil {
		t.Errorf("wl as ada: seatsLeft %v, full %v, waitlistPosition %v", e.SeatsLeft, e.Full, e.WaitlistPosition)
	}
}

func TestUpcomingListsTheNextEightyAndTheCallersOwnBeyondThem(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "maxCheckIns")
	        SELECT 'e' || g, 'Event ' || g, $1::timestamptz + g * interval '1 hour', 'C' || g, 'officer',
	          CASE WHEN g = 85 THEN 1 END FROM generate_series(1, 90) g`, clock)
	list := upcoming(t, f.as("ada"))
	if len(list) != 80 || list[0].Id != "e1" || list[79].Id != "e80" {
		t.Fatalf("%d events, first %s; want 80, e1 to e80", len(list), list[0].Id)
	}

	f.rsvp("e88", "ada", clock)
	f.rsvp("e85", "bob", clock)
	f.wait("e85", "ada", clock)
	f.rsvp("e90", "bob", clock) // another member's, so not ada's to see
	list = upcoming(t, f.as("ada"))
	if len(list) != 82 || list[80].Id != "e85" || list[81].Id != "e88" {
		t.Fatalf("%d events, last %s; want 82 ending e85, e88", len(list), list[len(list)-1].Id)
	}
	if list[80].GetWaitlistPosition() != 1 || list[81].RsvpedAt == nil {
		t.Errorf("e85 = %v, e88 = %v", list[80], list[81])
	}
}

// ---------------------------------------------------------------- myStats

func TestMyStatsIsZeroForAMemberWhoHasNotBeenToAnything(t *testing.T) {
	f := setup(t)
	if got := stats(t, f.as("ada")); got.TotalEvents != 0 || got.TotalPoints != 0 || got.MemberSince != nil {
		t.Errorf("got %v", got)
	}
}

// ports: check-in.integration "returns memberSince as a usable Date", and the
// totals that come back as numbers, not as the strings sum() and count() are.
func TestMyStatsCountsTheEventsThatStillCountAndReturnsMemberSinceAsAnInstant(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", startsAt: clock.Add(-30 * day)})
	f.event(spec{id: "b", startsAt: clock.Add(-day)})
	f.event(spec{id: "gone", startsAt: clock.Add(-2 * day), archived: true})
	f.checkIn("a", "ada", 10, clock.Add(-30*day))
	f.checkInBy("b", "ada", "manual", 15, clock.Add(-day))
	f.checkIn("gone", "ada", 99, clock.Add(-2*day))
	f.checkIn("a", "bob", 10, clock.Add(-29*day))

	got := stats(t, f.as("ada"))
	if got.TotalEvents != 2 || got.TotalPoints != 25 {
		t.Errorf("events %d, points %d; want 2, 25 (the archived event counts for nothing)", got.TotalEvents, got.TotalPoints)
	}
	if got.MemberSince == nil || !got.MemberSince.AsTime().Equal(clock.Add(-30*day)) {
		t.Errorf("memberSince = %v, want the first counted check-in", got.MemberSince)
	}
}

// ports: check-in.integration "leaves an existing row and total untouched when
// the event is re-priced": points are stamped when a member checks in.
func TestMyStatsAndMyEventsKeepThePointsStampedAtCheckIn(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "snapshot", startsAt: clock.Add(-hour), points: 50})
	f.checkIn("snapshot", "ada", 10, clock.Add(-30*time.Minute))

	if got := stats(t, f.as("ada")); got.TotalPoints != 10 || got.TotalEvents != 1 {
		t.Errorf("stats = %v", got)
	}
	if got := myEvents(t, f.as("ada")); len(got) != 1 || got[0].PointsEarned != 10 {
		t.Errorf("myEvents = %v", got)
	}
}

// ---------------------------------------------------------------- myEvents

func TestMyEventsListsWhatTheCallerAttendedNewestFirstAndOnlyTheirOwn(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", startsAt: clock.Add(-3 * day), location: "CULC"})
	f.event(spec{id: "b", startsAt: clock.Add(-2 * day)})
	f.event(spec{id: "gone", startsAt: clock.Add(-day), archived: true})
	f.checkIn("a", "ada", 10, clock.Add(-3*day))
	f.checkInBy("b", "ada", "manual", 4, clock.Add(-2*day))
	f.checkIn("gone", "ada", 10, clock.Add(-day))
	f.checkIn("a", "bob", 10, clock.Add(-3*day))

	got := myEvents(t, f.as("ada"))
	if ids := idsOf(got, (*buzzv1.EventAttended).GetId); !slices.Equal(ids, []string{"b", "a"}) {
		t.Fatalf("got %v, want [b a]: newest check-in first, archived events left out", ids)
	}
	if b := got[0]; b.Method != buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_MANUAL || b.PointsEarned != 4 || b.Location != nil || b.Title != "Event b" {
		t.Errorf("b = %v", b)
	}
	if a := got[1]; a.GetLocation() != "CULC" || a.Method != buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_CODE ||
		!a.StartsAt.AsTime().Equal(clock.Add(-3*day)) || !a.CheckedInAt.AsTime().Equal(clock.Add(-3*day)) {
		t.Errorf("a = %v", a)
	}
	if got := myEvents(t, f.as("cy")); len(got) != 0 {
		t.Errorf("cy has been to nothing, got %v", got)
	}
}

func TestMyEventsListsAtMostAHundred(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
	        SELECT 'e' || g, 'Event ' || g, $1::timestamptz - g * interval '1 hour', 'C' || g, 'officer' FROM generate_series(1, 105) g`, clock)
	f.exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt")
	        SELECT 'e' || g, 'ada', 1, $1::timestamptz - g * interval '1 hour' FROM generate_series(1, 105) g`, clock)
	got := myEvents(t, f.as("ada"))
	if len(got) != 100 || got[0].Id != "e1" {
		t.Errorf("%d events, first %s; want 100, e1", len(got), got[0].Id)
	}
}

// ------------------------------------------------------------------ home

// ports: check-in.integration "only marks an event open in home when checkIn
// would accept it".
func TestHomeOnlyMarksAnEventOpenWhenCheckInWouldAcceptIt(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "snapshot", startsAt: clock.Add(-hour)})
	f.event(spec{id: "disabled", startsAt: clock.Add(-hour), disabled: true})
	f.event(spec{id: "early", startsAt: clock.Add(3 * hour)})
	f.event(spec{id: "grace", startsAt: clock.Add(2 * hour)})

	open := map[string]bool{}
	for _, e := range home(t, f.as("ada")).Upcoming {
		open[e.Id] = e.CheckInOpen
	}
	for id, want := range map[string]bool{"snapshot": true, "disabled": false, "early": false, "grace": true} {
		if open[id] != want {
			t.Errorf("%s: checkInOpen %v, want %v", id, open[id], want)
		}
	}
}

func TestHomeIsTheAttendedUpcomingAndTheTotals(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", startsAt: clock.Add(-10 * day)})
	f.event(spec{id: "b", startsAt: clock.Add(-3 * day)})
	f.event(spec{id: "next", startsAt: clock.Add(day), seats: 1})
	f.checkIn("a", "ada", 10, clock.Add(-10*day))
	f.checkIn("b", "ada", 7, clock.Add(-3*day))
	f.rsvp("next", "bob", clock.Add(-hour)) // the seat is bob's: ada waits
	f.wait("next", "ada", clock)

	h := home(t, f.as("ada"))
	if ids := idsOf(h.Attended, (*buzzv1.EventAttended).GetId); !slices.Equal(ids, []string{"b", "a"}) {
		t.Errorf("attended = %v", ids)
	}
	if len(h.Upcoming) != 1 {
		t.Fatalf("upcoming = %v", h.Upcoming)
	}
	if u := h.Upcoming[0]; u.Id != "next" || u.GetSeatsLeft() != 0 || u.SeatsLeft == nil || !u.Full || u.GetWaitlistPosition() != 1 || u.RsvpedAt != nil {
		t.Errorf("next = %v", u)
	}
	if h.Stats.TotalEvents != 2 || h.Stats.TotalPoints != 17 || !h.Stats.MemberSince.AsTime().Equal(clock.Add(-10*day)) {
		t.Errorf("stats = %v", h.Stats)
	}
}

// What the card shows for this semester comes from the points ledger, the
// definition the leaderboard uses: attendance net of removals, on events that
// are not archived, in the window the event started in.
func TestHomeTotalsThisSemesterFromTheLedger(t *testing.T) {
	f := setup(t)
	// Fall 2026 runs from 25 July, Atlanta time, to 1 January. At the fixed
	// clock (29 November) the summer events are in the previous semester.
	f.event(spec{id: "fall1", startsAt: clock.Add(-60 * day)})
	f.event(spec{id: "fall2", startsAt: clock.Add(-20 * day)})
	f.event(spec{id: "summer", startsAt: time.Date(2026, time.July, 24, 20, 0, 0, 0, time.UTC)}) // 16:00 on 24 July in Atlanta
	f.event(spec{id: "edge", startsAt: time.Date(2026, time.July, 25, 4, 0, 0, 0, time.UTC)})    // midnight 25 July in Atlanta
	f.event(spec{id: "gone", startsAt: clock.Add(-30 * day), archived: true})
	for _, id := range []string{"fall1", "fall2", "summer", "edge", "gone"} {
		f.checkIn(id, "ada", 10, clock.Add(-day))
		f.ledger("ada", id, "check_in", 10)
	}
	// fall2 was taken back: -10 points and one event fewer.
	f.ledger("ada", "fall2", "check_in_removed", -10)
	// Another kind of points, and another member's attendance, are not it.
	f.ledger("ada", "fall1", "kin_award", 99)
	f.ledger("bob", "fall1", "check_in", 10)

	got := home(t, f.as("ada")).Stats
	// fall1 and edge count: 10 + 10 points, 2 events; fall2 nets to 0 and 0
	// events; summer and the archived event are out.
	if got.Semester.TotalPoints != 20 || got.Semester.TotalEvents != 2 {
		t.Errorf("semester = %v, want 20 points over 2 events", got.Semester)
	}
	// The all-time totals come from the check-in rows, which the removal left.
	if got.TotalEvents != 4 || got.TotalPoints != 40 {
		t.Errorf("totals = %d events, %d points; want 4, 40", got.TotalEvents, got.TotalPoints)
	}
}

func TestHomeForANewMemberIsEmpty(t *testing.T) {
	f := setup(t)
	h := home(t, f.as("ada"))
	if len(h.Attended) != 0 || len(h.Upcoming) != 0 || h.Stats == nil || h.Stats.Semester == nil ||
		h.Stats.TotalEvents != 0 || h.Stats.TotalPoints != 0 || h.Stats.MemberSince != nil ||
		h.Stats.Semester.TotalPoints != 0 || h.Stats.Semester.TotalEvents != 0 {
		t.Errorf("home = %v", h)
	}
}

// ports: points-rules "an archived event leaves myStats, myEvents and home, and
// comes back when it is restored".
func TestAnArchivedEventLeavesTheMembersReadsAndComesBackWhenRestored(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "t1", startsAt: clock.Add(-2 * day)})
	f.event(spec{id: "t2", startsAt: clock.Add(-day)})
	f.checkIn("t1", "ada", 10, clock.Add(-2*day))
	f.checkIn("t2", "ada", 5, clock.Add(-day))
	f.ledger("ada", "t1", "check_in", 10)
	f.ledger("ada", "t2", "check_in", 5)
	ada := f.as("ada")

	reads := func() (events, points int32, listed, homed bool, semester int32) {
		s := stats(t, ada)
		h := home(t, ada)
		return s.TotalEvents, s.TotalPoints,
			slices.Contains(idsOf(myEvents(t, ada), (*buzzv1.EventAttended).GetId), "t1"),
			slices.Contains(idsOf(h.Attended, (*buzzv1.EventAttended).GetId), "t1"),
			h.Stats.Semester.TotalPoints
	}
	if e, p, listed, homed, sem := reads(); e != 2 || p != 15 || !listed || !homed || sem != 15 {
		t.Fatalf("before: %d events, %d points, listed %v, home %v, semester %d", e, p, listed, homed, sem)
	}

	f.exec(`UPDATE buzz_event SET "archivedAt" = now() WHERE id = 't1'`)
	if e, p, listed, homed, sem := reads(); e != 1 || p != 5 || listed || homed || sem != 5 {
		t.Errorf("archived: %d events, %d points, listed %v, home %v, semester %d", e, p, listed, homed, sem)
	}

	f.exec(`UPDATE buzz_event SET "archivedAt" = NULL WHERE id = 't1'`)
	if e, p, listed, homed, sem := reads(); e != 2 || p != 15 || !listed || !homed || sem != 15 {
		t.Errorf("restored: %d events, %d points, listed %v, home %v, semester %d", e, p, listed, homed, sem)
	}
}

// ---------------------------------------------------------- member scoping

// Members see only their own RSVPs, check-ins and totals: no request names a
// member, and a read of another member's rows comes back empty.
func TestMembersSeeOnlyTheirOwnRsvpsCheckInsAndTotals(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "shared", startsAt: clock.Add(-hour), seats: 1})
	f.event(spec{id: "next", startsAt: clock.Add(day), seats: 1})
	f.checkIn("shared", "ada", 10, clock.Add(-30*time.Minute))
	f.ledger("ada", "shared", "check_in", 10)
	f.rsvp("next", "ada", clock)
	f.wait("next", "bob", clock)

	// bob has nothing of ada's.
	bob := f.as("bob")
	if got := myRsvps(t, bob, "shared", "next"); len(got) != 0 {
		t.Errorf("bob's myRsvps = %v", got)
	}
	if got := rsvpState(t, bob, "shared", "next"); len(got.Going) != 0 || len(got.Waitlisted) != 1 || got.Waitlisted[0].EventId != "next" {
		t.Errorf("bob's rsvpState = %v", got)
	}
	if got := myEvents(t, bob); len(got) != 0 {
		t.Errorf("bob's myEvents = %v", got)
	}
	if got := stats(t, bob); got.TotalEvents != 0 || got.TotalPoints != 0 || got.MemberSince != nil {
		t.Errorf("bob's myStats = %v", got)
	}
	h := home(t, bob)
	if len(h.Attended) != 0 || h.Stats.TotalPoints != 0 || h.Stats.Semester.TotalPoints != 0 {
		t.Errorf("bob's home = %v", h)
	}
	for _, e := range h.Upcoming {
		if e.AttendedAt != nil || e.RsvpedAt != nil {
			t.Errorf("bob's home shows ada's attendance or RSVP on %s", e.Id)
		}
	}
	for _, e := range upcoming(t, bob) {
		if e.AttendedAt != nil || e.RsvpedAt != nil {
			t.Errorf("bob's upcoming shows ada's attendance or RSVP on %s", e.Id)
		}
	}

	// And ada has all of hers.
	ada := f.as("ada")
	if got := myRsvps(t, ada, "shared", "next"); !slices.Equal(got, []string{"next"}) {
		t.Errorf("ada's myRsvps = %v", got)
	}
	if got := stats(t, ada); got.TotalEvents != 1 || got.TotalPoints != 10 {
		t.Errorf("ada's myStats = %v", got)
	}
}

// Every member read refuses a caller with no session before any query runs.
func TestMemberReadsRefuseAnonymousCallers(t *testing.T) {
	f := setup(t)
	c := f.anonymous()
	ctx := t.Context()
	for name, err := range map[string]error{
		"myEvents": func() error { _, err := c.MyEvents(ctx, req(&buzzv1.EventServiceMyEventsRequest{})); return err }(),
		"myStats":  func() error { _, err := c.MyStats(ctx, req(&buzzv1.EventServiceMyStatsRequest{})); return err }(),
		"myRsvps":  func() error { _, err := c.MyRsvps(ctx, req(&buzzv1.EventServiceMyRsvpsRequest{})); return err }(),
		"rsvpState": func() error {
			_, err := c.RsvpState(ctx, req(&buzzv1.EventServiceRsvpStateRequest{}))
			return err
		}(),
		"upcoming": func() error { _, err := c.Upcoming(ctx, req(&buzzv1.EventServiceUpcomingRequest{})); return err }(),
		"peek": func() error {
			_, err := c.Peek(ctx, req(&buzzv1.EventServicePeekRequest{Code: "ABCD2345"}))
			return err
		}(),
		"home": func() error { _, err := c.Home(ctx, req(&buzzv1.EventServiceHomeRequest{})); return err }(),
	} {
		rpctest.Refused(t, name, err, connect.CodeUnauthenticated, "UNAUTHORIZED")
	}
	if n := f.count(`SELECT count(*) FROM buzz_rate_limit`); n != 0 {
		t.Errorf("%d rate limit rows after anonymous calls", n)
	}
}
