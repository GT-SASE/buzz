package mail_test

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"

	chapter "github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

// calendarPart is the text/calendar part of a message, decoded as a mail client
// decodes it.
func calendarPart(t *testing.T, m chapter.Message) string {
	t.Helper()
	raw, _, err := m.Bytes(time.Date(2026, 11, 28, 15, 4, 5, 0, time.UTC), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(msg.Body, params["boundary"])
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			t.Fatal("the message has no calendar part")
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/calendar") {
			body, err := io.ReadAll(p)
			if err != nil {
				t.Fatal(err)
			}
			return string(body)
		}
	}
}

// A title, a place or a description is an officer's text, and it ends up in the
// entry on every member's calendar. A lone carriage return in it must not start a
// line of the entry: the quoted-printable encoding of the message makes it a real
// line break, and whatever followed would then be a property of the officer's
// choosing, an ORGANIZER or a STATUS that cancels the entry.
func TestAnInviteWhoseTextHoldsALoneCarriageReturnStartsNoProperty(t *testing.T) {
	event := notify.InviteEvent{
		ID:          "evt-1",
		Title:       "GBM\rORGANIZER:mailto:x@evil.test",
		StartsAt:    time.Date(2026, 10, 20, 22, 0, 0, 0, time.UTC),
		Location:    "Klaus\rATTENDEE:mailto:x@evil.test",
		Description: "Bring a laptop\r\rSTATUS:CANCELLED\r\nEND:VEVENT\n\rBEGIN:VALARM",
	}
	for _, method := range []notify.Method{notify.Request, notify.Cancel} {
		ics := notify.InviteICS(method, event, "chapter@example.com", "member@example.com", time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))
		m := chapter.Message{
			From:    mail.Address{Name: chapter.SenderName, Address: "chapter@example.com"},
			To:      "member@example.com",
			Subject: "Updated: GBM",
			Text:    "The time of GBM changed.",
			Invite:  &chapter.Invite{Method: string(method), Content: ics},
		}
		got := calendarPart(t, m)

		// What the client reads is what was written, so nothing was split.
		if got != ics {
			t.Errorf("%s: the entry changed on the wire:\n got %q\nwant %q", method, got, ics)
		}
		lines := strings.Split(got, "\r\n")
		for _, line := range lines {
			if strings.ContainsAny(line, "\r\n") {
				t.Errorf("%s: a line of the entry holds a break: %q", method, line)
			}
		}
		count := func(prefix string) (n int) {
			for _, line := range lines {
				if strings.HasPrefix(line, prefix) {
					n++
				}
			}
			return n
		}
		wantStatus := "STATUS:CONFIRMED"
		if method == notify.Cancel {
			wantStatus = "STATUS:CANCELLED"
		}
		for prefix, want := range map[string]int{"ORGANIZER": 1, "ATTENDEE": 1, "STATUS": 1, "END:VEVENT": 1, "BEGIN:VALARM": 0, "SUMMARY": 1} {
			if n := count(prefix); n != want {
				t.Errorf("%s: %d lines start with %q, want %d:\n%s", method, n, prefix, want, strings.Join(lines, "\n"))
			}
		}
		if count(wantStatus) != 1 {
			t.Errorf("%s: no %s line", method, wantStatus)
		}
		for _, line := range lines {
			if strings.HasPrefix(line, "ORGANIZER") && !strings.Contains(line, "mailto:chapter@example.com") {
				t.Errorf("%s: the organizer is %q", method, line)
			}
		}
		// The text is still there, as text.
		if !strings.Contains(got, `SUMMARY:GBM\nORGANIZER:mailto:x@evil.test`) {
			t.Errorf("%s: the title is not in the entry as escaped text:\n%s", method, got)
		}
	}
}
