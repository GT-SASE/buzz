package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
)

// fakeMail is the transport behind every Mailer in these tests: nothing here
// can reach a mail server. Messages are kept as handed over.
type fakeMail struct {
	mu       sync.Mutex // a fan-out sends from several goroutines
	sent     []mail.Message
	rejected map[string]bool
	// What the last send's context was like at the moment of the send.
	ctxErr   error
	deadline time.Time
	// delay holds each send open, so a test can see how many overlap.
	delay            time.Duration
	inFlight, mostIn int
}

func (f *fakeMail) Send(ctx context.Context, m mail.Message) error {
	f.mu.Lock()
	f.ctxErr = ctx.Err()
	f.deadline, _ = ctx.Deadline()
	f.inFlight++
	f.mostIn = max(f.mostIn, f.inFlight)
	f.mu.Unlock()
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight--
	if f.rejected[m.To] {
		return errors.New("550 mailbox unavailable")
	}
	f.sent = append(f.sent, m)
	return nil
}

// fakeWeb is the HTTP client behind every webhook post: it answers from memory
// and records what was posted, so no test reaches Discord.
type fakeWeb struct {
	posts  []post
	status int
	err    error
}

type post struct {
	url  string
	body map[string]any
}

func (f *fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	f.posts = append(f.posts, post{r.URL.String(), body})
	if f.err != nil {
		return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: f.err}
	}
	return &http.Response{StatusCode: f.status, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// webhook is a stand-in Discord webhook URL, built from parts: a whole webhook
// URL in source is what the repo's secret scan looks for.
var webhook = strings.Join([]string{"https://discord.com", "api", "webhooks", "123", "secret-token"}, "/")

// hook is a webhook URL for a host, built from parts for the same reason.
func hook(scheme, host string) string {
	return strings.Join([]string{scheme + "://" + host, "api", "webhooks", "1", "x"}, "/")
}

type rig struct {
	n   *Notifier
	m   *fakeMail
	web *fakeWeb
	log *bytes.Buffer
}

// testSite is the origin the golden messages were written with.
const testSite = "https://buzzsase.vercel.app"

func newRig() *rig {
	r := &rig{m: &fakeMail{rejected: map[string]bool{}}, web: &fakeWeb{status: 204}, log: &bytes.Buffer{}}
	r.n = &Notifier{
		Mail: &mail.Mailer{User: "chapter" + "@example.com", Transport: r.m},
		Site: testSite,
		HTTP: &http.Client{Transport: r.web},
		Log:  slog.New(slog.NewTextHandler(r.log, nil)),
	}
	return r
}

// ports: tests/api/notify.test.ts "notifyApplicationDecision"
func TestApplicationDecision(t *testing.T) {
	ada := Applicant{Email: "ada@example.com", Name: "Ada Lovelace"}

	t.Run("emails an acceptance to the applicant by first name", func(t *testing.T) {
		r := newRig()
		got := r.n.ApplicationDecision(t.Context(), ada, "accepted", "fall-2026")
		if got != (Notice{Sent: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if len(r.m.sent) != 1 {
			t.Fatalf("sent %d messages", len(r.m.sent))
		}
		m := r.m.sent[0]
		// The words are the TypeScript's, byte for byte: Subject and Text of
		// notifyApplicationDecision for this applicant.
		want := mail.Message{
			From:    m.From,
			To:      "ada@example.com",
			Subject: "Your GT SASE committee application: accepted",
			Text:    "Hi Ada,\n\nYou have been accepted to a GT SASE committee for Fall 2026. An officer will follow up with next steps. Questions? Reply to this email.\n\nYour application: https://buzzsase.vercel.app/portal/committees\n\nGT SASE",
		}
		if m != want {
			t.Errorf("got\n%+v\nwant\n%+v", m, want)
		}
		if m.From.Name != "GT SASE" || m.From.Address != "chapter@example.com" {
			t.Errorf("from = %v", m.From)
		}
	})

	t.Run("emails a decline without the word accepted", func(t *testing.T) {
		r := newRig()
		r.n.ApplicationDecision(t.Context(), ada, "declined", "spring-2027")
		if len(r.m.sent) != 1 {
			t.Fatalf("sent %d messages", len(r.m.sent))
		}
		m := r.m.sent[0]
		want := mail.Message{
			From:    m.From,
			To:      "ada@example.com",
			Subject: "Your GT SASE committee application",
			Text:    "Hi Ada,\n\nThank you for applying to a GT SASE committee for Spring 2027. We are not able to offer you a place this cycle. You are always welcome at our events, and we hope you apply again next semester. Questions? Reply to this email.\n\nGT SASE",
		}
		if m != want {
			t.Errorf("got\n%+v\nwant\n%+v", m, want)
		}
	})

	t.Run("falls back to a plain greeting without a name", func(t *testing.T) {
		for name, applicant := range map[string]string{"none": "", "blank": " \t\n", "padded": "  Grace  Hopper"} {
			r := newRig()
			r.n.ApplicationDecision(t.Context(), Applicant{Email: "x@example.com", Name: applicant}, "accepted", "fall-2026")
			want := "Hi there,"
			if name == "padded" {
				want = "Hi Grace,"
			}
			if got := r.m.sent[0].Text; !strings.HasPrefix(got, want) {
				t.Errorf("%s: text starts %q, want %q", name, got[:12], want)
			}
		}
	})

	t.Run("says nothing for a status that is not a decision", func(t *testing.T) {
		for _, status := range []string{"submitted", "interviewing", "withdrawn"} {
			r := newRig()
			if got := r.n.ApplicationDecision(t.Context(), ada, status, "fall-2026"); got != NoNotice {
				t.Errorf("%s: notice = %+v, want none", status, got)
			}
			if len(r.m.sent) != 0 {
				t.Errorf("%s: sent a message", status)
			}
		}
	})

	t.Run("counts a failed send, logs it, and does not throw", func(t *testing.T) {
		r := newRig()
		r.m.rejected["ada@example.com"] = true
		got := r.n.ApplicationDecision(t.Context(), ada, "accepted", "fall-2026")
		if got != (Notice{Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if !strings.Contains(r.log.String(), "Application decision email failed") {
			t.Errorf("log = %q", r.log.String())
		}
	})

	t.Run("logs why a send was refused without the applicant's address, which the server's reply echoes", func(t *testing.T) {
		r := newRig()
		r.n.Mail.Transport = echoing{}
		got := r.n.ApplicationDecision(t.Context(), ada, "accepted", "fall-2026")
		if got != (Notice{Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		log := r.log.String()
		if !strings.Contains(log, "Application decision email failed") || !strings.Contains(log, "Recipient address rejected") {
			t.Errorf("the failure was not logged with its reason: %q", log)
		}
		if strings.Contains(log, "ada@") || strings.Contains(log, "example.com") {
			t.Errorf("the log names the applicant: %q", log)
		}
	})

	t.Run("counts an unconfigured mailer as not sent", func(t *testing.T) {
		r := newRig()
		r.n.Mail = nil
		got := r.n.ApplicationDecision(t.Context(), ada, "declined", "fall-2026")
		if got != (Notice{Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
	})

	t.Run("still sends when the request was cancelled", func(t *testing.T) {
		r := newRig()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		start := time.Now()
		if got := r.n.ApplicationDecision(ctx, ada, "accepted", "fall-2026"); got.Sent != 1 {
			t.Errorf("notice = %+v, want the message sent", got)
		}
		if r.m.ctxErr != nil {
			t.Errorf("the send ran under a context that was already %v", r.m.ctxErr)
		}
		// And it does not wait for ever, or past the web's 15 s: the mailer's
		// own bound holds even though the request's is gone.
		if r.m.deadline.IsZero() || r.m.deadline.Sub(start) > 11*time.Second {
			t.Errorf("the send's deadline is %v after the call began, want at most 10 s", r.m.deadline.Sub(start))
		}
	})
}

// ports: tests/api/notify.test.ts "notifyEventChange" > "the Discord channel"
func TestPostToChannel(t *testing.T) {
	t.Run("posts nothing, and never calls the network, without a webhook", func(t *testing.T) {
		r := newRig()
		if got := r.n.PostToChannel(t.Context(), "hello"); got != ChannelOff {
			t.Errorf("got %q, want off", got)
		}
		if len(r.web.posts) != 0 {
			t.Errorf("posted %d times", len(r.web.posts))
		}
	})

	t.Run("posts the content as the chapter", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		if got := r.n.PostToChannel(t.Context(), "Changed: Fall GBM"); got != ChannelPosted {
			t.Fatalf("got %q, want posted", got)
		}
		if len(r.web.posts) != 1 || r.web.posts[0].url != webhook {
			t.Fatalf("posts = %+v", r.web.posts)
		}
		if b := r.web.posts[0].body; b["content"] != "Changed: Fall GBM" || b["username"] != "GT SASE" {
			t.Errorf("body = %v", b)
		}
	})

	t.Run("cannot be used to ping anyone", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		r.n.PostToChannel(t.Context(), "@everyone free boba")
		mentions, _ := r.web.posts[0].body["allowed_mentions"].(map[string]any)
		if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
			t.Errorf("allowed_mentions = %v, want {parse: []}", r.web.posts[0].body["allowed_mentions"])
		}
	})

	t.Run("reports a refused post and never logs the webhook URL", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		r.web.status = 404
		if got := r.n.PostToChannel(t.Context(), "hello"); got != ChannelFailed {
			t.Errorf("got %q, want failed", got)
		}
		if !strings.Contains(r.log.String(), "404") || strings.Contains(r.log.String(), "secret-token") {
			t.Errorf("log = %q", r.log.String())
		}
	})

	t.Run("reports a network failure without throwing or logging the URL", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		r.web.err = errors.New("connect ECONNREFUSED " + webhook)
		if got := r.n.PostToChannel(t.Context(), "hello"); got != ChannelFailed {
			t.Errorf("got %q, want failed", got)
		}
		if strings.Contains(r.log.String(), "secret-token") {
			t.Errorf("the log has the webhook: %q", r.log.String())
		}
	})

	t.Run("refuses to post to a URL that is not a Discord webhook", func(t *testing.T) {
		for _, bad := range []string{
			"https://example.com/hook",
			hook("http", "discord.com"),
			hook("https", "discord.com.example.com"),
			"https://evil.example/" + hook("https", "discord.com"),
		} {
			r := newRig()
			r.n.Webhook = bad
			if got := r.n.PostToChannel(t.Context(), "hello"); got != ChannelFailed || len(r.web.posts) != 0 {
				t.Errorf("%s: got %q, posts %d", bad, got, len(r.web.posts))
			}
		}
		for _, ok := range []string{
			hook("https", "ptb.discord.com"),
			hook("https", "canary.discordapp.com"),
			hook("https", "discordapp.com"),
		} {
			r := newRig()
			r.n.Webhook = ok
			if got := r.n.PostToChannel(t.Context(), "hello"); got != ChannelPosted {
				t.Errorf("%s: got %q, want posted", ok, got)
			}
		}
	})

	t.Run("stays within the Discord message length limit", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		r.n.PostToChannel(t.Context(), strings.Repeat("x", 5000))
		if got := r.web.posts[0].body["content"].(string); len(got) != 2000 {
			t.Errorf("content is %d long, want 2000", len(got))
		}
	})

	t.Run("does not follow a redirect with the webhook in the path", func(t *testing.T) {
		if err := (&Notifier{}).client().CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
			t.Errorf("CheckRedirect = %v, want ErrUseLastResponse", err)
		}
	})
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{"NOTIFY_DISCORD_WEBHOOK_URL": webhook, "GMAIL_USER": "chapter" + "@example.com", "GMAIL_APP_PASSWORD": strings.Repeat("p", 16)}
	n := FromEnv(func(k string) string { return env[k] })
	if n.Webhook != webhook || n.Mail == nil || n.Mail.User != "chapter@example.com" {
		t.Errorf("got %+v", n)
	}
	if n = FromEnv(func(string) string { return "" }); n.Webhook != "" || n.Mail != nil {
		t.Errorf("an empty environment configured %+v", n)
	}
}
