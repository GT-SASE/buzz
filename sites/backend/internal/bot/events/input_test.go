package events

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// ports: sites/discord-bot/src/events/input.test.ts describe("parsePickupTime")
func TestParsePickupTime(t *testing.T) {
	t.Parallel()

	// ports: input.test.ts parsePickupTime reads %j as %s
	for typed, stored := range map[string]string{
		"5:30 PM":     "17:30",
		"5 pm":        "17:00",
		"12:00 AM":    "00:00",
		"17:30":       "17:30",
		"5pm":         "17:00",
		"5:30 p.m.":   "17:30",
		"  5:30  PM ": "17:30",
		"12 pm":       "12:00",
		"12:15 am":    "00:15",
	} {
		got := ParsePickupTime(typed)
		if !got.OK || got.Time != stored {
			t.Errorf("%q: got %+v, want %s", typed, got, stored)
		}
	}

	// ports: input.test.ts parsePickupTime refuses %j
	for _, typed := range []string{"5:30", "13:00 PM", "24:00", "half five", "1730", "", "5:30 PM and more words"} {
		got := ParsePickupTime(typed)
		if got.OK || !strings.Contains(got.Problem.String(), "Enter the pickup time") {
			t.Errorf("%q: got %+v, want a refusal", typed, got)
		}
	}
}

// ports: sites/discord-bot/src/events/input.test.ts describe("hasInviteOrMaskedLink")
func TestHasInviteOrMaskedLink(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"discord.gg/abc", "Social [log in](https://evil.example)", "disc\u034Ford.gg/x", "discord\uFE00.gg/x"} {
		if !HasInviteOrMaskedLink(name) {
			t.Errorf("finds none in %q", name)
		}
	}
	for _, name := range []string{"Fall Social", "Budget (draft) [v2]"} {
		if HasInviteOrMaskedLink(name) {
			t.Errorf("finds one in %q", name)
		}
	}
}

var (
	liveSyntax = regexp.MustCompile("[@<>#\\[\\]`|*_~:/\\\\.]")
	lineBreaks = regexp.MustCompile(`[\n\r\x{2028}\x{202A}-\x{202E}\x{2066}-\x{2069}\x{200B}]`)
)

// ports: sites/discord-bot/src/events/input.test.ts describe("normaliseEventName")
func TestNormaliseEventName(t *testing.T) {
	t.Parallel()

	// ports: input.test.ts normaliseEventName keeps an ordinary name, and gives the post title the same text
	t.Run("keeps an ordinary name, and gives the post title the same text", func(t *testing.T) {
		t.Parallel()
		named, ok := NormaliseEventName("Café ☕ night & Mixer 2026!")
		if !ok || named.Name != "Café ☕ night & Mixer 2026!" || named.Title.String() != named.Name {
			t.Fatalf("got %+v, %v", named, ok)
		}
	})

	// ports: input.test.ts normaliseEventName leaves nothing live in: %s
	t.Run("leaves nothing live in hostile text", func(t *testing.T) {
		t.Parallel()
		for _, c := range testsupport.HostileText {
			named, ok := NormaliseEventName(c.Text)
			if !ok {
				continue
			}
			// No character here can open a mention, link, domain or markdown.
			if liveSyntax.MatchString(named.Name) || lineBreaks.MatchString(named.Name) {
				t.Errorf("%s: %q is live", c.Label, named.Name)
			}
			if again, ok := NormaliseEventName(named.Name); !ok || again.Name != named.Name {
				t.Errorf("%s: normalising %q again gave %q, %v", c.Label, named.Name, again.Name, ok)
			}
		}
	})

	// ports: input.test.ts normaliseEventName refuses %s
	t.Run("refuses invisible, unstorable and punctuation-only text", func(t *testing.T) {
		t.Parallel()
		cases := append(append([]testsupport.Case{}, testsupport.InvisibleText...), testsupport.UnstorableText...)
		cases = append(cases, testsupport.Case{Label: "punctuation", Text: "@#:/"})
		for _, c := range cases {
			if named, ok := NormaliseEventName(c.Text); ok {
				t.Errorf("%s: kept %q", c.Label, named.Name)
			}
		}
	})

	// ports: input.test.ts normaliseEventName counts length in the stricter unit, at the boundary
	t.Run("counts length in the stricter unit, at the boundary", func(t *testing.T) {
		t.Parallel()
		if named, ok := NormaliseEventName(strings.Repeat("😀", 50)); !ok || named.Name != strings.Repeat("😀", 50) {
			t.Errorf("fifty emoji: %q, %v", named.Name, ok)
		}
		if _, ok := NormaliseEventName(strings.Repeat("😀", 51)); ok {
			t.Error("fifty-one emoji are 102 units")
		}
		if _, ok := NormaliseEventName(strings.Repeat("x", 101)); ok {
			t.Error("101 letters are too long")
		}
	})
}

// ports: sites/discord-bot/src/events/input.test.ts describe("parseEventDate")
func TestParseEventDate(t *testing.T) {
	t.Parallel()
	const zone = "America/New_York"
	// 04:30 UTC on the 16th is still the 15th in New York.
	now := time.Date(2026, 11, 16, 4, 30, 0, 0, time.UTC)
	parse := func(raw, timeZone string) DateResult {
		t.Helper()
		got, err := ParseEventDate(raw, timeZone, now)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		return got
	}

	// ports: input.test.ts parseEventDate takes no more than the commands let someone type
	// (the commands' own max_length is the router's to check)
	if !parse("2026-11-20", zone).OK || parse(" 2026-11-20", zone).OK {
		t.Error("a date takes at most ten characters")
	}

	// ports: input.test.ts parseEventDate reads both forms against the guild's today, not the server's
	if got := parse(" 11/15 ", zone); !got.OK || got.Date != lib.DateOnly("2026-11-15") {
		t.Errorf("11/15: %+v", got)
	}
	if !parse("2026-11-15", zone).OK {
		t.Error("today in New York is the 15th")
	}
	if parse("2026-11-15", "Asia/Tokyo").OK {
		t.Error("the 15th has passed in Tokyo")
	}

	// ports: input.test.ts parseEventDate explains a past date differently from a bad one
	if past := parse("2020-01-01", zone); past.OK || !strings.Contains(past.Problem.String(), "passed") {
		t.Errorf("past: %+v", past)
	}
	for _, bad := range []string{"2026-02-30", "soon", "", "13/45"} {
		if got := parse(bad, zone); got.OK || !strings.Contains(got.Problem.String(), "isn't valid") {
			t.Errorf("%q: %+v", bad, got)
		}
	}

	if _, err := ParseEventDate("2026-11-20", "Mars/Base", now); err == nil {
		t.Error("an unknown zone is an error, not a bad date")
	}
}
