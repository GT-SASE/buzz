// ports: tests/api/chapter-router.test.ts (chapter.overview and chapter.attendance, against real rows
// instead of a stub db that reads the SQL it was handed)
// ports: tests/integration/turnout.integration.test.ts (chapter.turnout and the uncapped zero-point events)
//
// tests/integration/chapter-event.integration.test.ts is not ported: it tests the public event loader in
// sites/web/src/data/chapter-events.ts, which keeps its own SQL in Next and is no part of ChapterService.
package chapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const hour = time.Hour

// now is the clock of every test unless it says otherwise: 11:00 in Atlanta on
// April Fools' Day 2026, in the school year that began on 2025-07-25.
var now = time.Date(2026, 4, 1, 15, 0, 0, 0, time.UTC)

func days(n int) time.Duration { return time.Duration(n) * 24 * hour }

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func addUser(t *testing.T, pool *pgxpool.Pool, id, role string) {
	t.Helper()
	mustExec(t, pool, `INSERT INTO buzz_user (id, name, email, role) VALUES ($1::varchar, $1::varchar, $1::varchar || '@example.invalid', $2)`, id, role)
}

// ev is an event row. The zero value is a live event that opened check-in and
// gives 10 points.
type ev struct {
	id       string
	at       time.Time
	campus   bool // 0 points, check-in never opened: a campus listing
	closed   bool // check-in turned off, points kept
	archived bool
	location string
	max      *int32
	current  int32 // the currentCheckIns column, which no figure may read
}

func addEvent(t *testing.T, pool *pgxpool.Pool, e ev) {
	t.Helper()
	points, enabled := 10, !e.campus && !e.closed
	if e.campus {
		points = 0
	}
	var archivedAt *time.Time
	if e.archived {
		archivedAt = &e.at
	}
	var location *string
	if e.location != "" {
		location = &e.location
	}
	mustExec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", location, "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "archivedAt", "createdById")
		VALUES ($1::varchar, 'title ' || $1::varchar, $2, $3, $4, substr(md5($1::varchar), 1, 8), $5, $6, $7, $8, 'officer')`,
		e.id, e.at, location, points, enabled, e.max, e.current, archivedAt)
}

// checkIn records that each user came to the event at the given instant.
func checkIn(t *testing.T, pool *pgxpool.Pool, event string, at time.Time, users ...string) {
	t.Helper()
	for _, u := range users {
		mustExec(t, pool, `INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt") VALUES ($1, $2, 10, $3)`, event, u, at)
	}
}

func rsvp(t *testing.T, pool *pgxpool.Pool, event string, users ...string) {
	t.Helper()
	for _, u := range users {
		mustExec(t, pool, `INSERT INTO buzz_event_rsvp ("eventId", "userId") VALUES ($1, $2)`, event, u)
	}
}

// rig is the service behind the real Mux on a fresh database, with an officer
// named "officer". clock is what the service reads, and calls counts the readings.
type rig struct {
	pool  *pgxpool.Pool
	srv   *rpctest.Server
	calls atomic.Int32
	clock atomic.Pointer[time.Time]
}

func newRig(t *testing.T, members ...string) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{pool: pool}
	r.setClock(now)
	addUser(t, pool, "officer", "ADMIN")
	for _, m := range members {
		addUser(t, pool, m, "MEMBER")
	}
	r.srv = serve(t, New(pool, func() time.Time { r.calls.Add(1); return *r.clock.Load() }))
	return r
}

func (r *rig) setClock(t time.Time) { r.clock.Store(&t) }

// serve mounts the service behind the real Mux. The log of failed calls is
// printed when the test fails, because the client sees only "Internal server
// error." for most faults.
func serve(t *testing.T, s *Service) *rpctest.Server {
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewChapterServiceHandler(s, opts...)
	})
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("rpc.error log:\n%s", srv.Log)
		}
	})
	return srv
}

func (r *rig) officer() buzzv1connect.ChapterServiceClient {
	return buzzv1connect.NewChapterServiceClient(http.DefaultClient, r.srv.URL, rpctest.As("officer", "ADMIN"))
}

func (r *rig) overview(t *testing.T) *buzzv1.ChapterServiceOverviewResponse {
	t.Helper()
	res, err := r.officer().Overview(t.Context(), connect.NewRequest(&buzzv1.ChapterServiceOverviewRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func (r *rig) attendance(t *testing.T, period *string) *buzzv1.ChapterServiceAttendanceResponse {
	t.Helper()
	res, err := r.officer().Attendance(t.Context(), connect.NewRequest(&buzzv1.ChapterServiceAttendanceRequest{Period: period}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func (r *rig) turnout(t *testing.T, period *string) *buzzv1.ChapterServiceTurnoutResponse {
	t.Helper()
	res, err := r.officer().Turnout(t.Context(), connect.NewRequest(&buzzv1.ChapterServiceTurnoutRequest{Period: period}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// row is its operands separated by one space each.
func row(parts ...any) string { return strings.TrimSpace(fmt.Sprintln(parts...)) }

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Errorf("%s = %s, want %s", what, g, w)
	}
}

func all() *string      { return proto.String("all") }
func last30() *string   { return proto.String("30d") }
func semester() *string { return proto.String("semester") }

func seriesIDs(r *buzzv1.ChapterServiceAttendanceResponse) []string {
	ids := []string{}
	for _, e := range r.Series {
		ids = append(ids, e.Id)
	}
	return ids
}

func turnoutIDs(r *buzzv1.ChapterServiceTurnoutResponse) []string {
	ids := []string{}
	for _, e := range r.Events {
		ids = append(ids, e.Id)
	}
	return ids
}

// ---------------------------------------------------------- chapter.overview

// ports: "reports every total the officer dashboard reads"
// ports: "leaves archived events out of past, upcoming, the average and nextEvent"
func TestOverviewReportsEveryTotal(t *testing.T) {
	r := newRig(t, "u1", "u2", "u3", "u4", "u5")
	addEvent(t, r.pool, ev{id: "p1", at: now.Add(-days(10))})
	addEvent(t, r.pool, ev{id: "p2", at: now.Add(-days(20))})
	addEvent(t, r.pool, ev{id: "p3", at: now.Add(-days(40))})
	addEvent(t, r.pool, ev{id: "up1", at: now.Add(days(3))})
	addEvent(t, r.pool, ev{id: "up2", at: now.Add(days(10))})
	// Archived events count for nothing: not as events, not as attendance, not as
	// the next event, and the members who came only to them did not come.
	addEvent(t, r.pool, ev{id: "gone-past", at: now.Add(-days(5)), archived: true})
	addEvent(t, r.pool, ev{id: "gone-next", at: now.Add(days(1)), archived: true})
	checkIn(t, r.pool, "p1", now.Add(-days(10)), "u1", "u2", "u3")
	checkIn(t, r.pool, "p2", now.Add(-days(20)), "u1", "u2")
	checkIn(t, r.pool, "p3", now.Add(-days(40)), "u1")
	checkIn(t, r.pool, "gone-past", now.Add(-days(5)), "u4", "u5")

	res := r.overview(t)
	eq(t, "members", row(res.Members.Total, res.Members.WithCheckIns), "6 3") // five members and the officer
	eq(t, "check-ins", row(res.CheckIns.Total, res.CheckIns.Last_30Days), "6 5")
	eq(t, "events", row(res.Events.Total, res.Events.Past, res.Events.Upcoming, res.Events.AverageAttendance), "5 3 2 2")
	eq(t, "next event", res.NextEvent.GetId(), "up1")
}

// ports: "reports an average of 0, not NaN, before any event has happened"
// ports: "answers nextEvent with null when nothing is upcoming"
func TestOverviewBeforeAnyEventHasHappened(t *testing.T) {
	r := newRig(t)
	res := r.overview(t)
	if res.NextEvent != nil || res.Events.AverageAttendance != 0 || res.Events.Total != 0 || res.Members.Total != 1 {
		t.Errorf("a chapter with no events: %v", res)
	}
	addEvent(t, r.pool, ev{id: "up1", at: now.Add(days(2))})
	addEvent(t, r.pool, ev{id: "up2", at: now.Add(days(4))})
	res = r.overview(t)
	eq(t, "past, upcoming, average", row(res.Events.Past, res.Events.Upcoming, res.Events.AverageAttendance), "0 2 0")
}

func TestOverviewNextEventIsNullWithNothingUpcoming(t *testing.T) {
	r := newRig(t, "u1")
	addEvent(t, r.pool, ev{id: "p1", at: now.Add(-days(2))})
	addEvent(t, r.pool, ev{id: "gone", at: now.Add(days(2)), archived: true})
	if next := r.overview(t).NextEvent; next != nil {
		t.Errorf("next event = %v, want none", next)
	}
}

// ports: "rounds averageAttendance to one decimal place"
// ports: "keeps an event nobody attended in the average's denominator"
func TestOverviewAverage(t *testing.T) {
	for name, tc := range map[string]struct {
		attended []string // who came to p1; the other past events are empty
		past     int
		want     float64
	}{
		"to one decimal":              {[]string{"a", "b", "c", "d", "e", "f", "g"}, 3, 2.3}, // 7 over 3
		"empty events still divide":   {[]string{"a"}, 3, 0.3},                               // a join to the check-ins that drops them gives 1
		"half rounds up":              {[]string{"a", "b", "c"}, 4, 0.8},                     // 0.75
		"exact":                       {[]string{"a", "b"}, 1, 2},
		"a past event nobody came to": {nil, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			members := []string{"a", "b", "c", "d", "e", "f", "g"}
			r := newRig(t, members...)
			for i := range tc.past {
				addEvent(t, r.pool, ev{id: fmt.Sprint("p", i+1), at: now.Add(-days(i + 1))})
			}
			checkIn(t, r.pool, "p1", now.Add(-days(1)), tc.attended...)
			// The check-in rows are what count, never the column that caps them.
			mustExec(t, r.pool, `UPDATE buzz_event SET "currentCheckIns" = 99`)
			eq(t, "average", r.overview(t).Events.AverageAttendance, tc.want)
		})
	}
}

// ports: "splits past from upcoming and opens the 30-day window on one instant"
func TestOverviewReadsTheClockOnce(t *testing.T) {
	r := newRig(t, "u1")
	r.overview(t)
	if n := r.calls.Swap(0); n != 1 {
		t.Errorf("overview read the clock %d times", n)
	}
	r.attendance(t, nil)
	if n := r.calls.Swap(0); n != 1 {
		t.Errorf("attendance read the clock %d times", n)
	}
	r.turnout(t, nil)
	if n := r.calls.Swap(0); n != 1 {
		t.Errorf("turnout read the clock %d times", n)
	}
}

// The one instant is a JavaScript Date's, whole milliseconds: an event 0.5 ms
// after it is upcoming, though the clock has already passed it.
func TestOverviewSplitsAtOneInstantOfWholeMilliseconds(t *testing.T) {
	r := newRig(t, "u1")
	r.setClock(now.Add(999_999 * time.Nanosecond))
	since := now.Add(-days(30))
	addEvent(t, r.pool, ev{id: "just-past", at: now.Add(-time.Millisecond)})
	addEvent(t, r.pool, ev{id: "at-now", at: now})
	addEvent(t, r.pool, ev{id: "half-a-ms-on", at: now.Add(500 * time.Microsecond)})
	// The 30-day window is closed at its start: a check-in exactly then counts.
	checkIn(t, r.pool, "just-past", since, "u1")
	checkIn(t, r.pool, "just-past", since.Add(-time.Millisecond), "officer")

	res := r.overview(t)
	eq(t, "past and upcoming", row(res.Events.Past, res.Events.Upcoming), "1 2")
	eq(t, "next event", res.NextEvent.GetId(), "at-now")
	eq(t, "check-ins in the last 30 days", res.CheckIns.Last_30Days, 1)
	eq(t, "check-ins", res.CheckIns.Total, 2)
	eq(t, "until", r.attendance(t, all()).Until.AsTime(), now)
}

// ports: "answers nextEvent with the soonest upcoming event, not the furthest"
func TestOverviewNextEventIsTheSoonest(t *testing.T) {
	r := newRig(t, "u1", "u2", "u3")
	// Listed furthest first: a query that never orders gets this one.
	addEvent(t, r.pool, ev{id: "far", at: now.Add(days(30))})
	addEvent(t, r.pool, ev{id: "soon", at: now.Add(days(2)), location: "Klaus Atrium", max: proto.Int32(40), current: 99})
	addEvent(t, r.pool, ev{id: "mid", at: now.Add(days(9)), closed: true})
	// Checked in already (a rehearsal, or a clock a day off), and counted from the rows.
	checkIn(t, r.pool, "soon", now, "u1", "u2")
	// A past event's check-ins are not the next event's.
	addEvent(t, r.pool, ev{id: "before", at: now.Add(-days(2))})
	checkIn(t, r.pool, "before", now.Add(-days(2)), "u3")

	next := r.overview(t).NextEvent
	eq(t, "id and title", row(next.Id, next.Title), "soon title soon")
	eq(t, "starts at", next.StartsAt.AsTime(), now.Add(days(2)))
	eq(t, "location", next.GetLocation(), "Klaus Atrium")
	eq(t, "max check-ins", next.GetMaxCheckIns(), 40)
	eq(t, "check-in enabled", next.CheckInEnabled, true)
	eq(t, "current check-ins, from the rows", next.CurrentCheckIns, 2)

	r2 := newRig(t)
	addEvent(t, r2.pool, ev{id: "bare", at: now.Add(days(1)), closed: true})
	next = r2.overview(t).NextEvent
	if next.Location != nil || next.MaxCheckIns != nil || next.CheckInEnabled || next.CurrentCheckIns != 0 {
		t.Errorf("an event with no place, no cap and no check-ins: %v", next)
	}
}

// The check-in code is a bearer credential: nothing the dashboard answers may carry it.
func TestResponsesCarryNoCheckInCode(t *testing.T) {
	r := newRig(t, "u1")
	addEvent(t, r.pool, ev{id: "past", at: now.Add(-days(2))})
	addEvent(t, r.pool, ev{id: "next", at: now.Add(days(2))})
	checkIn(t, r.pool, "past", now.Add(-days(2)), "u1")
	rsvp(t, r.pool, "next", "u1")
	var codes []string
	rows, err := r.pool.Query(t.Context(), `SELECT "checkInCode" FROM buzz_event`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, c)
	}
	rows.Close()
	if len(codes) != 2 {
		t.Fatalf("codes = %v", codes)
	}
	body := protojson.Format(r.overview(t)) + protojson.Format(r.attendance(t, all())) + protojson.Format(r.turnout(t, all()))
	for _, c := range codes {
		if strings.Contains(body, c) {
			t.Errorf("a response carries the check-in code %s", c)
		}
	}
	if strings.Contains(strings.ToLower(body), "code") {
		t.Errorf("a response has a field about a code: %s", body)
	}
	// And by the contract itself, which has no field to put one in.
	var walk func(protoreflect.MessageDescriptors)
	walk = func(ms protoreflect.MessageDescriptors) {
		for i := range ms.Len() {
			m := ms.Get(i)
			for j := range m.Fields().Len() {
				if name := string(m.Fields().Get(j).Name()); strings.Contains(name, "code") {
					t.Errorf("%s has a field %s", m.FullName(), name)
				}
			}
			walk(m.Messages())
		}
	}
	walk(buzzv1.File_buzz_v1_chapter_proto.Messages())
}

// -------------------------------------------------------- chapter.attendance

// ports: "returns countable past events newest-first without the check-in code"
// ports: "still counts the event in chapter.attendance" (the uncapped zero-point event)
func TestAttendanceCountsWhatCountsNewestFirst(t *testing.T) {
	r := newRig(t, "u1", "u2")
	addEvent(t, r.pool, ev{id: "b", at: now.Add(-days(2))})
	addEvent(t, r.pool, ev{id: "a", at: now.Add(-days(3))})
	addEvent(t, r.pool, ev{id: "closed", at: now.Add(-days(4)), closed: true}) // check-in off, points kept
	// A campus listing somebody came to still happened: only the rows say so.
	addEvent(t, r.pool, ev{id: "uncapped-zero-point", at: now.Add(-days(5)), campus: true})
	addEvent(t, r.pool, ev{id: "campus", at: now.Add(-days(6)), campus: true}) // nobody came
	addEvent(t, r.pool, ev{id: "archived", at: now.Add(-days(1)), archived: true})
	addEvent(t, r.pool, ev{id: "upcoming", at: now.Add(days(1))})
	checkIn(t, r.pool, "b", now.Add(-days(2)), "u1", "u2")
	checkIn(t, r.pool, "uncapped-zero-point", now.Add(-days(5)), "u1")
	checkIn(t, r.pool, "archived", now.Add(-days(1)), "u1", "u2")
	checkIn(t, r.pool, "upcoming", now.Add(days(1)), "u1")

	res := r.attendance(t, all())
	eq(t, "series", seriesIDs(res), []string{"b", "a", "closed", "uncapped-zero-point"})
	eq(t, "check-ins by event", row(res.Series[0].CheckIns, res.Series[1].CheckIns, res.Series[2].CheckIns, res.Series[3].CheckIns), "2 0 0 1")
	eq(t, "series row", row(res.Series[0].Title, res.Series[0].StartsAt.AsTime()), row("title b", now.Add(-days(2))))
	// 3 check-ins over 4 events is 0.75, which rounds half up.
	eq(t, "events, check-ins, members, average", row(res.Events, res.CheckIns, res.UniqueMembers, res.AverageAttendance), "4 3 2 0.8")
	eq(t, "period", res.Period, "all")
}

func TestAttendanceSeriesStopsAtFortyEight(t *testing.T) {
	r := newRig(t)
	mustExec(t, r.pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'e' || lpad(n::text, 2, '0'), 'event', $1::timestamptz - n * interval '1 day', 'C' || n, 'officer' FROM generate_series(1, 50) n`, now)
	res := r.attendance(t, all())
	eq(t, "rows", len(res.Series), 48)
	eq(t, "newest", res.Series[0].Id, "e01")
	eq(t, "oldest kept", res.Series[47].Id, "e48")
	// The totals are over every event in the window, not over the rows shown.
	eq(t, "events", res.Events, 50)
}

// ports: "opens a 30-day window on the same instant as the past cutoff"
func TestAttendanceWindowEdges(t *testing.T) {
	r := newRig(t, "u1")
	since := now.Add(-days(30))
	addEvent(t, r.pool, ev{id: "at-start", at: since})
	addEvent(t, r.pool, ev{id: "before-start", at: since.Add(-time.Millisecond)})
	addEvent(t, r.pool, ev{id: "just-past", at: now.Add(-time.Millisecond)})
	addEvent(t, r.pool, ev{id: "at-now", at: now})
	res := r.attendance(t, last30())
	// from is the first instant included, and the end is the clock's, left out.
	eq(t, "series", seriesIDs(res), []string{"just-past", "at-start"})
	eq(t, "since", res.Since.AsTime(), since)
	eq(t, "until", res.Until.AsTime(), now)
	eq(t, "period", res.Period, "30d")

	res = r.attendance(t, proto.String("90d"))
	eq(t, "90 days since", res.Since.AsTime(), now.Add(-days(90)))
}

// ports: "starts the school year on 25 July in Atlanta"
// ports: "does not bind a lower start date for all time"
func TestAttendanceSemesterIsTheSchoolYearInAtlanta(t *testing.T) {
	r := newRig(t)
	addEvent(t, r.pool, ev{id: "long-ago", at: now.Add(-days(5 * 365))})
	for name, tc := range map[string]struct{ clock, since time.Time }{
		"April":                       {now, time.Date(2025, 7, 25, 4, 0, 0, 0, time.UTC)},
		"the last second of July 24":  {time.Date(2026, 7, 25, 3, 59, 59, 0, time.UTC), time.Date(2025, 7, 25, 4, 0, 0, 0, time.UTC)},
		"the first second of July 25": {time.Date(2026, 7, 25, 4, 0, 0, 0, time.UTC), time.Date(2026, 7, 25, 4, 0, 0, 0, time.UTC)},
		"December, before EST":        {time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC), time.Date(2026, 7, 25, 4, 0, 0, 0, time.UTC)},
	} {
		r.setClock(tc.clock)
		for label, period := range map[string]*string{"semester": semester(), "unset": nil} {
			res := r.attendance(t, period)
			eq(t, name+", "+label+": since", res.Since.AsTime(), tc.since)
			eq(t, name+", "+label+": period", res.Period, "semester")
			eq(t, name+", "+label+": the event from 2021 is out", len(res.Series), 0)
		}
	}
	res := r.attendance(t, all())
	if res.Since != nil {
		t.Errorf("all time has a start: %v", res.Since)
	}
	eq(t, "all time", seriesIDs(res), []string{"long-ago"})
}

// ports: "keeps empty events in the average's denominator"
func TestAttendanceKeepsEmptyEventsInTheAverage(t *testing.T) {
	r := newRig(t, "u1", "u2")
	for i := range 4 {
		addEvent(t, r.pool, ev{id: fmt.Sprint("p", i), at: now.Add(-days(i + 1))})
	}
	checkIn(t, r.pool, "p0", now.Add(-days(1)), "u1", "u2")
	res := r.attendance(t, all())
	eq(t, "events and check-ins", row(res.Events, res.CheckIns, res.UniqueMembers), "4 2 2")
	eq(t, "average", res.AverageAttendance, 0.5)

	empty := newRig(t).attendance(t, all())
	eq(t, "no events", row(empty.Events, empty.CheckIns, empty.AverageAttendance, len(empty.Series)), "0 0 0 0")
}

// ----------------------------------------------------------- chapter.turnout

// ports: "splits each event into first-timers and returning members, oldest first"
// ports: "counts RSVPs for upcoming events"
func TestTurnout(t *testing.T) {
	r := newRig(t, "alex", "sam")
	addEvent(t, r.pool, ev{id: "first", at: now.Add(-72 * hour)})
	addEvent(t, r.pool, ev{id: "second", at: now.Add(-24 * hour)})
	// Sam came to this one, but an archived event counts for nothing: it is not
	// on the chart and does not make Sam "returning".
	addEvent(t, r.pool, ev{id: "archived", at: now.Add(-96 * hour), archived: true})
	addEvent(t, r.pool, ev{id: "upcoming", at: now.Add(48 * hour)})
	checkIn(t, r.pool, "archived", now.Add(-96*hour), "sam")
	checkIn(t, r.pool, "first", now.Add(-72*hour), "alex")
	checkIn(t, r.pool, "second", now.Add(-24*hour), "alex", "sam")
	rsvp(t, r.pool, "upcoming", "alex", "sam")

	res := r.turnout(t, all())
	eq(t, "events, oldest first", turnoutIDs(res), []string{"first", "second"})
	counts := func(e *buzzv1.ChapterServiceTurnoutResponse_PastEvent) string {
		return row(e.CheckIns, e.FirstTimers, e.Returning)
	}
	eq(t, "first", counts(res.Events[0]), "1 1 0")
	eq(t, "second", counts(res.Events[1]), "2 1 1")
	eq(t, "starts at", res.Events[1].StartsAt.AsTime(), now.Add(-24*hour))
	eq(t, "upcoming", row(len(res.Upcoming), res.Upcoming[0].Id, res.Upcoming[0].Rsvps), "1 upcoming 2")
}

// ports: "still counts the event in chapter.turnout"
func TestTurnoutCountsUncappedZeroPointEvents(t *testing.T) {
	r := newRig(t, "u1")
	// Check-in was turned off after people came. Uncapped events never bump
	// currentCheckIns, so only the check-in rows say the event happened.
	addEvent(t, r.pool, ev{id: "uncapped", at: now.Add(-days(1)), campus: true})
	checkIn(t, r.pool, "uncapped", now.Add(-days(1)), "u1")
	addEvent(t, r.pool, ev{id: "nobody", at: now.Add(-days(2)), campus: true})
	res := r.turnout(t, all())
	eq(t, "events", turnoutIDs(res), []string{"uncapped"})
	eq(t, "check-ins", res.Events[0].CheckIns, 1)
}

func TestTurnoutWindowAndLimits(t *testing.T) {
	r := newRig(t, "u1")
	addEvent(t, r.pool, ev{id: "old", at: now.Add(-days(40))})
	addEvent(t, r.pool, ev{id: "recent", at: now.Add(-days(10))})
	eq(t, "30 days", turnoutIDs(r.turnout(t, last30())), []string{"recent"})
	eq(t, "all time", turnoutIDs(r.turnout(t, all())), []string{"old", "recent"})
	eq(t, "the school year, unset", turnoutIDs(r.turnout(t, nil)), []string{"old", "recent"})

	big := newRig(t)
	mustExec(t, big.pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'e' || lpad(n::text, 2, '0'), 'event', $1::timestamptz - n * interval '1 day', 'C' || n, 'officer' FROM generate_series(1, 50) n`, now)
	mustExec(t, big.pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'u' || lpad(n::text, 2, '0'), 'event', $1::timestamptz + n * interval '1 day', 'D' || n, 'officer' FROM generate_series(1, 14) n`, now)
	mustExec(t, big.pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt")
		VALUES ('u00', 'archived', $1, 'D0', 'officer', $1)`, now.Add(12*hour))
	res := big.turnout(t, all())
	// The newest 48 of the past, read left to right in time; the next 12 coming.
	eq(t, "past rows", len(res.Events), 48)
	eq(t, "oldest first", row(res.Events[0].Id, res.Events[47].Id), "e48 e01")
	eq(t, "upcoming rows", len(res.Upcoming), 12)
	eq(t, "soonest first, archived left out", row(res.Upcoming[0].Id, res.Upcoming[11].Id), "u01 u12")
	eq(t, "an event nobody RSVPed to", res.Upcoming[0].Rsvps, 0)
}

func TestPeriodIsRefusedUnlessItIsOneOfTheFour(t *testing.T) {
	r := newRig(t)
	c := r.officer()
	for _, p := range []string{"", "7d", "ALL", "semester "} {
		_, errA := c.Attendance(t.Context(), connect.NewRequest(&buzzv1.ChapterServiceAttendanceRequest{Period: &p}))
		_, errT := c.Turnout(t.Context(), connect.NewRequest(&buzzv1.ChapterServiceTurnoutRequest{Period: &p}))
		if connect.CodeOf(errA) != connect.CodeInvalidArgument || connect.CodeOf(errT) != connect.CodeInvalidArgument {
			t.Errorf("period %v: attendance %v, turnout %v, want invalid_argument", p, errA, errT)
		}
	}
}

// ports: "is refused to a member who is not an officer" (overview, attendance, turnout)
func TestOnlyOfficersCall(t *testing.T) {
	// No pool: a call that got past the gate would panic on it, and that comes
	// back as Internal, which is what "proves the gate ran before any query".
	srv := serve(t, New(nil, time.Now))
	for role, want := range map[string]struct {
		as   []connect.ClientOption
		code connect.Code
		msg  string
	}{
		"anonymous": {nil, connect.CodeUnauthenticated, "UNAUTHORIZED"},
		"MEMBER":    {[]connect.ClientOption{rpctest.As("member", "MEMBER")}, connect.CodePermissionDenied, "Officer access required."},
	} {
		c := buzzv1connect.NewChapterServiceClient(http.DefaultClient, srv.URL, want.as...)
		ctx := context.Background()
		_, errO := c.Overview(ctx, connect.NewRequest(&buzzv1.ChapterServiceOverviewRequest{}))
		_, errA := c.Attendance(ctx, connect.NewRequest(&buzzv1.ChapterServiceAttendanceRequest{Period: semester()}))
		_, errT := c.Turnout(ctx, connect.NewRequest(&buzzv1.ChapterServiceTurnoutRequest{Period: all()}))
		for name, err := range map[string]error{"overview": errO, "attendance": errA, "turnout": errT} {
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != want.code || ce.Message() != want.msg {
				t.Errorf("role %q, %s: %v, want %v %q", role, name, err, want.code, want.msg)
			}
		}
	}
}

func TestAverage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		sum, count int32
		want       float64
	}{
		{0, 0, 0},
		{396, 24, 16.5},
		{7, 3, 2.3},
		{1, 3, 0.3},
		{3, 4, 0.8}, // 7.5 rounds up
		{1, 8, 0.1}, // 1.25
		{5, 2, 2.5},
		{0, 5, 0},
	} {
		if got := average(tc.sum, tc.count); got != tc.want {
			t.Errorf("average(%d, %d) = %v, want %v", tc.sum, tc.count, got, tc.want)
		}
	}
}

// The three queries that list countable past events must agree on what counts.
// sqlc has no macros, so the predicate is written three times; this holds the copies together.
func TestCountablePredicateIsTheSameInEveryQuery(t *testing.T) {
	src, err := os.ReadFile("../../../db/queries/buzz/chapter.sql")
	if err != nil {
		t.Fatal(err)
	}
	predicate := regexp.MustCompile(`(?s)\nWHERE e\."startsAt" < @now::timestamptz\n  AND \(sqlc\.narg.*?AND e\."archivedAt" IS NULL`)
	space := regexp.MustCompile(`\s+`)
	found := predicate.FindAllString(string(src), -1)
	if len(found) != 3 {
		t.Fatalf("found %d copies of the predicate, want 3 (attendance totals, series, turnout past)", len(found))
	}
	for i, p := range found {
		if got, want := space.ReplaceAllString(p, " "), space.ReplaceAllString(found[0], " "); got != want {
			t.Errorf("copy %d differs from copy 0:\n%s\n%s", i, got, want)
		}
	}
}
