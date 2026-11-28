// ports: tests/api/leaderboard-periods.test.ts describe("semester and school-year windows")
package terms

import (
	"testing"
	"time"
)

// iso renders a window the way the TypeScript test did, in UTC with
// milliseconds.
func iso(w Window) [2]string {
	const layout = "2006-01-02T15:04:05.000Z"
	return [2]string{w.From.UTC().Format(layout), w.To.UTC().Format(layout)}
}

func TestSemesterAndSchoolYearWindows(t *testing.T) {
	t.Parallel()

	t.Run("holds fall from August 1st to January 1st, Atlanta time", func(t *testing.T) {
		t.Parallel()
		// Midnight Aug 1 is UTC-4 (EDT); midnight Jan 1 is UTC-5 (EST).
		want := [2]string{"2026-08-01T04:00:00.000Z", "2027-01-01T05:00:00.000Z"}
		for _, now := range []string{
			"2026-11-23T12:00:00Z",
			"2026-08-01T04:00:00Z",
			// 23:59 on December 31st in Atlanta is already January 1st in UTC.
			"2027-01-01T04:59:00Z",
		} {
			if got := iso(SemesterWindow(at(t, now))); got != want {
				t.Errorf("SemesterWindow(%s) = %v, want %v", now, got, want)
			}
		}
	})

	t.Run("starts spring at the first Atlanta midnight of January, summer included", func(t *testing.T) {
		t.Parallel()
		want := [2]string{"2027-01-01T05:00:00.000Z", "2027-08-01T04:00:00.000Z"}
		for _, now := range []string{
			"2027-01-01T05:00:00Z",
			"2027-06-15T12:00:00Z",
			// 23:59 on July 31st in Atlanta is still spring.
			"2027-08-01T03:59:00Z",
		} {
			if got := iso(SemesterWindow(at(t, now))); got != want {
				t.Errorf("SemesterWindow(%s) = %v, want %v", now, got, want)
			}
		}
	})

	t.Run("holds a school year from August 1st to the next August 1st", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			now  string
			want [2]string
		}{
			{"2026-08-01T04:00:00Z", [2]string{"2026-08-01T04:00:00.000Z", "2027-08-01T04:00:00.000Z"}},
			{"2027-03-01T12:00:00Z", [2]string{"2026-08-01T04:00:00.000Z", "2027-08-01T04:00:00.000Z"}},
			{"2027-08-01T03:59:00Z", [2]string{"2026-08-01T04:00:00.000Z", "2027-08-01T04:00:00.000Z"}},
			{"2027-08-01T04:00:00Z", [2]string{"2027-08-01T04:00:00.000Z", "2028-08-01T04:00:00.000Z"}},
		} {
			if got := iso(SchoolYearWindow(at(t, c.now))); got != c.want {
				t.Errorf("SchoolYearWindow(%s) = %v, want %v", c.now, got, c.want)
			}
		}
	})

	t.Run("has no bounds for all time", func(t *testing.T) {
		t.Parallel()
		now := at(t, "2026-11-23T12:00:00Z")
		if _, ok := LeaderboardWindow(LeaderboardAll, now); ok {
			t.Error("LeaderboardWindow(all) has bounds, want none")
		}
		if got, ok := LeaderboardWindow(LeaderboardSemester, now); !ok || iso(got) != iso(SemesterWindow(now)) {
			t.Errorf("LeaderboardWindow(semester) = %v, %v, want the semester window", iso(got), ok)
		}
		if got, ok := LeaderboardWindow(LeaderboardYear, now); !ok || iso(got) != iso(SchoolYearWindow(now)) {
			t.Errorf("LeaderboardWindow(year) = %v, %v, want the school-year window", iso(got), ok)
		}
	})

	t.Run("names the semester before one", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct{ id, want string }{
			{"spring-2027", "fall-2026"},
			{"fall-2027", "spring-2027"},
		} {
			if got := PreviousSemester(c.id); got != c.want {
				t.Errorf("PreviousSemester(%q) = %q, want %q", c.id, got, c.want)
			}
		}
	})
}

func TestPeriodSince(t *testing.T) {
	t.Parallel()
	now := at(t, "2026-11-23T12:00:00Z")
	for _, c := range []struct {
		period Period
		want   string
		ok     bool
	}{
		{Period30Days, "2026-10-24T12:00:00Z", true},
		{Period90Days, "2026-08-25T12:00:00Z", true},
		// The school-year start, not the semester start.
		{PeriodSemester, "2026-08-01T04:00:00Z", true},
		{PeriodAll, "", false},
	} {
		t.Run(string(c.period), func(t *testing.T) {
			t.Parallel()
			got, ok := PeriodSince(c.period, now)
			if ok != c.ok {
				t.Fatalf("PeriodSince(%s) ok = %v, want %v", c.period, ok, c.ok)
			}
			if !ok {
				return
			}
			if want := at(t, c.want); !got.Equal(want) || got.Location() != time.UTC {
				t.Errorf("PeriodSince(%s) = %v, want %v in UTC", c.period, got, want)
			}
		})
	}

	t.Run("semester in the spring is still the school-year start", func(t *testing.T) {
		t.Parallel()
		got, ok := PeriodSince(PeriodSemester, at(t, "2027-03-01T12:00:00Z"))
		if want := at(t, "2026-08-01T04:00:00Z"); !ok || !got.Equal(want) {
			t.Errorf("PeriodSince(semester) = %v, %v, want %v", got, ok, want)
		}
	})
}

// US clocks change on 2026-03-08 (07:00Z) and 2026-11-01 (06:00Z). The window
// edges are Aug 1 and Jan 1, which the change never touches, so the same edges
// come back whichever side of it now sits on.
func TestWindowsAcrossDST(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		now      string
		semester [2]string
		year     [2]string
	}{
		{
			"just before spring forward", "2026-03-08T06:59:00Z",
			[2]string{"2026-01-01T05:00:00.000Z", "2026-08-01T04:00:00.000Z"},
			[2]string{"2025-08-01T04:00:00.000Z", "2026-08-01T04:00:00.000Z"},
		},
		{
			"just after spring forward", "2026-03-08T07:01:00Z",
			[2]string{"2026-01-01T05:00:00.000Z", "2026-08-01T04:00:00.000Z"},
			[2]string{"2025-08-01T04:00:00.000Z", "2026-08-01T04:00:00.000Z"},
		},
		{
			"just before fall back", "2026-11-01T05:59:00Z",
			[2]string{"2026-08-01T04:00:00.000Z", "2027-01-01T05:00:00.000Z"},
			[2]string{"2026-08-01T04:00:00.000Z", "2027-08-01T04:00:00.000Z"},
		},
		{
			"just after fall back", "2026-11-01T06:01:00Z",
			[2]string{"2026-08-01T04:00:00.000Z", "2027-01-01T05:00:00.000Z"},
			[2]string{"2026-08-01T04:00:00.000Z", "2027-08-01T04:00:00.000Z"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			now := at(t, c.now)
			if got := iso(SemesterWindow(now)); got != c.semester {
				t.Errorf("SemesterWindow(%s) = %v, want %v", c.now, got, c.semester)
			}
			if got := iso(SchoolYearWindow(now)); got != c.year {
				t.Errorf("SchoolYearWindow(%s) = %v, want %v", c.now, got, c.year)
			}
		})
	}
}
