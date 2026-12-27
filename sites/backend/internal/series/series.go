// Package series is the date arithmetic of recurring events, a port of
// packages/api/src/series.ts. A series is a set of real event rows created
// together, so this is all there is to it. "Same time each week" means the same
// wall-clock time in Atlanta, not a fixed 7 x 24 hours: an 8 pm meeting stays at
// 8 pm across the clocks changing.
//
// The results are the TypeScript's to the second, but for ShiftLike keeping a
// time of day the edit left alone. Every date it derives goes
// through a wall-clock reading that has no milliseconds, so a derived date has
// none either, and a time that does not exist (the hour the clocks skip) or
// exists twice lands where its two passes settle. series_test.go holds a table
// of what the TypeScript returned.
package series

import (
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// MaxOccurrences is the most occurrences one series may create.
const MaxOccurrences = 26

// Cadence is how often a series repeats.
type Cadence string

const (
	Weekly   Cadence = "weekly"
	Biweekly Cadence = "biweekly"
)

// days is the step between two occurrences.
func (c Cadence) days() int {
	if c == Weekly {
		return 7
	}
	return 14
}

const dayMS = int64(24 * time.Hour / time.Millisecond)

// Local is a reading of the Atlanta clock, to the second.
type Local struct{ Year, Month, Day, Hour, Minute, Second int }

// ToLocal is what the Atlanta clock reads at t.
func ToLocal(t time.Time) Local {
	l := t.In(terms.Atlanta())
	return Local{l.Year(), int(l.Month()), l.Day(), l.Hour(), l.Minute(), l.Second()}
}

// asUTC is a wall-clock reading as if it were UTC, in epoch milliseconds. It is
// used only to take differences.
func (l Local) asUTC() int64 {
	return time.Date(l.Year, time.Month(l.Month), l.Day, l.Hour, l.Minute, l.Second, 0, time.UTC).UnixMilli()
}

// fromLocal is the instant at which Atlanta's clock reads l.
func fromLocal(l Local) time.Time {
	wanted := l.asUTC()
	guess := wanted
	// Two passes settle the offset even when the guess lands across a change.
	for range 2 {
		guess += wanted - ToLocal(time.UnixMilli(guess)).asUTC()
	}
	return time.UnixMilli(guess).UTC()
}

// AddLocalDays is t moved by whole calendar days, wall-clock time kept.
func AddLocalDays(t time.Time, days int) time.Time {
	l := ToLocal(t)
	moved := time.UnixMilli(l.asUTC() + int64(days)*dayMS).UTC()
	return fromLocal(Local{moved.Year(), int(moved.Month()), moved.Day(), l.Hour, l.Minute, l.Second})
}

// Limit says where a series ends: after Count occurrences, or with the last one
// that starts at or before Until. Set one of them.
type Limit struct {
	Count int
	Until time.Time
}

// Starts are the start times of a series: Count occurrences, or as many as fit up
// to and including Until, never more than MaxOccurrences and always at least the
// first. The first is first itself, to the millisecond.
func Starts(first time.Time, c Cadence, limit Limit) []time.Time {
	var starts []time.Time
	for i := range MaxOccurrences {
		start := first
		if i > 0 {
			start = AddLocalDays(first, i*c.days())
		}
		if limit.Until.IsZero() {
			if i >= limit.Count {
				break
			}
		} else if i > 0 && start.UnixMilli() > limit.Until.UnixMilli() {
			break
		}
		starts = append(starts, start)
	}
	return starts
}

// ShiftLike applies the edit that turned before into after to another
// occurrence: the same shift in calendar days, and the new time of day if it
// changed. The TypeScript wrote the new time of day even when it had not.
func ShiftLike(target, before, after time.Time) time.Time {
	a, b := ToLocal(before), ToLocal(after)
	midnight := func(l Local) int64 { return Local{l.Year, l.Month, l.Day, 0, 0, 0}.asUTC() }
	// Both are UTC midnights, so the difference is whole days.
	dayShift := int((midnight(b) - midnight(a)) / dayMS)
	l := ToLocal(AddLocalDays(target, dayShift))
	if !sameTimeOfDay(a, b) {
		l.Hour, l.Minute, l.Second = b.Hour, b.Minute, b.Second
	}
	return fromLocal(l)
}

func sameTimeOfDay(a, b Local) bool {
	return a.Hour == b.Hour && a.Minute == b.Minute && a.Second == b.Second
}

// ShiftResent is ShiftLike for a later occurrence when the edited one already
// starts at sent, so only opened, where the form was opened, says what changed.
// That is either an old form or the same save sent again, so the occurrence
// changes day only if it is still on the weekday the edit moves away from.
func ShiftResent(target, opened, sent time.Time) time.Time {
	weekday := func(t time.Time) time.Weekday { return t.In(terms.Atlanta()).Weekday() }
	if weekday(opened) != weekday(sent) && weekday(target) == weekday(opened) {
		return ShiftLike(target, opened, sent)
	}
	b := ToLocal(sent)
	if sameTimeOfDay(ToLocal(opened), b) {
		return target
	}
	l := ToLocal(target)
	l.Hour, l.Minute, l.Second = b.Hour, b.Minute, b.Second
	return fromLocal(l)
}
