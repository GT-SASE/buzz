package jstext

import "testing"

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
