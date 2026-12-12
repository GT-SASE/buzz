package notify

import (
	"context"
	"regexp"
	"sync"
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

// EventChange tells everyone who RSVPed to the occurrences of an edit about a time
// or place change, a cancellation or a restore. The email is the calendar invite
// itself (same entry, later sequence), so the calendar updates and nobody gets two
// messages. A member who switched event emails off keeps the old entry; that is
// looked up once for the whole edit. All the messages of the edit go out through
// one set of senders, occurrence by occurrence, under ctx's deadline (see
// WithCeiling). The channel post is about the first occurrence, goes out whoever
// RSVPed, and only when post is set: an edit that moved many occurrences posts
// once. It runs beside the emails, so a slow mail server cannot use up its time.
// Call it after the change has committed, never inside its transaction.
func (n *Notifier) EventChange(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence, post bool) Notice {
	// The change has committed. A request that is cancelled now must not drop the
	// message, so the send outlives the request.
	ctx, cancel := detach(ctx)
	defer cancel()

	channel := ChannelOff
	var posting sync.WaitGroup
	if post && len(occurrences) > 0 {
		posting.Go(func() { channel = n.PostToChannel(ctx, eventChannelPost(n.Site, occurrences[0].Event, change)) })
	}
	notice := n.inviteRSVPs(ctx, q, change, occurrences)
	posting.Wait()
	notice.Channel = channel
	return notice
}

// inviteRSVPs sends each occurrence's invite to the members who RSVPed and have
// not opted out of event emails, and tells the officer how it went. An occurrence
// whose RSVPs cannot be loaded counts as one failure, since how many members it
// holds is not known. When the opt-outs cannot be read nobody is told, since an
// opted-out member must not be, and every member loaded counts as failed.
func (n *Notifier) inviteRSVPs(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence) Notice {
	method := Request
	if change == Cancelled {
		method = Cancel
	}
	notice := Notice{Channel: ChannelOff}
	rsvped := make([][]Recipient, len(occurrences))
	var loaded int
	for i, o := range occurrences {
		rs, err := o.Recipients(ctx)
		if err != nil {
			n.log().ErrorContext(ctx, "Could not notify members", "category", string(CategoryEvent), "err", err)
			notice.Failed++
			continue
		}
		rsvped[i], loaded = rs, loaded+len(rs)
	}
	var optedOut map[string]bool
	if loaded > 0 {
		var err error
		if optedOut, err = OptedOutOf(ctx, q, CategoryEvent); err != nil {
			n.log().ErrorContext(ctx, "Could not notify members", "category", string(CategoryEvent), "err", err)
			notice.Failed += int32(loaded) //nolint:gosec // G115: a list of the members of a few dozen events, far below 2^31.
			return notice
		}
	}
	type invite struct {
		event InviteEvent
		to    string
	}
	var wanted []invite
	for i, rs := range rsvped {
		for _, r := range rs {
			if optedOut[r.ID] {
				notice.Skipped++
			} else {
				wanted = append(wanted, invite{occurrences[i].Event, r.Email})
			}
		}
	}
	sent, failed := fanOut(ctx, n.log(), wanted, func(ctx context.Context, w invite) bool {
		return n.sendInvite(ctx, method, w.event, w.to, change)
	})
	notice.Sent, notice.Failed = sent, notice.Failed+failed
	return notice
}

// WaitlistPromotion tells the members who just moved off a waitlist onto a seat.
// It is transactional like a committee decision, so it ignores the event-email
// opt-out: it answers something the member did (joining the waitlist), and they
// hold a seat that goes to the next person if they never learn they have it. The
// email is the calendar invite, the same entry an RSVP creates. No channel post:
// it concerns one member, not the chapter.
func (n *Notifier) WaitlistPromotion(ctx context.Context, e InviteEvent, promoted []Recipient) Notice {
	if len(promoted) == 0 {
		return NoNotice
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	sent, failed := fanOut(ctx, n.log(), promoted, func(ctx context.Context, r Recipient) bool {
		return n.sendInvite(ctx, Request, e, r.Email, Promoted)
	})
	return Notice{Sent: sent, Failed: failed, Channel: ChannelOff}
}

// PromotionInvite is WaitlistPromotion for one member, who asked for the seat the
// message tells them they have: the same calendar entry, and whether it went out,
// which is false when no mail account is set. Call it after the commit.
func (n *Notifier) PromotionInvite(ctx context.Context, e InviteEvent, to string) bool {
	ctx, cancel := detach(ctx)
	defer cancel()
	return n.sendInvite(ctx, Request, e, to, Promoted)
}
