// ports: tests/web/codebase-cases.test.ts describe("asDate")
package aggregates

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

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
