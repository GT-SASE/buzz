package jstext

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestPrefix(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		n    int
		want string
	}{
		"shorter than n":              {"abc", 5, "abc"},
		"exactly n":                   {"abc", 3, "abc"},
		"cut":                         {"abcdef", 3, "abc"},
		"an emoji is two units":       {"a🚀b", 3, "a🚀"},
		"cut inside a surrogate pair": {"a🚀b", 2, "a\uFFFD"},
		"empty":                       {"", 0, ""},
	} {
		if got := Prefix(tc.in, tc.n); got != tc.want {
			t.Errorf("%s: Prefix(%q, %d) = %q, want %q", name, tc.in, tc.n, got, tc.want)
		}
	}
}

func TestTrim(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"ascii":                    {" \t\r\n a b \v\f", "a b"},
		"BOM is space":             {"\uFEFFa\uFEFF", "a"},
		"NEL is not space":         {"\u0085a\u0085", "\u0085a\u0085"},
		"no-break and ideographic": {"\u00A0\u3000a\u2003", "a"},
		"line separators":          {"\u2028a\u2029", "a"},
		"inner space stays":        {"a  b", "a  b"},
		"all space":                {" \n ", ""},
	} {
		if got := Trim(tc.in); got != tc.want {
			t.Errorf("%s: Trim(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
}

// reference is the definition Prefix replaced: encode the whole string as
// UTF-16, cut it, decode it (a lone surrogate decodes to U+FFFD).
func reference(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

// Prefix agrees with the encode-cut-decode definition on strings that mix one,
// two, three and four byte characters, at every cut.
func TestPrefixMatchesTheUTF16Definition(t *testing.T) {
	for _, s := range []string{
		"",
		"plain ascii",
		strings.Repeat("é", 12),
		strings.Repeat("履歴書", 5),
		strings.Repeat("🚀", 7),
		"a🚀é履b🚀🚀c",
	} {
		for n := 0; n <= 2*len(s)+2; n++ {
			if got, want := Prefix(s, n), reference(s, n); got != want {
				t.Errorf("Prefix(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}
}

// A long name is cut without being copied whole: 3 MB of text is one pass.
func TestPrefixOfAHugeString(t *testing.T) {
	s := strings.Repeat("🚀", 750_000) // 3 MB, 1.5 million UTF-16 units
	if got, want := Prefix(s, 171), strings.Repeat("🚀", 85)+"�"; got != want {
		t.Errorf("got %d bytes, want %d", len(got), len(want))
	}
	if allocs := testing.AllocsPerRun(3, func() { _ = Prefix(s, 170) }); allocs > 1 {
		t.Errorf("%v allocations for one cut, want at most 1", allocs)
	}
}

func TestUTF16LenCountsUTF16Units(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 3, "é": 1, "履": 1, "🚀": 2, "a🚀b": 4} {
		if got := UTF16Len(s); got != want {
			t.Errorf("UTF16Len(%q) = %d, want %d", s, got, want)
		}
	}
}

// zod 4 counts a string's min, max and length in code points: an emoji is 1,
// where `.length` says 2.
func TestZodLenCountsCodePoints(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 3, "é": 1, "履": 1, "🚀": 1, "a🚀b": 3, "🚀🚀": 2} {
		if got := ZodLen(s); got != want {
			t.Errorf("ZodLen(%q) = %d, want %d", s, got, want)
		}
	}
}
