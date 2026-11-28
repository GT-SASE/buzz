// ports: tests/web/codebase-cases.test.ts describe("asInt") and describe("asDate")
package aggregates

import (
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func numeric(n int64, exp int32) pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(n), Exp: exp, Valid: true}
}

func TestAsInt(t *testing.T) {
	t.Parallel()

	t.Run("reads numeric strings the driver returns", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			in   any
			want int
		}{
			{"30", 30},
			{"-5", -5},
			{" 12 ", 12},
			{int(7), 7},
			{int32(-8), -8},
			{int64(math.MaxInt32) + 1, math.MaxInt32 + 1},
			{pgtype.Int8{Int64: 42, Valid: true}, 42},
			{numeric(30, 0), 30},
			// sum() over a numeric column keeps its scale: 30.00.
			{numeric(3000, -2), 30},
			{numeric(5, 2), 500},
		} {
			got, err := AsInt(c.in)
			if err != nil || got != c.want {
				t.Errorf("AsInt(%#v) = %d, %v, want %d", c.in, got, err, c.want)
			}
		}
	})

	t.Run("reads null, undefined and blank as zero", func(t *testing.T) {
		t.Parallel()
		for _, in := range []any{nil, "  ", "", pgtype.Int8{}, pgtype.Numeric{}} {
			got, err := AsInt(in)
			if err != nil || got != 0 {
				t.Errorf("AsInt(%#v) = %d, %v, want 0", in, got, err)
			}
		}
	})

	t.Run("does not hide text that is not a number", func(t *testing.T) {
		t.Parallel()
		for _, in := range []any{
			"nope",
			// Points and counts are integers: the TypeScript read 3.14 as 3.14.
			"3.14",
			numeric(314, -2),
			pgtype.Numeric{NaN: true, Valid: true},
			1.5,
			true,
		} {
			if got, err := AsInt(in); err == nil {
				t.Errorf("AsInt(%#v) = %d, want an error", in, got)
			}
		}
	})
}

func TestAsDate(t *testing.T) {
	t.Parallel()

	t.Run("passes a Date and an ISO string through", func(t *testing.T) {
		t.Parallel()
		const iso = "2026-08-28T22:00:00.000Z"
		want, err := time.Parse(time.RFC3339, iso)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range []any{
			want,
			iso,
			"  " + iso + "  ",
			pgtype.Timestamptz{Time: want, Valid: true},
		} {
			got, ok := AsDate(in)
			if !ok || !got.Equal(want) {
				t.Errorf("AsDate(%#v) = %v, %v, want %v", in, got, ok, want)
			}
		}
	})

	t.Run("returns null for missing or unparseable values", func(t *testing.T) {
		t.Parallel()
		for _, in := range []any{
			nil,
			"",
			"   ",
			"not a date",
			time.Time{},
			pgtype.Timestamptz{},
			pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true},
			// min() over timestamptz hands back the modifier itself for infinity.
			pgtype.Infinity,
			30,
		} {
			if got, ok := AsDate(in); ok {
				t.Errorf("AsDate(%#v) = %v, true, want false", in, got)
			}
		}
	})
}
