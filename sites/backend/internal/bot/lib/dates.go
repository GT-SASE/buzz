package lib

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	// The zone database goes in the binary, so a zone does not depend on one in
	// the OS image.
	_ "time/tzdata"
)

// DateOnly is a calendar date with no time of day, as YYYY-MM-DD. Deadlines are
// whole days in a guild's time zone, so they are kept as strings, the form
// Postgres returns for a `date` column. Zero-padded values also compare
// correctly as strings. Get one from ParseIsoDate, TodayInZone or
// ParseDateInput, which only make real dates.
type DateOnly string

// DateParseError says why ParseDateInput refused its input.
type DateParseError string

const (
	DateInvalidFormat DateParseError = "invalid_format"
	DateInvalidDate   DateParseError = "invalid_date"
	DatePast          DateParseError = "past_date"
)

// DateParseResult holds Date when OK is true and Error when it is false.
type DateParseResult struct {
	OK    bool
	Date  DateOnly
	Error DateParseError
}

type DateParseOptions struct {
	Today      DateOnly
	RejectPast bool
}

// ErrRange stands in for the RangeError that the TypeScript dates throw: an
// unknown time zone, an unusable today, or no occurrence before the year 10000.
var ErrRange = errors.New("range error")

const (
	msPerDay    = 86_400_000
	anyLeapYear = 2000
	maxYear     = 9999
)

var (
	isoDate  = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
	monthDay = regexp.MustCompile(`^([0-9]{1,2})/([0-9]{1,2})$`)
)

func atoi(digits string) int {
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0
	}
	return n
}

func utcDate(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func isCalendarDate(year, month, day int) bool {
	date := utcDate(year, month, day)
	return year >= 1 &&
		date.Year() == year &&
		int(date.Month()) == month &&
		date.Day() == day
}

func formatDate(year, month, day int) DateOnly {
	return DateOnly(fmt.Sprintf("%04d-%02d-%02d", year, month, day))
}

// loadZone finds a zone by IANA name. The OS zoneinfo directory can hold files
// that Go loads but Intl, which the TypeScript runs on, does not: an empty name
// and "Local" mean UTC and the machine's zone to Go, `Factory` means no real
// place, and the posix/ and right/ trees, localtime and posixrules are copies.
func loadZone(name string) (*time.Location, error) {
	lower := strings.ToLower(name)
	switch {
	case lower == "", lower == "local", lower == "factory",
		lower == "localtime", lower == "posixrules",
		strings.HasPrefix(lower, "posix/"), strings.HasPrefix(lower, "right/"):
		return nil, fmt.Errorf("%w: unknown time zone %q", ErrRange, name)
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: unknown time zone %q", ErrRange, name)
	}
	return zone, nil
}

// TodayInZone is the calendar date at an instant in the given IANA time zone.
// It returns ErrRange if the zone is unknown. The TypeScript also throws for an
// invalid Date (NaN), which a time.Time cannot be.
func TodayInZone(now time.Time, timeZone string) (DateOnly, error) {
	zone, err := loadZone(timeZone)
	if err != nil {
		return "", err
	}
	year, month, day := now.In(zone).Date()
	return formatDate(year, int(month), day), nil
}

// IsUsableTimeZone says whether reminders can work out today's date in a zone.
// Postgres and this runtime keep separate lists, so a zone the database accepts
// can still fail here. `Factory` means no real place, so it is refused by name.
func IsUsableTimeZone(timeZone string) bool {
	_, err := loadZone(timeZone)
	return err == nil
}

// isoParts reads the three numbers of a YYYY-MM-DD value, or reports false if
// it does not have that shape. It does not check that they make a real date.
func isoParts(value string) (year, month, day int, ok bool) {
	match := isoDate.FindStringSubmatch(value)
	if match == nil {
		return 0, 0, 0, false
	}
	return atoi(match[1]), atoi(match[2]), atoi(match[3]), true
}

func epochMs(date DateOnly) int64 {
	year, month, day, _ := isoParts(string(date))
	return utcDate(year, month, day).UnixMilli()
}

// zoneOffsetMs is how far the zone's clock is ahead of UTC at this instant, in
// milliseconds.
func zoneOffsetMs(instant int64, zone *time.Location) int64 {
	_, seconds := time.UnixMilli(instant).In(zone).Zone()
	return int64(seconds) * 1000
}

// InstantInZone is the instant at which a zone's clock reads this time on this
// date, using the offset in force on that date, so it stays right across a
// daylight saving change. A time the clocks skip comes out an hour early, and a
// time they show twice gives the first. It returns ErrRange for a zone that is
// not known, and the instant in UTC.
func InstantInZone(date DateOnly, hours, minutes int, timeZone string) (time.Time, error) {
	zone, err := loadZone(timeZone)
	if err != nil {
		return time.Time{}, err
	}
	clock := epochMs(date) + int64(hours*60+minutes)*60_000
	guess := clock - zoneOffsetMs(clock, zone)
	return time.UnixMilli(clock - zoneOffsetMs(guess, zone)).UTC(), nil
}

// DaysBetween is the whole days from `from` to `to`: positive when `to` is later.
func DaysBetween(from, to DateOnly) int {
	return int((epochMs(to) - epochMs(from)) / msPerDay)
}

// ParseIsoDate reads a strict YYYY-MM-DD value, or reports false if it is not a
// real date.
func ParseIsoDate(value string) (DateOnly, bool) {
	year, month, day, ok := isoParts(value)
	if !ok || !isCalendarDate(year, month, day) {
		return "", false
	}
	return formatDate(year, month, day), true
}

// nextOccurrence: Feb 29 can be up to eight years away, as 2096 to 2104 skips
// the year 2100.
func nextOccurrence(month, day int, today DateOnly) (DateOnly, error) {
	if _, ok := ParseIsoDate(string(today)); !ok {
		return "", fmt.Errorf("%w: today must be a real YYYY-MM-DD date", ErrRange)
	}
	year := atoi(string(today[:4]))
	for !isCalendarDate(year, month, day) || formatDate(year, month, day) < today {
		year++
		// A fifth year digit would break the string comparison above.
		if year > maxYear {
			return "", fmt.Errorf("%w: no occurrence before the year 10000", ErrRange)
		}
	}
	return formatDate(year, month, day), nil
}

// ParseDateInput parses a date typed by a user: `2026-11-15`, or `11/15` for
// the next time that month and day come round, counting today. The error is
// ErrRange when Today is not a real date or no occurrence is left before the
// year 10000; a date the user got wrong is in the result.
func ParseDateInput(input string, opts DateParseOptions) (DateParseResult, error) {
	text := trim(input)

	var date DateOnly
	found := false
	if match := monthDay.FindStringSubmatch(text); match != nil {
		month, day := atoi(match[1]), atoi(match[2])
		if isCalendarDate(anyLeapYear, month, day) {
			next, err := nextOccurrence(month, day, opts.Today)
			if err != nil {
				return DateParseResult{}, err
			}
			date, found = next, true
		}
	} else if isoDate.MatchString(text) {
		date, found = ParseIsoDate(text)
	} else {
		return DateParseResult{Error: DateInvalidFormat}, nil
	}

	if !found {
		return DateParseResult{Error: DateInvalidDate}, nil
	}
	if opts.RejectPast && date < opts.Today {
		return DateParseResult{Error: DatePast}, nil
	}
	return DateParseResult{OK: true, Date: date}, nil
}
