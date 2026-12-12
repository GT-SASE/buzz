package event

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// An edit that moves a whole series emails everyone who RSVPed to any of it, and
// does not stop at the time a member's RSVP gets: the edit has saved, and a member
// who is not told keeps the old time on their calendar for good, because saving the
// same edit again moves nothing. A slow mail server makes the officer wait; it drops
// no message.
func TestUpdateOfASeriesTellsEveryMemberWhenTheSendsTakeLongerThanAnRsvpBudget(t *testing.T) {
	f := setup(t)
	rows := f.series("slow", 10)
	users := f.users(6)
	for _, id := range users {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.svc.notify.Budget = 300 * time.Millisecond
	// 60 messages on five senders at 100 ms are 12 rounds, 1.2 s: four times the budget.
	f.mail.delay = 100 * time.Millisecond
	moved := rows[0].StartsAt.Add(hour)

	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))

	if got := res.Invites; got.Sent != 60 || got.Failed != 0 {
		t.Errorf("invites = %v, want all 60 sent", got)
	}
	perMember := map[string]int{}
	for _, m := range f.mail.messages() {
		perMember[m.To]++
	}
	for _, id := range users {
		if perMember[id+"@gatech.edu"] != 10 {
			t.Errorf("%s got %d invites, want one per occurrence", id, perMember[id+"@gatech.edu"])
		}
	}
	if res.Occurrences != 10 {
		t.Errorf("occurrences = %d", res.Occurrences)
	}
}

// Archiving a series cancels it for everyone who RSVPed, with the same reach.
func TestSetArchivedOfASeriesTellsEveryMemberWhenTheSendsTakeLongerThanAnRsvpBudget(t *testing.T) {
	f := setup(t)
	rows := f.series("slow", 3)
	for _, id := range f.users(4) {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.svc.notify.Budget = 100 * time.Millisecond
	// 12 messages on five senders at 100 ms are 3 rounds, three times the budget.
	f.mail.delay = 100 * time.Millisecond

	res := setArchived(t, f.as("officer"), rows[0].ID, true, future)

	if got := res.Invites; got.Sent != 12 || got.Failed != 0 {
		t.Errorf("invites = %v, want all 12 sent", got)
	}
	if got := len(f.mail.messages()); got != 12 {
		t.Errorf("%d messages sent, want 12", got)
	}
}

// A mail server that takes every message and answers none does not hold the edit
// for ever: the ceiling ends it, the messages not sent are failed and the officer
// is told so, and the edit stands.
func TestUpdateOfASeriesEndsAtTheCeilingWhenTheMailServerNeverAnswers(t *testing.T) {
	f := setup(t)
	rows := f.series("hung", 4)
	for _, id := range f.users(5) {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.svc.notify.Ceiling = 300 * time.Millisecond
	f.mail.hang = true
	moved := rows[0].StartsAt.Add(hour)

	start := time.Now()
	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))
	wall := time.Since(start)

	if wall < 250*time.Millisecond || wall > 3*time.Second {
		t.Errorf("answered after %v, want about the 300 ms ceiling", wall)
	}
	if got := res.Invites; got.Sent != 0 || got.Failed != 20 {
		t.Errorf("invites = %v, want all 20 failed", got)
	}
	for i, o := range f.occurrences(rows[0].ID) {
		if want := rows[i].StartsAt.Add(hour); !o.StartsAt.Equal(want) {
			t.Errorf("occurrence %d starts %v, want %v: the edit must stand", i, o.StartsAt, want)
		}
	}
}

// With the time to send all of them, every member of every occurrence is told
// once, and the ones who opted out are skipped in each. One occurrence has one
// member to tell, so only a set of senders shared by the occurrences gets five
// messages out at once.
func TestUpdateOfASeriesTellsEveryOccurrencesMembersThroughOneSetOfSenders(t *testing.T) {
	f := setup(t)
	rows := f.series("fast", 10)
	u := f.users(2)
	for _, id := range u {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.optOut(u[1])
	f.mail.delay = 200 * time.Millisecond

	start := time.Now()
	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(rows[0].StartsAt.Add(hour)) }))
	wall := time.Since(start)

	if got := res.Invites; got.Sent != 10 || got.Skipped != 10 || got.Failed != 0 {
		t.Errorf("invites = %v, want 10 sent and 10 skipped", got)
	}
	perMember := map[string]int{}
	for _, m := range f.mail.messages() {
		perMember[m.To]++
	}
	if perMember[u[0]+"@gatech.edu"] != 10 || perMember[u[1]+"@gatech.edu"] != 0 {
		t.Errorf("sent to %v, want the member who did not opt out once per occurrence", perMember)
	}
	// 10 sends on five senders are 2 rounds of 200 ms. One occurrence after another,
	// each with its own sender, would be 10 rounds and never two at once.
	if f.mail.mostIn != 5 {
		t.Errorf("%d sends overlapped at most, want 5", f.mail.mostIn)
	}
	if wall > 1500*time.Millisecond {
		t.Errorf("took %v, want about 0.4 s: one occurrence after another takes 2 s", wall)
	}
}

func TestCancelRsvpAnswersAtTheCeilingWhenTheMailServerNeverAnswers(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day), seats: 1})
	mustRsvp(t, f.as("ada"), "e")
	mustRsvp(t, f.as("bob"), "e")
	f.svc.notify.Budget = 300 * time.Millisecond
	f.svc.notify.Ceiling = 600 * time.Millisecond
	f.mail.hang = true

	start := time.Now()
	res := mustCancel(t, f.as("ada"), "e")
	wall := time.Since(start)

	// The cancel invite hangs until its budget ends it, and bob's promotion, which is
	// a seat he holds, until the ceiling. Before, each waited out the mail transport's
	// own 10 s, one after the other.
	if wall < 500*time.Millisecond || wall > 2*time.Second {
		t.Errorf("answered after %v, want about the 600 ms ceiling", wall)
	}
	if res.Uninvited {
		t.Error("the cancel invite reported as sent")
	}
	if got := f.going("e"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v: the cancel and the promotion must stand", got)
	}
}

// The member's own message and the promotions do not wait on each other.
func TestCancelRsvpSendsTheMembersInviteWhileThePromotionsGo(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day), seats: 1})
	mustRsvp(t, f.as("ada"), "e")
	mustRsvp(t, f.as("bob"), "e")
	f.mail.reset()
	f.mail.delay = 500 * time.Millisecond

	start := time.Now()
	res := mustCancel(t, f.as("ada"), "e")
	wall := time.Since(start)

	if !res.Uninvited || len(f.mail.messages()) != 2 {
		t.Errorf("uninvited %v, %d messages sent, want the cancel invite and bob's promotion", res.Uninvited, len(f.mail.messages()))
	}
	if wall > 900*time.Millisecond {
		t.Errorf("took %v, want about 500 ms: the two sends are not in a row", wall)
	}
}

func TestRsvpSendsTheMembersInviteWhileThePromotionsGo(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "gap", startsAt: clock.Add(day), seats: 4})
	f.rsvp("gap", "ada", clock.Add(-3*hour))
	f.wait("gap", "bob", clock.Add(-2*hour))
	f.wait("gap", "cy", clock.Add(-hour))
	f.mail.reset()
	f.mail.delay = 500 * time.Millisecond

	// Bob and Cy move up onto free seats, and so does the newcomer.
	start := time.Now()
	res := mustRsvp(t, f.as(u[0]), "gap")
	wall := time.Since(start)

	if !res.Rsvped || !res.Invited {
		t.Errorf("answer = %v", res)
	}
	if got := len(f.mail.messages()); got != 3 {
		t.Errorf("%d messages sent, want the newcomer's and the two promotions", got)
	}
	if wall > 900*time.Millisecond {
		t.Errorf("took %v, want about 500 ms: the newcomer's invite does not wait for the promotions", wall)
	}
}

// seatedSeries is series with n occurrences and the seats each has.
func (f *fixture) seatedSeries(title string, n, seats int32) []occurrence {
	f.t.Helper()
	r := newEvent(title)
	r.StartsAt, r.Location, r.MaxCheckIns, r.Repeat = stamp(clock.Add(3*day)), ptr("Klaus 1116"), ptr(seats), weekly(n)
	return f.occurrences(create(f.t, f.as("officer"), r).Id)
}

// seatMessages is how many of the messages sent tell a member a seat opened.
func (f *fixture) seatMessages() (n int) {
	for _, m := range f.mail.messages() {
		if strings.HasPrefix(m.Subject, "A seat opened") {
			n++
		}
	}
	return n
}

// An edit that lifts the seats of a series moves the waiters of every occurrence up,
// and the members who RSVPed are told of its new time. The messages are one queue
// for the five senders: the slow promotions of one occurrence do not make the rest
// wait for them, and the ceiling is for all of them together. Here the promotions
// one occurrence after another take 1.2 s and the invites 0.9 s more, past the
// ceiling, where one queue takes 1.2 s.
func TestUpdateOfASeriesSendsTheInvitesWhileThePromotionsOfItsOccurrencesAreStillGoing(t *testing.T) {
	f := setup(t)
	rows := f.seatedSeries("lift", 4, 3)
	u := f.users(5)
	for _, o := range rows {
		for _, id := range u[:3] {
			f.rsvp(o.ID, id, clock.Add(-hour))
		}
		for _, id := range u[3:] {
			f.wait(o.ID, id, clock.Add(-hour))
		}
	}
	f.svc.notify.Ceiling = 1700 * time.Millisecond
	f.mail.delay = 300 * time.Millisecond

	// No MaxCheckIns lifts the limit, so each occurrence's two waiters get a seat.
	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(rows[0].StartsAt.Add(hour)) }))

	if res.Promoted != 8 {
		t.Fatalf("promoted %d, want 8", res.Promoted)
	}
	if got := res.Invites; got.Sent != 12 || got.Failed != 0 {
		t.Errorf("invites = %v, want the 12 invites sent", got)
	}
	if got := f.seatMessages(); got != 8 {
		t.Errorf("%d members were told a seat opened, want 8", got)
	}
}

// Restoring a series gives the seats freed while it was archived to the waiters, and
// puts it back on the calendars of the members who RSVPed. One queue, as in Update.
func TestSetArchivedRestoreOfASeriesSendsTheInvitesWhileThePromotionsAreStillGoing(t *testing.T) {
	f := setup(t)
	rows := f.seatedSeries("back", 4, 2)
	u := f.users(3)
	for _, o := range rows {
		f.rsvp(o.ID, u[0], clock.Add(-hour))
		f.rsvp(o.ID, u[1], clock.Add(-hour))
		f.wait(o.ID, u[2], clock.Add(-hour))
	}
	officer := f.as("officer")
	setArchived(t, officer, rows[0].ID, true, future)
	f.exec(`DELETE FROM buzz_event_rsvp WHERE "userId" = $1`, u[1])
	f.mail.reset()
	f.svc.notify.Ceiling = 1100 * time.Millisecond
	f.mail.delay = 300 * time.Millisecond

	// One promotion and one invite for each of the four, 4 sends one after another
	// and then 4, where one queue is two rounds.
	res := setArchived(t, officer, rows[0].ID, false, future)

	if got := res.Invites; got.Sent != 4 || got.Failed != 0 {
		t.Errorf("invites = %v, want the 4 invites sent", got)
	}
	if got := f.seatMessages(); got != 4 {
		t.Errorf("%d members were told a seat opened, want 4", got)
	}
}

// The members an RSVP moved up onto a seat hold it whether or not the caller's own
// message goes out in time, so they are told even when the caller's budget is
// already spent.
func TestRsvpTellsTheMembersItMovedUpEvenWhenTheCallersBudgetIsSpent(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(1)
	f.event(spec{id: "gap", startsAt: clock.Add(day), seats: 4})
	f.rsvp("gap", "ada", clock.Add(-3*hour))
	f.wait("gap", "bob", clock.Add(-2*hour))
	f.wait("gap", "cy", clock.Add(-hour))
	f.mail.reset()
	f.svc.notify.Budget = time.Nanosecond

	mustRsvp(t, f.as(u[0]), "gap")

	if got := f.seatMessages(); got != 2 {
		t.Errorf("%d members were told a seat opened, want bob and cy", got)
	}
}

// A line long enough to take longer than the budget is still told in full.
func TestRsvpTellsAWholeLongLineItMovedUpPastTheCallersBudget(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(7)
	f.event(spec{id: "line", startsAt: clock.Add(day), seats: 8})
	f.rsvp("line", "ada", clock.Add(-9*hour))
	for i, id := range u[:6] {
		f.wait("line", id, clock.Add(time.Duration(i-8)*hour))
	}
	f.mail.reset()
	f.svc.notify.Budget = 300 * time.Millisecond
	// Six promotions on five senders are two rounds, 400 ms: more than the budget.
	f.mail.delay = 200 * time.Millisecond

	mustRsvp(t, f.as(u[6]), "line")

	if got := f.seatMessages(); got != 6 {
		t.Errorf("%d members were told a seat opened, want all 6", got)
	}
}

// Gmail throttles parallel connections, so one request has at most five sends on the
// wire: the member's own message among them, not a sixth beside a full set of
// senders for the promotions, and it starts at once, not behind the line.
func TestRsvpKeepsToFiveSendsOnTheWireAndSendsTheCallersMessageFirst(t *testing.T) {
	f := setup(t)
	f.ticking()
	u := f.users(7)
	f.event(spec{id: "line", startsAt: clock.Add(day), seats: 8})
	f.rsvp("line", "ada", clock.Add(-9*hour))
	for i, id := range u[:6] {
		f.wait("line", id, clock.Add(time.Duration(i-8)*hour))
	}
	f.mail.reset()
	f.mail.started = nil
	f.mail.delay = 200 * time.Millisecond

	res := mustRsvp(t, f.as(u[6]), "line")

	if !res.Rsvped || !res.Invited || f.seatMessages() != 6 {
		t.Fatalf("answer = %v, %d seat messages, want the caller invited and 6 members told", res, f.seatMessages())
	}
	if f.mail.mostIn != 5 {
		t.Errorf("%d sends on the wire at once, want 5: the caller's message is one of them", f.mail.mostIn)
	}
	if i := slices.Index(f.mail.started, u[6]+"@gatech.edu"); i < 0 || i >= 5 {
		t.Errorf("the caller's message started %dth, want among the first 5: %v", i+1, f.mail.started)
	}
}

func TestCancelRsvpTellsTheWaiterItMovedUpEvenWhenTheCallersBudgetIsSpent(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day), seats: 1})
	mustRsvp(t, f.as("ada"), "e")
	mustRsvp(t, f.as("bob"), "e")
	f.mail.reset()
	f.svc.notify.Budget = time.Nanosecond

	mustCancel(t, f.as("ada"), "e")

	if got := f.seatMessages(); got != 1 {
		t.Errorf("%d members were told a seat opened, want bob", got)
	}
}

// countingDB counts the statements that start with a query's name, which sqlc writes
// as the first line of each.
type countingDB struct {
	buzz.DBTX
	mu    sync.Mutex
	names []string
	// failFirst, when set, is the name of a query whose first run fails, as a dropped
	// connection does.
	failFirst string
	failed    bool
}

func (c *countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	name := strings.TrimPrefix(strings.SplitN(sql, "\n", 2)[0], "-- name: ")
	c.mu.Lock()
	c.names = append(c.names, name)
	fail := c.failFirst != "" && strings.HasPrefix(name, c.failFirst) && !c.failed
	c.failed = c.failed || fail
	c.mu.Unlock()
	if fail {
		return nil, errors.New("connection reset by peer")
	}
	return c.DBTX.Query(ctx, sql, args...)
}

func (c *countingDB) count(prefix string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, name := range c.names {
		if strings.HasPrefix(name, prefix) {
			n++
		}
	}
	return n
}

// An edit of a series reads who RSVPed to every occurrence in one statement, not one
// for each, so ten occurrences are one read of the members before the first invite.
func TestUpdateOfASeriesReadsWhoRSVPedToAllItsOccurrencesInOneStatement(t *testing.T) {
	f := setup(t)
	rows := f.series("one read", 10)
	for _, id := range f.users(3) {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	counted := &countingDB{DBTX: f.pool}
	f.svc.q = buzz.New(counted)

	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(rows[0].StartsAt.Add(hour)) }))

	if got := res.Invites; got.Sent != 30 || got.Failed != 0 {
		t.Errorf("invites = %v, want all 30 sent", got)
	}
	if n := counted.count("EventRsvpRecipients"); n != 1 {
		t.Errorf("who RSVPed was read in %d statements, want 1 for the 10 occurrences", n)
	}
}

// The one statement that reads who RSVPed fails once. Only a read that succeeded is
// kept: the occurrence that asked is a failed lookup, and the next one asks again, so
// one dropped connection costs one occurrence and not the whole series.
func TestUpdateOfASeriesReadsWhoRSVPedAgainAfterTheSharedReadFails(t *testing.T) {
	f := setup(t)
	rows := f.series("retry", 3)
	for _, id := range f.users(2) {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	counted := &countingDB{DBTX: f.pool, failFirst: "EventRsvpRecipientsOf"}
	f.svc.q = buzz.New(counted)

	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(rows[0].StartsAt.Add(hour)) }))

	if got := res.Invites; got.Sent != 4 || got.Failed != 1 {
		t.Errorf("invites = %v, want the other two occurrences' 4 sent and the first's lookup failed", got)
	}
	if n := counted.count("EventRsvpRecipients"); n != 2 {
		t.Errorf("who RSVPed was read in %d statements, want the one that failed and one more", n)
	}
}
