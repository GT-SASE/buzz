package safetext

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func TestUnicodeTablesMatchGoVersion(t *testing.T) {
	if UnicodeVersion != unicode.Version {
		t.Fatalf("unicode_tables.go is for Unicode %s but Go's unicode package is %s: run go generate",
			UnicodeVersion, unicode.Version)
	}
}

// GraphemeBreakTest.txt is the Unicode Consortium's own test of UAX #29, including the
// Indic conjunct (GB9c) and emoji (GB11) rules.
func TestGraphemeBreakTest(t *testing.T) {
	data, err := os.ReadFile("testdata/GraphemeBreakTest.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for n, line := range strings.Split(string(data), "\n") {
		body, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		var text, current strings.Builder
		var want []string
		for _, field := range fields {
			switch field {
			case "÷":
				if current.Len() > 0 {
					want = append(want, current.String())
					current.Reset()
				}
			case "×":
			default:
				var code rune
				if _, err := fmt.Sscanf(field, "%x", &code); err != nil {
					t.Fatalf("line %d: %v", n+1, err)
				}
				text.WriteRune(code)
				current.WriteRune(code)
			}
		}
		cases++
		if got := appendGraphemes(nil, text.String()); !slices.Equal(got, want) {
			t.Errorf("line %d: %q splits as %q, want %q", n+1, text.String(), got, want)
		}
	}
	if cases < 700 {
		t.Fatalf("read only %d cases", cases)
	}
	t.Logf("%d cases", cases)
}

func TestGraphemesOfAwkwardText(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"empty", "", nil},
		{"a family is one", "\U0001F468\u200D\U0001F469\u200D\U0001F467x", []string{"\U0001F468\u200D\U0001F469\u200D\U0001F467", "x"}},
		{"flags pair up", "\U0001F1FA\U0001F1F8\U0001F1EB\U0001F1F7\U0001F1E9", []string{"\U0001F1FA\U0001F1F8", "\U0001F1EB\U0001F1F7", "\U0001F1E9"}},
		{"a jamo run is one", "\u1100\u1161\u11A8\u1100\u1161", []string{"\u1100\u1161\u11A8", "\u1100\u1161"}},
		{"a conjunct is one", "\u0915\u094D\u0937x", []string{"\u0915\u094D\u0937", "x"}},
		{"an invalid byte stands alone", "a\xffb", []string{"a", "\xff", "b"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := appendGraphemes(nil, c.text); !slices.Equal(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
