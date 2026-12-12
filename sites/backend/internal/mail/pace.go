package mail

import (
	"context"
	"errors"
	"net/textproto"
	"sync"
	"time"
)

// Resend allows a team 10 requests a second, SMTP included, and answers a send
// beyond it with a 4xx. The service starts at most 8 a second, so one instance
// stays under the limit with room for a retry; instances that run at once share
// the team's limit and are not counted here. A failed send is not tried again
// later, so a refused one is a lost email.
const (
	resendInterval = 125 * time.Millisecond
	// retryDelay is how long a send that got a transient 4xx waits for its one retry.
	retryDelay = time.Second
)

// resendPacer is shared by every Resend transport of the process: FromEnv is
// called more than once, and the limit is the team's, not a transport's.
var resendPacer = newPacer(resendInterval)

// pacer hands out start times at least interval apart. now and sleep are fields
// so a test needs no real clock.
type pacer struct {
	interval time.Duration
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time // the earliest the next start may be
}

func newPacer(interval time.Duration) *pacer {
	return &pacer{interval: interval, now: time.Now, sleep: sleepCtx}
}

// sleepCtx waits d, or returns the context's error as soon as it ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// wait returns when the caller may start: each caller takes the next slot under
// the lock and then sleeps outside it. A context that ends first returns its
// error, and the caller must not send.
func (p *pacer) wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	now := p.now()
	start := p.next
	if start.Before(now) {
		start = now
	}
	p.next = start.Add(p.interval)
	p.mu.Unlock()
	return p.sleep(ctx, start.Sub(now))
}

// pacedTransport is a Transport whose sends start no faster than its pacer allows
// and that tries a send once more after a transient refusal.
type pacedTransport struct {
	next  Transport
	pacer *pacer
}

func newResend(key string) *pacedTransport {
	return &pacedTransport{next: newSMTP(resendHost, resendUser, key), pacer: resendPacer}
}

func (t *pacedTransport) Send(ctx context.Context, m Message) error {
	err := t.once(ctx, m)
	if !transient(err) {
		return err
	}
	// The server did not accept the message, so a second try cannot send it twice.
	// It waits its turn again. If the context ends meanwhile, the refusal is what
	// the caller hears.
	if t.pacer.sleep(ctx, retryDelay) != nil {
		return err
	}
	return t.once(ctx, m)
}

func (t *pacedTransport) once(ctx context.Context, m Message) error {
	if err := t.pacer.wait(ctx); err != nil {
		return err
	}
	return t.next.Send(ctx, m)
}

// transient reports whether err is an SMTP 4xx: the server asked for the message
// to be sent again later. A 5xx is final, and a message the server accepted (the
// 250 after DATA) comes back as nil, so neither is retried.
func transient(err error) bool {
	var e *textproto.Error
	return errors.As(err, &e) && e.Code >= 400 && e.Code < 500
}
