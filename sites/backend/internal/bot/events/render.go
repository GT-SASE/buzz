// Package events is how the bot shows and reads an event: what a name and a date may be,
// how its steps read as a checklist with their buttons, and the overview that carries
// them in the event's post. Everything here is pure: it takes rows the database layer
// returned and gives text and buttons, never sending either. Nothing here pings anyone:
// owners are shown by mention, and who is notified is decided by the message that
// carries the text.
//
// Port of src/events/input.ts, src/events/steps.ts and the rendering half of
// src/events/overview.ts.
package events

import (
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
)

// Small helpers for text that comes from Discord. Text written in the source goes
// through lit, which takes a constant and not a variable.
var (
	lit      = safetext.Lit
	plainLit = safetext.PlainLit
	join     = safetext.Safe
)

// escapedName is a name or description which anyone who can edit it controls. One with
// nothing visible left once cleaned is shown as a placeholder instead of failing the
// reply.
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

// renderer builds text from IDs and numbers, which can fail only for a malformed ID. The
// first failure is kept in err, so a run of calls needs one check.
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

// escape renders text that is not source text, such as a number or a date.
func (r *renderer) escape(raw string) safetext.SafeText {
	return r.note(safetext.EscapeUserText(raw, 0))
}
