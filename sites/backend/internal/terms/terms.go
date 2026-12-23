// Package terms is the chapter calendar, Atlanta time. A school year runs
// from July 25th to the next July 25th and holds two semesters: fall (July 25th
// to December) and spring (January to July 24th). Summer counts as spring so
// there is never a gap with no current term. It ports packages/api/src/terms.ts
// and periods.ts.
package terms

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	// The binary must not depend on the host's zoneinfo: Windows and distroless
	// images have none.
	_ "time/tzdata"
)

// atlanta is the zone every window is cut in. With tzdata embedded the load
// cannot fail, so a failure is a build problem and stops the process at init.
var atlanta = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// Atlanta is the chapter's time zone, for a package that writes a time in it.
func Atlanta() *time.Location { return atlanta }

var (
	// SchoolYearPattern matches ids such as 2026-2027.
	SchoolYearPattern = regexp.MustCompile(`^\d{4}-\d{4}$`)
	// SemesterPattern matches ids such as fall-2026 and spring-2027.
	SemesterPattern = regexp.MustCompile(`^(fall|spring)-\d{4}$`)
)

// fallMonth and fallDay are the day fall, and the school year with it, begins.
// sites/web/src/lib/terms.ts holds the same day.
const (
	fallMonth = time.July
	fallDay   = 25
)

// inFall reports whether an Atlanta time is on or after its year's first day of
// fall.
func inFall(local time.Time) bool {
	return local.Month() > fallMonth || (local.Month() == fallMonth && local.Day() >= fallDay)
}

// SchoolYear is "2026-2027". It rolls over on July 25th.
func SchoolYear(now time.Time) string {
	start := schoolYearStartYear(now)
	return fmt.Sprintf("%d-%d", start, start+1)
}

// Semester is "fall-2026" or "spring-2027". It rolls over on July 25th and
// January 1st.
func Semester(now time.Time) string {
	local := now.In(atlanta)
	if inFall(local) {
		return fmt.Sprintf("fall-%d", local.Year())
	}
	return fmt.Sprintf("spring-%d", local.Year())
}

// NextSemester maps fall-2026 to spring-2027 and spring-2027 to fall-2027.
// Ids are expected to match SemesterPattern; a malformed year reads as 0.
func NextSemester(id string) string {
	term, year := split(id)
	if term == "fall" {
		return fmt.Sprintf("spring-%d", year+1)
	}
	return fmt.Sprintf("fall-%d", year)
}

// PreviousSemester maps spring-2027 to fall-2026 and fall-2027 to spring-2027.
func PreviousSemester(id string) string {
	term, year := split(id)
	if term == "fall" {
		return fmt.Sprintf("spring-%d", year)
	}
	return fmt.Sprintf("fall-%d", year-1)
}

// SchoolYearOfSemester is the school year a semester id belongs to.
func SchoolYearOfSemester(id string) string {
	term, year := split(id)
	if term == "fall" {
		return fmt.Sprintf("%d-%d", year, year+1)
	}
	return fmt.Sprintf("%d-%d", year-1, year)
}

// SemesterLabel is "Fall 2026".
func SemesterLabel(id string) string {
	term, year, _ := strings.Cut(id, "-")
	if term == "fall" {
		return "Fall " + year
	}
	return "Spring " + year
}

// split reads "fall-2026" as ("fall", 2026).
func split(id string) (string, int) {
	term, yearText, _ := strings.Cut(id, "-")
	year, err := strconv.Atoi(yearText)
	if err != nil {
		year = 0
	}
	return term, year
}
