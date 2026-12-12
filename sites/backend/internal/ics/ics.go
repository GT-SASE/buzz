// Package ics writes RFC 5545 text: the escaping, line folding and date forms an
// iCalendar object is made of, and a read-only calendar of VEVENTs. The feed of
// public events (internal/eventfeed) and the invites members get by email
// (internal/notify) are both written with it. It is the Go of
// sites/web/src/lib/ics.ts, byte for byte.
package ics

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	crlf = "\r\n"
	// lineOctets is RFC 5545 section 3.1: no content line is longer than 75
	// octets, excluding the CRLF.
	lineOctets = 75
)

// EventLength is how long an entry on a calendar is: events store a start time
// only, and an entry needs an end.
const EventLength = 90 * time.Minute

// Text is a TEXT value (RFC 5545 section 3.3.11): backslash, semicolon, comma
// and every kind of line break (CRLF, a lone CR, LF, U+0085, U+2028, U+2029) are
// escaped, and the other control characters, which have no legal spelling, are
// dropped; a tab stays. One pass, so an escape is never escaped again, and a
// CRLF is one break. A line break can never reach the output raw, so no text can
// start a property of its own. Bytes that are not UTF-8 become U+FFFD.
func Text(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	afterCR := false
	for _, r := range s {
		if r == '\n' && afterCR {
			afterCR = false
			continue
		}
		afterCR = r == '\r'
		switch {
		case r == '\r', r == '\n', r == '\u0085', r == '\u2028', r == '\u2029':
			b.WriteString(`\n`)
		case r == '\\', r == ';', r == ',':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 && r != '\t', r == 0x7f:
			// No legal spelling: dropped.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Fold folds one content line at 75 octets (section 3.1). The limit is on
// octets, not characters, and a multi-byte character is never split. Each
// continuation starts with one space, which counts toward its 75.
func Fold(line string) string {
	if len(line) <= lineOctets {
		return line
	}
	var b strings.Builder
	b.Grow(len(line) + len(line)/(lineOctets-1)*len(crlf+" "))
	octets, limit := 0, lineOctets
	for _, r := range line {
		size := utf8.RuneLen(r)
		if octets+size > limit {
			b.WriteString(crlf + " ")
			octets, limit = 0, lineOctets-1
		}
		b.WriteRune(r)
		octets += size
	}
	return b.String()
}

// DateTime is t as a UTC date-time (section 3.3.5 form 2): 20261124T230000Z.
func DateTime(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// Date is the calendar day t reads as in its own zone (section 3.3.4):
// 20261124.
func Date(t time.Time) string { return t.Format("20060102") }

// Event is one VEVENT.
type Event struct {
	// UID is globally unique and stable for the life of the event.
	UID, Summary string
	// Description, Location and URL are left out when empty.
	Description, Location, URL string
	// Modified is DTSTAMP and LAST-MODIFIED: when this version of the event was
	// written.
	Modified time.Time
	// Start and End are the exact start and end. For an AllDay event they are
	// the first day and the day after the last one, as RFC 5545 has it, read in
	// their own zone.
	Start, End time.Time
	AllDay     bool
}

// Calendar is a VCALENDAR of events.
type Calendar struct {
	// ProductID is PRODID: who made the calendar. Name and Description are left
	// out when empty.
	ProductID, Name, Description string
	// RefreshHours is a hint to subscribers for how often to poll; 0 gives none.
	RefreshHours int
	Events       []Event
}

// property is one content line, folded.
func property(name, value string) string { return Fold(name + ":" + value) }

func (e Event) lines() []string {
	lines := []string{
		"BEGIN:VEVENT",
		property("UID", Text(e.UID)),
		property("DTSTAMP", DateTime(e.Modified)),
	}
	if e.AllDay {
		lines = append(lines,
			property("DTSTART;VALUE=DATE", Date(e.Start)),
			property("DTEND;VALUE=DATE", Date(e.End)))
	} else {
		lines = append(lines,
			property("DTSTART", DateTime(e.Start)),
			property("DTEND", DateTime(e.End)))
	}
	lines = append(lines, property("SUMMARY", Text(e.Summary)))
	if e.Location != "" {
		lines = append(lines, property("LOCATION", Text(e.Location)))
	}
	if e.Description != "" {
		lines = append(lines, property("DESCRIPTION", Text(e.Description)))
	}
	if e.URL != "" {
		lines = append(lines, property("URL", e.URL))
	}
	return append(lines,
		property("LAST-MODIFIED", DateTime(e.Modified)),
		"STATUS:CONFIRMED",
		"END:VEVENT")
}

// String is the complete VCALENDAR, CRLF after every line including the last.
func (c Calendar) String() string {
	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		property("PRODID", Text(c.ProductID)),
		"CALSCALE:GREGORIAN",
		"METHOD:PUBLISH",
	}
	if c.Name != "" {
		lines = append(lines, property("X-WR-CALNAME", Text(c.Name)))
	}
	if c.Description != "" {
		lines = append(lines, property("X-WR-CALDESC", Text(c.Description)))
	}
	if c.RefreshHours > 0 {
		// The standard property and the one Google and Outlook read.
		h := strconv.Itoa(c.RefreshHours)
		lines = append(lines, "REFRESH-INTERVAL;VALUE=DURATION:PT"+h+"H", "X-PUBLISHED-TTL:PT"+h+"H")
	}
	for _, e := range c.Events {
		lines = append(lines, e.lines()...)
	}
	lines = append(lines, "END:VCALENDAR")
	return strings.Join(lines, crlf) + crlf
}
