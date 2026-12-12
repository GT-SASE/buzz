package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

var fallGBM = InviteEvent{ID: "evt-1", Title: "Fall GBM", StartsAt: time.Date(2026, 10, 20, 22, 0, 0, 0, time.UTC), Location: "Van Leer C456"}

func members(n int) func(context.Context) ([]Recipient, error) {
	return func(context.Context) ([]Recipient, error) {
		out := make([]Recipient, n)
		for i := range out {
			out[i] = Recipient{ID: "m" + strconv.Itoa(i), Email: fmt.Sprintf("m%d@example.com", i)}
		}
		return out, nil
	}
}

// one is a change to a single event.
func one(e InviteEvent, recipients func(context.Context) ([]Recipient, error)) []Occurrence {
	return []Occurrence{{Event: e, Recipients: recipients}}
}

// methodOf is the METHOD of an invite that was sent.
func methodOf(m mail.Message) string {
	if m.Invite == nil {
		return ""
	}
	return m.Invite.Method
}

func tos(sent []mail.Message) []string {
	var out []string
	for _, m := range sent {
		out = append(out, m.To)
	}
	slices.Sort(out)
	return out
}

// ports: tests/api/notify.test.ts "notifyEventChange"
func TestEventChange(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	for i := range 20 {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, fmt.Sprintf("m%d", i), fmt.Sprintf("m%d@example.com", i)); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("re-sends the calendar entry as an update to each RSVP", func(t *testing.T) {
		r := newRig()
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(2)), nil, true)
		if got != (Notice{Sent: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if len(r.m.sent) != 2 || methodOf(r.m.sent[0]) != "REQUEST" || methodOf(r.m.sent[1]) != "REQUEST" {
			t.Fatalf("sent %+v", r.m.sent)
		}
		if r.m.sent[0].Subject != "Updated: Fall GBM" {
			t.Errorf("subject = %q", r.m.sent[0].Subject)
		}
	})

	t.Run("takes the entry off the calendar on a cancellation", func(t *testing.T) {
		r := newRig()
		r.n.EventChange(t.Context(), q, Cancelled, one(fallGBM, members(1)), nil, true)
		m := r.m.sent[0]
		if methodOf(m) != "CANCEL" || m.Subject != "Cancelled: Fall GBM" {
			t.Errorf("method %q, subject %q", methodOf(m), m.Subject)
		}
		// The event is cancelled, not the member's RSVP.
		if m.Text != "Fall GBM is cancelled. It is off your calendar." {
			t.Errorf("text = %q", m.Text)
		}
		if !strings.Contains(m.Invite.Content, "STATUS:CANCELLED") {
			t.Errorf("the entry is not cancelled:\n%s", m.Invite.Content)
		}
	})

	t.Run("puts the entry back on a restore", func(t *testing.T) {
		r := newRig()
		r.n.EventChange(t.Context(), q, Restored, one(fallGBM, members(1)), nil, true)
		m := r.m.sent[0]
		if methodOf(m) != "REQUEST" || m.Subject != "Back on: Fall GBM" {
			t.Errorf("method %q, subject %q", methodOf(m), m.Subject)
		}
		// Not "updated": nothing about the time or place changed.
		if !strings.Contains(m.Text, "is back on") || strings.Contains(m.Text, "time or place") {
			t.Errorf("text = %q", m.Text)
		}
	})

	t.Run("sends from the chapter, with the entry's organizer the chapter's address", func(t *testing.T) {
		r := newRig()
		r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(1)), nil, true)
		m := r.m.sent[0]
		if m.From.Name != "GT SASE" || m.From.Address != "chapter@example.com" {
			t.Errorf("from = %v", m.From)
		}
		// DTSTAMP and SEQUENCE are the clock's; the rest is the entry the TypeScript
		// writes (see TestInviteICSIsByteIdenticalToTheTypeScripts).
		clockless := func(ics string) string {
			var keep []string
			for line := range strings.SplitSeq(ics, "\r\n") {
				if !strings.HasPrefix(line, "DTSTAMP:") && !strings.HasPrefix(line, "SEQUENCE:") {
					keep = append(keep, line)
				}
			}
			return strings.Join(keep, "\r\n")
		}
		if got, want := clockless(m.Invite.Content), clockless(InviteICS(Request, fallGBM, "chapter@example.com", "m0@example.com", time.Time{})); got != want {
			t.Errorf("entry\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("logs why an invite was refused without the member's address, which the server's reply echoes", func(t *testing.T) {
		r := newRig()
		r.n.Mail.Transport = echoing{}
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(2)), nil, true)
		if got != (Notice{Failed: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		log := r.log.String()
		if !strings.Contains(log, "Calendar invite failed") || !strings.Contains(log, "Recipient address rejected") {
			t.Errorf("the failure was not logged with its reason: %q", log)
		}
		if strings.Contains(log, "m0@") || strings.Contains(log, "m1@") || strings.Contains(log, "example.com") {
			t.Errorf("the log names a member: %q", log)
		}
	})

	t.Run("sends an event whose title has a line break, on one line of the subject", func(t *testing.T) {
		r := newRig()
		e := fallGBM
		e.Title = "Fall\r\nGBM\nBcc: all@example.com"
		got := r.n.EventChange(t.Context(), q, Moved, one(e, members(1)), nil, true)
		if got.Sent != 1 || r.m.sent[0].Subject != "Updated: Fall GBM Bcc: all@example.com" {
			t.Errorf("notice %+v, subject %q", got, r.m.sent[0].Subject)
		}
	})

	t.Run("skips members who switched event emails off, and says how many", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_notification_preference ("userId", "eventEmails") VALUES ('m1', false)`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM buzz_notification_preference`) })
		r := newRig()
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(3)), nil, true)
		if got != (Notice{Sent: 2, Skipped: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if got := tos(r.m.sent); !slices.Equal(got, []string{"m0@example.com", "m2@example.com"}) {
			t.Errorf("sent to %v", got)
		}
	})

	t.Run("sends in batches rather than all at once", func(t *testing.T) {
		r := newRig()
		r.m.delay = 60 * time.Millisecond
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(sendBatch*3+1)), nil, true)
		if got.Sent != sendBatch*3+1 || r.m.mostIn != sendBatch {
			t.Errorf("sent %d with at most %d at once, want %d with %d", got.Sent, r.m.mostIn, sendBatch*3+1, sendBatch)
		}
	})

	t.Run("counts a bounced address and keeps sending to the rest", func(t *testing.T) {
		r := newRig()
		r.m.rejected["m1@example.com"] = true
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(3)), nil, true)
		if got != (Notice{Sent: 2, Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		if !strings.Contains(r.log.String(), "Calendar invite failed") {
			t.Errorf("log = %q", r.log.String())
		}
	})

	t.Run("counts an unconfigured mailer as not sent", func(t *testing.T) {
		r := newRig()
		r.n.Mail = nil
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(2)), nil, true)
		if got != (Notice{Failed: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
	})

	t.Run("reports a failed lookup as one failure instead of failing", func(t *testing.T) {
		r := newRig()
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, func(context.Context) ([]Recipient, error) {
			return nil, errors.New("connection reset")
		}), nil, true)
		if got != (Notice{Failed: 1, Channel: ChannelOff}) || len(r.m.sent) != 0 {
			t.Errorf("notice = %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("reports a failed opt-out lookup as every member it would have told", func(t *testing.T) {
		closed, _ := testdb.New(t)
		closed.Close()
		r := newRig()
		var series []Occurrence
		for i := range 3 {
			e := fallGBM
			e.ID = fmt.Sprintf("evt-%d", i)
			series = append(series, one(e, members(4))...)
		}
		got := r.n.EventChange(t.Context(), buzz.New(closed), Moved, series, nil, true)
		if got != (Notice{Failed: 12, Channel: ChannelOff}) || len(r.m.sent) != 0 {
			t.Errorf("notice = %+v, sent %d, want 12 failed (4 members of 3 occurrences) and nothing sent", got, len(r.m.sent))
		}
	})

	t.Run("tells the members it moved onto a seat, whether or not they opted out, and counts only the invites", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ('p0', 'p0@example.com')`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_notification_preference ("userId", "eventEmails") VALUES ('p0', false)`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), `DELETE FROM buzz_notification_preference`)
			_, _ = pool.Exec(context.Background(), `DELETE FROM buzz_user WHERE id = 'p0'`)
		})
		r := newRig()
		seated := []Promotion{{Event: fallGBM, Members: []Recipient{{ID: "p0", Email: "p0@example.com"}, {ID: "p1", Email: "p1@example.com"}}}}
		got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(2)), seated, false)
		if got != (Notice{Sent: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		var seats, updates []string
		for _, m := range r.m.sent {
			if strings.HasPrefix(m.Subject, "A seat opened") {
				seats = append(seats, m.To)
			} else {
				updates = append(updates, m.To)
			}
		}
		slices.Sort(seats)
		slices.Sort(updates)
		if !slices.Equal(seats, []string{"p0@example.com", "p1@example.com"}) || !slices.Equal(updates, []string{"m0@example.com", "m1@example.com"}) {
			t.Errorf("seat messages to %v, updates to %v", seats, updates)
		}
	})

	t.Run("tells the members it moved onto a seat when it could not look up who else to tell", func(t *testing.T) {
		closed, _ := testdb.New(t)
		closed.Close()
		r := newRig()
		seated := []Promotion{{Event: fallGBM, Members: []Recipient{{ID: "p0", Email: "p0@example.com"}}}}
		got := r.n.EventChange(t.Context(), buzz.New(closed), Moved, one(fallGBM, members(3)), seated, false)
		if got != (Notice{Failed: 3, Channel: ChannelOff}) || !slices.Equal(tos(r.m.sent), []string{"p0@example.com"}) {
			t.Errorf("notice = %+v, sent to %v, want the 3 failed and the promotion sent", got, tos(r.m.sent))
		}
	})

	t.Run("reads no opt-outs when nobody RSVPed", func(t *testing.T) {
		counted := &countingDB{DBTX: pool}
		r := newRig()
		got := r.n.EventChange(t.Context(), buzz.New(counted), Moved, one(fallGBM, members(0)), nil, true)
		if got != (Notice{Channel: ChannelOff}) || len(r.m.sent) != 0 {
			t.Errorf("notice = %+v, sent %d", got, len(r.m.sent))
		}
		if n := counted.queries("buzz_notification_preference"); n != 0 {
			t.Errorf("the opt-outs were read %d times with nobody to tell", n)
		}
	})

	t.Run("still sends when the request was cancelled", func(t *testing.T) {
		r := newRig()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if got := r.n.EventChange(ctx, q, Moved, one(fallGBM, members(1)), nil, true); got.Sent != 1 || r.m.ctxErr != nil {
			t.Errorf("notice = %+v, the send's context was %v", got, r.m.ctxErr)
		}
	})

	t.Run("the Discord channel", func(t *testing.T) {
		t.Run("posts nothing, and never calls the network, without a webhook", func(t *testing.T) {
			r := newRig()
			got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(0)), nil, true)
			if got.Channel != ChannelOff || len(r.web.posts) != 0 {
				t.Errorf("channel %q, %d posts", got.Channel, len(r.web.posts))
			}
		})

		t.Run("posts the change even when nobody RSVPed", func(t *testing.T) {
			r := newRig()
			r.n.Webhook = webhook
			got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(0)), nil, true)
			if got.Channel != ChannelPosted || len(r.web.posts) != 1 || r.web.posts[0].url != webhook {
				t.Fatalf("channel %q, posts %+v", got.Channel, r.web.posts)
			}
			content := r.web.posts[0].body["content"].(string)
			for _, want := range []string{"Fall GBM", "Van Leer C456", "EDT"} {
				if !strings.Contains(content, want) {
					t.Errorf("post %q lacks %q", content, want)
				}
			}
		})

		t.Run("posts only when asked: an edit that moved many occurrences posts once", func(t *testing.T) {
			r := newRig()
			r.n.Webhook = webhook
			got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(1)), nil, false)
			if got.Channel != ChannelOff || len(r.web.posts) != 0 || got.Sent != 1 {
				t.Errorf("notice = %+v, %d posts", got, len(r.web.posts))
			}
		})

		t.Run("cannot be used to ping anyone", func(t *testing.T) {
			r := newRig()
			r.n.Webhook = webhook
			e := fallGBM
			e.Title = "@everyone free boba"
			r.n.EventChange(t.Context(), q, Cancelled, one(e, members(0)), nil, true)
			mentions, _ := r.web.posts[0].body["allowed_mentions"].(map[string]any)
			if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
				t.Errorf("allowed_mentions = %v", r.web.posts[0].body["allowed_mentions"])
			}
		})

		t.Run("reports a refused post and never logs the webhook URL", func(t *testing.T) {
			r := newRig()
			r.n.Webhook = webhook
			r.web.status = http.StatusNotFound
			got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(1)), nil, true)
			if got != (Notice{Sent: 1, Channel: ChannelFailed}) {
				t.Errorf("notice = %+v", got)
			}
			if !strings.Contains(r.log.String(), "404") || strings.Contains(r.log.String(), "secret-token") {
				t.Errorf("log = %q", r.log.String())
			}
		})
	})

	t.Run("treats a deployment without the preferences table as nobody opted out", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `DROP TABLE buzz_notification_preference`); err != nil {
			t.Fatal(err)
		}
		r := newRig()
		if got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(2)), nil, true); got != (Notice{Sent: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
	})
}

// ports: events-v2b.integration "promotes the first waiter when a seat is freed,
// and tells them even if event emails are off"
func TestMemberChangePromotions(t *testing.T) {
	two := []Recipient{{ID: "c", Email: "c@example.com"}, {ID: "d", Email: "d@example.com"}}

	t.Run("sends each member the entry for their seat, whatever they chose about event emails", func(t *testing.T) {
		// It takes no database: there is no opt-out to read.
		r := newRig()
		got := r.n.MemberChange(t.Context(), fallGBM, nil, two[:1])
		if got != (Notice{Sent: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		m := r.m.sent[0]
		if m.To != "c@example.com" || methodOf(m) != "REQUEST" || !strings.Contains(m.Subject, "A seat opened") {
			t.Errorf("sent %+v", m)
		}
		if want := "A seat opened: you're going to Fall GBM"; m.Subject != want {
			t.Errorf("subject = %q, want %q", m.Subject, want)
		}
	})

	t.Run("posts nothing to the channel", func(t *testing.T) {
		r := newRig()
		r.n.Webhook = webhook
		r.n.MemberChange(t.Context(), fallGBM, nil, two)
		if len(r.web.posts) != 0 {
			t.Errorf("posted %d times", len(r.web.posts))
		}
	})

	t.Run("says nothing when nobody moved", func(t *testing.T) {
		r := newRig()
		if got := r.n.MemberChange(t.Context(), fallGBM, nil, nil); got != NoNotice || len(r.m.sent) != 0 {
			t.Errorf("notice = %+v, sent %d", got, len(r.m.sent))
		}
	})

	t.Run("counts a bounce and an unconfigured mailer", func(t *testing.T) {
		r := newRig()
		r.m.rejected["d@example.com"] = true
		if got := r.n.MemberChange(t.Context(), fallGBM, nil, two); got != (Notice{Sent: 1, Failed: 1, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
		r.n.Mail = nil
		if got := r.n.MemberChange(t.Context(), fallGBM, nil, two); got != (Notice{Failed: 2, Channel: ChannelOff}) {
			t.Errorf("notice = %+v", got)
		}
	})
}

// ports: tests/api/calendar-invite.test.ts
func TestInviteICS(t *testing.T) {
	spaceXAI := InviteEvent{
		ID:          "evt-1",
		Title:       "SASExSpaceXAI",
		StartsAt:    time.Date(2026, 10, 20, 22, 0, 0, 0, time.UTC),
		Location:    "Van Leer C456",
		Description: "Bring a laptop; we build, then eat, then demo.",
	}
	ics := func(method Method, now time.Time) string {
		return InviteICS(method, spaceXAI, "gt@saseconnect.org", "member@example.com", now)
	}
	oct1 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	t.Run("is a 90-minute UTC event with CRLF lines", func(t *testing.T) {
		body := ics(Request, oct1)
		for _, want := range []string{"METHOD:REQUEST\r\n", "DTSTART:20261020T220000Z", "DTEND:20261020T233000Z", "STATUS:CONFIRMED"} {
			if !strings.Contains(body, want) {
				t.Errorf("the entry lacks %q:\n%s", want, body)
			}
		}
		if regexp.MustCompile(`[^\r]\n`).MatchString(body) {
			t.Error("a line ends in a bare line feed")
		}
	})

	t.Run("escapes commas and semicolons in text fields", func(t *testing.T) {
		want := `DESCRIPTION:Bring a laptop\; we build\, then eat\, then demo.`
		if body := ics(Request, oct1); !strings.Contains(body, want) {
			t.Errorf("the entry lacks %q:\n%s", want, body)
		}
	})

	t.Run("cancels the same entry with a higher sequence", func(t *testing.T) {
		sent := ics(Request, oct1)
		cancelled := ics(Cancel, time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC))
		uid := func(body string) string { return regexp.MustCompile(`UID:(.*)`).FindStringSubmatch(body)[1] }
		sequence := func(body string) int {
			n, _ := strconv.Atoi(regexp.MustCompile(`SEQUENCE:(\d+)`).FindStringSubmatch(body)[1])
			return n
		}
		if uid(cancelled) != uid(sent) {
			t.Errorf("uid %q, then %q", uid(sent), uid(cancelled))
		}
		if sequence(cancelled) <= sequence(sent) {
			t.Errorf("sequence %d, then %d", sequence(sent), sequence(cancelled))
		}
		if !strings.Contains(cancelled, "METHOD:CANCEL") || !strings.Contains(cancelled, "STATUS:CANCELLED") {
			t.Errorf("the entry is not cancelled:\n%s", cancelled)
		}
	})

	t.Run("sending skips quietly when Gmail is not configured", func(t *testing.T) {
		r := newRig()
		r.n.Mail = nil
		if r.n.sendInvite(t.Context(), Request, spaceXAI, "member@example.com", Moved) {
			t.Error("reported a send")
		}
		if r.log.Len() != 0 {
			t.Errorf("logged %q", r.log.String())
		}
	})

	t.Run("sending returns false instead of failing when Gmail rejects the login", func(t *testing.T) {
		r := newRig()
		r.m.rejected["member@example.com"] = true
		if r.n.sendInvite(t.Context(), Cancel, spaceXAI, "member@example.com", Cancelled) {
			t.Error("reported a send")
		}
		if !strings.Contains(r.log.String(), "Calendar invite failed") {
			t.Errorf("log = %q", r.log.String())
		}
	})
}

type eventJSON struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	StartsAt    string  `json:"startsAt"`
	Location    *string `json:"location"`
	Description *string `json:"description"`
}

func (e eventJSON) event(t *testing.T) InviteEvent {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, e.StartsAt)
	if err != nil {
		t.Fatal(err)
	}
	out := InviteEvent{ID: e.ID, Title: e.Title, StartsAt: at}
	if e.Location != nil {
		out.Location = *e.Location
	}
	if e.Description != nil {
		out.Description = *e.Description
	}
	return out
}

type goldenInvite struct {
	Name, Method, Organizer, Attendee, Now, ICS string
	Event                                       eventJSON
}

type goldenPost struct {
	Name, Change, Content string
	Event                 eventJSON
}

func golden(t *testing.T) ([]goldenInvite, []goldenPost) {
	t.Helper()
	b, err := os.ReadFile("testdata/event-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Invites []goldenInvite
		Posts   []goldenPost
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Invites) < 10 || len(g.Posts) < 10 {
		t.Fatalf("the golden file has %d invites and %d posts: it checks nothing", len(g.Invites), len(g.Posts))
	}
	return g.Invites, g.Posts
}

// The calendar entry of every invite is the TypeScript's, byte for byte. The file
// is what inviteIcs returned for each case (tests/api/event-notice-golden.test.ts
// writes it and requires it to stay current).
func TestInviteICSIsByteIdenticalToTheTypeScripts(t *testing.T) {
	invites, _ := golden(t)
	for _, c := range invites {
		now, err := time.Parse(time.RFC3339Nano, c.Now)
		if err != nil {
			t.Fatal(err)
		}
		if got := InviteICS(Method(c.Method), c.Event.event(t), c.Organizer, c.Attendee, now); got != c.ICS {
			t.Errorf("%s:\ngot  %q\nwant %q", c.Name, got, c.ICS)
		}
	}
}

// The post to the channel is the TypeScript's, byte for byte.
func TestEventChannelPostIsByteIdenticalToTheTypeScripts(t *testing.T) {
	_, posts := golden(t)
	for _, c := range posts {
		if got := eventChannelPost(testSite, c.Event.event(t), Change(c.Change)); got != c.Content {
			t.Errorf("%s:\ngot  %q\nwant %q", c.Name, got, c.Content)
		}
	}
}
