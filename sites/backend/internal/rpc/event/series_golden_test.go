package event

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

var updateSeriesGolden = flag.Bool("update-series", false, "rewrite testdata/series-update.golden.json and testdata/series-archive.golden.json")

// What an edit of a series answers and leaves in the database, for one seed with
// every kind of occurrence an edit meets: with RSVPs and check-ins, an archived
// event, and one that had started. The golden is the answer of the statements as
// they were sent one occurrence at a time; a change to how Update asks the
// database must leave it as it is.
//
// Regenerate with: go test ./internal/rpc/event -run 'TestUpdateOfASeriesAnswers|TestSetArchivedOfASeriesAnswers' -update-series

// goldenRsvp is a member at an event and when they RSVPed.
type goldenRsvp struct {
	User string `json:"user"`
	At   string `json:"at"`
}

type goldenEvent struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	StartsAt string       `json:"startsAt"`
	Archived bool         `json:"archived"`
	CheckIns int          `json:"checkIns"`
	Going    []goldenRsvp `json:"going"`
}

type goldenAudit struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

type goldenState struct {
	Answer map[string]any `json:"answer"`
	Events []goldenEvent  `json:"events"`
	Audit  []goldenAudit  `json:"audit"`
	// Mail is "to: subject", sorted: the order members are told in is not promised.
	Mail         []string `json:"mail"`
	ChannelPosts int      `json:"channelPosts"`
}

// seedGoldenSeries is the series g0..g5 and members u1..u5. g0 is before the event
// the edits are made on, g1, so a later-occurrences edit leaves it alone.
func seedGoldenSeries(f *fixture) {
	f.t.Helper()
	f.users(5)
	at := func(minutes int) time.Time { return clock.Add(-day + time.Duration(minutes)*time.Minute) }
	events := []spec{
		{id: "g0", startsAt: clock.Add(day)},
		{id: "g1", startsAt: clock.Add(2 * day)},
		{id: "g2", startsAt: clock.Add(3 * day)},
		{id: "g3", startsAt: clock.Add(4 * day)},
		{id: "g4", startsAt: clock.Add(5 * day), archived: true},
		{id: "g5", startsAt: clock.Add(-hour)},
	}
	for i, e := range events {
		f.event(e)
		f.exec(`INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position") VALUES ($1, 'golden', 'weekly', $2)`, e.id, i)
	}
	rsvp := func(event string, users ...string) {
		for i, u := range users {
			f.rsvp(event, u, at(i))
		}
	}
	rsvp("g0", "u1", "u2")
	rsvp("g1", "u1", "u2")
	f.checkIn("g1", "u1", 10, at(30))
	rsvp("g2", "u1", "u2", "u3")
	for i, u := range []string{"u1", "u2", "u3"} {
		f.checkIn("g2", u, 10, at(30+i))
	}
	rsvp("g3", "u1", "u2")
	rsvp("g4", "u1")
	rsvp("g5", "u1")
}

func goldenStateOf(f *fixture, res proto.Message) goldenState {
	f.t.Helper()
	var state goldenState
	raw, err := protojson.MarshalOptions{EmitUnpopulated: true}.Marshal(res)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &state.Answer); err != nil {
		f.t.Fatal(err)
	}
	// Written by the database's clock, not the test's.
	delete(state.Answer, "createdAt")
	delete(state.Answer, "updatedAt")

	rsvps := func(sql, event string) []goldenRsvp {
		rows, err := f.pool.Query(f.t.Context(), sql, event)
		if err != nil {
			f.t.Fatal(err)
		}
		defer rows.Close()
		var out []goldenRsvp
		for rows.Next() {
			var s goldenRsvp
			var at time.Time
			if err := rows.Scan(&s.User, &at); err != nil {
				f.t.Fatal(err)
			}
			s.At = iso(at)
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			f.t.Fatal(err)
		}
		return out
	}
	for _, id := range []string{"g0", "g1", "g2", "g3", "g4", "g5"} {
		e := goldenEvent{ID: id}
		var startsAt time.Time
		f.scan(`SELECT title, "startsAt", "archivedAt" IS NOT NULL FROM buzz_event WHERE id = $1`,
			[]any{id}, &e.Title, &startsAt, &e.Archived)
		e.StartsAt = iso(startsAt)
		e.CheckIns = f.count(`SELECT count(*)::int FROM buzz_event_check_in WHERE "eventId" = $1`, id)
		e.Going = rsvps(`SELECT "userId", "createdAt" FROM buzz_event_rsvp WHERE "eventId" = $1 ORDER BY "createdAt", "userId"`, id)
		state.Events = append(state.Events, e)
	}

	rows, err := f.pool.Query(f.t.Context(), `SELECT action, coalesce("targetId", ''), before, after FROM buzz_audit_log ORDER BY at, id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a goldenAudit
		if err := rows.Scan(&a.Action, &a.Target, &a.Before, &a.After); err != nil {
			f.t.Fatal(err)
		}
		state.Audit = append(state.Audit, a)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}

	for _, m := range f.mail.messages() {
		state.Mail = append(state.Mail, m.To+": "+m.Subject)
	}
	sort.Strings(state.Mail)
	f.web.mu.Lock()
	state.ChannelPosts = len(f.web.posts)
	f.web.mu.Unlock()
	return state
}

func TestUpdateOfASeriesAnswersAndLeavesTheRowsAsTheGoldenSays(t *testing.T) {
	g1 := occurrence{ID: "g1", Title: "Event g1", StartsAt: clock.Add(2 * day), Points: 10}
	cases := []struct {
		name   string
		change func(*buzzv1.EventServiceUpdateRequest)
	}{
		{"moved", func(r *buzzv1.EventServiceUpdateRequest) {
			r.Title, r.StartsAt = "Moved", stamp(g1.StartsAt.Add(2*hour))
		}},
		{"title only", func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "Renamed" }},
	}
	got := map[string]goldenState{}
	var mu sync.Mutex
	// The cases run side by side; the group returns when every one has.
	t.Run("cases", func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				f := setup(t)
				seedGoldenSeries(f)
				res := update(t, f.as("officer"), editing(g1, future, c.change))
				state := goldenStateOf(f, res)
				mu.Lock()
				got[c.name] = state
				mu.Unlock()
			})
		}
	})
	checkGolden(t, "testdata/series-update.golden.json", got, len(cases))
}

// checkGolden compares what the cases left with the file, or rewrites the file
// when -update-series is given.
func checkGolden(t *testing.T, path string, got map[string]goldenState, cases int) {
	t.Helper()
	if t.Failed() {
		return
	}
	if len(got) < cases {
		t.Skip("the cases need a database, and go test -short has none")
	}
	gotJSON, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	gotJSON = append(gotJSON, '\n')
	if *updateSeriesGolden {
		if err := os.WriteFile(path, gotJSON, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(gotJSON) {
		t.Errorf("%s: the call no longer answers and writes what the golden says; diff the two:\n%s", path, firstDifference(string(want), string(gotJSON)))
	}
}

// What archiving or restoring a series answers and leaves, for the seed of the
// edits above. The golden is the answer of the statements as they were sent one
// occurrence at a time: a change to how SetArchived asks the database must leave
// it as it is.
func TestSetArchivedOfASeriesAnswersAndLeavesTheRowsAsTheGoldenSays(t *testing.T) {
	// RSVPs cancelled while the series was archived.
	cancel := func(f *fixture) {
		f.exec(`DELETE FROM buzz_event_rsvp WHERE ("eventId" = 'g1' AND "userId" IN ('u1', 'u2')) OR ("eventId" = 'g3' AND "userId" = 'u1')`)
	}
	cases := []struct {
		name      string
		archive   bool // the call under test
		cancelled bool
		scope     buzzv1.EventScope
		target    string
	}{
		{"archive the series", true, false, future, "g1"},
		{"archive one", true, false, one, "g3"},
		{"restore the series after RSVPs were cancelled", false, true, future, "g1"},
		{"restore one after an RSVP was cancelled", false, true, one, "g3"},
		{"restore the series", false, false, future, "g1"},
	}
	got := map[string]goldenState{}
	var mu sync.Mutex
	t.Run("cases", func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				f := setup(t)
				seedGoldenSeries(f)
				officer := f.as("officer")
				if !c.archive {
					setArchived(t, officer, "g1", true, future)
					if c.cancelled {
						cancel(f)
					}
					f.mail.reset()
				}
				state := goldenStateOf(f, setArchived(t, officer, c.target, c.archive, c.scope))
				mu.Lock()
				got[c.name] = state
				mu.Unlock()
			})
		}
	})
	checkGolden(t, "testdata/series-archive.golden.json", got, len(cases))
}

// firstDifference shows the lines around where two texts first part.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			from := max(i-3, 0)
			return "want:\n" + strings.Join(w[from:min(i+4, len(w))], "\n") + "\ngot:\n" + strings.Join(g[from:min(i+4, len(g))], "\n")
		}
	}
	return "one is a prefix of the other"
}
