// Package aggregates normalises the values pgx hands back from sum, count, min
// and max columns. The aggregate expressions themselves stay in SQL; this
// ports only asDate from packages/api/src/aggregates.ts.
package aggregates

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// AsDate reads a min or max timestamp. ok is false for NULL, blank, an
// unparseable string, and a zero or invalid time.
func AsDate(v any) (t time.Time, ok bool) {
	switch x := v.(type) {
	case time.Time:
		t = x
	case pgtype.Timestamptz:
		if x.Valid && x.InfinityModifier == pgtype.Finite {
			t = x.Time
		}
	case string:
		// A failed parse returns the zero time, which is rejected below.
		t, _ = time.Parse(time.RFC3339, strings.TrimSpace(x))
	}
	return t, !t.IsZero()
}
