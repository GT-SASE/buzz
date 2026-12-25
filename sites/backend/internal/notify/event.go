package notify

import (
	"cmp"
	"context"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Recipient is a member a message goes to.
type Recipient struct{ ID, Email string }

// lineBreaks are what a title may hold that a Subject header may not.
var lineBreaks = regexp.MustCompile(`[\r\n]+`)

// sendInvite is sendCalendarInvite for a change the organizer made: the same
// entry as the one sent before, with a later SEQUENCE, so the calendar replaces
// it. It reports whether the message went out, and logs why when it did not.
func (n *Notifier) sendInvite(ctx context.Context, method Method, e InviteEvent, to string, change Change) bool {
	subject, text := changeCopy(change, e.Title)
	return n.send(ctx, method, e, to, subject, text)
}

// MemberInvite is sendCalendarInvite for a member's own doing, with no change
// behind it: their RSVP puts the event on their calendar (REQUEST) and their
// cancel takes it off (CANCEL). It reports whether the message went out, which is
// false when no mail account is set, and it outlives the request that asked: the
// RSVP it answers has committed. Call it after the commit.
func (n *Notifier) MemberInvite(ctx context.Context, method Method, e InviteEvent, to string) bool {
	subject, text := "You're going: "+e.Title, "See you at "+e.Title+". It's on your calendar."
	if method == Cancel {
		subject, text = "Cancelled: "+e.Title, "Your RSVP for "+e.Title+" is cancelled."
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	return n.send(ctx, method, e, to, subject, text)
}

func (n *Notifier) send(ctx context.Context, method Method, e InviteEvent, to, subject, text string) bool {
	if n.Mail == nil {
		return false
	}
	err := n.Mail.SendInvite(ctx, to, lineBreaks.ReplaceAllString(subject, " "), text, mail.Invite{
		Method:  string(method),
		Content: InviteICS(method, e, n.Mail.User, to, time.Now()),
	})
	if err != nil {
		n.log().ErrorContext(ctx, "Calendar invite failed", "err", redactAddresses(err.Error()))
		return false
	}
	return true
}

// whenLayout is how the channel post writes a start: Intl's en-US with a short
// weekday, month and time zone, in Atlanta, as Bun's ICU writes it (Node's, with
// CLDR 42, puts U+202F before PM; event-golden.json holds what Bun wrote).
const whenLayout = "Mon, Jan 2, 3:04 PM MST"

// eventChannelPost is the Discord post about a change. site is the public
// origin its link starts with.
func eventChannelPost(site string, e InviteEvent, change Change) string {
	when := e.StartsAt.In(terms.Atlanta()).Format(whenLayout)
	where := ""
	if e.Location != "" {
		where = " at " + e.Location
	}
	link := site + "/events/" + e.ID
	switch change {
	case Cancelled:
		return "Cancelled: " + e.Title + " (" + when + ")."
	case Restored:
		return "Back on: " + e.Title + ", " + when + where + ".\n" + link
	}
	return "Changed: " + e.Title + " is now " + when + where + ".\n" + link
}

// Occurrence is one event a change touched, and how to find the members who RSVPed
// to it.
type Occurrence struct {
	Event      InviteEvent
	Recipients func(context.Context) ([]Recipient, error)
}

// Promotion is the members an edit moved off the waitlist of an event onto a seat.
type Promotion struct {
	Event   InviteEvent
	Members []Recipient
}

// EventChange tells everyone who RSVPed to the occurrences of an edit about a time
// or place change, a cancellation or a restore, and the members the edit moved off
// a waitlist onto a seat that they have one. The email is the calendar invite
// itself (same entry, later sequence), so the calendar updates and nobody gets two
// messages. A member who switched event emails off keeps the old entry; that is
// looked up once for the whole edit. A promotion answers something the member did,
// so it ignores the opt-out (see MemberChange), and a member the edit moved up is
// in promotions and not in the occurrence's Recipients. Every message of the edit
// goes out through one set of senders, under ctx's deadline (see WithCeiling): the
// promotions first, which need no lookup and go out while the lookups of who else
// to tell run, so a lookup that hangs does not hold them back and a slow promotion
// holds one sender and not the edit. The Notice counts the messages about the
// change, not the promotions. The channel post is about the first occurrence, goes
// out whoever RSVPed, and only when post is set: an edit that moved many
// occurrences posts once. It runs beside the emails, so a slow mail server cannot
// use up its time. Call it after the change has committed, never inside its
// transaction.
func (n *Notifier) EventChange(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence, promotions []Promotion, post bool) Notice {
	// The change has committed. A request that is cancelled now must not drop the
	// message, so the send outlives the request.
	ctx, cancel := detach(ctx)
	defer cancel()

	channel := ChannelOff
	var posting sync.WaitGroup
	if post && len(occurrences) > 0 {
		posting.Go(func() { channel = n.PostToChannel(ctx, eventChannelPost(n.Site, occurrences[0].Event, change)) })
	}
	notice := n.inviteRSVPs(ctx, q, change, occurrences, promotions)
	posting.Wait()
	notice.Channel = channel
	return notice
}

// queueInvites reads who to tell and queues each occurrence's invites as its read
// returns, so one that is slow, hangs or fails holds back only itself, and the
// ones already queued go out. A read that fails or hangs counts as one failure for
// its occurrence, since how many members it holds is not known, and the next
// occurrence reads for itself. Nobody may be emailed before the opt-outs are known,
// so they are read once, when the first occurrence with a member to tell has
// returned, and not at all when nobody RSVPed: when they cannot be read nobody is
// told, since an opted-out member must not be, and every member loaded counts as
// failed. Each read has its own time (Notifier.Lookup), and together they get half of
// the time the messages have left, so what they find always has the other half to go
// out in; an occurrence not read by then counts as failed. told counts the invites
// that went out; wanted, failed and skipped are for the Notice. It runs beside the
// senders, which take the invites as they are queued.
func (n *Notifier) queueInvites(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence, queue chan<- job, told *atomic.Int32) (wanted, failed, skipped int32) {
	method := Request
	if change == Cancelled {
		method = Cancel
	}
	lookup := cmp.Or(n.Lookup, DefaultLookup)
	reads := ctx
	if d, ok := ctx.Deadline(); ok {
		var stop context.CancelFunc
		reads, stop = context.WithDeadline(ctx, time.Now().Add(time.Until(d)/2))
		defer stop()
	}

	var optedOut map[string]bool
	var optErr error
	var optRead bool
	for _, o := range occurrences {
		rs, err := within(reads, lookup, o.Recipients)
		if err != nil {
			n.log().ErrorContext(ctx, "Could not notify members", "category", string(CategoryEvent), "err", err)
			failed++
			continue
		}
		if len(rs) == 0 {
			continue
		}
		if !optRead {
			optRead = true
			optedOut, optErr = within(reads, lookup, func(ctx context.Context) (map[string]bool, error) { return OptedOutOf(ctx, q, CategoryEvent) })
			if optErr != nil {
				n.log().ErrorContext(ctx, "Could not notify members", "category", string(CategoryEvent), "err", optErr)
			}
		}
		if optErr != nil {
			failed += int32(len(rs)) //nolint:gosec // G115: the members of one event, far below 2^31.
			continue
		}
		for _, r := range rs {
			if optedOut[r.ID] {
				skipped++
				continue
			}
			wanted++
			queue <- job{ctx, func(ctx context.Context) bool {
				ok := n.sendInvite(ctx, method, o.Event, r.Email, change)
				if ok {
					told.Add(1)
				}
				return ok
			}}
		}
	}
	return wanted, failed, skipped
}

// inviteRSVPs sends the promotions, then each occurrence's invite to the members who
// RSVPed and have not opted out of event emails, all through one set of senders, and
// tells the officer how the invites went. The promotions are in the queue before
// anything is looked up, and the lookups run beside the senders, which take the
// invites as they are queued.
func (n *Notifier) inviteRSVPs(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence, promotions []Promotion) Notice {
	// A member who holds a seat they do not know of is worse off than one who has an
	// old calendar time, so the promotions are first in the queue.
	seats := 0
	for _, p := range promotions {
		seats += len(p.Members)
	}
	queue := make(chan job, seats)
	for _, p := range promotions {
		for _, m := range p.Members {
			queue <- job{ctx, func(ctx context.Context) bool { return n.sendInvite(ctx, Request, p.Event, m.Email, Promoted) }}
		}
	}

	var told atomic.Int32
	var wanted, failed, skipped int32
	go func() {
		defer close(queue)
		wanted, failed, skipped = n.queueInvites(ctx, q, change, occurrences, queue, &told)
	}()
	sendAll(n.log(), queue)

	// sendAll returned after the queue was closed, which is after the lookups' answers.
	sent := told.Load()
	return Notice{Sent: sent, Failed: failed + wanted - sent, Skipped: skipped, Channel: ChannelOff}
}

// MemberChange sends what a member's own RSVP or cancel sends once it has committed:
// own, the message to the member (nil for none), and the promotions of the members
// who just moved off a waitlist onto a seat, who are told with the same calendar
// entry an RSVP creates. All of it goes through one set of senders, own first, so a
// request has at most sendBatch messages on the wire and the member's own message
// does not wait behind the promotions. Each answers to its own deadline. own gets
// WithBudget, so the member has an answer inside the web's 15 s. The promotions get
// WithCeiling: a member moved up holds a seat they do not know of until told, and
// nothing tells them later, so the answer waits for them, and a slow mail server and
// a long line can hold it past the web's 15 s. A promotion is transactional like a
// committee decision, so it ignores the event-email opt-out: it answers something
// the member did (joining the waitlist), and the seat goes to the next person if
// they never learn they have it. No channel post: it concerns one member, not the
// chapter. The Notice counts the promotions; own reports for itself.
func (n *Notifier) MemberChange(ctx context.Context, e InviteEvent, own func(context.Context) bool, promoted []Recipient) Notice {
	budget, stopBudget := n.WithBudget(ctx)
	defer stopBudget()
	ceiling, stopCeiling := n.WithCeiling(ctx)
	defer stopCeiling()

	queue := make(chan job, 1+len(promoted))
	var ownSent bool
	if own != nil {
		queue <- job{budget, func(ctx context.Context) bool { ownSent = own(ctx); return ownSent }}
	}
	for _, r := range promoted {
		queue <- job{ceiling, func(ctx context.Context) bool { return n.sendInvite(ctx, Request, e, r.Email, Promoted) }}
	}
	close(queue)
	sent, failed := sendAll(n.log(), queue)

	if len(promoted) == 0 {
		return NoNotice
	}
	if own != nil {
		if ownSent {
			sent--
		} else {
			failed--
		}
	}
	return Notice{Sent: sent, Failed: failed, Channel: ChannelOff}
}

// SeatNotice is a member a line moved up, and the event they now have a seat at.
type SeatNotice struct {
	Event InviteEvent
	To    Recipient
}

// PromotionInvites sends each notice under ctx's one deadline, for a caller that
// must answer before it, and returns the ones that did not go out.
func (n *Notifier) PromotionInvites(ctx context.Context, notices []SeatNotice) (unsent []SeatNotice) {
	went := make([]bool, len(notices))
	queue := make(chan job, len(notices))
	for i, m := range notices {
		queue <- job{ctx, func(ctx context.Context) bool {
			went[i] = n.sendInvite(ctx, Request, m.Event, m.To.Email, Promoted)
			return went[i]
		}}
	}
	close(queue)
	sendAll(n.log(), queue)
	for i, m := range notices {
		if !went[i] {
			unsent = append(unsent, m)
		}
	}
	return unsent
}

// PromotionInvite is the promotion message for one member, who asked for the seat the
// message tells them they have: the same calendar entry, and whether it went out,
// which is false when no mail account is set. Call it after the commit.
func (n *Notifier) PromotionInvite(ctx context.Context, e InviteEvent, to string) bool {
	ctx, cancel := detach(ctx)
	defer cancel()
	return n.sendInvite(ctx, Request, e, to, Promoted)
}
