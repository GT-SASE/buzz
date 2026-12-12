// What the member home and the RSVP buttons ask the database, and what they get
// back. Home runs on every visit to /portal, so the number of round trips each
// read makes is part of its behaviour: on a pooled, remote Postgres a round trip
// costs more than the query does. This file pins both. The golden is the answer
// of the reads before they were folded into fewer queries (go test -run
// TestMemberReads -update-reads rewrites it), so a fold that changes a byte fails.
package event

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

var updateGolden = flag.Bool("update-reads", false, "rewrite testdata/member-reads.golden.json")

// counted points the service at a second pool on the same database that logs
// every statement.
func (f *fixture) counted() *testdb.QueryLog {
	f.t.Helper()
	pool, log := testdb.Counted(f.t, f.pool)
	f.svc.pool, f.svc.q = pool, buzz.New(pool)
	return log
}

// seedMemberReads is a chapter at the fixed clock with every shape the member
// reads tell apart: past events attended (one archived, one removed from the
// ledger), uncapped and capped events, full ones the caller holds a seat at and
// ones they do not, a place in line behind a seat holder's inert row, a tie in
// the line at microsecond precision, and more open events than Upcoming shows.
// It returns every event id, in a fixed order.
func seedMemberReads(f *fixture) []string {
	f.users(5) // u1..u5
	ids := []string{}
	add := func(s spec) string { ids = append(ids, f.event(s)); return s.id }

	// Past: ada attended four that count, one archived; u1 two. The ledger has
	// ada's grants, and one she was refunded.
	for i, p := range []struct {
		id     string
		points int
		method string
	}{{"p1", 10, "code"}, {"p2", 10, "manual"}, {"p3", 20, "code"}, {"p4", 5, "code"}} {
		start := clock.Add(-time.Duration(30+10*i) * day)
		add(spec{id: p.id, title: "Past " + p.id, startsAt: start, points: p.points, location: "Klaus " + p.id})
		f.checkInBy(p.id, "ada", p.method, p.points, start.Add(20*time.Minute))
		f.ledger("ada", p.id, "check_in", p.points)
		if i < 2 {
			f.checkIn(p.id, "u1", p.points, start.Add(time.Hour))
			f.ledger("u1", p.id, "check_in", p.points)
		}
	}
	add(spec{id: "p5", startsAt: clock.Add(-20 * day), archived: true})
	f.checkIn("p5", "ada", 10, clock.Add(-20*day))
	f.ledger("ada", "p5", "check_in", 10)
	f.ledger("ada", "p4", "check_in_removed", -5)

	// Open: started within the day, or still to come.
	add(spec{id: "cur", startsAt: clock.Add(-2 * hour), seats: 4, description: "In progress"})
	f.checkIn("cur", "ada", 10, clock.Add(-hour))
	f.rsvp("cur", "ada", clock.Add(-5*day))
	add(spec{id: "open1", startsAt: clock.Add(day)})
	f.rsvp("open1", "ada", clock.Add(-day))
	add(spec{id: "open2", startsAt: clock.Add(2 * day), location: "Online"})
	// A waitlist row left behind when the cap was lifted: no seats, so no line.
	f.wait("open2", "ada", clock.Add(-2*hour))
	add(spec{id: "free", startsAt: clock.Add(3 * day), seats: 5})
	f.rsvp("free", "u1", clock.Add(-hour))
	f.rsvp("free", "u2", clock.Add(-hour))
	add(spec{id: "mine", startsAt: clock.Add(4 * day), seats: 3})
	for _, u := range []string{"ada", "u1", "u2"} {
		f.rsvp("mine", u, clock.Add(-2*hour))
	}
	add(spec{id: "full", startsAt: clock.Add(5 * day), seats: 2})
	f.rsvp("full", "u1", clock.Add(-hour))
	f.rsvp("full", "u2", clock.Add(-hour))

	// A line: ada third, cy fifth, bob there too on another.
	add(spec{id: "wait1", startsAt: clock.Add(6 * day), seats: 2})
	f.rsvp("wait1", "u1", clock.Add(-6*hour))
	f.rsvp("wait1", "u2", clock.Add(-6*hour))
	for i, u := range []string{"u3", "u4", "ada", "u5", "cy"} {
		f.wait("wait1", u, clock.Add(-time.Duration(5-i)*hour))
	}
	add(spec{id: "wait2", startsAt: clock.Add(7 * day), seats: 1})
	f.rsvp("wait2", "u1", clock.Add(-3*hour))
	f.wait("wait2", "ada", clock.Add(-hour))
	f.wait("wait2", "bob", clock.Add(-30*time.Minute))

	// ada holds a seat and a stale waitlist row: she is going, not waiting.
	add(spec{id: "stale", startsAt: clock.Add(8 * day), seats: 1})
	f.rsvp("stale", "ada", clock.Add(-2*hour))
	f.wait("stale", "ada", clock.Add(-3*hour))
	f.wait("stale", "u1", clock.Add(-2*hour))

	// u3's row ahead of ada's is inert, since u3 holds a seat: ada is 2nd.
	add(spec{id: "inert", startsAt: clock.Add(9 * day), seats: 1})
	f.rsvp("inert", "u3", clock.Add(-6*hour))
	f.wait("inert", "u3", clock.Add(-5*hour))
	f.wait("inert", "u4", clock.Add(-4*hour))
	f.wait("inert", "ada", clock.Add(-3*hour))

	// Two joined in the same instant, to the microsecond: each counts the other.
	add(spec{id: "tie", startsAt: clock.Add(10 * day), seats: 1})
	f.rsvp("tie", "u1", clock.Add(-3*hour))
	at := clock.Add(-hour).Add(123456 * time.Microsecond)
	f.wait("tie", "u4", at)
	f.wait("tie", "ada", at)

	add(spec{id: "gone", startsAt: clock.Add(11 * day), seats: 1, archived: true})
	f.rsvp("gone", "ada", clock)
	// Enough more that Upcoming's 20 cut the list.
	for i := range 12 {
		add(spec{id: fmt.Sprintf("later%02d", i), startsAt: clock.Add(time.Duration(12+i) * day)})
	}
	return ids
}

// roundTrips is what each read sends the server for each member: Home,
// Upcoming and RsvpState, in that order. It is the same for every member, however
// many lines they stand in. Before the seats were counted in the queries that
// list the events, it was 7 + N, 4 + N and 4 + N for the N events a member waits
// on (ada: 11, 8, 8).
var roundTrips = map[string][3]int{
	"ada": {3, 1, 1},
	"bob": {3, 1, 1},
	"cy":  {3, 1, 1},
	"u1":  {3, 1, 1},
	"u2":  {3, 1, 1},
}

// inIdOrder is an RsvpState answer with each list sorted by event id. The lists
// have no order a caller can use (the web builds a map from each), and the
// queries have never promised one, so the golden is compared sorted.
func inIdOrder(t *testing.T, answered string) string {
	t.Helper()
	var m buzzv1.EventServiceRsvpStateResponse
	if err := protojson.Unmarshal([]byte(answered), &m); err != nil {
		t.Fatal(err)
	}
	slices.Sort(m.Going)
	slices.Sort(m.Full)
	slices.SortFunc(m.Waitlisted, func(a, b *buzzv1.EventServiceRsvpStateResponse_Waiting) int {
		return strings.Compare(a.EventId, b.EventId)
	})
	return answer(t, &m)
}

// answer is a message as the JSON it reads as: the same text for the same
// message, whatever protojson's deliberate extra spacing says.
func answer(t *testing.T, m proto.Message) string {
	t.Helper()
	b, err := protojson.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v) // object keys come out sorted
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestMemberReadsRoundTripsAndAnswers(t *testing.T) {
	f := setup(t)
	ids := seedMemberReads(f)
	log := f.counted()
	// RsvpState gets every id, five of them twice, and one that does not exist.
	asked := append(append(append([]string{}, ids...), "no-such-event"), ids[:5]...)

	// The members whose pages differ: ada (a line to stand in, a seat, an
	// archived check-in), bob (nothing attended, one line), cy (fifth in a line)
	// u1 (a seat at a full event, one line) and u2 (seats, no line).
	got := map[string]map[string]string{}
	for who, want := range roundTrips {
		c := f.as(who)
		log.Take()
		h, err := c.Home(t.Context(), req(&buzzv1.EventServiceHomeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		homeQ := log.Take()
		u, err := c.Upcoming(t.Context(), req(&buzzv1.EventServiceUpcomingRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		upQ := log.Take()
		s, err := c.RsvpState(t.Context(), req(&buzzv1.EventServiceRsvpStateRequest{EventIds: asked}))
		if err != nil {
			t.Fatal(err)
		}
		stateQ := log.Take()
		t.Logf("%s: Home %d %v; Upcoming %d %v; RsvpState %d %v", who, len(homeQ), homeQ, len(upQ), upQ, len(stateQ), stateQ)
		if len(homeQ) != want[0] || len(upQ) != want[1] || len(stateQ) != want[2] {
			t.Errorf("%s: round trips Home %d, Upcoming %d, RsvpState %d; want %v", who, len(homeQ), len(upQ), len(stateQ), want)
		}
		got[who] = map[string]string{"home": answer(t, h.Msg), "upcoming": answer(t, u.Msg), "rsvpState": answer(t, s.Msg)}
	}

	// Home's totals are MyStats's: a fold must not give the card a second
	// definition of a counted check-in.
	ada := f.as("ada")
	if h, s := home(t, ada), stats(t, ada); h.Stats.TotalEvents != s.TotalEvents || h.Stats.TotalPoints != s.TotalPoints ||
		!proto.Equal(h.Stats.MemberSince, s.MemberSince) {
		t.Errorf("Home stats %v, MyStats %v", h.Stats, s)
	}

	const path = "testdata/member-reads.golden.json"
	if *updateGolden {
		b, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for who, byCall := range got {
		for name, a := range byCall {
			b := want[who][name]
			if name == "rsvpState" {
				a, b = inIdOrder(t, a), inIdOrder(t, b)
			}
			if a != b {
				t.Errorf("%s %s changed:\n got %s\nwant %s", who, name, a, b)
			}
		}
	}
}

// The list of what a member attended stops at 100, and the totals beside it do
// not: Home reads them off the same rows, before the limit cuts.
func TestHomeTotalsCountTheCheckInsTheListCuts(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInCode", "createdById")
	        SELECT 'x' || i, 'Event x' || i, $1::timestamptz - make_interval(days => i), 3, 'Kx' || i, 'officer'
	        FROM generate_series(1, 120) i`, clock)
	f.exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt")
	        SELECT 'x' || i, 'ada', 'code', 3, $1::timestamptz - make_interval(days => i) FROM generate_series(1, 120) i`, clock)

	got := home(t, f.as("ada"))
	if len(got.Attended) != 100 {
		t.Errorf("attended lists %d, want the newest 100", len(got.Attended))
	}
	if s := got.Stats; s.TotalEvents != 120 || s.TotalPoints != 360 || !s.MemberSince.AsTime().Equal(clock.Add(-120*day)) {
		t.Errorf("stats = %v, want 120 events, 360 points, since the oldest check-in", s)
	}
	if got, want := stats(t, f.as("ada")), got.Stats; got.TotalEvents != want.TotalEvents || got.TotalPoints != want.TotalPoints {
		t.Errorf("MyStats %v, Home %v", got, want)
	}
}
