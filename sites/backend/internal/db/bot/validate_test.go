package bot

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Pure unit tests of the checks before a query: validate.go's, and the date and search
// checks that the reads use (reminders.go, task_reads.go). Ports of the "input checks"
// part of sites/discord-bot/src/db/foundation.test.ts.
//
// A lone surrogate cannot be a Go string: the nearest is the bytes UTF-8 refuses, which
// is what a surrogate encoded as UTF-8 is.

// ports: src/db/foundation.test.ts describe("input checks")
func TestInputChecks(t *testing.T) {
	t.Parallel()

	// ports: src/db/foundation.test.ts input checks accepts a UUID and refuses near misses
	t.Run("accepts a UUID and refuses near misses", func(t *testing.T) {
		t.Parallel()
		const uuid = "11111111-2222-4333-8444-555555555555"
		if !isUUID(uuid) {
			t.Errorf("isUUID(%q) = false, want true", uuid)
		}
		for _, value := range []string{uuid + " ", uuid + "\n", "AAAAAAAA-2222-4333-8444-555555555555", ""} {
			if isUUID(value) {
				t.Errorf("isUUID(%q) = true, want false", value)
			}
		}
	})

	// ports: src/db/foundation.test.ts input checks refuses blank text, NUL, lone surrogates and overlong text
	t.Run("refuses blank text, NUL, lone surrogates and overlong text", func(t *testing.T) {
		t.Parallel()
		const party = "\U0001F389"
		for _, c := range []struct {
			name  string
			value string
			want  bool
		}{
			{"text", "ok", true},
			{"blank text", "  ", false},
			{"nothing", "", false},
			{"NUL", "a\x00b", false},
			{"a lone surrogate", "a\xed\xa0\x80b", false},
			{"bytes that are not UTF-8", "a\xffb", false},
			{"text at the limit", "1234567890", true},
			{"overlong text", "12345678901", false},
			// An astral character counts as two.
			{"astral characters at the limit", strings.Repeat(party, 5), true},
			{"astral characters over the limit", strings.Repeat(party, 6), false},
		} {
			if got := isStoredText(c.value, 10); got != c.want {
				t.Errorf("isStoredText for %s = %v, want %v", c.name, got, c.want)
			}
		}
	})

	// ports: src/db/foundation.test.ts input checks treats the date %s as %p
	t.Run("takes only a real date from 2000-01-01 to 9999-12-31", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			value string
			want  bool
		}{
			{"2000-01-01", true},
			{"9999-12-31", true},
			{"1999-12-31", false},
			{"2030-02-30", false},
			{"infinity", false},
			{"2030-01-01T00:00:00Z", false},
		} {
			if _, got := dbDate(c.value); got != c.want {
				t.Errorf("dbDate(%q) = %v, want %v", c.value, got, c.want)
			}
		}
	})

	// ports: src/db/foundation.test.ts input checks refuses search terms with NUL or a lone surrogate
	t.Run("refuses search terms with NUL or a lone surrogate", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			term string
			want bool
		}{
			{"a,b)c", true},
			{"a\x00", false},
			{"\xed\xa0\x80", false},
		} {
			if got := isSearchTerm(c.term); got != c.want {
				t.Errorf("isSearchTerm(%q) = %v, want %v", c.term, got, c.want)
			}
		}
	})

	// ports: src/db/foundation.test.ts input checks builds a literal pattern from %j
	t.Run("builds a literal pattern", func(t *testing.T) {
		t.Parallel()
		for term, want := range map[string]string{
			"50%": `%50\%%`,
			"a_b": `%a\_b%`,
			`a\b`: `%a\\b%`,
		} {
			if got := searchPattern(term); !got.Valid || got.String != want {
				t.Errorf("searchPattern(%q) = %+v, want %q", term, got, want)
			}
		}
	})

	// ports: src/db/foundation.test.ts input checks caps the term in code points without splitting a pair
	t.Run("caps the term in code points without splitting a pair", func(t *testing.T) {
		t.Parallel()
		pattern := searchPattern(strings.Repeat("\U0001F389", maxSearchLength+50)).String
		if !utf8.ValidString(pattern) {
			t.Fatalf("the pattern is not valid UTF-8: %q", pattern)
		}
		if got := utf8.RuneCountInString(pattern[1 : len(pattern)-1]); got != maxSearchLength {
			t.Errorf("the pattern holds %d code points, want %d", got, maxSearchLength)
		}
	})
}
