package safetext

import (
	"sort"
	"unicode/utf8"
)

//go:generate go run gen.go

// The Unicode properties Go's unicode package lacks come from unicode_tables.go.

// inRanges reports whether r is in a table of sorted lo, hi pairs.
func inRanges(table []rune, r rune) bool {
	n := len(table) / 2
	i := sort.Search(n, func(i int) bool { return table[2*i+1] >= r })
	return i < n && table[2*i] <= r
}

func isEmoji(r rune) bool                { return inRanges(emojiRanges, r) }
func isExtendedPictographic(r rune) bool { return inRanges(extendedPictographicRanges, r) }
func isDefaultIgnorable(r rune) bool     { return inRanges(defaultIgnorableRanges, r) }

// classOf looks r up in a table of sorted lo, hi, class triples. Code points the table
// does not list have class 0.
func classOf(table []rune, r rune) int {
	n := len(table) / 3
	i := sort.Search(n, func(i int) bool { return table[3*i+1] >= r })
	if i < n && table[3*i] <= r {
		return int(table[3*i+2])
	}
	return 0
}

const (
	hangulFirst = 0xAC00
	hangulLast  = 0xD7A3
)

func gcbOf(r rune) int {
	if r >= hangulFirst && r <= hangulLast {
		if (r-hangulFirst)%28 == 0 {
			return gcbLV
		}
		return gcbLVT
	}
	return classOf(gcbRanges, r)
}

// segmenter holds what the grapheme rules need to know about the text before a position.
type segmenter struct {
	prev int
	// Consecutive regional indicators ending at prev (GB12, GB13).
	regionalRun int
	// 1 after an Extended_Pictographic and any Extends, 2 once a ZWJ follows (GB11).
	pictographic int
	// 1 after an Indic consonant and any extenders or linkers, 2 once a linker is among
	// them (GB9c).
	conjunct int
}

// breaks reports whether a boundary falls before a character of class cur, which is r.
func (s *segmenter) breaks(cur int, r rune) bool {
	prev := s.prev
	switch {
	case prev == gcbCR && cur == gcbLF: // GB3
		return false
	case prev == gcbControl || prev == gcbCR || prev == gcbLF: // GB4
		return true
	case cur == gcbControl || cur == gcbCR || cur == gcbLF: // GB5
		return true
	case prev == gcbL && (cur == gcbL || cur == gcbV || cur == gcbLV || cur == gcbLVT): // GB6
		return false
	case (prev == gcbLV || prev == gcbV) && (cur == gcbV || cur == gcbT): // GB7
		return false
	case (prev == gcbLVT || prev == gcbT) && cur == gcbT: // GB8
		return false
	case cur == gcbExtend || cur == gcbZWJ: // GB9
		return false
	case cur == gcbSpacingMark: // GB9a
		return false
	case prev == gcbPrepend: // GB9b
		return false
	case s.conjunct == 2 && classOf(incbRanges, r) == incbConsonant: // GB9c
		return false
	case s.pictographic == 2 && isExtendedPictographic(r): // GB11
		return false
	case prev == gcbRegionalIndicator && cur == gcbRegionalIndicator && s.regionalRun%2 == 1: // GB12, GB13
		return false
	}
	return true // GB999
}

// advance records the character of class cur, which is r.
func (s *segmenter) advance(cur int, r rune) {
	s.prev = cur
	if cur == gcbRegionalIndicator {
		s.regionalRun++
	} else {
		s.regionalRun = 0
	}
	switch {
	case isExtendedPictographic(r):
		s.pictographic = 1
	case s.pictographic == 1 && cur == gcbExtend:
	case s.pictographic == 1 && cur == gcbZWJ:
		s.pictographic = 2
	default:
		s.pictographic = 0
	}
	switch incb := classOf(incbRanges, r); {
	case incb == incbConsonant:
		s.conjunct = 1
	case s.conjunct != 0 && incb == incbLinker:
		s.conjunct = 2
	case s.conjunct != 0 && incb == incbExtend:
	default:
		s.conjunct = 0
	}
}

// appendGraphemes splits text into extended grapheme clusters (UAX #29) and appends them
// to dst, like Intl.Segmenter's "grapheme" granularity. An invalid byte counts as a lone
// surrogate does in JavaScript.
func appendGraphemes(dst []string, text string) []string {
	var s segmenter
	start := 0
	for pos := 0; pos < len(text); {
		r, width := utf8.DecodeRuneInString(text[pos:])
		if r == utf8.RuneError && width == 1 {
			r = badRune
		}
		cur := gcbOf(r)
		if pos > 0 && s.breaks(cur, r) {
			dst = append(dst, text[start:pos])
			start = pos
		}
		s.advance(cur, r)
		pos += width
	}
	if start < len(text) {
		dst = append(dst, text[start:])
	}
	return dst
}
