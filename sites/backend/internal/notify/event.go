package notify

import (
	"context"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// sendBatch is how many messages go out at once: Gmail throttles a burst of
// parallel connections (SEND_BATCH).
const sendBatch = 5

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
	return n.send(context.WithoutCancel(ctx), method, e, to, subject, text)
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

// inBatches runs send for each item, sendBatch at a time, and counts the ones
// that did not go out.
func inBatches[T any](items []T, send func(T) bool) (sent, failed int32) {
	for i := 0; i < len(items); i += sendBatch {
		var wg sync.WaitGroup
		var went, lost atomic.Int32
		for _, item := range items[i:min(i+sendBatch, len(items))] {
			wg.Go(func() {
				if send(item) {
					went.Add(1)
				} else {
					lost.Add(1)
				}
			})
		}
		wg.Wait()
		sent, failed = sent+went.Load(), failed+lost.Load()
	}
	return sent, failed
}

// toMembers sends one message to each member who has not opted out of category,
// in batches, and tells the officer how it went. A lookup that fails counts as
// one failure so the officer is still told.
func (n *Notifier) toMembers(ctx context.Context, q *buzz.Queries, category Category, load func(context.Context) ([]Recipient, error), send func(to string) bool) Notice {
	recipients, err := load(ctx)
	var optedOut map[string]bool
	if err == nil {
		optedOut, err = OptedOutOf(ctx, q, category)
	}
	if err != nil {
		n.log().ErrorContext(ctx, "Could not notify members", "category", string(category), "err", err)
		return Notice{Failed: 1, Channel: ChannelOff}
	}
	var wanted []Recipient
	var skipped int32
	for _, r := range recipients {
		if optedOut[r.ID] {
			skipped++
		} else {
			wanted = append(wanted, r)
		}
	}
	sent, failed := inBatches(wanted, func(r Recipient) bool { return send(r.Email) })
	return Notice{Sent: sent, Failed: failed, Skipped: skipped, Channel: ChannelOff}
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

// EventChange tells everyone who RSVPed about a time or place change, a
// cancellation or a restore. The email is the calendar invite itself (same
// entry, later sequence), so the calendar updates and nobody gets two messages.
// A member who switched event emails off keeps the old entry. The channel post
// goes out whoever RSVPed, and only when post is set: an edit that moved many
// occurrences posts once. Call it after the change has committed, never inside
// its transaction.
func (n *Notifier) EventChange(ctx context.Context, q *buzz.Queries, e InviteEvent, change Change, recipients func(context.Context) ([]Recipient, error), post bool) Notice {
	// The change has committed. A request that is cancelled now must not drop the
	// message, so the send outlives the request.
	ctx = context.WithoutCancel(ctx)
	method := Request
	if change == Cancelled {
		method = Cancel
	}
	notice := n.toMembers(ctx, q, CategoryEvent, recipients, func(to string) bool {
		return n.sendInvite(ctx, method, e, to, change)
	})
	if post {
		notice.Channel = n.PostToChannel(ctx, eventChannelPost(n.Site, e, change))
	}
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
	ctx = context.WithoutCancel(ctx)
	sent, failed := inBatches(promoted, func(r Recipient) bool {
		return n.sendInvite(ctx, Request, e, r.Email, Promoted)
	})
	return Notice{Sent: sent, Failed: failed, Channel: ChannelOff}
}

// PromotionInvite is WaitlistPromotion for one member, who asked for the seat the
// message tells them they have: the same calendar entry, and whether it went out,
// which is false when no mail account is set. Call it after the commit.
func (n *Notifier) PromotionInvite(ctx context.Context, e InviteEvent, to string) bool {
	return n.sendInvite(context.WithoutCancel(ctx), Request, e, to, Promoted)
}

// SumNotices is several notices as one, for an edit that touched a whole series.
func SumNotices(notices []Notice) Notice {
	sum := Notice{Channel: ChannelOff}
	for _, n := range notices {
		sum.Sent += n.Sent
		sum.Failed += n.Failed
		sum.Skipped += n.Skipped
		switch {
		case n.Channel == ChannelFailed:
			sum.Channel = ChannelFailed
		case n.Channel == ChannelPosted && sum.Channel != ChannelFailed:
			sum.Channel = ChannelPosted
		}
	}
	return sum
}
