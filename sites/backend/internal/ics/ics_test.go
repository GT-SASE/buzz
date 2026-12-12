package ics

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// ports: tests/web/ics.test.ts

func unfold(s string) string { return strings.ReplaceAll(s, "\r\n ", "") }

func TestTextEscapesBackslashSemicolonAndCommaInOnePass(t *testing.T) {
	if got, want := Text(`a\b;c,d`), `a\\b\;c\,d`; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

func TestTextTurnsEveryKindOfLineBreakIntoALiteralN(t *testing.T) {
	for in, want := range map[string]string{
		"one\r\ntwo\rthree\nfour five six": `one\ntwo\nthree\nfour five six`,
		"a\u0085b c d":                     `a\nb\nc\nd`,
		"\r\n\r\n":                         `\n\n`,
		"\n\r":                             `\n\n`,
		// A control character between the halves of a CRLF makes two breaks.
		"a\r\x00\nb": `a\n\nb`,
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTextDropsControlCharactersThatHaveNoLegalSpellingAndKeepsTabs(t *testing.T) {
	if got, want := Text("a\u0000b\u0007c\u001fd\u007fe\tf\u000bg\u000ch"), "abcde\tfgh"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	// The C1 controls other than NEL are not dropped, as the web's feed leaves them.
	if got := Text("x\u0080y"); got != "x\u0080y" {
		t.Errorf("Text kept %q", got)
	}
}

func TestTextNeverLetsABreakThroughRaw(t *testing.T) {
	// The injection that matters: a title that ends its line and starts a property.
	got := Text("Fun\r\nATTENDEE:mailto:x@example.org\rEND:VEVENT\n BEGIN:VEVENT")
	if strings.ContainsAny(got, "\r\n\u0085  ") {
		t.Errorf("Text left a line break in %q", got)
	}
}

func TestTextAnswersValidUTF8(t *testing.T) {
	if got := Text("a\xffb"); !utf8.ValidString(got) || got != "a�b" {
		t.Errorf("Text(invalid) = %q", got)
	}
}

func TestFoldLeavesALineOfExactly75OctetsAloneAndFoldsOneOf76(t *testing.T) {
	exact := strings.Repeat("X", 75)
	if got := Fold(exact); got != exact {
		t.Errorf("Fold(75) = %q", got)
	}
	if got, want := Fold(exact+"X"), exact+"\r\n X"; got != want {
		t.Errorf("Fold(76) = %q, want %q", got, want)
	}
}

func TestFoldKeepsEveryPhysicalLineWithin75OctetsContinuationSpaceIncluded(t *testing.T) {
	lines := strings.Split(Fold("DESCRIPTION:"+strings.Repeat("word ", 200)), "\r\n")
	if len(lines) <= 10 {
		t.Fatalf("%d lines, want more than 10", len(lines))
	}
	for i, line := range lines {
		if len(line) > 75 {
			t.Errorf("line %d is %d octets", i, len(line))
		}
		if i > 0 && !strings.HasPrefix(line, " ") {
			t.Errorf("line %d does not start with a space: %q", i, line)
		}
	}
}

func TestFoldCountsOctetsAndNeverSplitsAMultiByteCharacter(t *testing.T) {
	// 2-byte, 3-byte and 4-byte characters mixed so a fold can land anywhere.
	text := "SUMMARY:" + strings.Repeat("é汉😀", 60)
	folded := Fold(text)
	for _, line := range strings.Split(folded, "\r\n") {
		if len(line) > 75 {
			t.Errorf("a line of %d octets", len(line))
		}
		if !utf8.ValidString(line) {
			t.Errorf("a split character in %q", line)
		}
	}
	if unfold(folded) != text {
		t.Error("unfolding does not give the line back")
	}
}

func TestFoldUnfoldsBackToTheOriginalLine(t *testing.T) {
	text := "LOCATION:" + strings.Repeat("Student Center, Room 117 ", 20)
	if got := unfold(Fold(text)); got != text {
		t.Errorf("unfold(Fold) = %q", got)
	}
}

func TestDateTimeIsUTCZeroPaddedAndEndsInZ(t *testing.T) {
	est := time.FixedZone("EST", -5*3600)
	for in, want := range map[time.Time]string{
		time.Date(2026, 3, 5, 4, 7, 9, 999_000_000, time.UTC): "20260305T040709Z",
		time.Date(2026, 3, 4, 23, 7, 9, 0, est):               "20260305T040709Z",
	} {
		if got := DateTime(in); got != want {
			t.Errorf("DateTime(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestDateIsTheDayInTheTimesOwnZone(t *testing.T) {
	est := time.FixedZone("EST", -5*3600)
	if got := Date(time.Date(2026, 12, 4, 22, 0, 0, 0, est)); got != "20261204" {
		t.Errorf("Date = %q", got)
	}
}

var event = Event{
	UID:         "abc-123@example.org",
	Summary:     "GBM 4: Friendsgiving, Social; bring food",
	Description: "Line one\nLine two",
	Location:    "Student Center, Room 117",
	URL:         "https://example.org/events/abc-123",
	Modified:    time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
	Start:       time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC),
	End:         time.Date(2026, 11, 25, 0, 30, 0, 0, time.UTC),
}

func feed(events ...Event) string {
	return Calendar{
		ProductID: "-//Test//Feed//EN", Name: "Test, calendar", Description: "About; it",
		RefreshHours: 1, Events: events,
	}.String()
}

func TestCalendarWrapsTheEventsInAVCALENDARWithTheRequiredProperties(t *testing.T) {
	lines := strings.Split(feed(event), "\r\n")
	if lines[0] != "BEGIN:VCALENDAR" || lines[len(lines)-2] != "END:VCALENDAR" {
		t.Errorf("calendar is not wrapped: first %q, last %q", lines[0], lines[len(lines)-2])
	}
	for _, want := range []string{"VERSION:2.0", "PRODID:-//Test//Feed//EN", "METHOD:PUBLISH", "REFRESH-INTERVAL;VALUE=DURATION:PT1H", "X-PUBLISHED-TTL:PT1H"} {
		if !slices.Contains(lines, want) {
			t.Errorf("no %q line", want)
		}
	}
}

func TestCalendarEndsEveryLineTheLastIncludedWithCRLFAndNeverABareLF(t *testing.T) {
	body := feed(event)
	if !strings.HasSuffix(body, "END:VCALENDAR\r\n") {
		t.Error("the last line has no CRLF")
	}
	if regexp.MustCompile(`[^\r]\n|\r[^\n]`).MatchString(body) {
		t.Error("a bare LF or CR")
	}
}

func TestCalendarEscapesTextPropertiesAndWritesUTCTimes(t *testing.T) {
	lines := strings.Split(feed(event), "\r\n")
	for _, want := range []string{
		`SUMMARY:GBM 4: Friendsgiving\, Social\; bring food`,
		`DESCRIPTION:Line one\nLine two`,
		`LOCATION:Student Center\, Room 117`,
		`X-WR-CALNAME:Test\, calendar`,
		`X-WR-CALDESC:About\; it`,
		"DTSTART:20261124T230000Z",
		"DTEND:20261125T003000Z",
		"URL:https://example.org/events/abc-123",
		"DTSTAMP:20261101T120000Z",
		"LAST-MODIFIED:20261101T120000Z",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("no %q line", want)
		}
	}
}

func TestCalendarIsByteIdenticalForTheSameInputWithAUIDThatDoesNotMove(t *testing.T) {
	body := feed(event)
	if feed(event) != body {
		t.Error("two calls differ")
	}
	renamed := event
	renamed.Summary = "Renamed"
	if got := feed(renamed); !strings.Contains(got, "UID:abc-123@example.org\r\n") || got == body {
		t.Error("a rename moved the UID or changed nothing")
	}
}

func TestCalendarWritesAWholeDayEventWithVALUEDATEAndNoTime(t *testing.T) {
	est := time.FixedZone("EST", -5*3600)
	day := event
	day.AllDay = true
	day.Start, day.End = time.Date(2026, 12, 4, 0, 0, 0, 0, est), time.Date(2026, 12, 5, 0, 0, 0, 0, est)
	got := feed(day)
	for _, want := range []string{"DTSTART;VALUE=DATE:20261204\r\n", "DTEND;VALUE=DATE:20261205\r\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(got, "DTSTART:") {
		t.Error("a whole-day event has a time")
	}
}

func TestCalendarOmitsLocationDescriptionAndURLWhenTheEventHasNone(t *testing.T) {
	bare := Event{UID: "bare@example.org", Summary: "Bare", Modified: event.Modified, Start: event.Start, End: event.End}
	got := feed(bare)
	for _, name := range []string{"LOCATION", "DESCRIPTION", "URL:"} {
		if strings.Contains(got, name) {
			t.Errorf("a %s that was not given", name)
		}
	}
}

func TestCalendarKeepsEveryLineWithin75OctetsHoweverLongTheTextIs(t *testing.T) {
	long := event
	long.Summary = strings.Repeat("Résumé review 😀 ", 30)
	long.Description = strings.Repeat("Bring a laptop; we build, then eat. ", 40)
	body := feed(long)
	for _, line := range strings.Split(body, "\r\n") {
		if len(line) > 75 {
			t.Errorf("a line of %d octets: %q", len(line), line)
		}
	}
	if !strings.Contains(unfold(body), `DESCRIPTION:Bring a laptop\; we build\, then eat. Bring`) {
		t.Error("unfolding does not restore the escaped text")
	}
}

// read is a reader written from RFC 5545 section 3.1 and 3.3.11 rather than from
// the writer: unfold, split `NAME;PARAM=x:VALUE`, unescape TEXT. If the writer
// and this disagree, one of them is wrong.
func read(t *testing.T, body string) (calendar map[string]string, events []map[string]string) {
	t.Helper()
	if !strings.HasSuffix(body, "\r\n") {
		t.Fatal("no final CRLF")
	}
	var logical []string
	for _, line := range strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n") {
		if len(line) > 75 {
			t.Errorf("a line of %d octets", len(line))
		}
		if rest, ok := strings.CutPrefix(line, " "); ok {
			logical[len(logical)-1] += rest
		} else {
			logical = append(logical, line)
		}
	}
	unescape := regexp.MustCompile(`\\([\\;,nN])`)
	calendar = map[string]string{}
	var current map[string]string
	for _, line := range logical {
		name, value, ok := strings.Cut(line, ":")
		if !ok || name == "" {
			t.Fatalf("not a content line: %q", line)
		}
		switch {
		case name == "BEGIN" && value == "VEVENT":
			current = map[string]string{}
		case name == "END" && value == "VEVENT":
			events = append(events, current)
			current = nil
		case name != "BEGIN" && name != "END":
			into := calendar
			if current != nil {
				into = current
			}
			into[name] = unescape.ReplaceAllStringFunc(value, func(m string) string {
				if m[1] == 'n' || m[1] == 'N' {
					return "\n"
				}
				return m[1:]
			})
		}
	}
	if current != nil {
		t.Fatal("a VEVENT that does not end")
	}
	return calendar, events
}

func TestCalendarReadsBackExactlyWhatWasWritten(t *testing.T) {
	for _, text := range []string{
		"plain",
		`commas, semicolons; backslash \ and \n literally`,
		"two\nlines\r\nand a third\rone",
		strings.Repeat("Résumé review 😀 汉字 ", 15),
		strings.Repeat("x", 74) + ",",
		strings.Repeat("x", 150),
		"",
	} {
		e := event
		e.Summary, e.Description, e.Location = text, text, text
		if text == "" {
			e.Summary = "s"
		}
		_, events := read(t, Calendar{ProductID: "-//Test//Feed//EN", Name: "n", Events: []Event{e}}.String())
		if len(events) != 1 {
			t.Fatalf("%q: %d events", text, len(events))
		}
		want := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
		if got := events[0]["SUMMARY"]; got != cmp.Or(want, "s") {
			t.Errorf("%q: SUMMARY = %q", text, got)
		}
		for _, name := range []string{"DESCRIPTION", "LOCATION"} {
			if got, ok := events[0][name]; got != want || ok != (want != "") {
				t.Errorf("%q: %s = %q (%v)", text, name, got, ok)
			}
		}
		if events[0]["UID"] != event.UID {
			t.Errorf("%q: UID = %q", text, events[0]["UID"])
		}
	}
}

func TestCalendarReadsAWholeFeedBackWithOneUIDPerEventAndEveryTimeInUTC(t *testing.T) {
	var events []Event
	for _, n := range []string{"e1", "e2", "e3"} {
		e := event
		e.UID, e.Summary = n+"@example.org", "Event "+n
		events = append(events, e)
	}
	calendar, got := read(t, feed(events...))
	if calendar["VERSION"] != "2.0" {
		t.Errorf("VERSION = %q", calendar["VERSION"])
	}
	var uids []string
	utc := regexp.MustCompile(`^\d{8}T\d{6}Z$`)
	for _, e := range got {
		uids = append(uids, e["UID"])
		for _, name := range []string{"DTSTAMP", "DTSTART", "DTEND"} {
			if !utc.MatchString(e[name]) {
				t.Errorf("%s = %q, want a UTC time", name, e[name])
			}
		}
		if e["DTEND"] <= e["DTSTART"] {
			t.Errorf("an event that ends at %s, before it starts at %s", e["DTEND"], e["DTSTART"])
		}
	}
	if want := []string{"e1@example.org", "e2@example.org", "e3@example.org"}; !slices.Equal(uids, want) {
		t.Errorf("UIDs = %v, want %v", uids, want)
	}
}

func TestACalendarWithNoNameOrDescriptionHasNeitherProperty(t *testing.T) {
	body := Calendar{ProductID: "-//x//EN", Events: []Event{{UID: "u", Summary: "s", Modified: time.Unix(0, 0), Start: time.Unix(0, 0), End: time.Unix(60, 0)}}}.String()
	for _, absent := range []string{"X-WR-CALNAME", "X-WR-CALDESC", "REFRESH-INTERVAL", "X-PUBLISHED-TTL"} {
		if strings.Contains(body, absent) {
			t.Errorf("%s in\n%s", absent, body)
		}
	}
	if !strings.Contains(body, "METHOD:PUBLISH\r\nBEGIN:VEVENT\r\n") {
		t.Errorf("the event does not follow METHOD:\n%s", body)
	}
}
