package main

import (
	"regexp"
	"strings"
	"unicode"
)

// ansi is every terminal escape sequence, which a tool's output may hold and a
// response must not: an OSC string (a window title) to its terminator, then
// Node's util.stripVTControlCharacters pattern.
var ansi = regexp.MustCompile(`\x{1B}\][^\x{7}\x{1B}]*(?:\x{7}|\x{1B}\\)|` +
	`[\x{1B}\x{9B}][[\]()#;?]*` +
	`(?:(?:(?:(?:;[-a-zA-Z\d/#&.:=?%@~_]+)*|[a-zA-Z\d]+(?:;[-a-zA-Z\d/#&.:=?%@~_]*)*)?\x{7})` +
	`|(?:(?:\d{1,4}(?:;\d{0,4})*)?[\dA-PR-TZcf-nq-uy=><~]))`)

// hidden are the characters that reorder, hide or break text without being a
// control: every format character (bidirectional marks, embeddings and
// isolates, the zero-width ones, the soft hyphen, the tag characters that carry
// text no one sees), the line and paragraph separators, and the code points
// Unicode says a renderer ignores by default (variation selectors, the
// Hangul fillers and the like).
func hidden(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// clean is s as one line an agent can read: escape sequences, control
// characters (C0, DEL and C1) and hidden characters removed, a tab a space,
// then cut at max characters. A max of 0 does not cut.
func clean(s string, max int) string {
	s = ansi.ReplaceAllString(s, "")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) || hidden(r) {
			continue
		}
		if max > 0 && n == max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
