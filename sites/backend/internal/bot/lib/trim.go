package lib

import (
	"strings"
	"unicode"
)

// IsSpace says whether r is JavaScript whitespace, which is what String.prototype.trim
// removes and what the \s of a JavaScript regular expression matches. It differs from
// unicode.IsSpace on U+0085, which Go counts and JavaScript does not, and on U+FEFF,
// which JavaScript counts and Go does not.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

// trim removes what JavaScript's String.prototype.trim removes.
func trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// Trim is what JavaScript's String.prototype.trim gives.
func Trim(s string) string { return trim(s) }

// IsBlank says whether s is empty once JavaScript's String.prototype.trim has
// run, which is what the TypeScript bot checks before it sends any text.
func IsBlank(s string) bool {
	return trim(s) == ""
}
