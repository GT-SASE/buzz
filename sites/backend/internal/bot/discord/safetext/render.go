package safetext

import (
	"strconv"
	"strings"
)

const ellipsis = "…"

func errNoVisible() error { return newError("Text has no visible characters") }

// EscapeUserText renders untrusted text inert on one line. It fails if nothing visible
// remains or if the text is over maxLength once cleaned (a maxLength of 0 or less means
// LimitContent). Escaping can then make it longer, so pass long text to ChunkMessages
// or use TruncateUserText.
func EscapeUserText(raw string, maxLength int) (SafeText, error) {
	if maxLength <= 0 {
		maxLength = LimitContent
	}
	cleaned := clean(raw)
	if cleaned == "" {
		return SafeText{}, errNoVisible()
	}
	if !IsWithinLimit(cleaned, maxLength) {
		return SafeText{}, newError("Text is " + strconv.Itoa(TextLength(cleaned)) +
			" long, the limit is " + strconv.Itoa(maxLength))
	}
	return SafeText{escapeSyntax(cleaned)}, nil
}

// ContainsInviteOrMaskedLink reports whether text holds a server invite or the shape of
// a masked link, which are the forms that disguise where they go or bring people
// somewhere new with the bot's authority. Escaping leaves these inert too, but a place
// that pings people can refuse them outright. It checks the cleaned text, so a
// zero-width character cannot break up a match.
func ContainsInviteOrMaskedLink(raw string) bool {
	return hasInviteOrMaskedLink(clean(raw))
}

// cutOversizedGrapheme handles a grapheme with no length limit: a run of Hangul jamo or
// a chain of joined emoji is one grapheme however long it is. When one is too long to
// show whole, this keeps as many code points as fit. It holds no syntax, because every
// such character is in an escape, and an escape stays whole, so one that does not fit
// gives nothing.
func cutOversizedGrapheme(atom string, maxLength int) string {
	if strings.HasPrefix(atom, `\`) {
		return ""
	}
	var cut strings.Builder
	units := 0
	for _, r := range atom {
		size := 1
		if r >= 0x10000 {
			size = 2
		}
		if units+size > maxLength {
			break
		}
		cut.WriteRune(r)
		units += size
	}
	trimmed := strings.TrimSuffix(cut.String(), "\u200D")
	if !hasVisible(trimmed) {
		return ""
	}
	return trimmed
}

// TruncateUserText is like EscapeUserText, but cuts long text so the rendered result
// fits maxLength, which has no default. The cut falls between graphemes, and inside one
// only when nothing visible fits before it. It fails if the result would still show
// nothing.
func TruncateUserText(raw string, maxLength int) (SafeText, error) {
	cleaned := clean(raw)
	if cleaned == "" {
		return SafeText{}, errNoVisible()
	}
	whole := escapeSyntax(cleaned)
	if IsWithinLimit(whole, maxLength) {
		return SafeText{whole}, nil
	}
	const ellipsisLength = 1
	var fitted strings.Builder
	units := 0
	firstUnfit := ""
	for _, atom := range atoms(whole) {
		size := TextLength(atom)
		if units+size+ellipsisLength > maxLength {
			firstUnfit = atom
			break
		}
		fitted.WriteString(atom)
		units += size
	}
	rendered := fitted.String()
	// What fits can be only stray marks and spaces, which show nothing by themselves.
	if !hasVisible(rendered) {
		rendered += cutOversizedGrapheme(firstUnfit, maxLength-units-ellipsisLength)
	}
	if !hasVisible(rendered) {
		return SafeText{}, newError("The limit leaves no room for any text")
	}
	return SafeText{rendered + ellipsis}, nil
}

// PlainLabel is for text Discord shows literally, where a backslash would be visible.
// Rather than escaping, this keeps only letters, marks, numbers, emoji, spaces and a few
// harmless marks. That leaves no mention, link or domain, since @, <, :, / and . are all
// removed. It fails if nothing usable remains or it is over maxLength (a maxLength of 0
// or less means LimitThreadName).
func PlainLabel(raw string, maxLength int) (PlainText, error) {
	if maxLength <= 0 {
		maxLength = LimitThreadName
	}
	label := cleanLabel(raw)
	if !labelNeeds(label) {
		return PlainText{}, newError("Label has no usable characters")
	}
	if !IsWithinLimit(label, maxLength) {
		return PlainText{}, newError("Label is " + strconv.Itoa(TextLength(label)) +
			" long, the limit is " + strconv.Itoa(maxLength))
	}
	return PlainText{label}, nil
}
