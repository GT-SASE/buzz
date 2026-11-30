package bot

import (
	"strings"
	"testing"
)

// Pure unit tests of the checks in validate.go. Ports of the "input checks" part of
// sites/discord-bot/src/db/foundation.test.ts. Not ported yet, because Go has no
// such check until the reads that use it arrive (P27 to P29):
//   - "treats the date %s as %p" (isDbDate), six cases.
//   - "refuses search terms with NUL or a lone surrogate" (isSearchTerm).
//   - "builds a literal pattern from %j" (searchPattern), three cases.
//   - "caps the term in code points without splitting a pair" (searchPattern).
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
}
