// ports: tests/integration/rsvp.integration.test.ts (the RSVP, the calendar
// emails, the refusals) and "stays in step with event.rsvp and event.cancelRsvp"
// of rsvp-status.integration.test.ts.
package event

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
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

func (m *fakeMail) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent, m.seen = nil, nil
}

// holds says whether the member has an RSVP to the event right now, as the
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
	if first.EventId != "future" || !first.Rsvped {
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

func TestRsvpIsStillSavedWhenNoMailAccountIsSet(t *testing.T) {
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
	f.event(spec{id: "future", startsAt: clock.Add(48 * hour)})
	f.svc.notify = &notify.Notifier{}
	mustRsvp(t, f.as("ada"), "future")
	mustRsvp(t, f.as("bob"), "future")
	if res := mustCancel(t, f.as("ada"), "future"); res.Uninvited {
		t.Errorf("answer = %v", res)
	}
	if got := f.going("future"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v", got)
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
	// A repeat is still a no-op, and the RSVP can still be cancelled.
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
	f.event(spec{id: "started", startsAt: clock.Add(-hour)})
	f.event(spec{id: "archived", startsAt: clock.Add(48 * hour), archived: true})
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
	for _, id := range []string{"started", "archived"} {
		if got := len(f.going(id)); got != 0 {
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

// --------------------------------------------------------------- no seat limit

// An event may still have a seat limit stored. Nothing reads it: every RSVP is
// taken, and a web build from before the removal is told of no seats, no full
// event and no line.
func TestRsvpOnAnEventWithAStoredSeatLimitIsAlwaysTaken(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 1})
	for _, who := range []string{"ada", "bob", "cy"} {
		res := mustRsvp(t, f.as(who), "e")
		if !res.Rsvped || res.Waitlisted || res.WaitlistPosition != nil { //nolint:staticcheck // an older web build reads them
			t.Errorf("%s: %v", who, res)
		}
	}
	if got := f.going("e"); !slices.Equal(got, []string{"ada", "bob", "cy"}) {
		t.Errorf("going = %v", got)
	}
	if e := upcomingBy(t, f.as("cy"), "e"); e.MaxCheckIns != nil || e.SeatsLeft != nil || e.Full || e.WaitlistPosition != nil { //nolint:staticcheck // as above
		t.Errorf("upcoming for cy = %v", e)
	}
}

// A JavaScript Date holds milliseconds, so what an RSVP stores is a whole one,
// the one the call read.
func TestRsvpStoresAWholeMillisecond(t *testing.T) {
	f := setup(t)
	f.at(clock.Add(123456 * time.Nanosecond)) // 0.123456 ms past the second
	f.event(spec{id: "ms", startsAt: clock.Add(day)})
	mustRsvp(t, f.as("ada"), "ms")
	var ok bool
	var got time.Time
	f.scan(`SELECT "createdAt" = date_trunc('milliseconds', "createdAt"), "createdAt" FROM buzz_event_rsvp WHERE "eventId" = 'ms' AND "userId" = 'ada'`, nil, &ok, &got)
	if !ok || !got.Equal(clock) {
		t.Errorf("the RSVP was stored at %v, want %v exactly", got, clock)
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

	// The budget is spent. The RSVP still comes and goes, and nothing is sent.
	for i := range 3 {
		res := mustRsvp(t, ada, "e")
		if !res.Rsvped || res.Invited {
			t.Errorf("rsvp %d past the budget answered %v, want an RSVP and no email", i+1, res)
		}
		if !f.holds("e", "ada") {
			t.Errorf("rsvp %d past the budget left no RSVP", i+1)
		}
		if res := mustCancel(t, ada, "e"); res.Uninvited {
			t.Errorf("cancel %d past the budget answered %v, want no email", i+1, res)
		}
		if f.holds("e", "ada") {
			t.Errorf("cancel %d past the budget left the RSVP", i+1)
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

// Only an email that would go out takes from the budget: a repeat RSVP and a
// cancel that removed nothing send nothing, so they cost nothing.
func TestOnlyAnEmailThatWouldBeSentSpendsTheCalendarEmailBudget(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "open", startsAt: clock.Add(day)})
	ada := f.as("ada")

	mustRsvp(t, ada, "open")
	mustRsvp(t, ada, "open")   // a repeat
	mustCancel(t, ada, "open") // sends the cancellation
	mustCancel(t, ada, "open") // removes nothing
	mustCancel(t, ada, "nowhere")

	var n int
	f.scan(`SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'invite-mail:ada'`, nil, &n)
	if n != 2 {
		t.Errorf("the budget of ada was hit %d times, want 2 for her two emails", n)
	}
}

// A member's RSVP is theirs: no request names anyone else, so what the caller
// does cannot reach another member's RSVP.
func TestRsvpAndCancelActOnTheCallerAlone(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	mustRsvp(t, f.as("ada"), "e")
	mustCancel(t, f.as("cy"), "e")
	if got := f.going("e"); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("going = %v", got)
	}
	if _, err := cancelRsvp(f.anonymous(), "e"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a signed-out cancel got %v", err)
	}
}
