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
// parallel connections (SEND_BATCH). Resend limits a team to 10 requests a second,
// which no batch size keeps to, so its transport spaces its own starts (the pacer
// in internal/mail).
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

// DefaultLookup is how long one read of who to tell (an occurrence's RSVPs, or the
// opt-outs) may take, well under DefaultCeiling: the reads run beside the messages
// that need no read, and one that hangs must not use up the time the others need.
const DefaultLookup = 10 * time.Second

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

// job is one message and the context it goes out under. Messages that answer to
// different deadlines (a member's own, and the promotions that must not be lost)
// can share one set of senders.
type job struct {
	ctx  context.Context
	send func(context.Context) bool
}

// sendAll runs the jobs of queue on sendBatch senders, each taking the next job as
// soon as its own send is done, so one slow send holds back nobody else, and at most
// sendBatch messages are on the wire at once however many sources fed the queue. It
// returns when queue is closed and every job has been taken, and counts the ones
// that did not go out. A job whose context has ended when a sender reaches it is
// not started, and counts as failed with the ones that failed. Whoever fills the
// queue must close it, and may keep filling it while the senders run.
func sendAll(log *slog.Logger, queue <-chan job) (sent, failed int32) {
	var went, lost, unstarted atomic.Int32
	var wg sync.WaitGroup
	for range sendBatch {
		wg.Go(func() {
			for j := range queue {
				switch {
				case j.ctx.Err() != nil:
					lost.Add(1)
					unstarted.Add(1)
				case j.send(j.ctx):
					went.Add(1)
				default:
					lost.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if n := unstarted.Load(); n > 0 {
		log.Warn("Messages not sent: the time for them ran out", "unsent", n, "total", went.Load()+lost.Load())
	}
	return went.Load(), lost.Load()
}

// fanOut runs send for each item under ctx through sendAll. Once ctx has ended no
// more are started.
func fanOut[T any](ctx context.Context, log *slog.Logger, items []T, send func(context.Context, T) bool) (sent, failed int32) {
	queue := make(chan job, len(items))
	for _, item := range items {
		queue <- job{ctx, func(ctx context.Context) bool { return send(ctx, item) }}
	}
	close(queue)
	return sendAll(log, queue)
}

// within runs look under its own timeout, so a lookup that hangs ends at d and
// not at the deadline of the messages that wait for it.
func within[T any](ctx context.Context, d time.Duration, look func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return look(ctx)
}
