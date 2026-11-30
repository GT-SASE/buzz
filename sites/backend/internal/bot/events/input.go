package events

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Checks on what a person or a post's title says an event is called and when it is. Both
// run before any query, so hostile text gets a plain refusal and never reaches the
// database or Discord.

const (
	// MaxDateInputLength is the longest date form, 2026-11-15, and the most the date
	// options let anyone type.
	MaxDateInputLength = 10
	// MaxPickupInputLength is the longest pickup time worth reading: "12:30 p.m." with
	// room for stray spaces.
	MaxPickupInputLength = 16

	// maxEventNameLength is the longest name the events table holds, which is Discord's
	// limit for a forum post title, in UTF-16 code units.
	maxEventNameLength = safetext.LimitThreadName
)

// units is a length in UTF-16 code units, which is what JavaScript's length and
// Discord's limits count.
func units(s string) int { return len(utf16.Encode([]rune(s))) }

// storable is text for a column: non-blank, within limit UTF-16 code units, and storable.
// The database counts code points, but Discord's limits are stricter for astral
// characters, and text that fits here always fits the column. Port of isStoredText.
func storable(value string, limit int) bool {
	return units(value) <= limit &&
		strings.TrimSpace(value) != "" &&
		!strings.ContainsRune(value, 0) &&
		utf8.ValidString(value)
}

// EventName is a name as it is stored and as the post's title shows it.
type EventName struct {
	// Name is what is stored. It is the same text as the post's title.
	Name  string
	Title safetext.PlainText
}

// NormaliseEventName is the strict form of an event name: one line of letters, marks,
// numbers, emoji and a few harmless marks. It holds no mention, link, domain, markdown or
// invisible text, and the same rule applies to a name typed here and to the title of a
// post being linked. False if the text cannot be stored or nothing usable remains.
//
// NUL characters, lone surrogates and text too long for the column are refused rather
// than cleaned. Normalising a result gives the same result.
func NormaliseEventName(raw string) (EventName, bool) {
	if !storable(raw, maxEventNameLength) {
		return EventName{}, false
	}
	title, err := safetext.PlainLabel(raw, safetext.LimitThreadName)
	if err != nil {
		return EventName{}, false
	}
	name := title.String()
	if !storable(name, maxEventNameLength) {
		return EventName{}, false
	}
	return EventName{Name: name, Title: title}, true
}

// HasInviteOrMaskedLink is whether a name as typed, or a post's title, holds a server
// invite or a masked link. The stored name could never keep one, since NormaliseEventName
// drops the ".", "/" and brackets they need, but a name that meant one is refused rather
// than quietly turned into something else. The same check guards task descriptions.
func HasInviteOrMaskedLink(raw string) bool { return safetext.ContainsInviteOrMaskedLink(raw) }

// DateResult is a date read from what someone typed, or the problem to tell them.
type DateResult struct {
	OK   bool
	Date lib.DateOnly
	// Problem is set when OK is false.
	Problem safetext.SafeText
}

// ParseEventDate reads a date in the guild's own time zone, from today onwards. It fails
// only for a time zone that is not one, which a guild's stored zone never is.
func ParseEventDate(raw, timeZone string, now time.Time) (DateResult, error) {
	badDate := DateResult{Problem: lit("That date isn't valid. Use YYYY\\-MM\\-DD, or MM/DD for the next time that day comes round.")}
	if units(raw) > MaxDateInputLength {
		return badDate, nil
	}
	today, err := lib.TodayInZone(now, timeZone)
	if err != nil {
		return DateResult{}, err
	}
	parsed, err := lib.ParseDateInput(raw, lib.DateParseOptions{Today: today, RejectPast: true})
	if err != nil {
		return DateResult{}, err
	}
	if !parsed.OK {
		if parsed.Error == lib.DatePast {
			return DateResult{Problem: lit("That date has already passed. Choose today or a later date.")}, nil
		}
		return badDate, nil
	}
	// A date from today on is inside the range the events table takes, which is 2000-01-01
	// to 9999-12-31, so there is no range check as the TypeScript's isDbDate has.
	return DateResult{OK: true, Date: parsed.Date}, nil
}

// PickupTimeResult is a time read from what someone typed, or the problem to tell them.
type PickupTimeResult struct {
	OK bool
	// Time is HH:MM on a 24-hour clock, as the database stores it.
	Time string
	// Problem is set when OK is false.
	Problem safetext.SafeText
}

var (
	twelveHour     = regexp.MustCompile(`^(1[0-2]|0?[1-9])(?::([0-5][0-9]))? ?([ap])\.? ?m\.?$`)
	twentyFourHour = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
)

// collapseSpace is s with each run of JavaScript whitespace as one space.
func collapseSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, lib.IsSpace), " ")
}

// ParsePickupTime reads a wall-clock time on the event's day, in the guild's own time
// zone, as the HH:MM the database stores. It takes "5:30 PM", "5pm", "5:30 p.m." or
// "17:30". A time with no AM or PM needs a two-digit hour, so "5:30" is refused rather
// than guessed.
func ParsePickupTime(raw string) PickupTimeResult {
	bad := PickupTimeResult{Problem: lit("Enter the pickup time like 5:30 PM, or on a 24-hour clock like 17:30.")}
	if units(raw) > MaxPickupInputLength {
		return bad
	}
	// FieldsFunc drops the ends too, so this is trim and collapse in one.
	text := collapseSpace(strings.ToLower(raw))
	if match := twelveHour.FindStringSubmatch(text); match != nil {
		hour, _ := strconv.Atoi(match[1])
		minutes := match[2]
		if minutes == "" {
			minutes = "00"
		}
		hours := hour % 12
		if match[3] == "p" {
			hours += 12
		}
		return PickupTimeResult{OK: true, Time: twoDigits(hours) + ":" + minutes}
	}
	if twentyFourHour.MatchString(text) {
		return PickupTimeResult{OK: true, Time: text}
	}
	return bad
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
