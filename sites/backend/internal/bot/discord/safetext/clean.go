package safetext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// RE2 has no Unicode properties such as Extended_Pictographic and no lookaround, so each
// pattern of the TypeScript is a small scanner here, named after it. They work on code
// points: a slice of runes where an invalid UTF-8 byte is badRune, a lone surrogate.

// badRune stands in for an invalid byte. It is a surrogate, so INVISIBLE removes it.
const badRune = 0xD800

func decodeRunes(s string) []rune {
	rs := make([]rune, 0, len(s))
	for i := 0; i < len(s); {
		r, width := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && width == 1 {
			r = badRune
		}
		rs = append(rs, r)
		i += width
	}
	return rs
}

// isJSSpace is JavaScript's \s: the WhiteSpace and LineTerminator productions. It has
// U+FEFF and U+00A0, and neither U+0085 nor U+180E.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// trimJS is String.prototype.trim.
func trimJS(s string) string { return strings.TrimFunc(s, isJSSpace) }

func isMark(r rune) bool   { return unicode.Is(unicode.M, r) }
func isLetter(r rune) bool { return unicode.Is(unicode.L, r) }
func isNumber(r rune) bool { return unicode.Is(unicode.N, r) }

// isVisible is VISIBLE: a letter, number, punctuation or symbol.
func isVisible(r rune) bool {
	return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
}

func hasVisible(s string) bool {
	for _, r := range s {
		if isVisible(r) {
			return true
		}
	}
	return false
}

// isInvisible is INVISIBLE: control, format (zero-width, bidi, tags), surrogate, private
// use and unassigned characters, every default-ignorable code point (such as the
// combining grapheme joiner and the variation selectors), the object replacement
// character, the null notehead, and the blank letters used for invisible names, except
// the zero-width joiner and VS16. Emoji need those two, so removeStrayJoiners deals with
// them.
func isInvisible(r rune) bool {
	switch r {
	case 0x200D, 0xFE0F:
		return false
	case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800, 0xFFFC, 0x1D159:
		return true
	}
	// Go's C is Cc, Cf, Cs, Co and Cn (unassigned and noncharacters) together.
	return unicode.Is(unicode.C, r) || isDefaultIgnorable(r)
}

// collapseWhitespace is WHITESPACE: each run of [\s\u0085] becomes one space.
func collapseWhitespace(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	inRun := false
	for _, r := range rs {
		if isJSSpace(r) || r == 0x85 {
			if !inRun {
				out = append(out, ' ')
			}
			inRun = true
			continue
		}
		inRun = false
		out = append(out, r)
	}
	return out
}

func removeInvisible(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	for _, r := range rs {
		if !isInvisible(r) {
			out = append(out, r)
		}
	}
	return out
}

func isSkinTone(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

// removeStrayJoiners is STRAY_JOINER: the joiner and VS16 are kept only inside an emoji
// sequence. A joiner needs an Extended_Pictographic before it, with at most a VS16 or a
// skin tone between, and one after it. VS16 needs an Emoji before it. Every look is at
// the original text, as in a regex replace.
func removeStrayJoiners(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch r {
		case 0x200D:
			afterPictographic := i >= 1 && (isExtendedPictographic(rs[i-1]) ||
				i >= 2 && isExtendedPictographic(rs[i-2]) && (rs[i-1] == 0xFE0F || isSkinTone(rs[i-1])))
			beforePictographic := i+1 < len(rs) && isExtendedPictographic(rs[i+1])
			if !afterPictographic || !beforePictographic {
				continue
			}
		case 0xFE0F:
			if i == 0 || !isEmoji(rs[i-1]) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// capMarks is EXCESS_MARKS: stacks of combining marks draw over other lines, so a run
// keeps its first eight. Eight is more than real text uses.
func capMarks(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	run := 0
	for _, r := range rs {
		if isMark(r) {
			run++
			if run > 8 {
				continue
			}
		} else {
			run = 0
		}
		out = append(out, r)
	}
	return out
}

// collapseSpaces turns each run of spaces into one.
func collapseSpaces(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		if r == ' ' && i > 0 && rs[i-1] == ' ' {
			continue
		}
		out = append(out, r)
	}
	return out
}

// normalizeNFC is String.prototype.normalize("NFC"): one form for each accented letter.
//
// golang.org/x/text v0.41.0 stops composing a segment once it holds a Hangul vowel or
// trailing jamo (a syllable counts, as it decomposes into them), so a vowel sign added in
// Unicode 16 (Tulu-Tigalari, Gunjala Gondi, Kirat Rai) that must be composed from two
// code points stays decomposed after one. ICU composes it. A syllable or jamo only
// composes with a vowel or trailing jamo straight after it, so the text is cut after each
// one that has none, and each part normalized alone.
func normalizeNFC(rs []rune) []rune {
	isSyllableOrJamoVT := func(r rune) bool {
		return r >= hangulFirst && r <= hangulLast || isJamoVT(r)
	}
	var out strings.Builder
	start := 0
	for i := 1; i < len(rs); i++ {
		if isSyllableOrJamoVT(rs[i-1]) && !isJamoVT(rs[i]) {
			out.WriteString(norm.NFC.String(string(rs[start:i])))
			start = i
		}
	}
	out.WriteString(norm.NFC.String(string(rs[start:])))
	return decodeRunes(out.String())
}

// isJamoVT is a conjoining vowel or trailing jamo, which compose onto a jamo or syllable
// before them.
func isJamoVT(r rune) bool { return r >= 0x1161 && r <= 0x11FF }

// clean is one line with nothing invisible. It is empty if nothing visible remains.
func clean(raw string) string {
	rs := collapseWhitespace(decodeRunes(raw))
	rs = removeInvisible(rs)
	rs = removeStrayJoiners(rs)
	rs = normalizeNFC(rs)
	rs = collapseSpaces(capMarks(rs))
	text := trimJS(string(rs))
	if !hasVisible(text) {
		return ""
	}
	return text
}

// isSyntax is SYNTAX at rs[i]: every character with a meaning in Discord's markdown or
// mention syntax. Masked links, mentions, commands, timestamps and custom emoji all need
// one of [, < or :. A full stop counts only where it could form a domain or a numbered
// list: after a digit (and an optional VS16), or before a letter or number (and any
// marks).
func isSyntax(rs []rune, i int) bool {
	switch rs[i] {
	case '\\', '*', '_', '~', '`', '|', '<', '>', '[', ']', '(', ')', '#', '@', ':', '/', '+', '-':
		return true
	case '.':
		if i > 0 && isASCIIDigit(rs[i-1]) || i > 1 && rs[i-1] == 0xFE0F && isASCIIDigit(rs[i-2]) {
			return true
		}
		j := i + 1
		for j < len(rs) && isMark(rs[j]) {
			j++
		}
		return j < len(rs) && (isLetter(rs[j]) || isNumber(rs[j]))
	}
	return false
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

func escapeSyntax(text string) string {
	rs := []rune(text)
	var b strings.Builder
	b.Grow(len(text) + len(text)/4)
	for i, r := range rs {
		if isSyntax(rs, i) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isWordChar is \w under the i and u flags: ASCII word characters, and the two that
// fold onto them, U+017F (long s) and U+212A (Kelvin sign).
func isWordChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || isASCIIDigit(r) || r == '_' || r == 0x17F || r == 0x212A
}

// foldASCII is simple case folding of the pattern's letters under the i and u flags.
func foldASCII(r rune) rune {
	switch {
	case r >= 'A' && r <= 'Z':
		return r + 'a' - 'A'
	case r == 0x17F:
		return 's'
	case r == 0x212A:
		return 'k'
	}
	return r
}

// hasFold reports whether rs holds word at i, ignoring case. The word is lowercase ASCII.
func hasFold(rs []rune, i int, word string) bool {
	if i+len(word) > len(rs) {
		return false
	}
	for k := 0; k < len(word); k++ {
		if foldASCII(rs[i+k]) != rune(word[k]) {
			return false
		}
	}
	return true
}

func inviteTail(rs []rune, i int) bool {
	return hasFold(rs, i, ".gg") || hasFold(rs, i, ".com/invite")
}

// hasInviteOrMaskedLink is INVITE_OR_MASKED_LINK on already cleaned text: an invite, or
// the join in the middle of a masked link. A plain URL does not count: escaping leaves it
// as text that nothing can click.
func hasInviteOrMaskedLink(text string) bool {
	rs := []rune(text)
	for i := range rs {
		if rs[i] == ']' && i+1 < len(rs) && rs[i+1] == '(' {
			return true
		}
		if i > 0 && isWordChar(rs[i-1]) {
			continue // \b needs a non-word character, or the start, before the d
		}
		if hasFold(rs, i, "discord") {
			end := i + len("discord")
			if inviteTail(rs, end) || hasFold(rs, end, "app") && inviteTail(rs, end+len("app")) {
				return true
			}
		}
		if hasFold(rs, i, "dsc.gg") {
			end := i + len("dsc.gg")
			if end == len(rs) || !isWordChar(rs[end]) {
				return true
			}
		}
	}
	return false
}

// notAllowedInLabel is NOT_ALLOWED_IN_LABEL: anything but letters, marks, numbers, emoji,
// spaces and a few harmless marks, with the joiner, VS16 and skin tones left for emoji.
func notAllowedInLabel(r rune) bool {
	if r == 0x200D || r == 0xFE0F || isSkinTone(r) {
		return false
	}
	switch r {
	case ' ', '-', '\'', ',', '&', '!', '?', '(', ')':
		return false
	}
	return !unicode.In(r, unicode.L, unicode.M, unicode.N) && !isExtendedPictographic(r)
}

func labelNeeds(s string) bool {
	for _, r := range s {
		if isLetter(r) || isNumber(r) || isExtendedPictographic(r) {
			return true
		}
	}
	return false
}

// dropLeadingMarks is /(^| )[\p{M}\u{FE0F}\u{200D}]+/gu replaced with "$1": marks, VS16
// and the joiner have nothing to attach to at the start or after a space.
func dropLeadingMarks(rs []rune) []rune {
	isAttaching := func(r rune) bool { return isMark(r) || r == 0xFE0F || r == 0x200D }
	skipRun := func(from int) int {
		for from < len(rs) && isAttaching(rs[from]) {
			from++
		}
		return from
	}
	out := make([]rune, 0, len(rs))
	for i := 0; i < len(rs); {
		switch {
		case i == 0 && isAttaching(rs[0]):
			i = skipRun(0)
		case rs[i] == ' ' && i+1 < len(rs) && isAttaching(rs[i+1]):
			out = append(out, ' ')
			i = skipRun(i + 1)
		default:
			out = append(out, rs[i])
			i++
		}
	}
	return out
}

// cleanLabel is the text PlainLabel checks.
func cleanLabel(raw string) string {
	rs := decodeRunes(clean(raw))
	for i, r := range rs {
		if notAllowedInLabel(r) {
			rs[i] = ' '
		}
	}
	return trimJS(string(collapseSpaces(dropLeadingMarks(rs))))
}
