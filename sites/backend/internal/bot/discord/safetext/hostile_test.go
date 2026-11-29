package safetext

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// ports: sites/discord-bot/src/discord/outbound.test.ts "hostile text", src/events/input.test.ts
// and src/reminders/render.test.ts, which run the shared hostile-text fixture through the
// render boundary.

// hostile is every input that must come out inert, as message text and as a label.
var hostile = append(slices.Clone(testsupport.HostileText),
	testsupport.Case{Label: "markdown", Text: "**bold** *it* __under__ ~~gone~~ `code`"},
	testsupport.Case{Label: "escaped backslash", Text: `\\<@1>`},
	testsupport.Case{Label: "lone surrogate", Text: "\xed\xa0\x80lone"},
)

var (
	escapedPair = regexp.MustCompile(`(?s)\\.`)
	liveChars   = regexp.MustCompile("[<>@*_~`|#\\[\\]()\\\\:/\\p{Cc}\\p{Cf}]")
	liveInLabel = regexp.MustCompile("[<>@*_~`|#\\[\\]\\\\:/.\\p{Cc}\\p{Cf}]")
)

// leavesNothingLive: whatever is left once escaped pairs are removed has no syntax in it.
func leavesNothingLive(text string) bool {
	return !liveChars.MatchString(escapedPair.ReplaceAllString(text, ""))
}

func hasInvisible(text string) bool {
	return slices.ContainsFunc([]rune(text), isInvisible) || strings.ContainsAny(text, "\u200D\uFE0F")
}

func requireInert(t *testing.T, where, text string) {
	t.Helper()
	// The line break ChunkMessages puts between lines is the one allowed.
	body := strings.ReplaceAll(text, "\n", "")
	switch {
	case !utf8.ValidString(text):
		t.Errorf("%s: %q is not valid UTF-8", where, text)
	case testsupport.HasLiveSyntax(text):
		t.Errorf("%s: %q has live syntax", where, text)
	case !leavesNothingLive(body):
		t.Errorf("%s: %q leaves syntax unescaped", where, text)
	case hasInvisible(body):
		t.Errorf("%s: %q holds something invisible", where, text)
	}
}

// firstUnits is the first n UTF-16 units of text, cut between characters.
func firstUnits(text string, n int) string {
	var b strings.Builder
	units := 0
	for _, r := range text {
		size := 1
		if r >= 0x10000 {
			size = 2
		}
		if units+size > n {
			break
		}
		b.WriteRune(r)
		units += size
	}
	return b.String()
}

func TestHostileTextComesOutInert(t *testing.T) {
	for _, row := range hostile {
		t.Run(row.Label, func(t *testing.T) {
			escaped, err := EscapeUserText(row.Text, 0)
			if err != nil {
				t.Fatalf("EscapeUserText: %v", err)
			}
			requireInert(t, "EscapeUserText", escaped.String())

			for _, limit := range []int{40, 12, 5} {
				if truncated, err := TruncateUserText(row.Text, limit); err == nil {
					requireInert(t, "TruncateUserText", strings.TrimSuffix(truncated.String(), "…"))
					if !IsWithinLimit(truncated.String(), limit) {
						t.Errorf("TruncateUserText(%d) is %d long", limit, TextLength(truncated.String()))
					}
				}
			}

			for _, maxLength := range []int{LimitContent, 16} {
				lines := []ChunkLine{{Text: Safe(Lit("Due "), escaped)}, {Text: escaped}}
				chunks, err := ChunkMessages(lines, ChunkLimits{MaxLength: maxLength})
				if err != nil {
					t.Fatalf("ChunkMessages(%d): %v", maxLength, err)
				}
				for _, chunk := range chunks {
					requireInert(t, "ChunkMessages", chunk.Content.String())
					if len(chunk.MentionUserIDs) != 0 || !IsWithinLimit(chunk.Content.String(), maxLength) {
						t.Errorf("chunk %q pings %v", chunk.Content.String(), chunk.MentionUserIDs)
					}
				}
			}

			label, err := PlainLabel(firstUnits(row.Text, 40), LimitModalTitle)
			if err != nil {
				t.Fatalf("PlainLabel: %v", err)
			}
			if liveInLabel.MatchString(label.String()) || hasInvisible(label.String()) {
				t.Errorf("PlainLabel left %q", label.String())
			}
		})
	}
}

func TestInvisibleTextIsRefused(t *testing.T) {
	for _, row := range testsupport.InvisibleText {
		t.Run(row.Label, func(t *testing.T) {
			_, err := EscapeUserText(row.Text, 0)
			wantError(t, err, "Text has no visible characters")
			_, err = TruncateUserText(row.Text, 100)
			wantError(t, err, "Text has no visible characters")
			_, err = PlainLabel(row.Text, 0)
			wantError(t, err, "Label has no usable characters")
			if ContainsInviteOrMaskedLink(row.Text) {
				t.Error("nothing to find")
			}
		})
	}
	for _, text := range []string{"@#:/"} {
		if _, err := PlainLabel(text, 0); err == nil {
			t.Errorf("PlainLabel(%q) has no letters", text)
		}
	}
}

func TestUnstorableTextComesOutWithoutNULOrSurrogates(t *testing.T) {
	want := map[string]string{"NUL": "abcdef", "lone high surrogate": "abcdef", "lone low surrogate": "abc"}
	for _, row := range testsupport.UnstorableText {
		t.Run(row.Label, func(t *testing.T) {
			for name, render := range map[string]func(string) (string, error){
				"escape":   func(s string) (string, error) { v, err := EscapeUserText(s, 0); return v.String(), err },
				"truncate": func(s string) (string, error) { v, err := TruncateUserText(s, 100); return v.String(), err },
				"label":    func(s string) (string, error) { v, err := PlainLabel(s, 0); return v.String(), err },
			} {
				got, err := render(row.Text)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if got != want[row.Label] || !utf8.ValidString(got) || strings.ContainsRune(got, 0) || strings.ContainsRune(got, utf8.RuneError) {
					t.Errorf("%s: got %q, want %q", name, got, want[row.Label])
				}
			}
		})
	}
}

func TestHostileFixturesAreAsDocumented(t *testing.T) {
	labels := map[string]bool{}
	for _, row := range testsupport.HostileText {
		if row.Label == "" || row.Text == "" || labels[row.Label] {
			t.Errorf("row %q", row.Label)
		}
		labels[row.Label] = true
	}
	if len(testsupport.HostileText) != 29 || len(testsupport.InvisibleText) != 6 || len(testsupport.UnstorableText) != 3 {
		t.Errorf("%d, %d, %d rows", len(testsupport.HostileText), len(testsupport.InvisibleText), len(testsupport.UnstorableText))
	}
}
