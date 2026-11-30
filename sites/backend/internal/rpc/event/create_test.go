// ports: tests/integration/events-v2b.integration.test.ts ("recurring events"),
// tests/api/event-router.test.ts ("eventInput (through event.create)"),
// tests/api/series.test.ts through the handler, and the "event.create" and
// "event.create_series" rows of tests/integration/audit-log.integration.test.ts.
package event

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/series"
)

func weekly(count int32) *buzzv1.EventRepeat {
	return &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_WEEKLY, Count: &count}
}

func TestCreateExpandsAWeeklySeriesIntoRealEventsWithOneAuditRow(t *testing.T) {
	f := setup(t)
	first := clock.Add(3 * day)
	r := newEvent("weekly")
	r.StartsAt, r.MaxCheckIns, r.Repeat = stamp(first), ptr(int32(25)), weekly(4)
	created := create(t, f.as("officer"), r)

	if created.Occurrences != 4 {
		t.Errorf("occurrences = %d, want 4", created.Occurrences)
	}
	rows := f.occurrences(created.Id)
	if len(rows) != 4 || rows[0].ID != created.Id {
		t.Fatalf("series = %+v, want 4 events, the first of them the answer", rows)
	}
	for i, o := range rows {
		if o.Position != i {
			t.Errorf("occurrence %d is at position %d", i, o.Position)
		}
		// A week, give or take the hour a clock change moves it.
		if i > 0 {
			if gap := o.StartsAt.Sub(rows[i-1].StartsAt) - 7*day; gap < -hour || gap > hour {
				t.Errorf("occurrence %d is %v from a week after the one before", i, gap)
			}
		}
		if o.Seats != 25 {
			t.Errorf("occurrence %d has %d seats, want 25", i, o.Seats)
		}
	}
	if !rows[0].StartsAt.Equal(first) {
		t.Errorf("first starts %v, want %v", rows[0].StartsAt, first)
	}

	// Real rows: each has its own key, and the officer made it.
	keys := map[string]bool{}
	for _, o := range rows {
		keys[f.storedKey(o.ID)] = true
	}
	if len(keys) != 4 {
		t.Errorf("%d distinct keys of 4 events", len(keys))
	}
	if n := f.count(`SELECT count(*) FROM buzz_event WHERE "createdById" = 'officer' AND "updatedAt" IS NOT NULL`); n != 4 {
		t.Errorf("%d events made by the officer with updatedAt, want 4", n)
	}

	logged := f.audit("event.create_series", created.Id)
	if len(logged) != 1 {
		t.Fatalf("%d audit rows, want one for the lot", len(logged))
	}
	a := logged[0]
	if a.Actor != "officer" || a.TargetType != "event" || a.Label != "weekly" {
		t.Errorf("audit row = %+v", a)
	}
	if a.After["cadence"] != "weekly" || a.After["occurrences"] != float64(4) || a.After["seats"] != float64(25) || a.After["points"] != float64(10) {
		t.Errorf("after = %v", a.After)
	}
	if a.After["startsAt"] != iso(first) || a.After["lastStartsAt"] != iso(rows[3].StartsAt) {
		t.Errorf("after = %v, want the first and the last start", a.After)
	}
	// No key in the log or the answer.
	for _, o := range rows {
		if strings.Contains(fmt.Sprint(a.After), f.storedKey(o.ID)) {
			t.Errorf("the audit row holds the key of %s", o.ID)
		}
	}
}

func TestCreateRepeatsEveryTwoWeeksUntilAnEndDate(t *testing.T) {
	f := setup(t)
	first := clock.Add(2 * day)
	r := newEvent("biweekly")
	r.StartsAt = stamp(first)
	r.Repeat = &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_BIWEEKLY, Until: stamp(first.Add(29 * day))}
	// Day 0, 14, 28 are in; 42 is out.
	if got := create(t, f.as("officer"), r).Occurrences; got != 3 {
		t.Errorf("occurrences = %d, want 3", got)
	}
}

func TestCreateRefusesARepeatThatIsNotOneOfCountAndEndDate(t *testing.T) {
	f := setup(t)
	officer := f.as("officer")
	until := stamp(clock.Add(30 * day))
	for _, c := range []struct {
		name    string
		repeat  *buzzv1.EventRepeat
		message string
	}{
		{"both", &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_WEEKLY, Count: ptr(int32(3)), Until: until}, "Say how many times it repeats, or the date it ends, not both."},
		{"neither", &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_WEEKLY}, "Say how many times it repeats, or the date it ends, not both."},
		{"27 times", weekly(27), ""},
		{"once", weekly(1), ""},
		{"no cadence", &buzzv1.EventRepeat{Count: ptr(int32(3))}, ""},
		{"an end date that leaves one event", &buzzv1.EventRepeat{Cadence: buzzv1.EventCadence_EVENT_CADENCE_WEEKLY, Until: stamp(clock.Add(day + time.Hour))}, "That end date leaves only one event. Pick a later date."},
	} {
		r := newEvent(c.name)
		r.Repeat = c.repeat
		_, err := officer.Create(t.Context(), req(r))
		code := connect.CodeInvalidArgument
		failedWith(t, c.name, err, code, c.message)
	}
	if n := f.count(`SELECT count(*) FROM buzz_event`); n != 0 {
		t.Errorf("%d events were made by refused requests", n)
	}
}

// ports: tests/api/series.test.ts "repeats weekly at the same wall-clock time
// across a clock change", through what is stored.
func TestCreateKeepsTheAtlantaWallClockTimeAcrossAClockChange(t *testing.T) {
	f := setup(t)
	for _, c := range []struct {
		name    string
		clock   time.Time
		first   time.Time
		cadence buzzv1.EventCadence
		want    []string
	}{
		{"the clocks go back", time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC), time.Date(2026, 10, 28, 23, 0, 0, 0, time.UTC), buzzv1.EventCadence_EVENT_CADENCE_WEEKLY,
			[]string{"2026-10-28T23:00:00.000Z", "2026-11-05T00:00:00.000Z", "2026-11-12T00:00:00.000Z", "2026-11-19T00:00:00.000Z"}},
		{"the clocks go forward", time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC), time.Date(2027, 3, 4, 0, 30, 0, 0, time.UTC), buzzv1.EventCadence_EVENT_CADENCE_WEEKLY,
			[]string{"2027-03-04T00:30:00.000Z", "2027-03-11T00:30:00.000Z", "2027-03-17T23:30:00.000Z", "2027-03-24T23:30:00.000Z"}},
		{"every two weeks across the change", time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC), time.Date(2026, 10, 28, 23, 0, 0, 0, time.UTC), buzzv1.EventCadence_EVENT_CADENCE_BIWEEKLY,
			[]string{"2026-10-28T23:00:00.000Z", "2026-11-12T00:00:00.000Z", "2026-11-26T00:00:00.000Z", "2026-12-10T00:00:00.000Z"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.svc.clock = func() time.Time { return c.clock }
			r := newEvent(c.name)
			r.StartsAt = stamp(c.first)
			r.Repeat = &buzzv1.EventRepeat{Cadence: c.cadence, Count: ptr(int32(4))}
			created := create(t, f.as("officer"), r)
			var got []string
			for _, o := range f.occurrences(created.Id) {
				got = append(got, iso(o.StartsAt))
				if h := series.ToLocal(o.StartsAt).Hour; h != series.ToLocal(c.first).Hour {
					t.Errorf("an occurrence reads %d o'clock in Atlanta, the first %d", h, series.ToLocal(c.first).Hour)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("starts = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCreateAOneOffIsOneEventAndOneAuditRow(t *testing.T) {
	f := setup(t)
	r := newEvent("Dinner")
	created := create(t, f.as("officer"), r)

	if created.Occurrences != 1 || created.Title != "Dinner" || created.PointsValue != 10 || !created.CheckInEnabled ||
		created.MaxCheckIns != nil || created.Description != nil || created.Location != nil || created.ArchivedAt != nil ||
		created.CurrentCheckIns != 0 || created.CreatedById != "officer" || created.UpdatedAt == nil || created.CreatedAt == nil {
		t.Errorf("created = %v", created)
	}
	if got := len(f.occurrences(created.Id)); got != 1 {
		t.Errorf("%d events", got)
	}
	if n := f.count(`SELECT count(*) FROM buzz_event_series_member`); n != 0 {
		t.Errorf("a one-off is in %d series", n)
	}
	if stored := f.storedKey(created.Id); len(stored) != checkincode.KeyLength || strings.Trim(stored, checkincode.Alphabet) != "" {
		t.Errorf("stored = %q", stored)
	}
	logged := f.audit("event.create", created.Id)
	if len(logged) != 1 || logged[0].After["seats"] != "no limit" || logged[0].After["points"] != float64(10) ||
		logged[0].After["startsAt"] != iso(clock.Add(day)) || logged[0].Before != nil || logged[0].Label != "Dinner" {
		t.Errorf("audit rows = %+v", logged)
	}
	if _, series := logged[0].After["cadence"]; series {
		t.Errorf("a one-off logs a cadence: %v", logged[0].After)
	}
}

// ports: event-router.test.ts "eventInput (through event.create)"
func TestCreateReadsTheFormAsEventInputDoes(t *testing.T) {
	f := setup(t)
	officer := f.as("officer")
	refused := func(name string, r *buzzv1.EventServiceCreateRequest, wantMessage string) {
		t.Helper()
		_, err := officer.Create(t.Context(), req(r))
		failedWith(t, name, err, connect.CodeInvalidArgument, "")
		if wantMessage != "" && (err == nil || !strings.Contains(err.Error(), wantMessage)) {
			t.Errorf("%s: %v does not say %q", name, err, wantMessage)
		}
	}
	with := func(edit func(*buzzv1.EventServiceCreateRequest)) *buzzv1.EventServiceCreateRequest {
		r := newEvent("Fall Kickoff")
		edit(r)
		return r
	}

	t.Run("rejects a points value outside 0..100", func(t *testing.T) {
		refused("-1", with(func(r *buzzv1.EventServiceCreateRequest) { r.PointsValue = ptr(int32(-1)) }), "")
		refused("101", with(func(r *buzzv1.EventServiceCreateRequest) { r.PointsValue = ptr(int32(101)) }), "")
		refused("unset", with(func(r *buzzv1.EventServiceCreateRequest) { r.PointsValue = nil }), "")
	})
	t.Run("rejects a fractional points value", func(t *testing.T) {
		// Points are summed into a member's total; a fraction there is a
		// rounding argument nobody wants to have.
		reply := f.srv.Post(t, buzzv1connect.EventServiceCreateProcedure, "officer", "ADMIN",
			`{"title":"x","startsAt":"2026-12-01T00:00:00Z","pointsValue":2.5}`)
		if reply.Status != 400 {
			t.Errorf("status %d, body %v", reply.Status, reply.Body)
		}
	})
	t.Run("accepts both ends of the points range", func(t *testing.T) {
		for _, p := range []int32{0, 100} {
			if got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.PointsValue = ptr(p) })).PointsValue; got != p {
				t.Errorf("points = %d, want %d", got, p)
			}
		}
	})
	t.Run("rejects a blank title, and one of white space alone", func(t *testing.T) {
		// trim() runs before min(1): without that ordering an event ships with an
		// invisible name and cannot be told apart from any other in the list.
		for _, title := range []string{"", "   \t \n ", "\u00a0\ufeff\u2003"} {
			refused(fmt.Sprintf("%q", title), with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = title }), "Too small: expected string to have >=1 characters")
		}
	})
	t.Run("rejects a title over 200 characters and accepts exactly 200", func(t *testing.T) {
		refused("201", with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = strings.Repeat("a", 201) }), "Too big: expected string to have <=200 characters")
		if got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = strings.Repeat("a", 200) })).Title; len(got) != 200 {
			t.Errorf("title has %d characters", len(got))
		}
	})
	t.Run("counts characters as zod does, in code points: an emoji is one", func(t *testing.T) {
		// "\U0001F389".length is 2 in JavaScript, and zod 4 still counts one.
		party := "\U0001F389"
		refused("201 emoji", with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = strings.Repeat(party, 201) }), "<=200")
		create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = strings.Repeat(party, 200) }))
		refused("1001 emoji", with(func(r *buzzv1.EventServiceCreateRequest) { r.Description = ptr(strings.Repeat(party, 1001)) }), "<=1000")
		refused("201 emoji of a place", with(func(r *buzzv1.EventServiceCreateRequest) { r.Location = ptr(strings.Repeat(party, 201)) }), "<=200")
		got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) {
			r.Description, r.Location = ptr(strings.Repeat(party, 1000)), ptr(strings.Repeat(party, 200))
		}))
		if utf8.RuneCountInString(got.GetDescription()) != 1000 || utf8.RuneCountInString(got.GetLocation()) != 200 {
			t.Errorf("stored %d and %d characters", utf8.RuneCountInString(got.GetDescription()), utf8.RuneCountInString(got.GetLocation()))
		}
	})
	t.Run("stores the title trimmed", func(t *testing.T) {
		if got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.Title = "  Fall Kickoff \u00a0" })).Title; got != "Fall Kickoff" {
			t.Errorf("title = %q", got)
		}
	})
	t.Run("trims the description and the place, and keeps what trims to nothing", func(t *testing.T) {
		got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) {
			r.Description, r.Location = ptr("  Boba and resumes "), ptr("   ")
		}))
		// zod keeps "" where it was given, so the column holds "" and not NULL.
		if got.Description == nil || *got.Description != "Boba and resumes" || got.Location == nil || *got.Location != "" {
			t.Errorf("description %v, location %v", got.Description, got.Location)
		}
	})
	t.Run("rejects a description over 1000 and a place over 200", func(t *testing.T) {
		refused("description", with(func(r *buzzv1.EventServiceCreateRequest) { r.Description = ptr(strings.Repeat("d", 1001)) }), "<=1000")
		refused("location", with(func(r *buzzv1.EventServiceCreateRequest) { r.Location = ptr(strings.Repeat("l", 201)) }), "<=200")
		create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) {
			r.Description, r.Location = ptr(strings.Repeat("d", 1000)), ptr(strings.Repeat("l", 200))
		}))
	})
	t.Run("says every problem of the form at once", func(t *testing.T) {
		_, err := officer.Create(t.Context(), req(with(func(r *buzzv1.EventServiceCreateRequest) {
			r.Title, r.Description = "", ptr(strings.Repeat("d", 1001))
		})))
		failedWith(t, "two problems", err, connect.CodeInvalidArgument, "")
		if err == nil || !strings.Contains(err.Error(), ">=1") || !strings.Contains(err.Error(), "<=1000") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("rejects a negative or zero capacity", func(t *testing.T) {
		refused("-1", with(func(r *buzzv1.EventServiceCreateRequest) { r.MaxCheckIns = ptr(int32(-1)) }), "")
		// Zero is not "uncapped", it is an event nobody can enter; unset is.
		refused("0", with(func(r *buzzv1.EventServiceCreateRequest) { r.MaxCheckIns = ptr(int32(0)) }), "")
		refused("10001", with(func(r *buzzv1.EventServiceCreateRequest) { r.MaxCheckIns = ptr(int32(10001)) }), "")
		if got := create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.MaxCheckIns = ptr(int32(10000)) })).MaxCheckIns; got == nil || *got != 10000 {
			t.Errorf("capacity = %v", got)
		}
	})
	t.Run("treats an omitted capacity as uncapped", func(t *testing.T) {
		got := create(t, officer, newEvent("uncapped"))
		if got.MaxCheckIns != nil {
			t.Errorf("capacity = %v, want none", got.MaxCheckIns)
		}
		var isNull bool
		f.scan(`SELECT "maxCheckIns" IS NULL FROM buzz_event WHERE id = $1`, []any{got.Id}, &isNull)
		if !isNull {
			t.Error("the column is not NULL")
		}
	})
	t.Run("rejects a start more than two years from now, either way", func(t *testing.T) {
		const message = "Event start must be within two years of today."
		refused("ahead", with(func(r *buzzv1.EventServiceCreateRequest) { r.StartsAt = stamp(clock.Add(2*365*day + 13*time.Hour)) }), message)
		refused("behind", with(func(r *buzzv1.EventServiceCreateRequest) { r.StartsAt = stamp(clock.Add(-2*365*day - 13*time.Hour)) }), message)
		for _, ok := range []time.Duration{2*365*day + 11*hour, -2*365*day - 11*hour, 0} {
			create(t, officer, with(func(r *buzzv1.EventServiceCreateRequest) { r.StartsAt = stamp(clock.Add(ok)) }))
		}
	})
	t.Run("rejects a start that is not a date rather than storing Invalid Date", func(t *testing.T) {
		reply := f.srv.Post(t, buzzv1connect.EventServiceCreateProcedure, "officer", "ADMIN", `{"title":"x","startsAt":"next tuesday","pointsValue":1}`)
		if reply.Status != 400 {
			t.Errorf("status %d, body %v", reply.Status, reply.Body)
		}
		refused("no start", with(func(r *buzzv1.EventServiceCreateRequest) { r.StartsAt = nil }), "")
	})
	t.Run("never lets the request body choose the key or the creator", func(t *testing.T) {
		// A credential and audit data: the key is drawn here and the creator is the
		// session's, whatever the body says.
		reply := f.srv.Post(t, buzzv1connect.EventServiceCreateProcedure, "officer", "ADMIN",
			`{"title":"x","startsAt":"2026-12-01T00:00:00Z","pointsValue":1,"checkInCode":"AAAAAAAA","createdById":"somebody-else","currentCheckIns":999}`)
		if reply.Status != 200 {
			t.Fatalf("status %d, body %v", reply.Status, reply.Body)
		}
		id, _ := reply.Body["id"].(string)
		var by string
		var current int
		f.scan(`SELECT "createdById", "currentCheckIns" FROM buzz_event WHERE id = $1`, []any{id}, &by, &current)
		if by != "officer" || current != 0 || f.storedKey(id) == "AAAAAAAA" {
			t.Errorf("created by %q with %d check-ins and the key %q", by, current, f.storedKey(id))
		}
	})
}

func TestCreateDrawsAnotherKeyWhenOneIsTaken(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "taken", key: "TAKEN234", startsAt: clock.Add(day)})
	draws := []string{"TAKEN234", "TAKEN234", "FREE2345"}
	f.svc.newKey = func() (string, error) {
		k := draws[0]
		if len(draws) > 1 {
			draws = draws[1:]
		}
		return k, nil
	}
	created := create(t, f.as("officer"), newEvent("collides"))
	if got := f.storedKey(created.Id); got != "FREE2345" {
		t.Errorf("stored key = %q, want the third draw", got)
	}

	// Five draws that are all taken: it gives up, with the words of the TypeScript.
	f.svc.newKey = func() (string, error) { return "TAKEN234", nil }
	_, err := f.as("officer").Create(t.Context(), req(newEvent("never")))
	failedWith(t, "five taken keys", err, connect.CodeInternal, "Could not create that event.")
	if n := f.count(`SELECT count(*) FROM buzz_event WHERE title = 'never'`); n != 0 {
		t.Errorf("%d events made by a request that gave up", n)
	}
}

func TestCreateWritesNothingWhenTheAuditRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.refuse("buzz_audit_log", `action LIKE 'event.create%'`)
	r := newEvent("rolled back")
	r.Repeat = weekly(3)
	_, err := f.as("officer").Create(t.Context(), req(r))
	if err == nil {
		t.Fatal("the create went through")
	}
	if n := f.count(`SELECT count(*) FROM buzz_event`) + f.count(`SELECT count(*) FROM buzz_event_series_member`); n != 0 {
		t.Errorf("%d rows left behind by a create that failed", n)
	}
}

// The writes are the officer's: a member is refused on every method, and nobody
// signed out gets in. Neither leaves a row behind.
func TestEveryWriteRefusesAMemberAndASignedOutCaller(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	f.user("victim", "MEMBER", "Vic")
	f.checkIn("e", "victim", 10, clock)

	yes := true
	for name, call := range map[string]func(c buzzv1connect.EventServiceClient) error{
		"Create": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.Create(t.Context(), req(newEvent("x")))
			return err
		},
		"Update": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.Update(t.Context(), req(&buzzv1.EventServiceUpdateRequest{Id: "e", Title: "x", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(1))}))
			return err
		},
		"SetCheckInEnabled": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.SetCheckInEnabled(t.Context(), req(&buzzv1.EventServiceSetCheckInEnabledRequest{Id: "e", Enabled: &yes}))
			return err
		},
		"SetArchived": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.SetArchived(t.Context(), req(&buzzv1.EventServiceSetArchivedRequest{Id: "e", Archived: &yes}))
			return err
		},
		"RegenerateCode": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "e"}))
			return err
		},
		"PresentCode": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "e"}))
			return err
		},
		"ManualCheckIn": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.ManualCheckIn(t.Context(), req(&buzzv1.EventServiceManualCheckInRequest{EventId: "e", Email: "cy@gatech.edu"}))
			return err
		},
		"RemoveCheckIn": func(c buzzv1connect.EventServiceClient) error {
			_, err := c.RemoveCheckIn(t.Context(), req(&buzzv1.EventServiceRemoveCheckInRequest{EventId: "e", UserId: "victim"}))
			return err
		},
	} {
		failedWith(t, name+" as a member", call(f.as("ada")), connect.CodePermissionDenied, "")
		failedWith(t, name+" signed out", call(f.anonymous()), connect.CodeUnauthenticated, "")
	}

	// Nothing was written: no event, no key, no check-in, no row of any log.
	for table, want := range map[string]int{"buzz_event": 1, "buzz_event_check_in": 1, "buzz_audit_log": 0, "buzz_points_ledger": 0, "buzz_rate_limit": 0} {
		if n := f.count(`SELECT count(*) FROM ` + table); n != want {
			t.Errorf("%s has %d rows, want %d", table, n, want)
		}
	}
	if key := f.storedKey("e"); key != "Ke" {
		t.Errorf("the key is %q: a refused call changed it", key)
	}
}
