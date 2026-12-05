package notify

import (
	"strconv"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/ics"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
)

// InviteEvent is what an invite and a message about an event need of it.
// Location and Description are empty when the event has none, which the
// TypeScript's null and its empty string both are, to an invite.
type InviteEvent struct {
	ID, Title             string
	StartsAt              time.Time
	Location, Description string
}

// Method is the METHOD of an iCalendar object: REQUEST puts an entry on a
// calendar and CANCEL takes it off.
type Method string

const (
	Request Method = "REQUEST"
	Cancel  Method = "CANCEL"
)

// InviteICS is calendar-invite.ts inviteIcs, byte for byte. One invite per
// member per event: the UID is stable so a cancel replaces the same entry, and
// SEQUENCE only ever grows so a re-RSVP after a cancel is treated as newer than
// the cancel. A reading of the clock at now is its DTSTAMP and, in whole seconds,
// its SEQUENCE. Text is escaped by ics.Text: a lone CR must go as well as a CRLF,
// because the quoted-printable writer turns it into a real line break on the
// wire, and what follows would then start a property of its own.
func InviteICS(method Method, e InviteEvent, organizer, attendee string, now time.Time) string {
	lines := []string{
		"BEGIN:VCALENDAR",
		"PRODID:-//GT SASE//Buzz//EN",
		"VERSION:2.0",
		"METHOD:" + string(method),
		"BEGIN:VEVENT",
		"UID:rsvp-" + e.ID + "-" + ics.Text(attendee) + "@buzz",
		"SEQUENCE:" + strconv.FormatInt(now.Unix(), 10),
		"DTSTAMP:" + ics.DateTime(now),
		"DTSTART:" + ics.DateTime(e.StartsAt),
		"DTEND:" + ics.DateTime(e.StartsAt.Add(ics.EventLength)),
		"SUMMARY:" + ics.Text(e.Title),
	}
	if e.Location != "" {
		lines = append(lines, "LOCATION:"+ics.Text(e.Location))
	}
	if e.Description != "" {
		lines = append(lines, "DESCRIPTION:"+ics.Text(e.Description))
	}
	status := "CONFIRMED"
	if method == Cancel {
		status = "CANCELLED"
	}
	lines = append(lines,
		"ORGANIZER;CN="+mail.SenderName+":mailto:"+organizer,
		"ATTENDEE;PARTSTAT=ACCEPTED;RSVP=FALSE:mailto:"+attendee,
		"STATUS:"+status,
		"END:VEVENT",
		"END:VCALENDAR",
	)
	return strings.Join(lines, "\r\n")
}

// Change is why an organizer sends an invite the member did not ask for.
type Change string

const (
	Moved     Change = "moved"
	Cancelled Change = "cancelled"
	Restored  Change = "restored"
	Promoted  Change = "promoted"
)

// changeCopy is what the message of an event change says.
func changeCopy(c Change, title string) (subject, text string) {
	switch c {
	case Moved:
		return "Updated: " + title, "The time or place of " + title + " changed. Your calendar entry is updated."
	case Cancelled:
		return "Cancelled: " + title, title + " is cancelled. It is off your calendar."
	case Promoted:
		return "A seat opened: you're going to " + title, "A spot opened up and you moved off the waitlist for " + title + ". You're going, and it's on your calendar. If you can't make it any more, cancel your RSVP so the next person gets the seat."
	default: // Restored
		return "Back on: " + title, title + " is back on after being cancelled. It is on your calendar again."
	}
}
