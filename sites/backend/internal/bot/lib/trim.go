package lib

import (
	"strings"
	"unicode"
)

// trim removes what JavaScript's String.prototype.trim removes. It differs from
// strings.TrimSpace on U+0085, which Go trims and JavaScript does not, and on
// U+FEFF, which JavaScript trims and Go does not.
func trim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', 0xFEFF, 0x2028, 0x2029:
			return true
		}
		return unicode.Is(unicode.Zs, r)
	})
}

// IsBlank says whether s is empty once JavaScript's String.prototype.trim has
// run, which is what the TypeScript bot checks before it sends any text.
func IsBlank(s string) bool {
	return trim(s) == ""
}
