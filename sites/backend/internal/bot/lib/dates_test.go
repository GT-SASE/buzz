// ports: sites/discord-bot/src/lib/dates.test.ts

package lib

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

const newYork = "America/New_York"

func date(t *testing.T, value string) DateOnly {
	t.Helper()
	result, ok := ParseIsoDate(value)
	if !ok {
		t.Fatalf("Bad date in test: %s", value)
	}
	return result
}

func instant(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func parsed(t *testing.T, input, today string, rejectPast bool) (DateParseResult, error) {
	t.Helper()
	return ParseDateInput(input, DateParseOptions{Today: date(t, today), RejectPast: rejectPast})
}

func TestTodayInZone(t *testing.T) {
	t.Parallel()

	for _, row := range []struct{ instant, expected string }{
		// Spring forward on 2026-03-08: 01:59:59 EST is followed by 03:00:00 EDT.
		{"2026-03-08T04:59:59Z", "2026-03-07"},
		{"2026-03-08T05:00:00Z", "2026-03-08"},
		// Fall back on 2026-11-01: 01:00 to 01:59 happens twice, EDT and then EST.
		{"2026-11-01T03:59:59Z", "2026-10-31"},
		{"2026-11-01T04:00:00Z", "2026-11-01"},
		{"2026-11-01T06:30:00Z", "2026-11-01"},
	} {
		t.Run(fmt.Sprintf("reads %s as %s in New York across DST", row.instant, row.expected), func(t *testing.T) {
			got, err := TodayInZone(instant(t, row.instant), newYork)
			if err != nil || string(got) != row.expected {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}

	for _, row := range []struct{ instant, zone, expected string }{
		{"2026-11-16T03:30:00Z", newYork, "2026-11-15"},
		{"2026-11-16T03:30:00Z", "UTC", "2026-11-16"},
		{"2027-01-01T04:59:59Z", newYork, "2026-12-31"},
		{"2027-01-01T05:00:00Z", newYork, "2027-01-01"},
		{"2028-02-29T04:59:59Z", newYork, "2028-02-28"},
		{"2026-11-16T03:30:00Z", "Asia/Tokyo", "2026-11-16"},
	} {
		t.Run(fmt.Sprintf("reads %s in %s as %s", row.instant, row.zone, row.expected), func(t *testing.T) {
			got, err := TodayInZone(instant(t, row.instant), row.zone)
			if err != nil || string(got) != row.expected {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}

	// The TypeScript also throws for an invalid Date (NaN), which a time.Time
	// cannot be, so only the unknown zone is left.
	t.Run("throws a RangeError for an unknown zone or an invalid instant", func(t *testing.T) {
		if _, err := TodayInZone(time.Unix(0, 0), "Not/AZone"); !errors.Is(err, ErrRange) {
			t.Errorf("got %v, want ErrRange", err)
		}
	})
}

func TestInstantInZone(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		day            string
		hours, minutes int
		zone, expected string
	}{
		// The fall change was on 2026-11-01 and the spring one on 2026-03-08.
		{"2026-10-31", 17, 30, newYork, "2026-10-31T21:30:00.000Z"},
		{"2026-11-03", 17, 30, newYork, "2026-11-03T22:30:00.000Z"},
		// On the day itself, either side of the change.
		{"2026-11-01", 0, 30, newYork, "2026-11-01T04:30:00.000Z"},
		{"2026-11-01", 3, 0, newYork, "2026-11-01T08:00:00.000Z"},
		{"2026-03-08", 1, 30, newYork, "2026-03-08T06:30:00.000Z"},
		{"2026-03-08", 3, 30, newYork, "2026-03-08T07:30:00.000Z"},
		// Ahead of UTC, past midnight UTC, and with no daylight saving.
		{"2026-11-03", 7, 0, "Asia/Singapore", "2026-11-02T23:00:00.000Z"},
		{"2026-04-05", 12, 0, "Pacific/Auckland", "2026-04-05T00:00:00.000Z"},
		{"2026-04-04", 12, 0, "Pacific/Auckland", "2026-04-03T23:00:00.000Z"},
	} {
		t.Run(fmt.Sprintf("reads %s %d:%d in %s as %s", row.day, row.hours, row.minutes, row.zone, row.expected), func(t *testing.T) {
			got, err := InstantInZone(date(t, row.day), row.hours, row.minutes, row.zone)
			if err != nil {
				t.Fatal(err)
			}
			if iso := got.UTC().Format("2006-01-02T15:04:05.000Z"); iso != row.expected {
				t.Errorf("got %s", iso)
			}
		})
	}

	t.Run("refuses a zone the runtime does not know", func(t *testing.T) {
		if _, err := InstantInZone(date(t, "2026-11-03"), 9, 0, "Mars/Base"); !errors.Is(err, ErrRange) {
			t.Errorf("got %v, want ErrRange", err)
		}
	})

	// Go only: the two edges that the doc comment states and the TypeScript tests
	// leave out. Both come from the TypeScript's own arithmetic.
	t.Run("puts a skipped time an hour early and takes the first of a repeated one", func(t *testing.T) {
		for _, row := range []struct {
			day            string
			hours, minutes int
			expected       string
		}{
			{"2026-03-08", 2, 30, "2026-03-08T06:30:00.000Z"},
			{"2026-11-01", 1, 30, "2026-11-01T05:30:00.000Z"},
		} {
			got, err := InstantInZone(date(t, row.day), row.hours, row.minutes, newYork)
			if err != nil {
				t.Fatal(err)
			}
			if iso := got.UTC().Format("2006-01-02T15:04:05.000Z"); iso != row.expected {
				t.Errorf("%s %d:%d: got %s, want %s", row.day, row.hours, row.minutes, iso, row.expected)
			}
		}
	})
}

func TestDaysBetween(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		from, to string
		expected int
	}{
		{"2026-11-15", "2026-11-18", 3},
		{"2026-11-18", "2026-11-15", -3},
		// Both DST changes, where the local day is 23 or 25 hours long.
		{"2026-03-07", "2026-03-08", 1},
		{"2026-10-31", "2026-11-01", 1},
		// Year boundaries.
		{"2026-12-31", "2027-01-01", 1},
		// Leap days.
		{"2028-02-28", "2028-03-01", 2},
		{"2100-02-28", "2100-03-01", 1},
		// Years below 100 are not read as 19xx.
		{"0099-12-31", "0100-01-01", 1},
	} {
		t.Run(fmt.Sprintf("from %s to %s is %d", row.from, row.to, row.expected), func(t *testing.T) {
			if got := DaysBetween(date(t, row.from), date(t, row.to)); got != row.expected {
				t.Errorf("got %d", got)
			}
		})
	}

	// Go only: time.Duration would overflow over this span.
	t.Run("spans the whole range of years", func(t *testing.T) {
		if got := DaysBetween(date(t, "0001-01-01"), date(t, "9999-12-31")); got != 3_652_058 {
			t.Errorf("got %d", got)
		}
	})
}

func TestParseIsoDate(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"2026-11-15", "2028-02-29", "2000-02-29", "0001-01-01"} {
		t.Run("accepts "+value, func(t *testing.T) {
			if got, ok := ParseIsoDate(value); !ok || string(got) != value {
				t.Errorf("got %q, %t", got, ok)
			}
		})
	}

	for _, value := range []string{
		"2026-02-29",
		"2100-02-29",
		"2026-13-01",
		"0000-01-01",
		"2026-1-5",
		"2026-11-15T00:00:00Z",
		"",
	} {
		t.Run(fmt.Sprintf("rejects %q", value), func(t *testing.T) {
			if got, ok := ParseIsoDate(value); ok {
				t.Errorf("got %q", got)
			}
		})
	}
}

func TestParseDateInput(t *testing.T) {
	t.Parallel()

	okResult := func(date string) DateParseResult {
		return DateParseResult{OK: true, Date: DateOnly(date)}
	}
	failure := func(reason DateParseError) DateParseResult {
		return DateParseResult{Error: reason}
	}

	for _, row := range []struct {
		input      string
		rejectPast bool
		result     DateParseResult
	}{
		{"2026-11-15", false, okResult("2026-11-15")},
		{"2026-11-04", true, okResult("2026-11-04")},
		{"2026-11-03", true, failure(DatePast)},
		// A month and day is never in the past: yesterday means next year.
		{"11/03", true, okResult("2027-11-03")},
	} {
		t.Run(fmt.Sprintf("reads %q on 2026-11-04 with rejectPast %t", row.input, row.rejectPast), func(t *testing.T) {
			if got, err := parsed(t, row.input, "2026-11-04", row.rejectPast); err != nil || got != row.result {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}

	t.Run("with a month and day", func(t *testing.T) {
		t.Parallel()

		for _, row := range []struct{ input, today, expected string }{
			{"11/15", "2026-11-04", "2026-11-15"},
			{"1/5", "2026-11-04", "2027-01-05"},
			{"  11/15 ", "2026-11-04", "2026-11-15"},
			// Today counts as upcoming, and yesterday means next year.
			{"11/04", "2026-11-04", "2026-11-04"},
			{"11/03", "2026-11-04", "2027-11-03"},
			// Year boundaries.
			{"12/31", "2027-01-01", "2027-12-31"},
			{"1/1", "2026-12-31", "2027-01-01"},
			// Feb 29 goes to the next leap year that has it still ahead.
			{"2/29", "2026-11-04", "2028-02-29"},
			{"2/29", "2028-03-01", "2032-02-29"},
			{"2/29", "2096-03-01", "2104-02-29"},
		} {
			t.Run(fmt.Sprintf("reads %q on %s as %s", row.input, row.today, row.expected), func(t *testing.T) {
				got, err := parsed(t, row.input, row.today, false)
				if err != nil || got != okResult(row.expected) {
					t.Errorf("got %+v, %v", got, err)
				}
			})
		}
	})

	t.Run("with an unusable today", func(t *testing.T) {
		t.Parallel()

		for _, today := range []string{"garbage", "", "2026-02-30"} {
			t.Run(fmt.Sprintf("throws a RangeError for %q instead of looping forever", today), func(t *testing.T) {
				_, err := ParseDateInput("11/15", DateParseOptions{Today: DateOnly(today)})
				if !errors.Is(err, ErrRange) {
					t.Errorf("got %v, want ErrRange", err)
				}
			})
		}

		t.Run("throws a RangeError when the next occurrence is past the year 9999", func(t *testing.T) {
			if got, err := parsed(t, "12/31", "9999-12-31", false); err != nil || got != okResult("9999-12-31") {
				t.Errorf("12/31: got %+v, %v", got, err)
			}
			if _, err := parsed(t, "1/1", "9999-12-31", false); !errors.Is(err, ErrRange) {
				t.Errorf("1/1: got %v, want ErrRange", err)
			}
			if _, err := parsed(t, "2/29", "9999-03-01", false); !errors.Is(err, ErrRange) {
				t.Errorf("2/29: got %v, want ErrRange", err)
			}
		})
	})

	t.Run("with an impossible date", func(t *testing.T) {
		t.Parallel()

		for _, input := range []string{
			"2/30",
			"4/31",
			"13/1",
			"0/5",
			"2026-02-29",
			"2100-02-29",
			"0000-01-01",
		} {
			t.Run(fmt.Sprintf("returns invalid_date for %q", input), func(t *testing.T) {
				if got, err := parsed(t, input, "2026-11-04", false); err != nil || got != failure(DateInvalidDate) {
					t.Errorf("got %+v, %v", got, err)
				}
			})
		}

		t.Run("reports an impossible past date as invalid, not past", func(t *testing.T) {
			if got, err := parsed(t, "2020-02-30", "2026-11-04", true); err != nil || got != failure(DateInvalidDate) {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	})

	t.Run("with an unrecognised format", func(t *testing.T) {
		t.Parallel()

		for _, input := range []string{
			"",
			"tomorrow",
			"11/15/2026",
			"2026-1-5",
			"11 / 15",
			"١١/١٥",
			"11/15\nextra",
		} {
			t.Run(fmt.Sprintf("returns invalid_format for %q", input), func(t *testing.T) {
				if got, err := parsed(t, input, "2026-11-04", false); err != nil || got != failure(DateInvalidFormat) {
					t.Errorf("got %+v, %v", got, err)
				}
			})
		}
	})

	// Go only: the trim is JavaScript's, so U+FEFF goes and U+0085 stays.
	t.Run("trims what JavaScript trims", func(t *testing.T) {
		if got, err := parsed(t, "\xef\xbb\xbf11/15\xc2\xa0", "2026-11-04", false); err != nil || got != okResult("2026-11-15") {
			t.Errorf("U+FEFF: got %+v, %v", got, err)
		}
		if got, err := parsed(t, "\u008511/15", "2026-11-04", false); err != nil || got != failure(DateInvalidFormat) {
			t.Errorf("U+0085: got %+v, %v", got, err)
		}
	})
}

func TestIsUsableTimeZone(t *testing.T) {
	t.Parallel()

	for _, zone := range []string{"America/New_York", "Pacific/Auckland", "UTC"} {
		t.Run("accepts "+zone, func(t *testing.T) {
			if !IsUsableTimeZone(zone) {
				t.Error("refused")
			}
		})
	}

	for _, zone := range []string{"Factory", "Not/AZone", "posix/America/New_York"} {
		t.Run(fmt.Sprintf("refuses %q", zone), func(t *testing.T) {
			if IsUsableTimeZone(zone) {
				t.Error("accepted")
			}
		})
	}

	// Go only: names that Go's loader takes and Intl does not.
	t.Run("refuses what Go reads as UTC, as the local zone or from the OS", func(t *testing.T) {
		for _, zone := range []string{"", "Local", "factory", "localtime", "posixrules", "right/UTC", "/UTC", "../UTC"} {
			if IsUsableTimeZone(zone) {
				t.Errorf("accepted %q", zone)
			}
		}
	})
}
