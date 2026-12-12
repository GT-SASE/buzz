package mail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// refusing makes fakeSMTPAt answer reply to the command that starts with cmd. cmd
// "" is the greeting and "." the end of the message.
func refusing(cmd, reply string) func(string) string {
	return func(got string) string {
		if got == cmd || (cmd != "" && cmd != "." && strings.HasPrefix(got, cmd)) {
			return reply
		}
		return ""
	}
}

// clock is a pacer's time for a test: sleep records what it was asked for and, when
// advance is set, moves the clock on by it, as a real sleep would. hook, when set,
// can end a sleep with an error.
type clock struct {
	mu      sync.Mutex
	t       time.Time
	advance bool
	slept   []time.Duration
	hook    func(d time.Duration) error
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.slept = append(c.slept, d)
	if c.advance {
		c.t = c.t.Add(d)
	}
	hook := c.hook
	c.mu.Unlock()
	if hook != nil {
		return hook(d)
	}
	return nil
}

func (c *clock) pacer(interval time.Duration) *pacer {
	p := newPacer(interval)
	p.now, p.sleep = c.now, c.sleep
	return p
}

func ms(n ...int) []time.Duration {
	out := make([]time.Duration, len(n))
	for i, v := range n {
		out[i] = time.Duration(v) * time.Millisecond
	}
	return out
}

func TestPacerSpacesStarts(t *testing.T) {
	t.Run("one caller after another", func(t *testing.T) {
		c := &clock{t: time.Unix(1000, 0), advance: true}
		p := c.pacer(125 * time.Millisecond)
		var starts []time.Time
		for range 5 {
			if err := p.wait(t.Context()); err != nil {
				t.Fatal(err)
			}
			starts = append(starts, c.now())
		}
		for i := 1; i < len(starts); i++ {
			if gap := starts[i].Sub(starts[i-1]); gap != 125*time.Millisecond {
				t.Errorf("start %d came %v after the one before, want 125ms", i, gap)
			}
		}
	})

	t.Run("callers at once take one slot each", func(t *testing.T) {
		c := &clock{t: time.Unix(1000, 0)} // the clock stands still: every call sees the same now
		p := c.pacer(125 * time.Millisecond)
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				if err := p.wait(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		slices.Sort(c.slept)
		if want := ms(0, 125, 250, 375, 500); !slices.Equal(c.slept, want) {
			t.Errorf("waits = %v, want %v", c.slept, want)
		}
	})

	t.Run("an idle pacer does not save up a burst", func(t *testing.T) {
		c := &clock{t: time.Unix(1000, 0)}
		p := c.pacer(125 * time.Millisecond)
		_ = p.wait(t.Context())
		c.t = c.t.Add(time.Hour)
		_ = p.wait(t.Context())
		_ = p.wait(t.Context())
		if want := ms(0, 0, 125); !slices.Equal(c.slept, want) {
			t.Errorf("waits = %v, want %v", c.slept, want)
		}
	})
}

func TestPacerWaitForACancelledContextTakesNoSlot(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	p := c.pacer(125 * time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if err := p.wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := ms(0); !slices.Equal(c.slept, want) {
		t.Errorf("waits = %v, want %v: the cancelled caller kept a slot", c.slept, want)
	}
}

func TestPacerWaitEndsWithItsContext(t *testing.T) {
	p := newPacer(time.Hour)
	if err := p.wait(t.Context()); err != nil {
		t.Fatal(err) // the first start is at once
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)
	start := time.Now()
	if err := p.wait(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a wait for an hour ended %v after its context did", took)
	}
}

// scripted is a Transport that fails with each of errs in turn, then succeeds.
type scripted struct {
	errs  []error
	sends int
}

func (s *scripted) Send(context.Context, Message) error {
	s.sends++
	if s.sends <= len(s.errs) {
		return s.errs[s.sends-1]
	}
	return nil
}

// reply is an SMTP reply as the transport returns it, from some stage.
func reply(code int) error {
	return fmt.Errorf("mail: sender: %w", &textproto.Error{Code: code, Msg: "refused"})
}

func TestPacedTransportRetriesATransientRefusalOnce(t *testing.T) {
	msg := Message{From: mail.Address{Name: SenderName, Address: testFrom}, To: "ada@example.com", Subject: "Hello", Text: "Body"}
	// The clock stands still, so a start that takes the pacer's second slot waits 125
	// ms: the retry goes through the pacer again, after its own pause of retryDelay.
	once, retried := ms(0), []time.Duration{0, retryDelay, 125 * time.Millisecond}
	for _, tc := range []struct {
		name      string
		errs      []error // what the transport answers to each send, then it succeeds
		wantSends int
		wantCode  int // the SMTP code of the error returned, 0 for none, -1 for one that is no SMTP reply
		wantWaits []time.Duration
	}{
		{"a 4xx then a 250 sends once more and succeeds", []error{reply(451)}, 2, 0, retried},
		{"a 5xx gets no retry", []error{reply(554)}, 1, 554, once},
		{"two 4xx get one retry and then fail", []error{reply(451), reply(452), reply(453)}, 2, 452, retried},
		{"a 4xx then a 5xx fails with the 5xx", []error{reply(421), reply(550)}, 2, 550, retried},
		{"a failure that is no SMTP reply gets no retry", []error{errors.New("mail: connect: connection reset")}, 1, -1, once},
		{"a message the server accepted is not sent again", nil, 1, 0, once},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &clock{t: time.Unix(1000, 0)}
			next := &scripted{errs: tc.errs}
			tr := &pacedTransport{next: next, pacer: c.pacer(125 * time.Millisecond)}
			err := tr.Send(t.Context(), msg)

			if next.sends != tc.wantSends {
				t.Errorf("sends = %d, want %d", next.sends, tc.wantSends)
			}
			var smtpErr *textproto.Error
			switch {
			case tc.wantCode == 0 && err != nil:
				t.Errorf("err = %v, want success", err)
			case tc.wantCode > 0 && (!errors.As(err, &smtpErr) || smtpErr.Code != tc.wantCode):
				t.Errorf("err = %v, want SMTP %d", err, tc.wantCode)
			case tc.wantCode < 0 && (err == nil || errors.As(err, &smtpErr)):
				t.Errorf("err = %v, want the failure that is no SMTP reply", err)
			}
			if !slices.Equal(c.slept, tc.wantWaits) {
				t.Errorf("waits = %v, want %v", c.slept, tc.wantWaits)
			}
		})
	}
}

func TestPacedTransportStopsWhenItsContextEnds(t *testing.T) {
	msg := Message{From: mail.Address{Name: SenderName, Address: testFrom}, To: "ada@example.com", Subject: "Hello", Text: "Body"}

	t.Run("before the first start", func(t *testing.T) {
		next := &scripted{}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := (&pacedTransport{next: next, pacer: newPacer(time.Hour)}).Send(ctx, msg)
		if !errors.Is(err, context.Canceled) || next.sends != 0 {
			t.Errorf("err = %v after %d sends, want context.Canceled and none", err, next.sends)
		}
	})

	t.Run("while it waits for its turn", func(t *testing.T) {
		next := &scripted{}
		p := newPacer(time.Hour)
		_ = p.wait(t.Context()) // someone else has the slot for the next hour
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := (&pacedTransport{next: next, pacer: p}).Send(ctx, msg)
		if !errors.Is(err, context.DeadlineExceeded) || next.sends != 0 {
			t.Errorf("err = %v after %d sends, want the deadline and none", err, next.sends)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("returned %v after the deadline", took)
		}
	})

	t.Run("while it waits to retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := &clock{t: time.Unix(1000, 0), hook: func(d time.Duration) error {
			if d == retryDelay {
				cancel()
				return ctx.Err()
			}
			return nil
		}}
		next := &scripted{errs: []error{reply(451)}}
		err := (&pacedTransport{next: next, pacer: c.pacer(125 * time.Millisecond)}).Send(ctx, msg)
		var smtpErr *textproto.Error
		if next.sends != 1 || !errors.As(err, &smtpErr) || smtpErr.Code != 451 {
			t.Errorf("err = %v after %d sends, want the 451 and no retry", err, next.sends)
		}
	})
}

// Only Resend is paced and retried: Gmail's transport is the bare SMTP one, and
// every Resend transport of the process shares one pacer, under Resend's 10
// requests a second.
func TestOnlyResendIsPaced(t *testing.T) {
	gmailVars := map[string]string{"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": testPass}
	resendVars := map[string]string{"RESEND_API_KEY": testKey, "MAIL_FROM": testFrom}

	if g := FromEnv(env(gmailVars)); g == nil {
		t.Fatal("no gmail mailer")
	} else if _, bare := g.Transport.(*smtpTransport); !bare {
		t.Errorf("gmail transport is %T, want the bare SMTP transport", g.Transport)
	}
	a, ok := FromEnv(env(resendVars)).Transport.(*pacedTransport)
	if !ok {
		t.Fatal("the Resend transport is not paced")
	}
	b := FromEnv(env(resendVars)).Transport.(*pacedTransport)
	if a.pacer != b.pacer || a.pacer != resendPacer {
		t.Error("two Resend transports have their own pacers")
	}
	if perSecond := time.Second / resendPacer.interval; perSecond > 8 {
		t.Errorf("the pacer allows %d starts a second, want at most 8", perSecond)
	}
}

// transient is a 4xx from the server at any stage before it has accepted the
// message, as the SMTP transport reports it, and nothing else.
func TestTransientIsAnSMTP4xxBeforeTheMessageIsAccepted(t *testing.T) {
	stages := []struct{ name, cmd string }{
		{"the greeting", ""},
		{"the login", "AUTH"},
		{"the sender", "MAIL FROM:"},
		{"the recipient", "RCPT TO:"},
		{"the DATA command", "DATA"},
		{"the end of the message", "."},
	}
	send := func(t *testing.T, refuse func(string) string) error {
		t.Helper()
		addr, _ := fakeSMTPAt(t, nil, refuse)
		tr := &smtpTransport{host: "127.0.0.1", user: testUser, pass: testPass,
			dial: func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "tcp", addr) }}
		return (&Mailer{User: testUser, Transport: tr}).Send(t.Context(), "ada@example.com", "Hello", "Body")
	}

	for _, st := range stages {
		t.Run("4xx at "+st.name, func(t *testing.T) {
			err := send(t, refusing(st.cmd, "451 4.3.0 try again later"))
			if err == nil || !transient(err) {
				t.Errorf("err = %v, want a transient refusal", err)
			}
		})
		t.Run("5xx at "+st.name, func(t *testing.T) {
			err := send(t, refusing(st.cmd, "554 5.7.1 refused"))
			if err == nil || transient(err) {
				t.Errorf("err = %v, want a final refusal", err)
			}
		})
	}

	t.Run("a message the server accepted is no error to retry", func(t *testing.T) {
		if err := send(t, nil); err != nil {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a refused connection is not a reply", func(t *testing.T) {
		if transient(&net.OpError{Op: "dial", Err: errors.New("connection refused")}) || transient(nil) {
			t.Error("a dial error or nil counts as transient")
		}
	})
}
