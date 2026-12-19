package event

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// seedSeries is n weekly occurrences from three days out, each with seats, r RSVPs
// (u1..ur), w members in line behind them (the next w users) and two check-ins
// (u1 and u2). The members must exist already. Returns the first occurrence.
func (f *fixture) seedSeries(prefix string, n, seats, r, w int) occurrence {
	f.t.Helper()
	first := clock.Add(3 * day)
	f.exec(`INSERT INTO buzz_event (id, title, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "createdById")
	        SELECT $1 || '-' || i, 'Series ' || $1, 'Klaus 1116', $2::timestamptz + i * interval '7 days', 10, 'K' || $1 || '-' || i, true, $3::int, 2, 'officer'
	        FROM generate_series(0, $4::int - 1) i`, prefix, first, seats, n)
	f.exec(`INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position")
	        SELECT $1 || '-' || i, $1, 'weekly', i FROM generate_series(0, $2::int - 1) i`, prefix, n)
	f.exec(`INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
	        SELECT $1 || '-' || i, 'u' || j, $2::timestamptz + j * interval '1 minute'
	        FROM generate_series(0, $3::int - 1) i, generate_series(1, $4::int) j`, prefix, clock.Add(-day), n, r)
	f.exec(`INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt")
	        SELECT $1 || '-' || i, 'u' || j, $2::timestamptz + j * interval '1 minute'
	        FROM generate_series(0, $3::int - 1) i, generate_series($4::int + 1, $4::int + $5::int) j`, prefix, clock.Add(-day), n, r, w)
	f.exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt")
	        SELECT $1 || '-' || i, 'u' || j, 'code', 10, $2::timestamptz
	        FROM generate_series(0, $3::int - 1) i, generate_series(1, 2) j`, prefix, clock.Add(-hour), n)
	return occurrence{ID: prefix + "-0", Title: "Series " + prefix, StartsAt: first, Location: "Klaus 1116", Points: 10}
}

// statementNames is what a pool sent, as sqlc names the statements and as the
// word that starts one the transaction sends itself ("begin", "savepoint").
func statementNames(sql []string) []string {
	var out []string
	for _, s := range sql {
		if name, ok := strings.CutPrefix(strings.TrimSpace(s), "-- name: "); ok {
			out = append(out, strings.Fields(name)[0])
		} else {
			out = append(out, strings.ToLower(strings.Fields(s)[0]))
		}
	}
	return out
}

// The officer's edit of a series holds every occurrence's row until it commits,
// so each statement it sends while it holds them is a wait for a door scan, an
// RSVP or another officer at those events. What it sends does not grow with the
// length of the series: one write and one promotion for all of them.
func TestUpdateOfASeriesAsksTheDatabaseTheSameNumberOfTimesHoweverLongTheSeriesIs(t *testing.T) {
	f, w, as := tracedDesk(t)
	f.users(12)
	const most = 12 // begin, the lock's three, write, savepoint, promotion, release, audit, commit: 10
	var shapes [][]string
	for _, n := range []int{2, 26} {
		first := f.seedSeries(fmt.Sprintf("wire%d", n), n, 5, 5, 3)
		w.take()
		res := update(t, as("officer"), editing(first, future, func(r *buzzv1.EventServiceUpdateRequest) { r.MaxCheckIns = ptr(int32(8)) }))
		if int(res.Occurrences) != n || int(res.Promoted) != 3*n {
			t.Fatalf("%d occurrences: answered %d occurrences and %d promoted, want %d and %d", n, res.Occurrences, res.Promoted, n, 3*n)
		}
		names := statementNames(w.take())
		if len(names) > most {
			t.Errorf("%d occurrences took %d statements, want at most %d; the first %d: %v", n, len(names), most, most, names[:most])
		}
		if lock, write := slices.Index(names, "EventLockMany"), slices.Index(names, "EventEditMany"); lock < 0 || write < lock {
			t.Errorf("%d occurrences: the write is at %d and the lock at %d; the rows must be locked before anything is written", n, write, lock)
		}
		shapes = append(shapes, names)
	}
	if !slices.Equal(shapes[0], shapes[1]) {
		t.Errorf("a series of 2 sent %d statements and one of 26 sent %d: they should send the same", len(shapes[0]), len(shapes[1]))
	}
}

// A restore holds every occurrence's row until it commits, as an edit does, and
// gives the seats freed while the series was archived to the line of each. What it
// sends besides the write of each row (one statement for each, which an archive
// sends too) does not grow with the length of the series: one promotion for all of
// them, in one savepoint, and not a count, a look at the line, a delete and an
// insert for each.
func TestSetArchivedRestoreOfASeriesPromotesAllItsOccurrencesInOneStatement(t *testing.T) {
	f, w, as := tracedDesk(t)
	f.users(12)
	// begin, the lock's three, savepoint, promotion, release, audit, commit, and after
	// it the two reads of who to tell: the opt-outs and who RSVPed to all of them.
	const most = 11
	var shapes [][]string
	for _, n := range []int{2, 10, 26} {
		prefix := fmt.Sprintf("back%d", n)
		first := f.seedSeries(prefix, n, 8, 5, 3)
		setArchived(t, as("officer"), first.ID, true, future)
		w.take()

		res := setArchived(t, as("officer"), first.ID, false, future)

		if int(res.Occurrences) != n {
			t.Fatalf("%d occurrences: answered %d", n, res.Occurrences)
		}
		for i := range n {
			if got, want := f.going(fmt.Sprintf("%s-%d", prefix, i)), []string{"u1", "u2", "u3", "u4", "u5", "u6", "u7", "u8"}; !slices.Equal(got, want) {
				t.Fatalf("%d occurrences: occurrence %d going = %v, want the line moved up onto the free seats %v", n, i, got, want)
			}
		}
		names := statementNames(w.take())
		var rest []string
		writes := 0
		for _, name := range names {
			if name == "EventSetArchivedAt" {
				writes++
				continue
			}
			rest = append(rest, name)
		}
		t.Logf("%d occurrences: %d statements, %d besides the %d writes", n, len(names), len(rest), writes)
		if writes != n {
			t.Errorf("%d occurrences: %d writes, want one for each", n, writes)
		}
		if len(rest) > most {
			t.Errorf("%d occurrences: %d statements besides the writes, want at most %d; the first %d: %v", n, len(rest), most, most, rest[:min(len(rest), most)])
		}
		if lock, write := slices.Index(names, "EventLockMany"), slices.Index(names, "EventSetArchivedAt"); lock < 0 || write < lock {
			t.Errorf("%d occurrences: the first write is at %d and the lock at %d; the rows must be locked before anything is written", n, write, lock)
		}
		if promote, release := slices.Index(names, "EventPromoteWaitlists"), slices.Index(names, "release"); promote < 0 || release < promote {
			t.Errorf("%d occurrences: the promotion is at %d and the release of its savepoint at %d", n, promote, release)
		}
		shapes = append(shapes, rest)
	}
	for _, other := range shapes[1:] {
		if !slices.Equal(shapes[0], other) {
			t.Errorf("a series of 2 sent %d statements besides its writes and a longer one sent %d: they should send the same", len(shapes[0]), len(other))
		}
	}
}

// A promotion moves at most a thousand members onto the seats of one event, the
// next thousand at the next edit.
func TestUpdatePromotesAtMostAThousandMembersOfALine(t *testing.T) {
	f := setup(t)
	f.users(1005)
	f.event(spec{id: "crowd", startsAt: clock.Add(day), seats: 1})
	f.bulk(`INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt")
	        SELECT 'crowd', 'u' || i, $1::timestamptz + i * interval '1 second' FROM generate_series(1, 1005) i`, clock.Add(-day))
	officer := f.as("officer")
	edit := func(seats *int32) {
		update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "crowd", Title: "Event crowd", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: seats})
	}
	edit(ptr(int32(1500))) // free seats for everyone, and the line is longer than one promotion moves
	if got, want := len(f.going("crowd")), 1000; got != want {
		t.Errorf("%d going after the first edit, want %d", got, want)
	}
	if got, want := f.waiting("crowd"), []string{"u1001", "u1002", "u1003", "u1004", "u1005"}; !slices.Equal(got, want) {
		t.Errorf("waiting = %v, want the last five of the line %v", got, want)
	}
	edit(nil)
	if got := len(f.going("crowd")); got != 1005 {
		t.Errorf("%d going after the limit was lifted, want 1005", got)
	}
}
