// ports: tests/api/event-router.test.ts ("event.listAll check-in state",
// "event.getById check-in state"), tests/integration/round-trips.integration.test.ts
// (the two event.getById cases), tests/integration/check-in.integration.test.ts
// ("adminProcedure"), tests/integration/events-v2b.integration.test.ts (the
// series on the officer list, the waitlist on the detail), and
// tests/api/admin-actions.test.ts ("event.exportAttendance") with
// tests/integration/audit-log.integration.test.ts (the export's audit row).
package event

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func TestListAllCheckInState(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "old", startsAt: clock.Add(-3 * day)})
	f.event(spec{id: "now", startsAt: clock.Add(-60 * time.Second)})
	f.event(spec{id: "off", startsAt: clock.Add(-61 * time.Second), disabled: true})
	f.event(spec{id: "soon", startsAt: clock.Add(day)})

	res := listAll(t, f.as("officer"), nil, nil)

	// Newest start first.
	if got, want := idsOf(res.Events, (*buzzv1.EventListed).GetId), []string{"soon", "now", "off", "old"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	by := map[string]*buzzv1.EventListed{}
	for _, e := range res.Events {
		by[e.Id] = e
	}

	t.Run("reads closed for a past event whose stored flag is still true", func(t *testing.T) {
		for _, c := range []struct {
			id           string
			past, enable bool
		}{{"old", true, false}, {"now", false, true}, {"off", false, false}} {
			if e := by[c.id]; e.IsPast != c.past || e.CheckInEnabled != c.enable {
				t.Errorf("%s: isPast %v, checkInEnabled %v; want %v, %v", c.id, e.IsPast, e.CheckInEnabled, c.past, c.enable)
			}
		}
	})
	t.Run("flags an event more than two hours out as not open yet", func(t *testing.T) {
		if !by["soon"].NotYetOpen || by["now"].NotYetOpen {
			t.Errorf("notYetOpen: soon %v, now %v; want true, false", by["soon"].NotYetOpen, by["now"].NotYetOpen)
		}
		if got, want := by["soon"].OpensAt.AsTime(), clock.Add(day-2*hour); !got.Equal(want) {
			t.Errorf("opensAt = %v, want %v", got, want)
		}
	})
}

func TestListAllCountsAttendeesAndPages(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", startsAt: clock.Add(3 * day), description: "About it", location: "Klaus 1456", seats: 40})
	f.event(spec{id: "b", startsAt: clock.Add(2 * day)})
	f.event(spec{id: "c", startsAt: clock.Add(day), archived: true})
	f.checkIn("b", "ada", 10, clock.Add(-hour))
	f.checkIn("b", "bob", 10, clock.Add(-hour))

	res := listAll(t, f.as("officer"), nil, nil)
	if res.Total != 3 || len(res.Events) != 3 {
		t.Fatalf("total %d, %d events; want 3, 3", res.Total, len(res.Events))
	}
	a, b, c := res.Events[0], res.Events[1], res.Events[2]
	if a.Attendees != 0 || b.Attendees != 2 || c.Attendees != 0 {
		t.Errorf("attendees = %d, %d, %d; want 0, 2, 0 (an event nobody attended is 0, not 1)", a.Attendees, b.Attendees, c.Attendees)
	}
	if a.GetDescription() != "About it" || a.GetLocation() != "Klaus 1456" || a.GetMaxCheckIns() != 40 || a.ArchivedAt != nil {
		t.Errorf("event a = %v", a)
	}
	if b.Description != nil || b.Location != nil || b.MaxCheckIns != nil {
		t.Errorf("event b has NULL text and capacity, got %v", b)
	}
	if c.ArchivedAt == nil {
		t.Error("an archived event is still listed, with its archive time")
	}

	page := listAll(t, f.as("officer"), ptr(int32(1)), ptr(int32(1)))
	if len(page.Events) != 1 || page.Events[0].Id != "b" || page.Total != 3 {
		t.Errorf("limit 1 offset 1 = %v of total %d, want b of 3", idsOf(page.Events, (*buzzv1.EventListed).GetId), page.Total)
	}
}

func TestListAllDefaultsToFiftyAMember(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
	        SELECT 'e' || g, 'Event ' || g, $1::timestamptz + g * interval '1 minute', 'C' || g, 'officer' FROM generate_series(1, 55) g`, clock)
	res := listAll(t, f.as("officer"), nil, nil)
	if len(res.Events) != 50 || res.Total != 55 {
		t.Errorf("%d events of %d, want 50 of 55", len(res.Events), res.Total)
	}
}

func TestListAllRefusesLimitsOutsideTheRange(t *testing.T) {
	f := setup(t)
	for _, c := range []struct{ limit, offset *int32 }{
		{ptr(int32(0)), nil}, {ptr(int32(201)), nil}, {nil, ptr(int32(-1))},
	} {
		_, err := f.as("officer").ListAll(t.Context(), req(&buzzv1.EventServiceListAllRequest{Limit: c.limit, Offset: c.offset}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("limit %v offset %v: %v, want invalid_argument", c.limit, c.offset, err)
		}
	}
	if res := listAll(t, f.as("officer"), ptr(int32(200)), nil); res.Total != 0 {
		t.Errorf("limit 200 is allowed, got total %d", res.Total)
	}
}

// ports: events-v2b "says a series member is in a series on the officer list, and a one-off is not"
func TestListAllSaysWhichEventsAreInASeries(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "series", startsAt: clock.Add(2 * day)})
	f.event(spec{id: "lone", startsAt: clock.Add(day)})
	f.exec(`INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position") VALUES ('series', 'sr1', 'biweekly', 0)`)

	res := listAll(t, f.as("officer"), nil, nil)
	if s := res.Events[0].Series; s == nil || s.SeriesId != "sr1" || s.Cadence != buzzv1.EventCadence_EVENT_CADENCE_BIWEEKLY || s.Position != 0 {
		t.Errorf("series event: %v", res.Events[0].Series)
	}
	if res.Events[1].Series != nil {
		t.Errorf("a one-off has no series, got %v", res.Events[1].Series)
	}
}

// A preview runs this build against a database the migration has not reached:
// the officer list must still load, as one-offs.
func TestListAllLoadsWithoutTheSeriesTable(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	f.exec(`DROP TABLE buzz_event_series_member`)

	res := listAll(t, f.as("officer"), nil, nil)
	if len(res.Events) != 1 || res.Events[0].Series != nil {
		t.Errorf("events = %v", res.Events)
	}
	if d := getByID(t, f.as("officer"), "e"); d.Series != nil {
		t.Errorf("series = %v", d.Series)
	}
}

func TestGetByIdIsNotFoundForAMissingEvent(t *testing.T) {
	f := setup(t)
	_, err := f.as("officer").GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{Id: "no-such-event"}))
	rpctest.Refused(t, "getById", err, connect.CodeNotFound, "Event not found.")
}

func TestGetByIdReturnsTheEventWithItsRosterInOneCall(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "past", startsAt: clock.Add(-3 * day), description: "A talk", location: "CULC"})
	f.checkIn("past", "ada", 10, clock.Add(-3*day+time.Minute))
	f.checkInBy("past", "bob", "manual", 7, clock.Add(-3*day+2*time.Minute))

	d := getByID(t, f.as("officer"), "past")
	if d.Event.Id != "past" || d.Event.Title != "Event past" || d.Event.GetDescription() != "A talk" || d.Event.CreatedById != "officer" {
		t.Errorf("event = %v", d.Event)
	}
	if d.RosterTotal != 2 || len(d.Roster) != 2 || len(d.Rsvps) != 0 || len(d.Waitlist) != 0 {
		t.Fatalf("rosterTotal %d, roster %d, rsvps %d, waitlist %d", d.RosterTotal, len(d.Roster), len(d.Rsvps), len(d.Waitlist))
	}
	// Newest check-in first, with the member, method and points.
	bob, ada := d.Roster[0], d.Roster[1]
	if bob.UserId != "bob" || bob.Name != nil || bob.Email != "bob@gatech.edu" ||
		bob.Method != buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_MANUAL || bob.PointsEarned != 7 {
		t.Errorf("bob = %v", bob)
	}
	if ada.UserId != "ada" || ada.GetName() != "Ada Lovelace" || ada.Method != buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_CODE {
		t.Errorf("ada = %v", ada)
	}
	if d.Event.UpdatedAt != nil {
		t.Errorf("updatedAt is NULL until an edit, got %v", d.Event.UpdatedAt)
	}
}

// ports: event-router.test.ts "event.getById check-in state"
func TestGetByIdReadsClosedForAPastEventWhoseStoredFlagIsStillTrue(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "past", startsAt: clock.Add(-3 * day)})
	f.event(spec{id: "soon", startsAt: clock.Add(day)})

	past := getByID(t, f.as("officer"), "past")
	if !past.IsPast || past.Event.CheckInEnabled || past.NotYetOpen {
		t.Errorf("past: isPast %v, checkInEnabled %v, notYetOpen %v", past.IsPast, past.Event.CheckInEnabled, past.NotYetOpen)
	}
	soon := getByID(t, f.as("officer"), "soon")
	if soon.IsPast || !soon.Event.CheckInEnabled || !soon.NotYetOpen || !soon.OpensAt.AsTime().Equal(clock.Add(day-2*hour)) {
		t.Errorf("soon: isPast %v, checkInEnabled %v, notYetOpen %v, opensAt %v", soon.IsPast, soon.Event.CheckInEnabled, soon.NotYetOpen, soon.OpensAt.AsTime())
	}
}

func TestGetByIdListsRsvpsOldestFirstAndTheWaitlistInLineOrder(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day), seats: 1})
	f.rsvp("e", "bob", clock.Add(-3*hour))
	f.rsvp("e", "ada", clock.Add(-2*hour))
	// Two joined in the same instant: the user id breaks the tie.
	f.user("ada2", "MEMBER", "Ada Two")
	f.user("bea", "MEMBER", "Bea")
	f.wait("e", "cy", clock.Add(-hour))
	f.wait("e", "ada2", clock.Add(-2*hour))
	f.wait("e", "bea", clock.Add(-hour))

	d := getByID(t, f.as("officer"), "e")
	if got, want := idsOf(d.Rsvps, (*buzzv1.EventSignup).GetUserId), []string{"bob", "ada"}; !slices.Equal(got, want) {
		t.Errorf("rsvps = %v, want %v", got, want)
	}
	if got, want := idsOf(d.Waitlist, (*buzzv1.EventSignup).GetUserId), []string{"ada2", "bea", "cy"}; !slices.Equal(got, want) {
		t.Errorf("waitlist = %v, want %v", got, want)
	}
	if d.Rsvps[0].Name != nil || d.Rsvps[1].GetName() != "Ada Lovelace" || d.Rsvps[1].Email != "ada@gatech.edu" {
		t.Errorf("rsvps = %v", d.Rsvps)
	}
}

// A preview runs this build before its migration: the door list must still load.
func TestGetByIdLoadsWithoutTheWaitlistTable(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	f.exec(`DROP TABLE buzz_event_waitlist`)
	if d := getByID(t, f.as("officer"), "e"); len(d.Waitlist) != 0 {
		t.Errorf("waitlist = %v", d.Waitlist)
	}
}

func TestGetByIdPagesTheRoster(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(-day)})
	for i, id := range f.users(5) {
		f.checkIn("e", id, 10, clock.Add(-time.Duration(i)*time.Minute))
	}
	res, err := f.as("officer").GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{Id: "e", Limit: ptr(int32(2)), Offset: ptr(int32(1))}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := idsOf(res.Msg.Roster, (*buzzv1.EventCheckInRow).GetUserId), []string{"u2", "u3"}; !slices.Equal(got, want) || res.Msg.RosterTotal != 5 {
		t.Errorf("roster = %v of %d, want %v of 5", got, res.Msg.RosterTotal, want)
	}
	for _, c := range []struct{ limit, offset *int32 }{{ptr(int32(0)), nil}, {ptr(int32(501)), nil}, {nil, ptr(int32(-1))}} {
		_, err := f.as("officer").GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{Id: "e", Limit: c.limit, Offset: c.offset}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("limit %v offset %v: %v, want invalid_argument", c.limit, c.offset, err)
		}
	}
	if _, err := f.as("officer").GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty id: %v, want invalid_argument", err)
	}
}

// ports: check-in.integration "adminProcedure": refuses a MEMBER session with
// FORBIDDEN, admits an ADMIN session, refuses a caller with no session.
func TestOfficerReadsRefuseMembersAndAnonymousCallers(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})

	for who, id := range map[string]string{"a member": "ada", "an anonymous caller": ""} {
		c := f.anonymous()
		code, message := connect.CodeUnauthenticated, "UNAUTHORIZED"
		if id != "" {
			c, code, message = f.as(id), connect.CodePermissionDenied, "Officer access required."
		}
		_, err := c.ListAll(t.Context(), req(&buzzv1.EventServiceListAllRequest{}))
		rpctest.Refused(t, who+" listAll", err, code, message)
		_, err = c.GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{Id: "e"}))
		rpctest.Refused(t, who+" getById", err, code, message)
		_, err = c.ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "e"}))
		rpctest.Refused(t, who+" exportAttendance", err, code, message)
	}
	// Refused before anything was read, so before anything was written.
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows after refused exports", n)
	}
	if n := f.count(`SELECT count(*) FROM buzz_rate_limit`); n != 0 {
		t.Errorf("%d rate limit rows after refused exports: a member spent an officer's tokens", n)
	}
	if res := listAll(t, f.as("officer"), nil, nil); len(res.Events) != 1 {
		t.Errorf("an officer is admitted, got %v", res.Events)
	}
}

// ---------------------------------------------------------------- the export

func attendanceDesk(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.event(spec{id: "e1", title: "GBM 3", startsAt: clock.Add(-day)})
	return f
}

func exportOf(t *testing.T, f *fixture, id string) *buzzv1.EventServiceExportAttendanceResponse {
	t.Helper()
	res, err := f.as("officer").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func TestExportAttendanceReturnsTheRosterAndReportsItAsUntruncatedBelowTheCap(t *testing.T) {
	f := attendanceDesk(t)
	f.checkIn("e1", "ada", 10, clock.Add(-2*hour))
	f.checkInBy("e1", "bob", "manual", 5, clock.Add(-hour))

	res := exportOf(t, f, "e1")
	if res.Truncated || len(res.Rows) != 2 {
		t.Fatalf("truncated %v, %d rows", res.Truncated, len(res.Rows))
	}
	bob, ada := res.Rows[0], res.Rows[1] // newest first
	if bob.UserId != "bob" || bob.Name != nil || bob.Email != "bob@gatech.edu" || bob.PointsEarned != 5 ||
		bob.Method != buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_MANUAL || !bob.CheckedInAt.AsTime().Equal(clock.Add(-hour)) {
		t.Errorf("bob = %v", bob)
	}
	if ada.UserId != "ada" || ada.GetName() != "Ada Lovelace" {
		t.Errorf("ada = %v", ada)
	}
}

type auditRow struct {
	actor, action, targetType, targetID, targetLabel, before, after *string
}

func auditRows(t *testing.T, f *fixture) (rows []auditRow) {
	t.Helper()
	res, err := f.pool.Query(t.Context(), `SELECT "actorId", action, "targetType", "targetId", "targetLabel", before::text, after::text FROM buzz_audit_log ORDER BY at`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	for res.Next() {
		var r auditRow
		if err := res.Scan(&r.actor, &r.action, &r.targetType, &r.targetID, &r.targetLabel, &r.before, &r.after); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestExportAttendanceLogsTheExportWithTheEventTheRowCountAndWhetherItWasCutOff(t *testing.T) {
	f := attendanceDesk(t)
	f.checkIn("e1", "ada", 10, clock.Add(-2*hour))
	f.checkIn("e1", "bob", 10, clock.Add(-hour))
	exportOf(t, f, "e1")

	rows := auditRows(t, f)
	if len(rows) != 1 {
		t.Fatalf("%d audit rows, want 1", len(rows))
	}
	r := rows[0]
	if *r.actor != "officer" || *r.action != "export.attendance" || *r.targetType != "event" || *r.targetID != "e1" ||
		*r.targetLabel != "GBM 3" || r.before != nil || *r.after != `{"rows": 2, "truncated": false}` {
		t.Errorf("audit row = actor %s, action %s, target %s %s %q, before %v, after %s",
			*r.actor, *r.action, *r.targetType, *r.targetID, *r.targetLabel, r.before, *r.after)
	}
}

func TestExportAttendanceLogsNothingWhenTheEventDoesNotExist(t *testing.T) {
	f := attendanceDesk(t)
	_, err := f.as("officer").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "missing"}))
	rpctest.Refused(t, "export", err, connect.CodeNotFound, "Event not found.")
	if rows := auditRows(t, f); len(rows) != 0 {
		t.Errorf("%d audit rows for an export that found nothing", len(rows))
	}
}

func TestExportAttendanceFlagsTruncationOnceTheQueryComesBackFull(t *testing.T) {
	f := attendanceDesk(t)
	f.users(5001)
	f.exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt")
	        SELECT 'e1', 'u' || g, 10, $1::timestamptz + g * interval '1 second' FROM generate_series(1, 5000) g`, clock)

	res := exportOf(t, f, "e1")
	if !res.Truncated || len(res.Rows) != 5000 {
		t.Errorf("5000 check-ins: truncated %v, %d rows; want true, 5000", res.Truncated, len(res.Rows))
	}
	// Newest first, so the cut drops the oldest.
	if res.Rows[0].UserId != "u5000" {
		t.Errorf("first row = %s, want u5000", res.Rows[0].UserId)
	}
	if after := *auditRows(t, f)[0].after; after != `{"rows": 5000, "truncated": true}` {
		t.Errorf("audit after = %s", after)
	}

	// One fewer is the whole list: truncated is when the query came back full.
	f.exec(`DELETE FROM buzz_event_check_in WHERE "userId" = 'u1'`)
	if res := exportOf(t, f, "e1"); res.Truncated || len(res.Rows) != 4999 {
		t.Errorf("4999 check-ins: truncated %v, %d rows; want false, 4999", res.Truncated, len(res.Rows))
	}
}

func TestExportAttendanceRateLimitsRepeatExportsPerOfficerUnderTheSharedKey(t *testing.T) {
	f := attendanceDesk(t)
	f.user("olga", "ADMIN", "Olga")
	exportOf(t, f, "e1")
	if n := f.count(`SELECT count FROM buzz_rate_limit WHERE key = 'export-attendance:officer'`); n != 1 {
		t.Fatalf("count = %d under export-attendance:officer", n)
	}
	// The limit is 5 a minute: put the window at it instead of spending 4 calls.
	f.exec(`UPDATE buzz_rate_limit SET count = 5 WHERE key = 'export-attendance:officer'`)

	_, err := f.as("officer").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "e1"}))
	rpctest.Refused(t, "the sixth export", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	// A refused export is not logged, and another officer's window is their own.
	if rows := auditRows(t, f); len(rows) != 1 {
		t.Errorf("%d audit rows, want the first export's only", len(rows))
	}
	if _, err := f.as("olga").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "e1"})); err != nil {
		t.Errorf("another officer's export: %v", err)
	}
	// The token is taken before the event is looked up, as in the TypeScript.
	f.exec(`UPDATE buzz_rate_limit SET count = 5 WHERE key = 'export-attendance:olga'`)
	_, err = f.as("olga").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "missing"}))
	rpctest.Refused(t, "a missing event over the limit", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
}

func TestExportAttendanceTakesATokenEvenForAMissingEvent(t *testing.T) {
	f := attendanceDesk(t)
	_, _ = f.as("officer").ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: "missing"}))
	if n := f.count(`SELECT count FROM buzz_rate_limit WHERE key = 'export-attendance:officer'`); n != 1 {
		t.Errorf("count = %d, want 1: the token comes before the lookup", n)
	}
}

// ports: audit-log.integration "the attendance export logs the event and the row count"
func TestExportAttendanceAuditRowIsTheOneTheTypeScriptWrites(t *testing.T) {
	f := attendanceDesk(t)
	f.checkInBy("e1", "ada", "manual", 10, clock.Add(-hour))
	exportOf(t, f, "e1")
	var n int
	f.scan(`SELECT count(*) FROM buzz_audit_log WHERE "actorId" = 'officer' AND action = 'export.attendance'
	        AND "targetType" = 'event' AND "targetId" = 'e1' AND after = '{"rows": 1, "truncated": false}'::jsonb`, nil, &n)
	if n != 1 {
		t.Errorf("%d matching audit rows, want 1", n)
	}
}
