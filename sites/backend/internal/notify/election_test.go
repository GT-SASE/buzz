package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
)

// told is what the election flow's drain does for one batch of a phase: the emails
// and the channel post. Who is told, the opt-outs and the place kept between
// batches are the flow's (internal/election), and tested there.
func (r *rig) told(ctx context.Context, title, phase string, n int) Notice {
	members, _ := members(n)(ctx)
	sent, failed := r.n.ElectionEmails(ctx, title, phase, members)
	return Notice{Sent: sent, Failed: failed, Channel: r.n.ElectionPost(ctx, title, phase)}
}

// ports: tests/api/notify.test.ts "notifyElectionPhase"
func TestElectionMessages(t *testing.T) {
	const title = "Board 2026"

	t.Run("announces nominating, voting and published", func(t *testing.T) {
		for phase, subject := range map[string]string{
			"nominating": "Nominations are open: Board 2026",
			"voting":     "Voting is open: Board 2026",
			"published":  "Results are in: Board 2026",
		} {
			r := newRig()
			got := r.told(t.Context(), title, phase, 2)
			if got != (Notice{Sent: 2, Channel: ChannelOff}) {
				t.Errorf("%s: notice = %+v", phase, got)
			}
			if len(r.m.sent) != 2 || r.m.sent[0].Subject != subject || r.m.sent[1].Subject != subject {
				t.Fatalf("%s: sent %+v", phase, r.m.sent)
			}
			if !strings.Contains(r.m.sent[0].Text, "/portal/elections") {
				t.Errorf("%s: text = %q", phase, r.m.sent[0].Text)
			}
			if m := r.m.sent[0]; m.From.Name != "GT SASE" || m.From.Address != "chapter@example.com" {
				t.Errorf("%s: from = %v", phase, m.From)
			}
		}
	})

	t.Run("does not announce the polls closing, nor a phase that is not one", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		for _, phase := range []string{"closed", ""} {
			if got := r.told(t.Context(), title, phase, 2); got != NoNotice || len(r.m.sent) != 0 || len(r.web.posts) != 0 {
				t.Errorf("%q: notice %+v, sent %d, posts %d; want nothing at all", phase, got, len(r.m.sent), len(r.web.posts))
			}
		}
	})

	t.Run("posts to the channel as well as emailing", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		got := r.told(t.Context(), title, "voting", 1)
		if got != (Notice{Sent: 1, Channel: ChannelPosted}) {
			t.Errorf("notice = %+v", got)
		}
		if len(r.web.posts) != 1 || r.web.posts[0].body["content"] != "Voting is open: Board 2026\nhttps://buzzsase.vercel.app/portal/elections" {
			t.Errorf("posts = %+v", r.web.posts)
		}
	})

	t.Run("posts to the channel even when nobody is to be emailed", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		got := r.told(t.Context(), title, "published", 0)
		if got != (Notice{Channel: ChannelPosted}) || len(r.m.sent) != 0 {
			t.Errorf("notice %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("counts every email as failed, and still posts, when mail is not configured", func(t *testing.T) {
		r := newRig()
		r.n.Mail = nil
		r.n.Webhook = webhook
		got := r.told(t.Context(), title, "voting", 2)
		if got != (Notice{Failed: 2, Channel: ChannelPosted}) {
			t.Errorf("notice = %+v", got)
		}
	})

	t.Run("counts the emails that were refused", func(t *testing.T) {
		r := newRig()
		r.m.rejected["m1@example.com"] = true
		got := r.told(t.Context(), title, "voting", 3)
		if got != (Notice{Sent: 2, Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if !strings.Contains(r.log.String(), "Election email failed") {
			t.Errorf("the failure was not logged: %q", r.log.String())
		}
	})

	t.Run("logs why an email was refused without the member's address, which the server's reply echoes", func(t *testing.T) {
		r := newRig()
		r.n.Mail.Transport = echoing{}
		got := r.told(t.Context(), title, "voting", 2)
		if got != (Notice{Failed: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		log := r.log.String()
		if !strings.Contains(log, "Election email failed") || !strings.Contains(log, "Recipient address rejected") {
			t.Errorf("the failure was not logged with its reason: %q", log)
		}
		if strings.Contains(log, "example.com") || strings.Contains(log, "m0@") || strings.Contains(log, "m1@") {
			t.Errorf("the log names a member: %q", log)
		}
	})

	t.Run("sends in batches of five", func(t *testing.T) {
		r := newRig()
		r.m.delay = 20 * time.Millisecond
		got := r.told(t.Context(), title, "voting", 12)
		if got.Sent != 12 {
			t.Fatalf("notice = %+v", got)
		}
		if r.m.mostIn < 2 || r.m.mostIn > sendBatch {
			t.Errorf("%d sends overlapped at most, want some, and no more than the batch of %d", r.m.mostIn, sendBatch)
		}
	})

	t.Run("puts a title with a line break on one line of the subject, as nodemailer does", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		const odd = "Board\r\n\nBcc: all@example.com\rEnd"
		got := r.told(t.Context(), odd, "voting", 1)
		if got.Sent != 1 || r.m.sent[0].Subject != "Voting is open: Board  Bcc: all@example.com End" {
			t.Errorf("notice %+v, subject %q", got, r.m.sent[0].Subject)
		}
		// The text and the post keep the title as it is.
		if !strings.Contains(r.m.sent[0].Text, "Voting is open for "+odd+". ") {
			t.Errorf("text = %q", r.m.sent[0].Text)
		}
		if r.web.posts[0].body["content"] != "Voting is open: "+odd+"\nhttps://buzzsase.vercel.app/portal/elections" {
			t.Errorf("post = %v", r.web.posts[0].body["content"])
		}
	})
}

// The messages are the TypeScript's, byte for byte. The file is what
// notifyElectionPhase sent for each case (tests/api/election-notice-golden.test.ts
// writes it and requires it to stay current).
func TestElectionMessagesAreByteIdenticalToTheTypeScripts(t *testing.T) {
	b, err := os.ReadFile("testdata/election-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Messages []struct {
			Name, Title, Phase string
			Subject, Text      *string // null for a phase nobody is told about
			Post               *string
		}
	}
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden.Messages) < 8 {
		t.Fatalf("the golden file has %d messages: it checks nothing", len(golden.Messages))
	}
	told := 0
	for _, c := range golden.Messages {
		r := newRig()
		r.n.Webhook = webhook
		got := r.told(t.Context(), c.Title, c.Phase, 1)
		if c.Subject == nil {
			if got != NoNotice || len(r.m.sent) != 0 || len(r.web.posts) != 0 {
				t.Errorf("%s: told someone: %+v", c.Name, got)
			}
			continue
		}
		told++
		if got.Sent != 1 || len(r.m.sent) != 1 || len(r.web.posts) != 1 {
			t.Errorf("%s: notice %+v, sent %d, posts %d", c.Name, got, len(r.m.sent), len(r.web.posts))
			continue
		}
		// nodemailer writes a line break in a header as a space; the file holds the
		// Subject as the TypeScript handed it over, so a break is still in it.
		wantSubject := headerBreaks.ReplaceAllString(*c.Subject, " ")
		if m := r.m.sent[0]; m.Subject != wantSubject || m.Text != *c.Text {
			t.Errorf("%s:\nsubject %q want %q\ntext    %q want %q", c.Name, m.Subject, wantSubject, m.Text, *c.Text)
		}
		if post := r.web.posts[0].body["content"]; post != *c.Post {
			t.Errorf("%s: post %q want %q", c.Name, post, *c.Post)
		}
	}
	if told < 6 {
		t.Errorf("%d cases tell someone: the corpus covers too little", told)
	}
}

// echoing is a mail transport whose server answers a refused recipient as Gmail
// does, with the address in the reply.
type echoing struct{}

func (echoing) Send(_ context.Context, m mail.Message) error {
	return fmt.Errorf("550 5.1.1 <%s>: Recipient address rejected: User unknown", m.To)
}
