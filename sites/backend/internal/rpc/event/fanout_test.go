package event

import (
	"context"
	"errors"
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

// A mail server that never answers does not hold a cancel past its budget, and
// the cancel stands.
func TestCancelRsvpAnswersAtItsBudgetWhenTheMailServerNeverAnswers(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day)})
	mustRsvp(t, f.as("ada"), "e")
	f.svc.notify.Budget = 300 * time.Millisecond
	f.mail.hang = true

	start := time.Now()
	res := mustCancel(t, f.as("ada"), "e")
	wall := time.Since(start)

	if wall < 200*time.Millisecond || wall > 2*time.Second {
		t.Errorf("answered after %v, want about the 300 ms budget", wall)
	}
	if res.Uninvited {
		t.Error("the cancel invite reported as sent")
	}
	if got := f.going("e"); len(got) != 0 {
		t.Errorf("going = %v: the cancel must stand", got)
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
