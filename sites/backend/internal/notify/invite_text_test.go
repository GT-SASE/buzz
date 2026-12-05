package notify

import (
	"strings"
	"testing"
	"time"
)

// A title, place or text an officer wrote cannot end its line and start a
// property of its own: the invite is escaped by ics.Text, whose own tests hold
// the rest of the rules.
func TestInviteICSNeverLetsAnOfficersTextStartAProperty(t *testing.T) {
	e := InviteEvent{
		ID:          "evt-1",
		Title:       "GBM\u2028ATTENDEE:mailto:evil@example.org\x0b\x00",
		Location:    "Klaus\u0085BEGIN:VEVENT",
		Description: "one\rtwo\r\nthree\nfour\u2029END:VCALENDAR",
		StartsAt:    time.Date(2026, 10, 20, 22, 0, 0, 0, time.UTC),
	}
	got := InviteICS(Request, e, "gt@example.org", "member@example.org", time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))

	attendees := 0
	for _, line := range strings.Split(got, "\r\n") {
		if strings.ContainsAny(line, "\r\n\u0085\u2028\u2029\x00\x0b") {
			t.Errorf("a break or control character in the line %q", line)
		}
		if strings.HasPrefix(line, "ATTENDEE") {
			attendees++
		}
	}
	if attendees != 1 {
		t.Errorf("%d ATTENDEE properties, want the one invitee:\n%s", attendees, got)
	}
	if want := `SUMMARY:GBM\nATTENDEE:mailto:evil@example.org` + "\r\n"; !strings.Contains(got, want) {
		t.Errorf("the title is not one escaped line, want %q in\n%s", want, got)
	}
}
