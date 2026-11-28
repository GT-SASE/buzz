// Package aggregates normalises the values pgx hands back from sum, count, min
// and max columns. The aggregate expressions themselves stay in SQL; this
// ports only asInt and asDate from packages/api/src/aggregates.ts.
package aggregates

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// AsInt reads a count or points total. NULL, a blank string and an invalid
// pgtype value are 0. Points and counts are integers, so text that is not an
// integer and a numeric with a fractional part are errors where the TypeScript
// returned NaN or a fraction.
func AsInt(v any) (int, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case int:
		return x, nil
	case int32:
		return int(x), nil
	case int64:
		return int(x), nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("aggregates: %q is not an integer", x)
		}
		return n, nil
	case pgtype.Int8:
		if !x.Valid {
			return 0, nil
		}
		return int(x.Int64), nil
	case pgtype.Numeric:
		// An invalid Numeric yields an invalid Int8 holding 0.
		n, err := x.Int64Value()
		if err != nil {
			return 0, fmt.Errorf("aggregates: numeric is not an integer: %w", err)
		}
		return int(n.Int64), nil
	default:
		return 0, fmt.Errorf("aggregates: cannot read %T as an integer", v)
	}
}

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
