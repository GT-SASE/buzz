package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// electionRig is a notifier on a database of twelve members, m0 to m11.
func electionRig(t *testing.T) (*rig, *buzz.Queries, func(ids ...string)) {
	t.Helper()
	pool, _ := testdb.New(t)
	for i := range 12 {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, fmt.Sprintf("m%d", i), fmt.Sprintf("m%d@example.com", i)); err != nil {
			t.Fatal(err)
		}
	}
	optOut := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_notification_preference ("userId", "electionEmails") VALUES ($1, false)`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	return newRig(), buzz.New(pool), optOut
}

// ports: tests/api/notify.test.ts "notifyElectionPhase"
func TestElectionPhase(t *testing.T) {
	const title = "Board 2026"

	t.Run("announces nominating, voting and published", func(t *testing.T) {
		for phase, subject := range map[string]string{
			"nominating": "Nominations are open: Board 2026",
			"voting":     "Voting is open: Board 2026",
			"published":  "Results are in: Board 2026",
		} {
			r, q, _ := electionRig(t)
			got := r.n.ElectionPhase(t.Context(), q, title, phase, members(2))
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

	t.Run("does not announce the polls closing, nor load who to tell", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		loaded := false
		got := r.n.ElectionPhase(t.Context(), q, title, "closed", func(context.Context) ([]Recipient, error) {
			loaded = true
			return members(2)(t.Context())
		})
		if got != NoNotice || loaded || len(r.m.sent) != 0 || len(r.web.posts) != 0 {
			t.Errorf("notice %+v, loaded %v, sent %d, posts %d; want nothing at all", got, loaded, len(r.m.sent), len(r.web.posts))
		}
		// Nor a phase that is not one.
		if got := r.n.ElectionPhase(t.Context(), q, title, "", members(1)); got != NoNotice || len(r.m.sent) != 0 {
			t.Errorf("an unknown phase told %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("skips members who switched election emails off, and says how many", func(t *testing.T) {
		r, q, optOut := electionRig(t)
		optOut("m0", "m1")
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(3))
		if got != (Notice{Sent: 1, Skipped: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if to := tos(r.m.sent); len(to) != 1 || to[0] != "m2@example.com" {
			t.Errorf("sent to %v, want only m2", to)
		}
	})

	t.Run("posts to the channel as well as emailing", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(1))
		if got != (Notice{Sent: 1, Channel: ChannelPosted}) {
			t.Errorf("notice = %+v", got)
		}
		if len(r.web.posts) != 1 || r.web.posts[0].body["content"] != "Voting is open: Board 2026\nhttps://buzzsase.vercel.app/portal/elections" {
			t.Errorf("posts = %+v", r.web.posts)
		}
	})

	t.Run("posts to the channel even when nobody is to be emailed", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		got := r.n.ElectionPhase(t.Context(), q, title, "published", members(0))
		if got != (Notice{Channel: ChannelPosted}) || len(r.m.sent) != 0 {
			t.Errorf("notice %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("counts every email as failed, and keeps going, when mail is not configured", func(t *testing.T) {
		r, q, optOut := electionRig(t)
		optOut("m0")
		r.n.Mail = nil
		r.n.Webhook = webhook
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(3))
		if got != (Notice{Failed: 2, Skipped: 1, Channel: ChannelPosted}) {
			t.Errorf("notice = %+v", got)
		}
	})

	t.Run("counts the emails that were refused", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.m.rejected["m1@example.com"] = true
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(3))
		if got != (Notice{Sent: 2, Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if !strings.Contains(r.log.String(), "Election email failed") {
			t.Errorf("the failure was not logged: %q", r.log.String())
		}
	})

	t.Run("logs why an email was refused without the member's address, which the server's reply echoes", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Mail.Transport = echoing{}
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(2))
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

	t.Run("counts a failed lookup as one failure, and still posts", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", func(context.Context) ([]Recipient, error) {
			return nil, errors.New("connection reset")
		})
		if got != (Notice{Failed: 1, Channel: ChannelPosted}) || len(r.m.sent) != 0 {
			t.Errorf("notice %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("sends in batches of five", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.m.delay = 20 * time.Millisecond
		got := r.n.ElectionPhase(t.Context(), q, title, "voting", members(12))
		if got.Sent != 12 {
			t.Fatalf("notice = %+v", got)
		}
		if r.m.mostIn < 2 || r.m.mostIn > sendBatch {
			t.Errorf("%d sends overlapped at most, want some, and no more than the batch of %d", r.m.mostIn, sendBatch)
		}
	})

	t.Run("keeps the deadline of the request it outlives", func(t *testing.T) {
		r, q, _ := electionRig(t)
		parent, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		want, _ := parent.Deadline()
		var lookup time.Time
		got := r.n.ElectionPhase(parent, q, title, "voting", func(ctx context.Context) ([]Recipient, error) {
			lookup, _ = ctx.Deadline()
			return members(2)(ctx)
		})
		// The lookup, and each send (whose own limit is shorter, 10 s), run within the
		// time the caller allowed: not unbounded, and not past it.
		if got.Sent != 2 || !lookup.Equal(want) {
			t.Errorf("notice %+v, the lookup's deadline %v, want %v", got, lookup, want)
		}
		if r.m.deadline.IsZero() || r.m.deadline.After(want) {
			t.Errorf("a send's deadline is %v, want one no later than %v", r.m.deadline, want)
		}
	})

	t.Run("sends after the request that started it is cancelled", func(t *testing.T) {
		r, q, _ := electionRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if got := r.n.ElectionPhase(ctx, q, title, "voting", members(1)); got.Sent != 1 || r.m.ctxErr != nil {
			t.Errorf("notice %+v, send context error %v", got, r.m.ctxErr)
		}
	})

	t.Run("puts a title with a line break on one line of the subject, as nodemailer does", func(t *testing.T) {
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		const odd = "Board\r\n\nBcc: all@example.com\rEnd"
		got := r.n.ElectionPhase(t.Context(), q, odd, "voting", members(1))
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
		r, q, _ := electionRig(t)
		r.n.Webhook = webhook
		got := r.n.ElectionPhase(t.Context(), q, c.Title, c.Phase, members(1))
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
