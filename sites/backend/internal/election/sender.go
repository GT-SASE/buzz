package election

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

// notifier is the Sender that sends: the chapter's own mail and channel post, with
// the opt-outs of the pool it reads.
type notifier struct {
	n *notify.Notifier
	q *buzz.Queries
}

// NewSender is notifyElectionPhase for the flow: the email and the channel post of
// n, with the election opt-outs read through db. A nil n is a nil Sender, which
// tells nobody and queues nothing: the shadow stack is given none, because its pool
// is read only and nothing it does is a reason to tell anyone.
func NewSender(n *notify.Notifier, db buzz.DBTX) Sender {
	if n == nil {
		return nil
	}
	return notifier{n: n, q: buzz.New(db)}
}

func (s notifier) OptedOut(ctx context.Context) (map[string]bool, error) {
	return notify.OptedOutOf(ctx, s.q, notify.CategoryElection)
}

func (s notifier) Email(ctx context.Context, title string, phase Phase, to []Recipient) (sent, failed int32) {
	members := make([]notify.Recipient, len(to))
	for i, r := range to {
		members[i] = notify.Recipient(r)
	}
	return s.n.ElectionEmails(ctx, title, string(phase), members)
}

func (s notifier) Post(ctx context.Context, title string, phase Phase) string {
	return string(s.n.ElectionPost(ctx, title, string(phase)))
}
