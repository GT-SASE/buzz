// ports: tests/api/series.test.ts. The vectors are what the TypeScript returns,
// see tests/api/series-vectors.test.ts, which holds the same table.
package series

import (
	"slices"
	"testing"
	"time"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func isos(ts []time.Time) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = iso(t)
	}
	return out
}

func hours(ts []time.Time) []int {
	out := make([]int, len(ts))
	for i, t := range ts {
		out[i] = ToLocal(t).Hour
	}
	return out
}

// 7 pm Atlanta on Wed 28 Oct 2026, a few days before the clocks go back.
const firstEvening = "2026-10-28T23:00:00.000Z"

func TestRepeatsWeeklyAtTheSameWallClockTimeAcrossAClockChange(t *testing.T) {
	first := at(t, firstEvening)
	if h := ToLocal(first).Hour; h != 19 {
		t.Fatalf("the first start is at %d on the Atlanta clock, want 19", h)
	}
	starts := Starts(first, Weekly, Limit{Count: 4})
	if len(starts) != 4 || !starts[0].Equal(first) {
		t.Fatalf("starts = %v", isos(starts))
	}
	// 4 Nov is after DST ended on 1 Nov: 7 pm is now 00:00 UTC the next day.
	if got := iso(starts[1]); got != "2026-11-05T00:00:00.000Z" {
		t.Errorf("second start = %s", got)
	}
	if got := hours(starts); !slices.Equal(got, []int{19, 19, 19, 19}) {
		t.Errorf("hours = %v, want 19 each time", got)
	}
	// Never a fixed 7 x 24 hours.
	if got, want := starts[1].Sub(starts[0]), 7*24*time.Hour+time.Hour; got != want {
		t.Errorf("gap = %v, want %v", got, want)
	}
}

func TestRepeatsEveryTwoWeeks(t *testing.T) {
	starts := Starts(at(t, firstEvening), Biweekly, Limit{Count: 3})
	var days []int
	for _, s := range starts {
		days = append(days, ToLocal(s).Day)
	}
	if !slices.Equal(days, []int{28, 11, 25}) || !slices.Equal(hours(starts), []int{19, 19, 19}) {
		t.Errorf("days %v, hours %v", days, hours(starts))
	}
}

func TestStopsAtAnEndDateCountingItAsInclusive(t *testing.T) {
	first := at(t, firstEvening)
	// 28 Oct, 4 Nov, 11 Nov, 18 Nov (7 pm Atlanta is 00:00Z the next day).
	if n := len(Starts(first, Weekly, Limit{Until: at(t, "2026-11-18T23:00:00.000Z")})); n != 3 {
		t.Errorf("until 18 Nov 23:00Z: %d occurrences, want 3", n)
	}
	if n := len(Starts(first, Weekly, Limit{Until: at(t, "2026-11-19T01:00:00.000Z")})); n != 4 {
		t.Errorf("until 19 Nov 01:00Z: %d occurrences, want 4", n)
	}
}

func TestIsBoundedHoweverFarTheEndDateIs(t *testing.T) {
	first := at(t, firstEvening)
	if n := len(Starts(first, Weekly, Limit{Until: at(t, "2036-01-01T00:00:00.000Z")})); n != MaxOccurrences {
		t.Errorf("a far end date made %d occurrences, want %d", n, MaxOccurrences)
	}
	if n := len(Starts(first, Weekly, Limit{Count: 500})); n != MaxOccurrences {
		t.Errorf("a count of 500 made %d occurrences, want %d", n, MaxOccurrences)
	}
}

func TestKeepsALateNightStartOnItsOwnCalendarDay(t *testing.T) {
	late := at(t, "2026-11-04T04:30:00.000Z") // 11:30 pm Atlanta
	if d := ToLocal(late).Day; d != 3 {
		t.Fatalf("day = %d, want 3", d)
	}
	if got := ToLocal(AddLocalDays(late, 7)); got.Day != 10 || got.Hour != 23 || got.Minute != 30 {
		t.Errorf("a week later reads %+v, want the 10th at 23:30", got)
	}
}

func TestShiftsALaterOccurrenceByTheSameDaysAndTimeOfDayAsTheEdit(t *testing.T) {
	before := at(t, "2026-10-28T23:00:00.000Z") // Wed 7 pm
	after := at(t, "2026-10-29T22:30:00.000Z")  // Thu 6:30 pm
	target := at(t, "2026-11-12T00:00:00.000Z") // Wed 11 Nov 7 pm
	got := ToLocal(ShiftLike(target, before, after))
	if got.Month != 11 || got.Day != 12 || got.Hour != 18 || got.Minute != 30 {
		t.Errorf("shifted reads %+v, want 12 Nov at 18:30", got)
	}
}

// A start the clocks skip or repeat, the millisecond the first start keeps, the
// year's end and a month's end: each as the TypeScript answers.
func TestStartsAreTheTypeScripts(t *testing.T) {
	for _, c := range []struct {
		first   string
		cadence Cadence
		count   int
		until   string
		want    []string
	}{
		{firstEvening, Weekly, 4, "", []string{"2026-10-28T23:00:00.000Z", "2026-11-05T00:00:00.000Z", "2026-11-12T00:00:00.000Z", "2026-11-19T00:00:00.000Z"}},
		{firstEvening, Biweekly, 3, "", []string{"2026-10-28T23:00:00.000Z", "2026-11-12T00:00:00.000Z", "2026-11-26T00:00:00.000Z"}},
		// 7:30 pm EST, the clocks go forward on 14 Mar 2027.
		{"2027-03-04T00:30:00.000Z", Weekly, 4, "", []string{"2027-03-04T00:30:00.000Z", "2027-03-11T00:30:00.000Z", "2027-03-17T23:30:00.000Z", "2027-03-24T23:30:00.000Z"}},
		// 2:30 am on 14 Mar 2027 does not exist.
		{"2027-03-07T07:30:00.000Z", Weekly, 3, "", []string{"2027-03-07T07:30:00.000Z", "2027-03-14T06:30:00.000Z", "2027-03-21T06:30:00.000Z"}},
		// 1:30 am on 1 Nov 2026 happens twice.
		{"2026-10-25T05:30:00.000Z", Weekly, 3, "", []string{"2026-10-25T05:30:00.000Z", "2026-11-01T05:30:00.000Z", "2026-11-08T06:30:00.000Z"}},
		// The first keeps its millisecond; a derived start has none.
		{"2026-11-29T18:00:00.456Z", Weekly, 3, "", []string{"2026-11-29T18:00:00.456Z", "2026-12-06T18:00:00.000Z", "2026-12-13T18:00:00.000Z"}},
		{"2026-12-24T01:00:00.000Z", Weekly, 3, "", []string{"2026-12-24T01:00:00.000Z", "2026-12-31T01:00:00.000Z", "2027-01-07T01:00:00.000Z"}},
		{firstEvening, Weekly, 0, "2026-11-18T23:00:00.000Z", []string{"2026-10-28T23:00:00.000Z", "2026-11-05T00:00:00.000Z", "2026-11-12T00:00:00.000Z"}},
		{firstEvening, Weekly, 0, "2026-11-19T01:00:00.000Z", []string{"2026-10-28T23:00:00.000Z", "2026-11-05T00:00:00.000Z", "2026-11-12T00:00:00.000Z", "2026-11-19T00:00:00.000Z"}},
		{"2026-11-04T04:30:00.000Z", Biweekly, 3, "", []string{"2026-11-04T04:30:00.000Z", "2026-11-18T04:30:00.000Z", "2026-12-02T04:30:00.000Z"}},
	} {
		limit := Limit{Count: c.count}
		if c.until != "" {
			limit = Limit{Until: at(t, c.until)}
		}
		if got := isos(Starts(at(t, c.first), c.cadence, limit)); !slices.Equal(got, c.want) {
			t.Errorf("Starts(%s, %s, %+v) = %v, want %v", c.first, c.cadence, c, got, c.want)
		}
	}
}

func TestAddLocalDaysIsTheTypeScripts(t *testing.T) {
	for _, c := range []struct {
		from string
		days int
		want string
	}{
		{"2026-11-04T04:30:00.000Z", 7, "2026-11-11T04:30:00.000Z"},
		{"2026-11-04T04:30:00.000Z", -7, "2026-10-28T03:30:00.000Z"},
		{"2027-03-07T07:30:00.000Z", 7, "2027-03-14T06:30:00.000Z"},
		{"2026-10-25T05:30:00.000Z", 7, "2026-11-01T05:30:00.000Z"},
		{"2026-12-31T04:59:59.999Z", 1, "2027-01-01T04:59:59.000Z"},
	} {
		if got := iso(AddLocalDays(at(t, c.from), c.days)); got != c.want {
			t.Errorf("AddLocalDays(%s, %d) = %s, want %s", c.from, c.days, got, c.want)
		}
	}
}

func TestShiftLikeIsTheTypeScripts(t *testing.T) {
	for _, c := range []struct{ target, before, after, want string }{
		{"2026-11-12T00:00:00.000Z", "2026-10-28T23:00:00.000Z", "2026-10-29T22:30:00.000Z", "2026-11-12T23:30:00.000Z"},
		{"2027-03-14T11:00:00.000Z", "2027-03-07T12:00:00.000Z", "2027-03-07T07:30:00.000Z", "2027-03-14T06:30:00.000Z"},
		{"2026-11-08T05:00:00.000Z", "2026-11-01T12:00:00.000Z", "2026-11-01T06:30:00.000Z", "2026-11-08T06:30:00.000Z"},
		{"2026-11-12T00:00:00.000Z", "2026-10-29T22:30:00.000Z", "2026-10-28T23:00:00.000Z", "2026-11-11T00:00:00.000Z"},
		// The time of day is not edited, so the target keeps its 7 pm. The
		// TypeScript answered 2026-03-04T17:00:00.000Z, the edited event's noon.
		{"2026-03-04T00:00:00.000Z", "2026-01-31T17:00:00.000Z", "2026-02-01T17:00:00.000Z", "2026-03-05T00:00:00.000Z"},
		{"2026-11-29T18:00:00.456Z", "2026-11-29T18:00:00.000Z", "2026-11-29T20:00:00.000Z", "2026-11-29T20:00:00.000Z"},
	} {
		if got := iso(ShiftLike(at(t, c.target), at(t, c.before), at(t, c.after))); got != c.want {
			t.Errorf("ShiftLike(%s, %s, %s) = %s, want %s", c.target, c.before, c.after, got, c.want)
		}
	}
}

func TestShiftResentMovesOnlyWhatIsStillWhereTheFormWasOpened(t *testing.T) {
	const (
		tue     = "2026-12-01T23:00:00.000Z" // Tue 6 pm Atlanta
		wed     = "2026-12-02T23:00:00.000Z" // Wed 6 pm
		wedLate = "2026-12-03T00:00:00.000Z" // Wed 7 pm
	)
	for _, c := range []struct{ name, target, opened, sent, want string }{
		{"still on Tuesday", "2026-12-08T23:00:00.000Z", tue, wed, "2026-12-09T23:00:00.000Z"},
		{"already moved", "2026-12-09T23:00:00.000Z", tue, wed, "2026-12-09T23:00:00.000Z"},
		{"moved by hand to Friday, keeps its time", "2026-12-12T01:00:00.000Z", tue, wed, "2026-12-12T01:00:00.000Z"},
		{"moved by hand to Friday, takes a new time", "2026-12-11T23:00:00.000Z", tue, wedLate, "2026-12-12T00:00:00.000Z"},
		{"time only", "2026-12-09T23:00:00.000Z", wed, wedLate, "2026-12-10T00:00:00.000Z"},
	} {
		if got := iso(ShiftResent(at(t, c.target), at(t, c.opened), at(t, c.sent))); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
