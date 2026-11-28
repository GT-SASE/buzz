// ports: tests/api/committee.test.ts describe("nextSemester")
package terms

import (
	"testing"
	"time"
)

// at parses an RFC3339 instant for a table row.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	got, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestNextSemester(t *testing.T) {
	t.Parallel()
	t.Run("alternates fall and spring, rolling the year after fall", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct{ id, want string }{
			{"fall-2026", "spring-2027"},
			{"spring-2027", "fall-2027"},
		} {
			if got := NextSemester(c.id); got != c.want {
				t.Errorf("NextSemester(%q) = %q, want %q", c.id, got, c.want)
			}
		}
	})
}

// The Atlanta midnights are 04:00Z on August 1st (EDT) and 05:00Z on January
// 1st (EST).
func TestSemester(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		now  string
		want string
	}{
		{"minute before August 1st", "2026-08-01T03:59:00Z", "spring-2026"},
		{"August 1st midnight", "2026-08-01T04:00:00Z", "fall-2026"},
		{"minute after August 1st", "2026-08-01T04:01:00Z", "fall-2026"},
		{"mid fall", "2026-11-23T12:00:00Z", "fall-2026"},
		{"minute before January 1st", "2027-01-01T04:59:00Z", "fall-2026"},
		{"January 1st midnight", "2027-01-01T05:00:00Z", "spring-2027"},
		{"minute after January 1st", "2027-01-01T05:01:00Z", "spring-2027"},
		{"summer is spring", "2027-06-15T12:00:00Z", "spring-2027"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := Semester(at(t, c.now)); got != c.want {
				t.Errorf("Semester(%s) = %q, want %q", c.now, got, c.want)
			}
		})
	}

	t.Run("ignores the zone the instant is expressed in", func(t *testing.T) {
		t.Parallel()
		// 03:59Z is already August 1st in UTC+14, still July 31st in Atlanta.
		ahead := time.FixedZone("UTC+14", 14*60*60)
		if got := Semester(at(t, "2026-08-01T03:59:00Z").In(ahead)); got != "spring-2026" {
			t.Errorf("Semester = %q, want spring-2026", got)
		}
	})
}

func TestSchoolYear(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		now  string
		want string
	}{
		{"minute before August 1st", "2026-08-01T03:59:00Z", "2025-2026"},
		{"August 1st midnight", "2026-08-01T04:00:00Z", "2026-2027"},
		{"January of the same year", "2027-01-01T05:00:00Z", "2026-2027"},
		{"minute before the next August 1st", "2027-08-01T03:59:00Z", "2026-2027"},
		{"the next August 1st", "2027-08-01T04:00:00Z", "2027-2028"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := SchoolYear(at(t, c.now)); got != c.want {
				t.Errorf("SchoolYear(%s) = %q, want %q", c.now, got, c.want)
			}
		})
	}
}

func TestSchoolYearOfSemester(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ id, want string }{
		{"fall-2026", "2026-2027"},
		{"spring-2027", "2026-2027"},
	} {
		if got := SchoolYearOfSemester(c.id); got != c.want {
			t.Errorf("SchoolYearOfSemester(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}

func TestSemesterLabel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ id, want string }{
		{"fall-2026", "Fall 2026"},
		{"spring-2027", "Spring 2027"},
	} {
		if got := SemesterLabel(c.id); got != c.want {
			t.Errorf("SemesterLabel(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}

func TestPatterns(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		input string
		year  bool
		sem   bool
	}{
		{"school year", "2026-2027", true, false},
		{"fall", "fall-2026", false, true},
		{"spring", "spring-2027", false, true},
		{"two digit year", "fall-26", false, false},
		{"unknown term", "summer-2026", false, false},
		{"trailing newline", "fall-2026\n", false, false},
		{"empty", "", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := SchoolYearPattern.MatchString(c.input); got != c.year {
				t.Errorf("SchoolYearPattern(%q) = %v, want %v", c.input, got, c.year)
			}
			if got := SemesterPattern.MatchString(c.input); got != c.sem {
				t.Errorf("SemesterPattern(%q) = %v, want %v", c.input, got, c.sem)
			}
		})
	}
}
