package terms

import "time"

// Atlanta-local reporting windows, shared by the routers that report over one,
// so member metrics cannot drift on when a school year starts. All times are
// returned in UTC.

const dayLength = 24 * time.Hour

// Period is a reporting range for chapter and member metrics.
type Period string

const (
	Period30Days   Period = "30d"
	Period90Days   Period = "90d"
	PeriodSemester Period = "semester"
	PeriodAll      Period = "all"
)

// LeaderboardPeriod is a leaderboard range.
type LeaderboardPeriod string

const (
	LeaderboardSemester LeaderboardPeriod = "semester"
	LeaderboardYear     LeaderboardPeriod = "year"
	LeaderboardAll      LeaderboardPeriod = "all"
)

// Window is the half-open range [From, To).
type Window struct {
	From, To time.Time
}

// fallStart and springStart are the Atlanta midnights a year's semesters begin
// at. DST changes at 02:00, so a midnight is never skipped or repeated.
func fallStart(year int) time.Time {
	return time.Date(year, fallMonth, fallDay, 0, 0, 0, 0, atlanta).UTC()
}

func springStart(year int) time.Time {
	return time.Date(year, time.January, 1, 0, 0, 0, 0, atlanta).UTC()
}

// schoolYearStartYear is the calendar year of the July 25th that starts the
// school year now falls in.
func schoolYearStartYear(now time.Time) int {
	local := now.In(atlanta)
	if inFall(local) {
		return local.Year()
	}
	return local.Year() - 1
}

// SchoolYearStart is July 25th of the school year now falls in.
func SchoolYearStart(now time.Time) time.Time {
	return fallStart(schoolYearStartYear(now))
}

// PeriodSince is the start of a period. ok is false for PeriodAll, which has
// no start. PeriodSemester returns the school-year start, not the semester
// start, as the TypeScript does.
func PeriodSince(period Period, now time.Time) (since time.Time, ok bool) {
	switch period {
	case PeriodAll:
		return time.Time{}, false
	case Period30Days:
		return now.Add(-30 * dayLength).UTC(), true
	case Period90Days:
		return now.Add(-90 * dayLength).UTC(), true
	default:
		return SchoolYearStart(now), true
	}
}

// SemesterWindow is the semester now falls in: fall is July 25th to
// January 1st, spring (summer included) is January 1st to July 25th.
func SemesterWindow(now time.Time) Window {
	local := now.In(atlanta)
	if inFall(local) {
		return Window{fallStart(local.Year()), springStart(local.Year() + 1)}
	}
	return Window{springStart(local.Year()), fallStart(local.Year())}
}

// SchoolYearWindow is the school year now falls in.
func SchoolYearWindow(now time.Time) Window {
	start := schoolYearStartYear(now)
	return Window{fallStart(start), fallStart(start + 1)}
}

// LeaderboardWindow is the range a leaderboard counts. ok is false for
// LeaderboardAll: no bounds, every event ever.
func LeaderboardWindow(period LeaderboardPeriod, now time.Time) (w Window, ok bool) {
	switch period {
	case LeaderboardAll:
		return Window{}, false
	case LeaderboardSemester:
		return SemesterWindow(now), true
	default:
		return SchoolYearWindow(now), true
	}
}
