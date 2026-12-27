// ports: tests/api/event-router.test.ts ("event.update"), tests/integration/
// events-v2b.integration.test.ts (the edits of a series, and the waitlist when an
// officer raises the seats), tests/integration/notifications.integration.test.ts
// ("event changes"), and the "event.update" and "event.update_series" rows of
// tests/integration/audit-log.integration.test.ts.
package event

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/series"
)

const (
	future = buzzv1.EventScope_EVENT_SCOPE_FUTURE
	one    = buzzv1.EventScope_EVENT_SCOPE_ONE
)

// optOut switches a member's event emails off.
func (f *fixture) optOut(id string) {
	f.t.Helper()
	f.exec(`INSERT INTO buzz_notification_preference ("userId", "eventEmails") VALUES ($1, false)`, id)
}

// startsAtProbe is what a message or a post asks the database for as it goes out:
// when the event starts, in milliseconds. It runs on the sender's goroutine, so it
// cannot fail the test.
func (f *fixture) startsAtProbe(id string) func() any {
	return func() any {
		var at time.Time
		if err := f.pool.QueryRow(context.Background(), `SELECT "startsAt" FROM buzz_event WHERE id = $1`, id).Scan(&at); err != nil {
			return err.Error()
		}
		return at.UnixMilli()
	}
}

func (f *fixture) createdAt(eventID, userID string) (at time.Time) {
	f.t.Helper()
	f.scan(`SELECT "createdAt" FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2`, []any{eventID, userID}, &at)
	return at
}

func TestUpdateWritesAnExplicitNullForEveryOmittedNullableColumn(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day), description: "About it", location: "Klaus 1456", seats: 5})

	// The regression: an update that leaves a field out must clear the column,
	// not keep the old text that members still read.
	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{
		Id: "e", Title: "Event e", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)),
	})
	if res.Description != nil || res.Location != nil || res.MaxCheckIns != nil {
		t.Errorf("answer = %v", res)
	}
	var d, l, m bool
	f.scan(`SELECT description IS NULL, location IS NULL, "maxCheckIns" IS NULL FROM buzz_event WHERE id = 'e'`, nil, &d, &l, &m)
	if !d || !l || !m {
		t.Errorf("NULL: description %v, location %v, seats %v; want all", d, l, m)
	}
}

func TestUpdatePassesSuppliedValuesThrough(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{
		Id: "e", Title: "  New title ", Description: ptr("Boba and resumes"), Location: ptr("Klaus 1443"),
		StartsAt: stamp(clock.Add(2 * day)), PointsValue: ptr(int32(25)), MaxCheckIns: ptr(int32(60)),
	})
	if res.Title != "New title" || res.GetDescription() != "Boba and resumes" || res.GetLocation() != "Klaus 1443" ||
		res.PointsValue != 25 || res.GetMaxCheckIns() != 60 || !res.StartsAt.AsTime().Equal(clock.Add(2*day)) {
		t.Errorf("answer = %v", res)
	}
	if res.Id != "e" || res.CreatedById != "officer" || res.UpdatedAt == nil || res.Occurrences != 1 || res.Promoted != 0 {
		t.Errorf("answer = %v", res)
	}
	// The key is the officer's to read from the projector, never from here.
	if strings.Contains(res.String(), "KEe") {
		t.Errorf("the answer holds the key: %v", res)
	}
}

// The uncapped check-in path leaves currentCheckIns untouched, so the moment a
// capacity is added the counter may be stale and the gate it feeds would admit
// past the limit. Adding a capacity has to recount.
func TestUpdateRecountsCheckInsWhenACapacityIsSet(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	f.checkIn("e", "ada", 10, clock)
	f.checkIn("e", "bob", 10, clock)
	f.checkIn("e", "cy", 10, clock)
	f.exec(`UPDATE buzz_event SET "currentCheckIns" = 7`)
	officer := f.as("officer")
	edit := func(seats *int32) *buzzv1.EventServiceUpdateResponse {
		return update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "e", Title: "Event e", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: seats})
	}

	if got := edit(nil).CurrentCheckIns; got != 7 {
		t.Errorf("an event that stays uncapped has its counter changed to %d", got)
	}
	// Recounted under the row lock, from the rows that exist.
	if got := edit(ptr(int32(60))).CurrentCheckIns; got != 3 {
		t.Errorf("the counter is %d after a capacity is set, want the 3 check-ins", got)
	}
}

func TestUpdateIsNotFoundForAnEventThatDoesNotExist(t *testing.T) {
	f := setup(t)
	_, err := f.as("officer").Update(t.Context(), req(&buzzv1.EventServiceUpdateRequest{Id: "nope", Title: "x", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(1))}))
	failedWith(t, "a missing event", err, connect.CodeNotFound, "Event not found.")
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows for an edit that found nothing", n)
	}
}

func TestUpdateReadsTheFormAsEventInputDoes(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	officer := f.as("officer")
	for name, edit := range map[string]func(*buzzv1.EventServiceUpdateRequest){
		"a blank title":    func(r *buzzv1.EventServiceUpdateRequest) { r.Title = " \t " },
		"a long title":     func(r *buzzv1.EventServiceUpdateRequest) { r.Title = strings.Repeat("a", 201) },
		"a start too far":  func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(clock.Add(3 * 365 * day)) },
		"no id":            func(r *buzzv1.EventServiceUpdateRequest) { r.Id = "" },
		"negative points":  func(r *buzzv1.EventServiceUpdateRequest) { r.PointsValue = ptr(int32(-1)) },
		"zero seats":       func(r *buzzv1.EventServiceUpdateRequest) { r.MaxCheckIns = ptr(int32(0)) },
		"an unknown scope": func(r *buzzv1.EventServiceUpdateRequest) { r.Scope = 9 },
	} {
		r := &buzzv1.EventServiceUpdateRequest{Id: "e", Title: "Event e", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10))}
		edit(r)
		_, err := officer.Update(t.Context(), req(r))
		failedWith(t, name, err, connect.CodeInvalidArgument, "")
	}
}

// An edit that changes nothing the log names writes no audit row, but the event
// is still written, as the target of an update always takes the whole form.
func TestUpdateThatChangesNothingWritesNoAuditRow(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(day)})
	update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "e", Title: "Event e", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10))})
	if n := f.count(`SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows", n)
	}
	var stamped bool
	f.scan(`SELECT "updatedAt" IS NOT NULL FROM buzz_event WHERE id = 'e'`, nil, &stamped)
	if !stamped {
		t.Error(`"updatedAt" was not written, as $onUpdate does`)
	}
}

// series makes a series of n weekly events from clock+3 days, with a location, and
// returns the first and the rest, in order.
func (f *fixture) series(title string, n int32) []occurrence {
	f.t.Helper()
	r := newEvent(title)
	r.StartsAt, r.Location, r.Repeat = stamp(clock.Add(3*day)), ptr("Klaus 1116"), weekly(n)
	return f.occurrences(create(f.t, f.as("officer"), r).Id)
}

// editing is an update of occurrence o that keeps its form but for what the test
// changes.
func editing(o occurrence, scope buzzv1.EventScope, change func(*buzzv1.EventServiceUpdateRequest)) *buzzv1.EventServiceUpdateRequest {
	r := &buzzv1.EventServiceUpdateRequest{Id: o.ID, Title: o.Title, StartsAt: stamp(o.StartsAt), PointsValue: ptr(o.Points), Scope: scope}
	if o.Location != "" {
		r.Location = ptr(o.Location)
	}
	if change != nil {
		change(r)
	}
	return r
}

// editingFrom is editing, from a form opened on o before the change.
func editingFrom(o occurrence, scope buzzv1.EventScope, change func(*buzzv1.EventServiceUpdateRequest)) *buzzv1.EventServiceUpdateRequest {
	r := editing(o, scope, nil)
	r.Opened = &buzzv1.EventOpenedForm{Title: r.Title, Location: r.Location, StartsAt: r.StartsAt, PointsValue: o.Points}
	change(r)
	return r
}

func TestUpdateKeepsWhatAnotherOfficerChangedSinceTheFormWasOpened(t *testing.T) {
	for name, scope := range map[string]buzzv1.EventScope{"one": one, "future": future} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			rows := f.series("s", 3)
			b := rows[1]
			officer := f.as("officer")

			update(t, officer, editingFrom(b, scope, func(r *buzzv1.EventServiceUpdateRequest) { r.Location = ptr("Klaus 2443") }))
			update(t, officer, editingFrom(b, scope, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "renamed" }))

			got := f.occurrences(b.ID)
			if got[1].Title != "renamed" || got[1].Location != "Klaus 2443" {
				t.Errorf("edited event: %q at %q", got[1].Title, got[1].Location)
			}
			if scope == future && (got[2].Title != "renamed" || got[2].Location != "Klaus 2443") {
				t.Errorf("later event: %q at %q", got[2].Title, got[2].Location)
			}
			if got[0].Title != rows[0].Title || got[0].Location != rows[0].Location {
				t.Errorf("earlier event: %q at %q", got[0].Title, got[0].Location)
			}
		})
	}
}

func TestUpdateRefusesAChangeToATimeSomeoneElseMoved(t *testing.T) {
	f := setup(t)
	b := f.series("s", 3)[1]
	officer := f.as("officer")
	move := func(by time.Duration) *buzzv1.EventServiceUpdateRequest {
		return editingFrom(b, one, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(b.StartsAt.Add(by)) })
	}

	update(t, officer, move(time.Hour))
	_, err := officer.Update(t.Context(), req(move(2*time.Hour)))
	failedWith(t, "a second move", err, connect.CodeAborted, "The time changed after you opened this event.")
	if got, want := f.startsAtOf(b.ID), b.StartsAt.Add(time.Hour); !got.Equal(want) {
		t.Errorf("starts at %v, want the first move's %v", got, want)
	}
	if n := f.count(`SELECT count(*) FROM buzz_audit_log WHERE action = 'event.update'`); n != 1 {
		t.Errorf("%d audit rows, want the first edit's", n)
	}
}

// uuidFor is the save id the tests call name, of at most six bytes.
func uuidFor(name string) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012x", name)
}

// named is r as the save called name.
func named(name string, r *buzzv1.EventServiceUpdateRequest) *buzzv1.EventServiceUpdateRequest {
	id := uuidFor(name)
	r.SaveId = &id
	return r
}

// sameEvents is whether two readings of a series hold the same titles and times.
func sameEvents(a, b []occurrence) bool {
	return slices.EqualFunc(a, b, func(x, y occurrence) bool {
		return x.Title == y.Title && x.StartsAt.Equal(y.StartsAt)
	})
}

// A later week moved or renamed after the first send landed is not written again,
// whole weeks included, and nobody is told twice.
func TestUpdateSentAgainAfterALostAnswerWritesNothing(t *testing.T) {
	for name, by := range map[string]time.Duration{"a day and an hour": day + hour, "a whole week": 7 * day} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			rows := f.series("s", 4)
			b, c := rows[1], rows[2]
			f.rsvp(b.ID, "ada", clock)
			officer := f.as("officer")
			edit := named("save", editingFrom(b, future, func(r *buzzv1.EventServiceUpdateRequest) {
				r.Title, r.StartsAt = "renamed", stamp(b.StartsAt.Add(by))
			}))
			update(t, officer, edit)
			// Then one later week is moved by hand and another renamed.
			now := f.occurrences(b.ID)
			update(t, officer, editingFrom(now[2], one, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(c.StartsAt) }))
			update(t, officer, editingFrom(now[3], one, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "finale" }))
			want := f.occurrences(b.ID)
			sent := len(f.mail.messages())

			res := update(t, officer, edit)
			if res.Occurrences != 3 || res.Promoted != 0 || res.Title != "renamed" {
				t.Errorf("answer = %d occurrences, %d promoted, %q", res.Occurrences, res.Promoted, res.Title)
			}
			if got := f.occurrences(b.ID); !sameEvents(got, want) {
				t.Errorf("sent again: %v, want %v", got, want)
			}
			if got := len(f.mail.messages()); got != sent {
				t.Errorf("%d messages after sending again, want %d", got, sent)
			}
			if got := f.audit("event.update_series", b.ID); len(got) != 1 || got[0].After["saveId"] != uuidFor("save") {
				t.Errorf("audit rows = %+v", got)
			}
		})
	}
}

func TestUpdateKnowsASaveOnlyByItsOfficerItsEventAndItsID(t *testing.T) {
	f := setup(t)
	f.user("second", "ADMIN", "Sam Second")
	rows := f.series("s", 3)
	b, c := rows[1], rows[2]
	rename := func(o occurrence) *buzzv1.EventServiceUpdateRequest {
		return named("save", editing(o, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "renamed" }))
	}
	undo := func() { f.exec(`UPDATE buzz_event SET title = 'undone' WHERE id = $1`, b.ID) }
	update(t, f.as("officer"), rename(b))
	undo()

	// The same id on another event, or from another officer, is a new save.
	update(t, f.as("officer"), rename(c))
	update(t, f.as("second"), rename(b))
	if got := f.occurrences(b.ID); got[1].Title != "renamed" || got[2].Title != "renamed" {
		t.Errorf("titles = %v", titles(got))
	}
}

func TestUpdateSentTwiceAtOnceLandsOnce(t *testing.T) {
	f := setup(t)
	rows := f.series("s", 3)
	b := rows[1]
	officer := f.as("officer")
	moved := b.StartsAt.Add(7 * day)
	edit := func() *buzzv1.EventServiceUpdateRequest {
		return named("save", editingFrom(b, future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))
	}

	// The row is held while they are sent, so both queue on it.
	f.whileLockedUntil(2, b.ID, clock, func() {
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				if _, err := officer.Update(t.Context(), req(edit())); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	})

	if got, want := f.startsAtOf(rows[2].ID), series.AddLocalDays(rows[2].StartsAt, 7); !got.Equal(want) {
		t.Errorf("the later week starts %v, want %v", got, want)
	}
	if n := f.count(`SELECT count(*) FROM buzz_audit_log WHERE action = 'event.update_series'`); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
}

// With nothing changed there is no row to know the save by, and nothing to redo.
func TestUpdateThatChangedNothingSentAgainChangesNothing(t *testing.T) {
	f := setup(t)
	b := f.series("s", 3)[1]
	officer := f.as("officer")
	edit := named("save", editingFrom(b, future, func(*buzzv1.EventServiceUpdateRequest) {}))
	before := f.occurrences(b.ID)
	update(t, officer, edit)
	update(t, officer, edit)
	if got := f.occurrences(b.ID); !sameEvents(got, before) {
		t.Errorf("got %v, want %v", got, before)
	}
	if n := f.count(`SELECT count(*) FROM buzz_audit_log WHERE action LIKE 'event.update%'`); n != 0 {
		t.Errorf("%d audit rows", n)
	}
}

// following is r as a save made after earlier got no answer.
func following(r *buzzv1.EventServiceUpdateRequest, earlier ...*buzzv1.EventServiceUpdateRequest) *buzzv1.EventServiceUpdateRequest {
	for _, e := range earlier {
		r.EarlierSaves = append(r.EarlierSaves, &buzzv1.EventEarlierSave{SaveId: e.GetSaveId(), Sent: &buzzv1.EventOpenedForm{
			Title: e.Title, Description: e.Description, Location: e.Location,
			StartsAt: e.StartsAt, PointsValue: e.GetPointsValue(), MaxCheckIns: e.MaxCheckIns,
		}})
	}
	return r
}

// All from one form, opened on the second week before any of the saves.
func TestUpdateAfterAnUnansweredSaveMovesTheLaterWeeksOnce(t *testing.T) {
	type save struct {
		scope buzzv1.EventScope
		days  int
		title string // empty keeps the form's
	}
	for name, c := range map[string]struct {
		saves []save
		// Where the second and third weeks end, in days from where they began.
		second, third int
		titles        []string
	}{
		"then another field":                  {saves: []save{{future, 1, ""}, {future, 1, "renamed"}}, second: 1, third: 1, titles: []string{"renamed", "renamed"}},
		"then the time again":                 {saves: []save{{future, 1, ""}, {future, 3, ""}}, second: 3, third: 3},
		"one week, then all":                  {saves: []save{{one, 1, ""}, {future, 1, ""}}, second: 1, third: 1},
		"one week, then all at another time":  {saves: []save{{one, 1, ""}, {future, 3, ""}}, second: 3, third: 3},
		"all, one week, all":                  {saves: []save{{future, 1, ""}, {one, 2, ""}, {future, 3, ""}}, second: 3, third: 3},
		"one title, then another for all":     {saves: []save{{one, 0, "B"}, {future, 0, "C"}}, titles: []string{"C", "C"}},
		"one title, then the old one for all": {saves: []save{{one, 0, "B"}, {future, 0, ""}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			rows := f.series("s", 3)
			b := rows[1]
			officer := f.as("officer")

			var sent []*buzzv1.EventServiceUpdateRequest
			for i, s := range c.saves {
				r := named(strconv.Itoa(i), editingFrom(b, s.scope, func(r *buzzv1.EventServiceUpdateRequest) {
					r.StartsAt = stamp(series.AddLocalDays(b.StartsAt, s.days))
					r.Title = cmp.Or(s.title, b.Title)
				}))
				update(t, officer, following(r, sent...))
				sent = append(sent, r)
			}

			got := f.occurrences(b.ID)
			for i, days := range []int{0, c.second, c.third} {
				if want := series.AddLocalDays(rows[i].StartsAt, days); !got[i].StartsAt.Equal(want) {
					t.Errorf("week %d starts %v, want %v", i, got[i].StartsAt, want)
				}
			}
			want := []string{rows[0].Title, rows[1].Title, rows[2].Title}
			copy(want[1:], c.titles)
			if !slices.Equal(titles(got), want) {
				t.Errorf("titles = %v, want %v", titles(got), want)
			}
		})
	}
}

func TestUpdateIgnoresAnotherOfficersEarlierSave(t *testing.T) {
	f := setup(t)
	f.user("second", "ADMIN", "Sam Second")
	b := f.series("s", 3)[1]
	move := func(id string, scope buzzv1.EventScope, days int) *buzzv1.EventServiceUpdateRequest {
		return named(id, editingFrom(b, scope, func(r *buzzv1.EventServiceUpdateRequest) {
			r.StartsAt = stamp(series.AddLocalDays(b.StartsAt, days))
		}))
	}
	first := move("first", one, 1)
	update(t, f.as("officer"), first)

	_, err := f.as("second").Update(t.Context(), req(following(move("next", future, 3), first)))
	failedWith(t, "another officer's save", err, connect.CodeAborted, "The time changed after you opened this event.")
}

// The series has moved, and a form that does not know it makes the same move.
func TestUpdateFromAnOldFormDoesNotMoveASeriesTwice(t *testing.T) {
	for name, who := range map[string]string{"opened again from an old list": "officer", "another officer": "second"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.user("second", "ADMIN", "Sam Second")
			rows := f.series("s", 3)
			b, c := rows[1], rows[2]
			move := func(id string) *buzzv1.EventServiceUpdateRequest {
				return named(id, editingFrom(b, future, func(r *buzzv1.EventServiceUpdateRequest) {
					r.StartsAt = stamp(series.AddLocalDays(b.StartsAt, 1))
				}))
			}
			update(t, f.as("officer"), move("first"))

			_, err := f.as(who).Update(t.Context(), req(move("next")))
			failedWith(t, "the same move", err, connect.CodeAborted, "The time changed after you opened this event.")
			if got, want := f.startsAtOf(c.ID), series.AddLocalDays(c.StartsAt, 1); !got.Equal(want) {
				t.Errorf("the later week starts %v, want %v", got, want)
			}
		})
	}
}

func TestUpdatePuttingAValueBackKeepsALaterWeeksOwn(t *testing.T) {
	f := setup(t)
	rows := f.series("s", 3)
	b, c := rows[1], rows[2]
	officer := f.as("officer")
	update(t, officer, editingFrom(c, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Location = ptr("Library") }))
	first := named("first", editingFrom(b, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Location = ptr("Room A") }))
	update(t, officer, first)

	update(t, officer, following(named("next", editingFrom(b, future, func(*buzzv1.EventServiceUpdateRequest) {})), first))

	got := f.occurrences(b.ID)
	if got[1].Location != b.Location || got[2].Location != "Library" {
		t.Errorf("places = %q and %q, want %q and %q", got[1].Location, got[2].Location, b.Location, "Library")
	}
}

func TestUpdateRefusesToOverwriteAnotherOfficersRevert(t *testing.T) {
	f := setup(t)
	f.user("second", "ADMIN", "Sam Second")
	b := f.series("s", 3)[1]
	officer := f.as("officer")
	rename := func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "renamed" }
	first := named("first", editingFrom(b, one, rename))
	update(t, officer, first)
	update(t, f.as("second"), editingFrom(f.occurrences(b.ID)[1], one, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = b.Title }))

	next := named("next", editingFrom(b, one, func(r *buzzv1.EventServiceUpdateRequest) {
		rename(r)
		r.Location = ptr("Klaus 2443")
	}))
	_, err := officer.Update(t.Context(), req(following(next, first)))
	failedWith(t, "over a revert", err, connect.CodeAborted, "The title changed after you opened this event.")
	if got := f.occurrences(b.ID)[1]; got.Title != b.Title || got.Location != b.Location {
		t.Errorf("%q at %q, want it as the other officer left it", got.Title, got.Location)
	}
}

// A form opened before the event was moved by itself still says what to do with
// the later weeks, though the event already holds the time it sends.
func TestUpdateFromAStaleFormMovesTheLaterWeeks(t *testing.T) {
	for name, c := range map[string]struct {
		days int
		by   time.Duration
	}{"day": {days: 1}, "time": {by: hour}, "day and time": {days: 1, by: hour}, "a week": {days: 7}, "two weeks": {days: 14}} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			rows := f.series("stale", 5)
			b, byHand := rows[1], rows[4]
			officer := f.as("officer")
			// The last week was moved two days on by hand.
			hand := series.AddLocalDays(byHand.StartsAt, 2)
			update(t, officer, editingFrom(byHand, one, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(hand) }))
			moved := func(at time.Time) time.Time { return series.AddLocalDays(at, c.days).Add(c.by) }
			change := func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved(b.StartsAt)) }
			first := named("one", editingFrom(b, one, change))
			update(t, officer, first)

			// A form that does not name that save cannot tell it from another's.
			_, err := officer.Update(t.Context(), req(named("other", editingFrom(b, future, change))))
			failedWith(t, "an unnamed save", err, connect.CodeAborted, "The time changed after you opened this event.")
			if got := f.startsAtOf(rows[2].ID); !got.Equal(rows[2].StartsAt) {
				t.Errorf("a refused save moved the later week to %v", got)
			}

			// By position: a week's move can put one week on another's old time.
			want := []time.Time{rows[0].StartsAt, moved(b.StartsAt), moved(rows[2].StartsAt), moved(rows[3].StartsAt), moved(hand)}
			// Sent, then sent again after a lost answer.
			for send := range 2 {
				update(t, officer, following(named("future", editingFrom(b, future, change)), first))
				for i, o := range f.occurrences(b.ID) {
					if !o.StartsAt.Equal(want[i]) {
						t.Errorf("send %d: week %d starts %v, want %v", send, i, o.StartsAt, want[i])
					}
				}
			}
		})
	}
}

// A web build from before save ids cannot be told from a landed save sent again.
func TestUpdateFromAStaleFormWithNoSaveIDKeepsTheLaterWeeksDays(t *testing.T) {
	f := setup(t)
	rows := f.series("old", 3)
	b, c := rows[1], rows[2]
	officer := f.as("officer")
	change := func(r *buzzv1.EventServiceUpdateRequest) {
		r.StartsAt = stamp(series.AddLocalDays(b.StartsAt, 1).Add(hour))
	}
	update(t, officer, editingFrom(b, one, change))
	for send := range 2 {
		update(t, officer, editingFrom(b, future, change))
		if got, want := f.startsAtOf(c.ID), c.StartsAt.Add(hour); !got.Equal(want) {
			t.Errorf("send %d: the later week starts %v, want %v", send, got, want)
		}
	}
}

func TestUpdateThatMovesOnlyTheDayKeepsATimeChangedByHand(t *testing.T) {
	f := setup(t)
	rows := f.series("day", 3)
	b, c := rows[1], rows[2]
	officer := f.as("officer")
	later := c.StartsAt.Add(hour)
	update(t, officer, editingFrom(c, one, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(later) }))

	update(t, officer, editingFrom(b, future, func(r *buzzv1.EventServiceUpdateRequest) {
		r.StartsAt = stamp(series.AddLocalDays(b.StartsAt, 1))
	}))

	if got, want := f.startsAtOf(c.ID), series.AddLocalDays(later, 1); !got.Equal(want) {
		t.Errorf("the later week starts %v, want %v", got, want)
	}
}

func TestUpdateWithoutAnOpenedFormWritesWhatItIsSent(t *testing.T) {
	f := setup(t)
	b := f.series("s", 2)[0]
	officer := f.as("officer")

	update(t, officer, editing(b, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Location = ptr("Klaus 2443") }))
	update(t, officer, editing(b, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "renamed" }))
	if got := f.occurrences(b.ID)[0]; got.Title != "renamed" || got.Location != b.Location {
		t.Errorf("%q at %q", got.Title, got.Location)
	}
}

func titles(rows []occurrence) []string {
	var out []string
	for _, o := range rows {
		out = append(out, o.Title)
	}
	return out
}

func TestUpdateEditsOneOccurrenceWithoutTouchingTheOthers(t *testing.T) {
	f := setup(t)
	rows := f.series("one", 3)
	a, b, c := rows[0], rows[1], rows[2]

	res := update(t, f.as("officer"), editing(b, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Title = "one renamed" }))
	if res.Occurrences != 1 {
		t.Errorf("occurrences = %d, want 1", res.Occurrences)
	}
	if got, want := titles(f.occurrences(a.ID)), []string{a.Title, "one renamed", c.Title}; !slices.Equal(got, want) {
		t.Errorf("titles = %v, want %v", got, want)
	}
	logged := f.audit("event.update", b.ID)
	if len(logged) != 1 || len(logged[0].Before) != 1 || logged[0].Before["title"] != a.Title || len(logged[0].After) != 1 || logged[0].After["title"] != "one renamed" {
		t.Errorf("audit rows = %+v", logged)
	}
}

func TestUpdateEditsThisAndLaterOccurrencesNeverEarlierOnesAndOnlyWhatChanged(t *testing.T) {
	f := setup(t)
	rows := f.series("all", 4)
	a, b, c := rows[0], rows[1], rows[2]
	officer := f.as("officer")
	// One later week already moved rooms by hand.
	update(t, officer, editing(c, one, func(r *buzzv1.EventServiceUpdateRequest) { r.Location = ptr("CULC 144") }))

	res := update(t, officer, editing(b, future, func(r *buzzv1.EventServiceUpdateRequest) {
		r.Title, r.PointsValue = "all renamed", ptr(int32(25))
	}))
	if res.Occurrences != 3 {
		t.Errorf("occurrences = %d, want 3", res.Occurrences)
	}

	after := f.occurrences(a.ID)
	if got, want := titles(after), []string{a.Title, "all renamed", "all renamed", "all renamed"}; !slices.Equal(got, want) {
		t.Errorf("titles = %v, want %v", got, want)
	}
	// The hand-edited room survives: location was not part of this edit.
	var places []string
	var points []int32
	for _, o := range after {
		places, points = append(places, o.Location), append(points, o.Points)
	}
	if want := []string{"Klaus 1116", "Klaus 1116", "CULC 144", "Klaus 1116"}; !slices.Equal(places, want) {
		t.Errorf("locations = %v, want %v", places, want)
	}
	if want := []int32{10, 25, 25, 25}; !slices.Equal(points, want) {
		t.Errorf("points = %v, want %v", points, want)
	}

	logged := f.audit("event.update_series", b.ID)
	if len(logged) != 1 || logged[0].After["occurrences"] != float64(3) || logged[0].After["points"] != float64(25) || logged[0].After["title"] != "all renamed" {
		t.Fatalf("audit rows = %+v", logged)
	}
	if logged[0].Before["points"] != float64(10) || logged[0].Before["title"] != b.Title {
		t.Errorf("before = %v", logged[0].Before)
	}
	if _, has := logged[0].Before["occurrences"]; has {
		t.Errorf("before = %v: the count of occurrences is not a thing that changed", logged[0].Before)
	}
}

func TestUpdateMovesLaterOccurrencesByTheSameShiftWhenTheTimeChanges(t *testing.T) {
	f := setup(t)
	rows := f.series("shift", 3)
	a, b, c := rows[0], rows[1], rows[2]
	moved := b.StartsAt.Add(2 * hour)

	update(t, f.as("officer"), editing(b, future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))

	after := f.occurrences(a.ID)
	if !after[0].StartsAt.Equal(a.StartsAt) {
		t.Errorf("an earlier occurrence moved to %v", after[0].StartsAt)
	}
	if !after[1].StartsAt.Equal(moved) {
		t.Errorf("the edited occurrence starts %v, want %v", after[1].StartsAt, moved)
	}
	// The same shift on the Atlanta clock, as the TypeScript's shiftLike makes it.
	if want := series.ShiftLike(c.StartsAt, b.StartsAt, moved); !after[2].StartsAt.Equal(want) {
		t.Errorf("the later occurrence starts %v, want %v", after[2].StartsAt, want)
	}
	if d := after[2].StartsAt.Sub(c.StartsAt.Add(2 * hour)); d < -hour || d > hour {
		t.Errorf("the later occurrence moved %v from two hours on", d)
	}
}

func TestUpdateWithTheWholeSeriesOnAnEventInNoSeriesIsJustThatEvent(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "lone", startsAt: clock.Add(day)})
	f.event(spec{id: "other", startsAt: clock.Add(2 * day)})
	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{
		Id: "lone", Title: "renamed", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), Scope: future,
	})
	if res.Occurrences != 1 {
		t.Errorf("occurrences = %d, want 1", res.Occurrences)
	}
	if n := f.count(`SELECT count(*) FROM buzz_event WHERE title = 'renamed'`); n != 1 {
		t.Errorf("%d events renamed", n)
	}
	if len(f.audit("event.update", "lone")) != 1 || len(f.audit("event.update_series", "lone")) != 0 {
		t.Error("an edit of one event is logged as an edit of a series")
	}
}

// ports: events-v2b "promotes from the waitlist when an officer raises the seats,
// and when the limit is lifted"
func TestUpdatePromotesTheWaitlistWhenSeatsAreAddedOrTheLimitIsLifted(t *testing.T) {
	f := setup(t)
	u := f.users(4)
	f.event(spec{id: "grow", startsAt: clock.Add(day), seats: 1})
	f.rsvp("grow", u[0], clock.Add(-4*hour))
	f.wait("grow", u[1], clock.Add(-3*hour))
	f.wait("grow", u[2], clock.Add(-2*hour))
	f.wait("grow", u[3], clock.Add(-hour))
	officer := f.as("officer")
	edit := func(seats *int32) *buzzv1.EventServiceUpdateResponse {
		return update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "grow", Title: "Event grow", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: seats})
	}

	// Lowering, or keeping, evicts and moves nobody.
	if got := edit(ptr(int32(1))).Promoted; got != 0 {
		t.Errorf("promoted %d with the seats as they were", got)
	}
	if raised := edit(ptr(int32(2))); raised.Promoted != 1 {
		t.Errorf("promoted %d when a seat was added, want 1", raised.Promoted)
	}
	if got, want := f.going("grow"), []string{u[0], u[1]}; !slices.Equal(got, want) {
		t.Errorf("going = %v, want %v", got, want)
	}
	if got, want := f.waiting("grow"), []string{u[2], u[3]}; !slices.Equal(got, want) {
		t.Errorf("waiting = %v, want %v", got, want)
	}

	if lifted := edit(nil); lifted.Promoted != 2 || lifted.MaxCheckIns != nil {
		t.Errorf("lifting the limit promoted %d, seats %v, want 2 and none", lifted.Promoted, lifted.MaxCheckIns)
	}
	if got := f.going("grow"); !slices.Equal(got, u) {
		t.Errorf("going = %v, want everyone %v", got, u)
	}
	if got := f.waiting("grow"); len(got) != 0 {
		t.Errorf("waiting = %v, want nobody", got)
	}

	// The audit rows are the two edits that changed the seats.
	var seats []any
	for _, r := range f.audit("event.update", "grow") {
		seats = append(seats, r.After["seats"])
	}
	if !slices.Equal(seats, []any{float64(2), "no limit"}) {
		t.Errorf("seats logged = %v, want 2, then no limit", seats)
	}
}

// A promoted member joins the RSVPs at the millisecond a JavaScript Date holds. A
// row with microseconds counts one short in a TypeScript waitlist place.
func TestUpdateSeatsAPromotedMemberAtAWholeMillisecond(t *testing.T) {
	f := setup(t)
	u := f.users(2)
	f.svc.clock = func() time.Time { return clock.Add(123456 * time.Nanosecond) } // 0.123456 ms past the second
	f.event(spec{id: "ms", startsAt: clock.Add(day), seats: 1})
	f.rsvp("ms", u[0], clock)
	f.wait("ms", u[1], clock)

	update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "ms", Title: "Event ms", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(2))})

	var whole bool
	f.scan(`SELECT "createdAt" = date_trunc('milliseconds', "createdAt") FROM buzz_event_rsvp WHERE "eventId" = 'ms' AND "userId" = $1`, []any{u[1]}, &whole)
	if !whole {
		t.Errorf("the seat was written at %v, which has microseconds", f.createdAt("ms", u[1]))
	}
}

// Whether an event has started is read when the edit has the row, not when it
// arrived: an event that starts while the edit waits for another officer's lock is
// over by the time the seats are made, and the TypeScript's Date.now() says so.
func TestUpdateReadsTheClockAfterTheLockWaitAndAfterTheCommit(t *testing.T) {
	f := setup(t)
	u := f.users(3)
	start := clock.Add(10 * time.Minute)
	f.event(spec{id: "late", startsAt: start, seats: 1})
	f.rsvp("late", u[0], clock.Add(-hour))
	f.rsvp("late", u[2], clock.Add(-hour))
	f.wait("late", u[1], clock.Add(-hour))
	f.svc.notify.Webhook = webhook

	var res *buzzv1.EventServiceUpdateResponse
	f.whileLocked("late", clock.Add(20*time.Minute), func() {
		// The form is read at the call's own time, when the event had 10 minutes to
		// go and the new place was a fair one to announce.
		got, err := f.as("officer").Update(t.Context(), req(&buzzv1.EventServiceUpdateRequest{
			Id: "late", Title: "Event late", Location: ptr("Elsewhere"), StartsAt: stamp(start), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(3)),
		}))
		if err != nil {
			t.Error(err)
			return
		}
		res = got.Msg
	}) // released 20 minutes on, after the event began
	if res == nil {
		t.FailNow()
	}
	if res.Promoted != 0 || !slices.Equal(f.waiting("late"), []string{u[1]}) {
		t.Errorf("promoted %d, waiting %v: a seat was given for an event that had started by the time the edit had the row", res.Promoted, f.waiting("late"))
	}
	if res.Invites.Sent != 0 || res.Invites.Failed != 0 || len(f.web.posts) != 0 {
		t.Errorf("invites %v, posts %q: a place changed on an event that is already over", res.Invites, f.web.posts)
	}
}

func TestUpdateMovesNobodyOntoASeatOfAnEventThatIsOverOrArchived(t *testing.T) {
	f := setup(t)
	u := f.users(2)
	f.event(spec{id: "started", startsAt: clock.Add(-hour), seats: 1})
	f.event(spec{id: "archived", startsAt: clock.Add(day), seats: 1, archived: true})
	// The seats grow in both; the one that has started keeps its start.
	for id, startsAt := range map[string]time.Time{"started": clock.Add(-hour), "archived": clock.Add(day)} {
		f.rsvp(id, u[0], clock.Add(-day))
		f.wait(id, u[1], clock.Add(-day))
		res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: id, Title: "Event " + id, StartsAt: stamp(startsAt), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(5))})
		if res.Promoted != 0 {
			t.Errorf("%s: promoted %d", id, res.Promoted)
		}
		if got := f.waiting(id); !slices.Equal(got, []string{u[1]}) {
			t.Errorf("%s: waiting = %v, want the member left where they were", id, got)
		}
	}
}

// ports: events-v2b "a preview running ahead of migration 0018", for the officer's
// edit: a missing table must not abort the edit that reaches for it.
func TestUpdateKeepsWorkingWhenTheWaitlistTableIsAbsent(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "ahead", startsAt: clock.Add(day), seats: 1})
	f.exec(`DROP TABLE buzz_event_waitlist`)
	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "ahead", Title: "Event ahead", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(3))})
	if res.Promoted != 0 || res.GetMaxCheckIns() != 3 {
		t.Errorf("answer = %v", res)
	}
	if len(f.audit("event.update", "ahead")) != 1 {
		t.Error("the edit was not logged")
	}
}

// ports: events-v2b "promotes the first waiter when a seat is freed, and tells
// them even if event emails are off", for the seats an edit makes.
func TestUpdateTellsAPromotedMemberEvenIfTheyTurnedEventEmailsOff(t *testing.T) {
	f := setup(t)
	u := f.users(3)
	f.event(spec{id: "seat", startsAt: clock.Add(day), seats: 1})
	f.rsvp("seat", u[0], clock.Add(-3*hour))
	f.wait("seat", u[1], clock.Add(-2*hour))
	f.wait("seat", u[2], clock.Add(-hour))
	f.optOut(u[1])

	update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "seat", Title: "Event seat", StartsAt: stamp(clock.Add(day)), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(2))})

	sent := f.mail.messages()
	if len(sent) != 1 || sent[0].To != u[1]+"@gatech.edu" || sent[0].Invite == nil || sent[0].Invite.Method != "REQUEST" || !strings.Contains(sent[0].Subject, "A seat opened") {
		t.Fatalf("sent %+v, want one invitation to the member who moved up", sent)
	}
	// Nobody else is mailed a promotion, and the chapter's channel hears nothing.
	if len(f.web.posts) != 0 {
		t.Errorf("posted %v", f.web.posts)
	}
}

func TestUpdateTellsTheMembersWhoRSVPedOnceItHasCommittedExceptThoseWhoOptedOut(t *testing.T) {
	f := setup(t)
	u := f.users(3)
	start := clock.Add(48 * hour)
	f.event(spec{id: "moved", startsAt: start, location: "Klaus 1456"})
	for _, id := range u {
		f.rsvp("moved", id, clock.Add(-hour))
	}
	f.optOut(u[1])
	moved := start.Add(2 * hour)
	f.mail.probe = f.startsAtProbe("moved")

	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "moved", Title: "Event moved", Location: ptr("Klaus 1456"), StartsAt: stamp(moved), PointsValue: ptr(int32(10))})

	if got := res.Invites; got.Sent != 2 || got.Skipped != 1 || got.Failed != 0 || got.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
		t.Errorf("invites = %v", got)
	}
	sent := f.mail.messages()
	var to []string
	for _, m := range sent {
		to = append(to, m.To)
		if m.Invite.Method != "REQUEST" || !strings.Contains(m.Invite.Content, "DTSTART:"+moved.UTC().Format("20060102T150405Z")) || m.Subject != "Updated: Event moved" {
			t.Errorf("message to %s: %q, %s", m.To, m.Subject, m.Invite.Content)
		}
	}
	slices.Sort(to)
	if want := []string{u[0] + "@gatech.edu", u[2] + "@gatech.edu"}; !slices.Equal(to, want) {
		t.Errorf("sent to %v, want %v", to, want)
	}
	// After the commit: at the moment each went out, the database had the new time.
	for _, seen := range f.mail.seen {
		if seen != moved.UnixMilli() {
			t.Errorf("a message went out while the database said %v, want the new time %d", seen, moved.UnixMilli())
		}
	}
}

func TestUpdateOnlyTellsMembersWhenTheTimeOrPlaceMoved(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "e", startsAt: clock.Add(48 * hour)})
	f.rsvp("e", "ada", clock)
	f.svc.notify.Webhook = webhook
	officer := f.as("officer")

	res := update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "e", Title: "A new title", Description: ptr("and a text"), StartsAt: stamp(clock.Add(48 * hour)), PointsValue: ptr(int32(20))})
	if got := res.Invites; got.Sent != 0 || got.Failed != 0 || got.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
		t.Errorf("a title, text and points change sent %v", got)
	}
	if len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("sent %v, posted %v", f.mail.messages(), f.web.posts)
	}

	// A place alone is enough.
	res = update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "e", Title: "A new title", Description: ptr("and a text"), Location: ptr("Tech Green"), StartsAt: stamp(clock.Add(48 * hour)), PointsValue: ptr(int32(20))})
	if res.Invites.Sent != 1 || res.Invites.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("a new place sent %v", res.Invites)
	}
}

func TestUpdateLeavesAnEventThatIsOverOrCancelledAlone(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "over", startsAt: clock.Add(-hour)})
	f.event(spec{id: "off", startsAt: clock.Add(day), archived: true})
	f.rsvp("over", "ada", clock.Add(-day))
	f.rsvp("off", "ada", clock.Add(-day))
	f.svc.notify.Webhook = webhook

	// A typo fix on either should not email the whole list. The place moves in both;
	// the one that is over starts where it did, in the past.
	for id, startsAt := range map[string]time.Time{"over": clock.Add(-hour), "off": clock.Add(2 * day)} {
		res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: id, Title: "Event " + id, Location: ptr("Elsewhere"), StartsAt: stamp(startsAt), PointsValue: ptr(int32(10))})
		if res.Invites.Sent != 0 || res.Invites.Failed != 0 {
			t.Errorf("%s: invites = %v", id, res.Invites)
		}
	}
	if len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("sent %v, posted %v", f.mail.messages(), f.web.posts)
	}
}

func TestUpdateKeepsTheEditWhenASendBouncesAndSaysSo(t *testing.T) {
	f := setup(t)
	u := f.users(3)
	f.event(spec{id: "bounce", startsAt: clock.Add(48 * hour)})
	for _, id := range u {
		f.rsvp("bounce", id, clock.Add(-hour))
	}
	f.optOut(u[0])
	f.mail.rejected[u[2]+"@gatech.edu"] = true
	moved := clock.Add(49 * hour)

	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "bounce", Title: "Event bounce", StartsAt: stamp(moved), PointsValue: ptr(int32(10))})

	if got := res.Invites; got.Sent != 1 || got.Failed != 1 || got.Skipped != 1 {
		t.Errorf("invites = %v, want 1 sent, 1 failed, 1 skipped", got)
	}
	if !res.StartsAt.AsTime().Equal(moved) || !f.startsAtOf("bounce").Equal(moved) {
		t.Error("the edit was undone by a send that failed")
	}
}

// One Discord post per edit, however many occurrences it moved.
func TestUpdateOfASeriesPostsToTheChannelOnce(t *testing.T) {
	f := setup(t)
	u := f.users(2)
	rows := f.series("posted", 3)
	for _, o := range rows {
		for _, id := range u {
			f.rsvp(o.ID, id, clock)
		}
	}
	f.svc.notify.Webhook = webhook
	f.web.probe = f.startsAtProbe(rows[0].ID)
	moved := rows[0].StartsAt.Add(hour)

	res := update(t, f.as("officer"), editing(rows[0], future, func(r *buzzv1.EventServiceUpdateRequest) { r.StartsAt = stamp(moved) }))

	if res.Occurrences != 3 || res.Invites.Sent != 6 || res.Invites.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("answer: %d occurrences, invites %v; want 3, 6 sent, posted", res.Occurrences, res.Invites)
	}
	if len(f.web.posts) != 1 || !strings.HasPrefix(f.web.posts[0], "Changed: posted") {
		t.Errorf("posts = %q, want one", f.web.posts)
	}
	if len(f.web.seen) != 1 || f.web.seen[0] != moved.UnixMilli() {
		t.Errorf("the post went out while the database said %v, want the committed time", f.web.seen)
	}
}

func TestUpdateSendsNothingWhenTheAuditRowCannotBeWritten(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "rb", startsAt: clock.Add(48 * hour)})
	f.rsvp("rb", "ada", clock)
	f.svc.notify.Webhook = webhook
	f.refuse("buzz_audit_log", `action = 'event.update'`)

	_, err := f.as("officer").Update(t.Context(), req(&buzzv1.EventServiceUpdateRequest{Id: "rb", Title: "Event rb", StartsAt: stamp(clock.Add(50 * hour)), PointsValue: ptr(int32(10))}))
	if err == nil {
		t.Fatal("the edit went through")
	}
	if !f.startsAtOf("rb").Equal(clock.Add(48 * hour)) {
		t.Error("the edit was kept though its audit row failed")
	}
	if len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("a rolled back edit sent %v and posted %v", f.mail.messages(), f.web.posts)
	}
}

// A service with no notifier still answers: it sends nothing and tells the
// officer so.
func TestUpdateWithoutANotifierSendsNothing(t *testing.T) {
	f := setup(t)
	f.svc.notify = &notify.Notifier{}
	f.event(spec{id: "quiet", startsAt: clock.Add(48 * hour)})
	f.rsvp("quiet", "ada", clock)

	res := update(t, f.as("officer"), &buzzv1.EventServiceUpdateRequest{Id: "quiet", Title: "Event quiet", StartsAt: stamp(clock.Add(50 * hour)), PointsValue: ptr(int32(10))})
	if res.Invites.Sent != 0 || res.Invites.Failed != 1 {
		t.Errorf("invites = %v, want the one RSVP counted as not sent", res.Invites)
	}
	if len(f.mail.messages()) != 0 || len(f.web.posts) != 0 {
		t.Errorf("sent %v, posted %v", f.mail.messages(), f.web.posts)
	}
}
