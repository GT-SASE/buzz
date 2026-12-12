package notify

import (
	"cmp"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// sendBatch is how many messages go out at once: Gmail throttles a burst of
// parallel connections (SEND_BATCH).
const sendBatch = 5

// DefaultBudget is how long a member's own message of an RSVP or a cancel gets,
// from the moment the change has committed. The web gives up on a call after 15 s
// (CALL_TIMEOUT_MS in sites/web/src/rpc/shared.ts, which
// TestDefaultBudgetIsUnderTheWebsCallTimeout reads), and the time before the commit
// and the answer come out of the same 15 s.
const DefaultBudget = 8 * time.Second

// DefaultCeiling is the longest the messages that must not be lost keep sending: an
// officer's edit, and the members an RSVP or cancel moved onto a seat. It sits under
// the 60 s WriteTimeout of the server (cmd/server/main.go, which
// TestDefaultCeilingIsUnderTheServersWriteTimeout reads), so a mail server that has
// hung cannot hold the handler past it. It is not a budget to answer in: an edit can
// reach every member of a series, more than fit in the web's 15 s, so the handler
// keeps sending past the web's abort and no member goes without the email.
const DefaultCeiling = 45 * time.Second

// answerSlack is what a request keeps for its answer when its own deadline, the
// one the web sent, is nearer than the budget.
const answerSlack = time.Second

// WithBudget is ctx for the message a member's own RSVP or cancel sends after its
// change has committed: it ends after the notifier's Budget (DefaultBudget when
// zero), or a second before the request's own deadline when that comes first, so
// the member gets an answer inside the web's 15 s. The request's cancellation does
// not reach it, because the change has committed and must still be announced. A
// message not sent when it ends counts as failed in the Notice. The members it
// moved onto a seat are not under it: see WithCeiling.
func (n *Notifier) WithBudget(ctx context.Context) (context.Context, context.CancelFunc) {
	end := time.Now().Add(cmp.Or(n.Budget, DefaultBudget))
	if d, ok := ctx.Deadline(); ok && d.Add(-answerSlack).Before(end) {
		end = d.Add(-answerSlack)
	}
	return context.WithDeadline(context.WithoutCancel(ctx), end)
}

// WithCeiling is ctx for every message that must not be lost after a change has
// committed: an officer's edit, and the members an RSVP or cancel moved onto a seat.
// It ends after the notifier's Ceiling (DefaultCeiling when zero). The request's
// cancellation and its own deadline, the web's 15 s, do not reach it: the change has
// committed, and every member it moved must still be told. A message not sent when
// it ends counts as failed in the Notice.
func (n *Notifier) WithCeiling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(n.Ceiling, DefaultCeiling))
}

// detach is ctx for a send that outlives its request: the change has committed,
// so a request that is cancelled now must not drop the message. It keeps the
// deadline, which is the request's budget or ceiling when the caller set one
// (WithBudget, WithCeiling).
func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	d, ok := ctx.Deadline()
	ctx = context.WithoutCancel(ctx)
	if !ok {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, d)
}

// fanOut runs send for each item, sendBatch at a time, and counts the ones that
// did not go out. A worker takes the next item as soon as its own send is done, so
// one slow send holds back nobody else. Once ctx has ended no more are started,
// and they count as failed with the ones that failed.
func fanOut[T any](ctx context.Context, log *slog.Logger, items []T, send func(context.Context, T) bool) (sent, failed int32) {
	var next, went, lost atomic.Int32
	var wg sync.WaitGroup
	for range min(sendBatch, len(items)) {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(items) {
					return
				}
				if send(ctx, items[i]) {
					went.Add(1)
				} else {
					lost.Add(1)
				}
			}
		})
	}
	wg.Wait()
	unstarted := items[min(int(next.Load()), len(items)):]
	for range unstarted {
		lost.Add(1)
	}
	if len(unstarted) > 0 {
		log.WarnContext(ctx, "Messages not sent: the time for them ran out", "unsent", len(unstarted), "total", len(items))
	}
	return went.Load(), lost.Load()
}
