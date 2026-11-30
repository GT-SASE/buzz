// Package jstext has the string operations a Go port must not approximate,
// because the TypeScript it replaces runs them on UTF-16 strings and the
// results are stored: `slice(0, n)` and `trim()`. It also has the two lengths
// a port must not mix up: UTF16Len, which is `s.length`, and ZodLen, which is
// what zod's string limits count.
package jstext

import (
	"strings"
	"unicode/utf8"
)

// Prefix is s.slice(0, n): the first n UTF-16 code units. A cut inside a
// surrogate pair leaves a lone surrogate, which Node writes as U+FFFD, and so
// does this.
func Prefix(s string, n int) string {
	// A string's UTF-16 length never exceeds its UTF-8 length, so a short one
	// needs no walk, and a long one is cut without being copied.
	if len(s) <= n {
		return s
	}
	units := 0
	for i, r := range s {
		width := 1
		if r >= 0x10000 {
			width = 2
		}
		if units+width > n {
			if units < n {
				// Only the first half of a pair fits.
				return s[:i] + "�"
			}
			return s[:i]
		}
		units += width
	}
	return s
}

// Trim is s.trim(): it drops ECMAScript white space and line terminators. That
// is not strings.TrimSpace, which keeps U+FEFF and drops U+0085.
func Trim(s string) string {
	return strings.TrimFunc(s, isSpace)
}

func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return 0x2000 <= r && r <= 0x200A
}

// UTF16Len is s.length: the number of UTF-16 code units, an emoji being 2. Use
// it only where the TypeScript reads `.length` itself; a zod limit counts
// ZodLen.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// ZodLen is the length zod 4 checks a string's min, max and length against:
// Unicode code points, an emoji being 1.
func ZodLen(s string) int { return utf8.RuneCountInString(s) }
