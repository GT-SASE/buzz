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

// EventChange tells everyone who RSVPed to the occurrences of an edit about a time
// or place change, a cancellation or a restore. The email is the calendar invite
// itself (same entry, later sequence), so the calendar updates and nobody gets two
// messages. A member who switched event emails off keeps the old entry; that is
// looked up once for the whole edit. Every message of the edit goes out through one
// set of senders, under ctx's deadline (see WithCeiling). The channel post is about
// the first occurrence, goes out whoever RSVPed, and only when post is set: an edit
// that moved many occurrences posts once. It runs beside the emails, so a slow mail
// server cannot use up its time. Call it after the change has committed, never
// inside its transaction.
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

// inviteRSVPs sends each occurrence's invite to the members who RSVPed and have not
// opted out of event emails, all through one set of senders, and tells the officer
// how the invites went. The lookups run beside the senders, which take the invites
// as they are queued.
func (n *Notifier) inviteRSVPs(ctx context.Context, q *buzz.Queries, change Change, occurrences []Occurrence) Notice {
	queue := make(chan job)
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
