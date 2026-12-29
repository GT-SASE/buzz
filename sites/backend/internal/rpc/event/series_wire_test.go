package event

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// seedSeries is n weekly occurrences from three days out, each with r RSVPs
// (u1..ur) and two check-ins (u1 and u2). The members must exist already. Returns
// the first occurrence.
func (f *fixture) seedSeries(prefix string, n, r int) occurrence {
	f.t.Helper()
	first := clock.Add(3 * day)
	f.exec(`INSERT INTO buzz_event (id, title, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "createdById")
	        SELECT $1 || '-' || i, 'Series ' || $1, 'Klaus 1116', $2::timestamptz + i * interval '7 days', 10, 'K' || $1 || '-' || i, true, 'officer'
	        FROM generate_series(0, $3::int - 1) i`, prefix, first, n)
	f.exec(`INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position")
	        SELECT $1 || '-' || i, $1, 'weekly', i FROM generate_series(0, $2::int - 1) i`, prefix, n)
	f.exec(`INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
	        SELECT $1 || '-' || i, 'u' || j, $2::timestamptz + j * interval '1 minute'
	        FROM generate_series(0, $3::int - 1) i, generate_series(1, $4::int) j`, prefix, clock.Add(-day), n, r)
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
// length of the series: one write for all of them.
func TestUpdateOfASeriesAsksTheDatabaseTheSameNumberOfTimesHoweverLongTheSeriesIs(t *testing.T) {
	f, w, as := tracedDesk(t)
	f.users(12)
	const most = 9 // begin, the lock's three, write, audit, commit: 7
	var shapes [][]string
	for _, n := range []int{2, 26} {
		first := f.seedSeries(fmt.Sprintf("wire%d", n), n, 5)
		w.take()
		res := update(t, as("officer"), editing(first, future, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "renamed" }))
		if int(res.Occurrences) != n {
			t.Fatalf("%d occurrences: answered %d", n, res.Occurrences)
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

// A restore holds every occurrence's row until it commits, as an edit does. What
// it sends besides the write of each row (one statement for each, which an archive
// sends too) does not grow with the length of the series.
func TestSetArchivedRestoreOfASeriesAsksTheSameBesidesItsWritesHoweverLongTheSeriesIs(t *testing.T) {
	f, w, as := tracedDesk(t)
	f.users(12)
	// begin, the lock's three, audit, commit, and after it the two reads of who to
	// tell: the opt-outs and who RSVPed to all of them.
	const most = 8
	var shapes [][]string
	for _, n := range []int{2, 10, 26} {
		prefix := fmt.Sprintf("back%d", n)
		first := f.seedSeries(prefix, n, 5)
		setArchived(t, as("officer"), first.ID, true, future)
		w.take()

		res := setArchived(t, as("officer"), first.ID, false, future)

		if int(res.Occurrences) != n {
			t.Fatalf("%d occurrences: answered %d", n, res.Occurrences)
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
		shapes = append(shapes, rest)
	}
	for _, other := range shapes[1:] {
		if !slices.Equal(shapes[0], other) {
			t.Errorf("a series of 2 sent %d statements besides its writes and a longer one sent %d: they should send the same", len(shapes[0]), len(other))
		}
	}
}
