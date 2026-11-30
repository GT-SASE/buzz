package handlers

import (
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
)

// Small helpers for text that comes from Discord. Text written in the source goes
// through lit, which takes a constant and not a variable.
var (
	lit  = safetext.Lit
	join = safetext.Safe
)

// escapedName is a role or channel name, which anyone who can edit it controls. A name
// with nothing visible left once cleaned is shown as a placeholder instead of failing
// the reply.
func escapedName(raw string, maxLength int) safetext.SafeText {
	text, err := safetext.TruncateUserText(raw, maxLength)
	if err != nil {
		return lit("(no visible name)")
	}
	return text
}

// commaList joins items with ", ", and says false for none.
func commaList(items []safetext.SafeText) (safetext.SafeText, bool) {
	return joinWith(items, lit(", "))
}

// lines joins items one to a line, and says false for none.
func lines(items []safetext.SafeText) (safetext.SafeText, bool) {
	return joinWith(items, lit("\n"))
}

func joinWith(items []safetext.SafeText, separator safetext.SafeText) (safetext.SafeText, bool) {
	if len(items) == 0 {
		return safetext.SafeText{}, false
	}
	list := items[0]
	for _, item := range items[1:] {
		list = join(list, separator, item)
	}
	return list, true
}

// linesOr is lines, or fallback for none.
func linesOr(items []safetext.SafeText, fallback safetext.SafeText) safetext.SafeText {
	if list, ok := lines(items); ok {
		return list
	}
	return fallback
}

// renderer builds text from IDs and numbers, which can fail only for a malformed ID.
// The first failure is kept in err, so a run of calls needs one check.
type renderer struct{ err error }

func (r *renderer) note(text safetext.SafeText, err error) safetext.SafeText {
	if err != nil && r.err == nil {
		r.err = err
	}
	return text
}

func (r *renderer) userMention(id string) safetext.SafeText {
	return r.note(safetext.UserMention(id))
}

func (r *renderer) roleMention(id string) safetext.SafeText {
	return r.note(safetext.RoleMention(id))
}

func (r *renderer) channelMention(id string) safetext.SafeText {
	return r.note(safetext.ChannelMention(id))
}

func (r *renderer) timestamp(epochMs int64, style safetext.TimestampStyle) safetext.SafeText {
	return r.note(safetext.DiscordTimestamp(epochMs, style))
}

// escape renders text that is not source text, such as a number or a date.
func (r *renderer) escape(raw string) safetext.SafeText {
	return r.note(safetext.EscapeUserText(raw, 0))
}
