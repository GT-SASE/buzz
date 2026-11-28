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

// monthStart is midnight on the first of a month in Atlanta. DST changes at
// 02:00, so that midnight is never skipped or repeated.
func monthStart(year int, month time.Month) time.Time {
	return time.Date(year, month, 1, 0, 0, 0, 0, atlanta).UTC()
}

// schoolYearStartYear is the calendar year of the August 1st that starts the
// school year now falls in.
func schoolYearStartYear(now time.Time) int {
	local := now.In(atlanta)
	if local.Month() >= time.August {
		return local.Year()
	}
	return local.Year() - 1
}

// SchoolYearStart is August 1st of the school year now falls in.
func SchoolYearStart(now time.Time) time.Time {
	return monthStart(schoolYearStartYear(now), time.August)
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

// SemesterWindow is the semester now falls in: fall is August 1st to
// January 1st, spring (summer included) is January 1st to August 1st.
func SemesterWindow(now time.Time) Window {
	local := now.In(atlanta)
	if local.Month() >= time.August {
		return Window{monthStart(local.Year(), time.August), monthStart(local.Year()+1, time.January)}
	}
	return Window{monthStart(local.Year(), time.January), monthStart(local.Year(), time.August)}
}

// SchoolYearWindow is the school year now falls in.
func SchoolYearWindow(now time.Time) Window {
	start := schoolYearStartYear(now)
	return Window{monthStart(start, time.August), monthStart(start+1, time.August)}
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
