// Package safetext is the render boundary: the only way text reaches a Discord message.
//
// Store text raw and escape it here when it is rendered, whichever path renders it.
// SafeText and PlainText have unexported fields, so only this package builds them, and a
// plain string from user data does not type-check where a message needs text. Text
// written in the source goes through Lit and PlainLit, whose Literal parameter accepts
// constants but not variables.
//
// Member nicknames, global names and usernames are never rendered, because any member
// controls them. Refer to a person with UserMention and a role with RoleMention. Role
// and channel names go through EscapeUserText like any other text.
//
// Go strings are UTF-8 and the TypeScript bot's are UTF-16. Lengths are counted in
// UTF-16 code units (see TextLength). An invalid UTF-8 byte stands in for a lone
// surrogate: text cleaning removes it like any other unpaired surrogate.
package safetext

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Discord's documented limits. All are measured with TextLength.
const (
	LimitContent                 = 2000
	LimitThreadName              = 100
	LimitMentionedUsers          = 100
	LimitMentionedRoles          = 100
	LimitButtonLabel             = 80
	LimitCustomID                = 100
	LimitSelectOptionLabel       = 100
	LimitSelectOptionValue       = 100
	LimitSelectPlaceholder       = 150
	LimitSelectOptions           = 25
	LimitAutocompleteChoiceName  = 100
	LimitAutocompleteChoiceValue = 100
	LimitAutocompleteChoices     = 25
	LimitCommandOptions          = 25
	LimitModalTitle              = 45
	LimitTextInputLabel          = 45
	LimitActionRows              = 5
	LimitButtonsPerRow           = 5
)

// Error is returned for text that cannot be rendered. It never repeats the text. Match
// it with errors.As.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func newError(msg string) error { return &Error{msg: msg} }

// SafeText is text that is safe to place in a message's content. Its field differs
// from PlainText's, so the one cannot be converted into the other.
type SafeText struct{ safe string }

// String returns the text, ready to send.
func (t SafeText) String() string { return t.safe }

// PlainText is text for places Discord shows literally: thread names, labels and titles.
type PlainText struct{ plain string }

// String returns the text, ready to send.
func (t PlainText) String() string { return t.plain }

// Literal is a string the compiler knows is written in the source: an untyped string
// constant converts to it implicitly and a string variable does not.
type Literal string

// Lit is text written in the source, with no values placed in it.
func Lit(s Literal) SafeText { return SafeText{string(s)} }

// PlainLit is text written in the source and shown literally.
func PlainLit(s Literal) PlainText { return PlainText{string(s)} }

// Safe joins text written in the source with SafeText values, the way the TypeScript
// tag does: Safe(Lit("Due soon: "), title, Lit("!")).
func Safe(parts ...SafeText) SafeText {
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(part.safe)
	}
	return SafeText{b.String()}
}

// TextLength is the one measure of text length: UTF-16 code units, exactly like
// JavaScript's .length. An astral character counts as 2 here and as 1 in Postgres's
// char_length, so text that passes this also passes a database rule with the same
// number. An invalid byte counts as 1, and so does the 3-byte encoding of a surrogate
// (a lone surrogate in WTF-8).
func TextLength(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, width := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && width == 1 && isEncodedSurrogate(s[i:]):
			width = 3
			n++
		case r >= 0x10000:
			n += 2
		default:
			n++
		}
		i += width
	}
	return n
}

// isEncodedSurrogate reports whether s starts with the 3-byte form of U+D800 to U+DFFF.
func isEncodedSurrogate(s string) bool {
	return len(s) >= 3 && s[0] == 0xED && s[1] >= 0xA0 && s[1] <= 0xBF && s[2] >= 0x80 && s[2] <= 0xBF
}

// IsWithinLimit reports whether s is at most limit UTF-16 code units long.
func IsWithinLimit(s string, limit int) bool {
	return TextLength(s) <= limit
}

func idMention(prefix, id string) (SafeText, error) {
	if !lib.IsSnowflake(id) {
		return SafeText{}, newError("A mention needs a Discord ID")
	}
	return SafeText{"<" + prefix + id + ">"}, nil
}

// UserMention shows a person. This alone pings nobody: the message's mentioned user IDs
// decide who is notified.
func UserMention(id string) (SafeText, error) { return idMention("@", id) }

// RoleMention shows a role. This alone pings nobody: the message's mentioned role IDs
// decide which roles are notified. Role IDs must come from the signed guild's config row.
func RoleMention(id string) (SafeText, error) { return idMention("@&", id) }

// ChannelMention shows a channel.
func ChannelMention(id string) (SafeText, error) { return idMention("#", id) }

// TimestampStyle is one of Discord's timestamp styles: short and long time, date, date
// and time, and relative.
type TimestampStyle string

// The timestamp styles Discord defines.
const (
	StyleShortTime     TimestampStyle = "t"
	StyleLongTime      TimestampStyle = "T"
	StyleShortDate     TimestampStyle = "d"
	StyleLongDate      TimestampStyle = "D"
	StyleShortDateTime TimestampStyle = "f"
	StyleLongDateTime  TimestampStyle = "F"
	StyleRelative      TimestampStyle = "R"
)

// maxSafeInteger is the largest integer a JavaScript number holds exactly.
const maxSafeInteger = 1<<53 - 1

// DiscordTimestamp is an instant that each reader sees in their own time zone, such as
// <t:1793745000:t>. Built only from a number, so no stored or typed text can become one:
// escaping turns the < and : of user text into literals.
func DiscordTimestamp(epochMs int64, style TimestampStyle) (SafeText, error) {
	seconds := epochMs / 1000
	if epochMs%1000 < 0 {
		seconds-- // floor, not truncate
	}
	switch style {
	case StyleShortTime, StyleLongTime, StyleShortDate, StyleLongDate,
		StyleShortDateTime, StyleLongDateTime, StyleRelative:
	default:
		return SafeText{}, newError("A timestamp needs a real instant and style")
	}
	if seconds > maxSafeInteger || seconds < -maxSafeInteger {
		return SafeText{}, newError("A timestamp needs a real instant and style")
	}
	return SafeText{"<t:" + strconv.FormatInt(seconds, 10) + ":" + string(style) + ">"}, nil
}
