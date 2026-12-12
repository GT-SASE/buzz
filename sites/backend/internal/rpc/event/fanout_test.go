package event

import (
	"slices"
	"testing"
	"time"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// An edit that moves a whole series emails everyone who RSVPed to any of it. When
// the mail server is slow the web is still owed an answer inside its 15 s: the edit
// has saved, the messages not sent in time are failed, and the officer is told so.
func TestUpdateOfASeriesAnswersInsideItsBudgetWhenTheMailServerIsSlow(t *testing.T) {
	f := setup(t)
	rows := f.series("slow", 10)
	for _, id := range f.users(10) {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.svc.notify.Budget = time.Second
	f.mail.delay = 200 * time.Millisecond
	moved := rows[0].StartsAt.Add(hour)

	start := time.Now()
	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))
	wall := time.Since(start)

	// 100 messages on five senders at 200 ms each would take 4 s.
	if wall > 2500*time.Millisecond {
		t.Errorf("answered after %v, want about the 1 s budget", wall)
	}
	if got := res.Invites; got.Sent == 0 || got.Failed == 0 || got.Sent+got.Failed != 100 {
		t.Errorf("invites = %v, want some sent, the rest failed, 100 in all", got)
	}
	if res.Occurrences != 10 {
		t.Errorf("occurrences = %d", res.Occurrences)
	}
	for i, o := range f.occurrences(rows[0].ID) {
		if want := rows[i].StartsAt.Add(hour); !o.StartsAt.Equal(want) {
			t.Errorf("occurrence %d starts %v, want %v: the edit must stand", i, o.StartsAt, want)
		}
	}
}

// With the time to send all of them, every member of every occurrence is told
// once, and the ones who opted out are skipped in each.
func TestUpdateOfASeriesTellsEveryOccurrencesMembersThroughOneSetOfSenders(t *testing.T) {
	f := setup(t)
	rows := f.series("fast", 10)
	u := f.users(4)
	for _, id := range u {
		for _, o := range rows {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.optOut(u[3])
	f.mail.delay = 200 * time.Millisecond

	start := time.Now()
	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(rows[0].StartsAt.Add(hour)) }))
	wall := time.Since(start)

	if got := res.Invites; got.Sent != 30 || got.Skipped != 10 || got.Failed != 0 {
		t.Errorf("invites = %v, want 30 sent and 10 skipped", got)
	}
	perMember := map[string]int{}
	for _, m := range f.mail.messages() {
		perMember[m.To]++
	}
	for _, id := range u[:3] {
		if perMember[id+"@gatech.edu"] != 10 {
			t.Errorf("%s got %d invites, want one per occurrence", id, perMember[id+"@gatech.edu"])
		}
	}
	// 30 sends on five senders are 6 rounds of 200 ms. Ten sets of three, one
	// occurrence after another, would be 10 rounds.
	if wall > 1600*time.Millisecond {
		t.Errorf("took %v, want about 1.2 s", wall)
	}
}

func TestCancelRsvpAnswersInsideItsBudgetWhenTheMailServerNeverAnswers(t *testing.T) {
	f := setup(t)
	f.ticking()
	f.event(spec{id: "e", title: "Dinner", startsAt: clock.Add(2 * day), seats: 1})
	mustRsvp(t, f.as("ada"), "e")
	mustRsvp(t, f.as("bob"), "e")
	f.svc.notify.Budget = 300 * time.Millisecond
	f.mail.hang = true

	start := time.Now()
	res := mustCancel(t, f.as("ada"), "e")
	wall := time.Since(start)

	// The cancel invite and bob's promotion each hang until the budget ends them.
	// Before, each waited out the mail transport's own 10 s, one after the other.
	if wall < 250*time.Millisecond || wall > 2*time.Second {
		t.Errorf("answered after %v, want about the 300 ms budget", wall)
	}
	if res.Uninvited {
		t.Error("the cancel invite reported as sent")
	}
	if got := f.going("e"); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("going = %v: the cancel and the promotion must stand", got)
	}
}

// What the member's own message and the promotions answer to is the same budget,
// and neither waits on the other.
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
