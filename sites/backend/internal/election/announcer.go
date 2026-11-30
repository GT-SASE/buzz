package election

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

// notifier is the Announcer that sends: the chapter's own mail and channel post,
// with the opt-outs of the pool it reads.
type notifier struct {
	n *notify.Notifier
	q *buzz.Queries
}

// NewAnnouncer is notifyElectionPhase for the flow: the email and the channel
// post of n, with the election opt-outs read through db. A nil n is a nil
// Announcer, which tells nobody: the shadow stack is given none, because its pool
// is read only and nothing it does is a reason to tell anyone.
func NewAnnouncer(n *notify.Notifier, db buzz.DBTX) Announcer {
	if n == nil {
		return nil
	}
	return notifier{n: n, q: buzz.New(db)}
}

// Phase announces the phase of the election called title. It sends only for the
// phases that have a message (nominating, voting, published).
func (a notifier) Phase(ctx context.Context, title string, phase Phase, recipients func(context.Context) ([]Recipient, error)) Notice {
	got := a.n.ElectionPhase(ctx, a.q, title, string(phase), func(ctx context.Context) ([]notify.Recipient, error) {
		to, err := recipients(ctx)
		out := make([]notify.Recipient, len(to))
		for i, r := range to {
			out[i] = notify.Recipient(r)
		}
		return out, err
	})
	return Notice{Sent: got.Sent, Failed: got.Failed, Skipped: got.Skipped, Channel: string(got.Channel)}
}
