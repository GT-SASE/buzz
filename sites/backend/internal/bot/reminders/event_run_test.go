package reminders

import (
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The event workflow reminders, run as part of the daily reminder run against the real
// schema, with Discord mocked at the transport. The database's own statements decide
// every claim, including which days a pickup reminder may be claimed for.
// ports: sites/discord-bot/test/db/event-reminder-run.test.ts
//
// The step commands are not ported yet, so the fixtures write the rows they would.

// assign puts a person on a step. Food pickup becomes done once it has a time and people.
func (w *world) assign(g guildFx, e eventFx, kind string) string {
	w.t.Helper()
	user := testsupport.FakeID()
	w.exec(`INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by) VALUES ($1, $2, $3::discord_bot.event_step_kind, $4, $5)`,
		e.ID, g.GuildID, kind, user, testsupport.FakeID())
	w.settleFoodPickup(e)
	return user
}

// settleFoodPickup is what the bot does after a change to Food pickup: done with a time
// and someone on it, open otherwise.
func (w *world) settleFoodPickup(e eventFx) {
	w.exec(`UPDATE discord_bot.event_steps SET status = 'done', completed_at = now(), completed_by = $2
		WHERE event_id = $1 AND kind = 'food_pickup' AND status = 'open'
		  AND EXISTS (SELECT 1 FROM discord_bot.events WHERE id = $1 AND pickup_time IS NOT NULL)
		  AND EXISTS (SELECT 1 FROM discord_bot.event_step_assignees WHERE event_id = $1 AND kind = 'food_pickup' AND removed_at IS NULL)`, e.ID, testsupport.FakeID())
}

func (w *world) complete(e eventFx, kinds ...string) {
	for _, kind := range kinds {
		w.exec(`UPDATE discord_bot.event_steps SET status = 'done', completed_at = now(), completed_by = $3 WHERE event_id = $1 AND kind = $2::discord_bot.event_step_kind`, e.ID, kind, testsupport.FakeID())
	}
}

func (w *world) reopenStep(e eventFx, kind string) {
	w.exec(`UPDATE discord_bot.event_steps SET status = 'open', completed_at = NULL, completed_by = NULL WHERE event_id = $1 AND kind = $2::discord_bot.event_step_kind`, e.ID, kind)
}

func (w *world) pickupAt(e eventFx, hhmm string) {
	w.exec(`UPDATE discord_bot.events SET pickup_time = $2::time WHERE id = $1`, e.ID, hhmm)
	w.settleFoodPickup(e)
}

// readyForPickup is Budget Sheet, Engage post and Budget approved done, and Food pickup
// set up.
func (w *world) readyForPickup(g guildFx, e eventFx, people int) []string {
	w.complete(e, "budget_sheet", "engage_post", "budget_approved")
	var ids []string
	for range people {
		ids = append(ids, w.assign(g, e, "food_pickup"))
	}
	w.pickupAt(e, "17:30")
	return ids
}

func (w *world) slidesNotNeeded(e eventFx) {
	w.exec(`UPDATE discord_bot.event_steps SET not_needed_at = now(), not_needed_by = $2 WHERE event_id = $1 AND kind = 'slides'`, e.ID, testsupport.FakeID())
}

// engageDoneOn is Engage post done at noon on the given date.
func (w *world) engageDoneOn(e eventFx, day string) {
	w.complete(e, "engage_post")
	w.exec(`UPDATE discord_bot.event_steps SET completed_at = $2 WHERE event_id = $1 AND kind = 'engage_post'`, e.ID, day+"T12:00:00Z")
}

type eventLog struct {
	Kind, Date, State string
	Attempts          int
}

func (w *world) eventLogRows(e eventFx) []eventLog {
	var out []eventLog
	for _, r := range w.rows(`SELECT kind::text AS kind, to_char(reminder_date, 'YYYY-MM-DD') AS date, state::text AS state, attempts
		FROM discord_bot.event_reminder_log WHERE event_id = $1 ORDER BY kind::text, reminder_date`, e.ID) {
		out = append(out, eventLog{r["kind"].(string), r["date"].(string), r["state"].(string), int(r["attempts"].(int32))})
	}
	return out
}

func kindsOf(rows []eventLog) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Kind
	}
	return out
}

// claimAgo is a claim on the date, left by a run that crashed that many minutes ago.
func (w *world) claimAgo(e eventFx, date string, minutes int, kind string) {
	w.exec(`INSERT INTO discord_bot.event_reminder_log (event_id, kind, reminder_date, claimed_at)
		VALUES ($1, $4::discord_bot.event_reminder_kind, $2, now() - make_interval(mins => $3))`, e.ID, date, minutes, kind)
}

// besidesSaturday leaves out the Saturday ping, which goes by the calendar, so an event
// a few days out gets one on some days and not others.
func besidesSaturday(rows []eventLog) []eventLog {
	return slices.DeleteFunc(slices.Clone(rows), func(r eventLog) bool { return r.Kind == "marketing_saturday" })
}

func sentBesidesSaturday(w *world, g guildFx) []sent {
	return slices.DeleteFunc(w.sentMessages(), func(m sent) bool { return slices.Contains(m.Roles, g.MarketingRoleID) })
}

// configChange applies a /config change: reminders on or off, then forums to add and remove.
func (w *world) configChange(g guildFx, reminders *bool, add, remove []string) {
	w.t.Helper()
	version, err := strconv.Atoi(w.text(`SELECT version::text FROM discord_bot.guild_config WHERE guild_id = $1`, g.GuildID))
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.store.ApplyConfigChange(w.t.Context(), bot.ConfigChangeInput{
		GuildID: g.GuildID, ActorID: testsupport.FakeID(), ExpectedVersion: int32(version), RemindersEnabled: reminders, AddChannelIDs: add, RemoveChannelIDs: remove, //nolint:gosec // G115: a small number.
	}); err != nil {
		w.t.Fatal(err)
	}
}

func boolPtr(b bool) *bool { return &b }

// pauses are ways a guild stops its event reminders, each undone by passing true.
var pauses = []struct {
	name  string
	apply func(w *world, g guildFx, on bool)
}{
	{"reminders are off", func(w *world, g guildFx, on bool) { w.configChange(g, boolPtr(on), nil, nil) }},
	{"its forum is unmanaged", func(w *world, g guildFx, on bool) {
		if on {
			w.configChange(g, nil, []string{g.ChannelID}, nil)
		} else {
			w.configChange(g, nil, nil, []string{g.ChannelID})
		}
	}},
}

// failPost answers a POST to one thread with a Discord error.
func failPost(threadID string, status, code int) func(string, string, *sent) *http.Response {
	return func(method, path string, _ *sent) *http.Response {
		if method == http.MethodPost && strings.Contains(path, threadID) {
			return jsonResponse(status, map[string]int{"code": code})
		}
		return nil
	}
}

type who struct{ users, roles []string }

func TestCountdownPings(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		days  int
		setup func(w *world, g guildFx, e eventFx) who
		text  string
	}{
		{"steps_unassigned", 35, func(w *world, g guildFx, e eventFx) who {
			w.assign(g, e, "budget_sheet")
			return who{roles: []string{g.OfficerRoleID}}
		}, "Nobody is on Engage post for **Spring social**."},
		{"budget_due", 28, func(w *world, g guildFx, e eventFx) who { return who{users: []string{w.assign(g, e, "budget_sheet")}} }, "Budget Sheet for **Spring social** is due."},
		{"engage_due", 28, func(w *world, g guildFx, e eventFx) who { return who{users: []string{w.assign(g, e, "engage_post")}} }, "Engage post for **Spring social** is due."},
		{"budget_overdue", 21, func(w *world, g guildFx, e eventFx) who {
			return who{users: []string{w.assign(g, e, "budget_sheet")}, roles: []string{g.OfficerRoleID}}
		}, "Budget Sheet for **Spring social** is overdue."},
		{"engage_overdue", 21, func(w *world, g guildFx, e eventFx) who {
			return who{users: []string{w.assign(g, e, "engage_post")}, roles: []string{g.OfficerRoleID}}
		}, "Engage post for **Spring social** is overdue."},
		{"engage_picture_late", 30, func(w *world, g guildFx, e eventFx) who {
			w.engageDoneOn(e, dateOffset(-7))
			return who{roles: []string{g.MarketingRoleID}}
		}, "Engage picture for **Spring social** hasn't been added yet."},
		{"marketing_week", 7, func(w *world, g guildFx, e eventFx) who { return who{roles: []string{g.MarketingRoleID}} }, "in 7 days."},
		{"slides_unassigned", 7, func(w *world, g guildFx, e eventFx) who { return who{roles: []string{g.OfficerRoleID}} }, "Nobody is on Slides for **Spring social**."},
		{"pickup_unset", 7, func(w *world, g guildFx, e eventFx) who {
			w.pickupAt(e, "17:30")
			if got := w.text(`SELECT status::text FROM discord_bot.event_steps WHERE event_id = $1 AND kind = 'food_pickup'`, e.ID); got != "open" {
				t.Errorf("Food pickup is %s with a time and nobody on it", got)
			}
			return who{roles: []string{g.OfficerRoleID}}
		}, "Food pickup for **Spring social** isn't set up: nobody is on it."},
		{"slides_due", 2, func(w *world, g guildFx, e eventFx) who { return who{users: []string{w.assign(g, e, "slides")}} }, "Slides for **Spring social** are needed for the event on"},
		{"slides_tomorrow", 1, func(w *world, g guildFx, e eventFx) who { return who{users: []string{w.assign(g, e, "slides")}} }, "Slides for **Spring social** are needed for the event tomorrow"},
		{"event_today", 0, func(w *world, g guildFx, e eventFx) who {
			return who{roles: []string{g.OfficerRoleID, g.EventsCommitteeRoleID}}
		}, "**Spring social** is today"},
	} {
		t.Run("sends "+tc.kind+" on its day", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			e := w.event(g, "Spring social", dateOffset(tc.days))
			expected := tc.setup(w, g, e)

			if got := w.run([]guildFx{g}); got.Status != StatusSucceeded {
				t.Fatalf("status = %s (%s)", got.Status, got.Error)
			}

			var message *sent
			for _, m := range w.sentMessages() {
				if strings.Contains(m.Content, tc.text) {
					message = &m
					break
				}
			}
			if message == nil {
				t.Fatalf("no message holds %q: %+v", tc.text, w.sentMessages())
			}
			slices.Sort(message.Roles)
			slices.Sort(expected.roles)
			if message.ThreadID != e.ThreadID || len(message.Parse) != 0 || !equalIDs(message.Users, expected.users) || !equalIDs(message.Roles, expected.roles) {
				t.Errorf("sent %+v, want thread %s, users %v, roles %v", message, e.ThreadID, expected.users, expected.roles)
			}
			var of []eventLog
			for _, r := range w.eventLogRows(e) {
				if r.Kind == tc.kind {
					of = append(of, r)
				}
			}
			if len(of) != 1 || of[0].Date != dateOffset(0) || of[0].State != "sent" {
				t.Errorf("log = %+v", of)
			}
		})
	}

	t.Run("sends engage_picture_late a week after Engage post, though the event has passed", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(-4))
		w.engageDoneOn(e, dateOffset(-7))

		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("status = %s", got)
		}

		messages := w.sentMessages()
		if len(messages) != 1 || !strings.Contains(messages[0].Content, "Engage picture for **Spring social**") {
			t.Fatalf("sent %+v", messages)
		}
		if rows := w.eventLogRows(e); len(rows) != 1 || rows[0].Kind != "engage_picture_late" || rows[0].Date != dateOffset(0) || rows[0].State != "sent" {
			t.Errorf("log = %+v", rows)
		}
	})

	for _, tc := range []struct {
		kind  string
		days  int
		setup func(w *world, g guildFx, e eventFx)
	}{
		{"steps_unassigned", 35, func(w *world, g guildFx, e eventFx) { w.assign(g, e, "budget_sheet"); w.assign(g, e, "engage_post") }},
		{"budget_due", 28, func(w *world, g guildFx, e eventFx) { w.assign(g, e, "budget_sheet"); w.complete(e, "budget_sheet") }},
		{"budget_due", 28, func(*world, guildFx, eventFx) {}},
		{"engage_due", 28, func(*world, guildFx, eventFx) {}},
		{"budget_overdue", 21, func(w *world, g guildFx, e eventFx) { w.complete(e, "budget_sheet") }},
		{"engage_overdue", 21, func(w *world, g guildFx, e eventFx) { w.complete(e, "engage_post") }},
		{"engage_picture_late", 30, func(w *world, g guildFx, e eventFx) {
			w.engageDoneOn(e, dateOffset(-7))
			w.complete(e, "engage_picture")
		}},
		{"slides_unassigned", 7, func(w *world, g guildFx, e eventFx) { w.slidesNotNeeded(e) }},
		{"pickup_unset", 7, func(w *world, g guildFx, e eventFx) { w.assign(g, e, "food_pickup"); w.pickupAt(e, "17:30") }},
		{"slides_due", 2, func(*world, guildFx, eventFx) {}},
		{"slides_tomorrow", 1, func(w *world, g guildFx, e eventFx) { w.assign(g, e, "slides"); w.slidesNotNeeded(e) }},
	} {
		t.Run("skips "+tc.kind+" when it is not needed", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			e := w.event(g, "Spring social", dateOffset(tc.days))
			tc.setup(w, g, e)

			if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
				t.Fatalf("status = %s", got)
			}
			if slices.Contains(kindsOf(w.eventLogRows(e)), tc.kind) {
				t.Errorf("%s was claimed: %+v", tc.kind, w.eventLogRows(e))
			}
		})
	}

	t.Run("sends a due ping again once the step is undone", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(28))
		user := w.assign(g, e, "budget_sheet")
		w.complete(e, "budget_sheet")
		w.reopenStep(e, "budget_sheet")

		w.run([]guildFx{g})

		for _, m := range w.sentMessages() {
			if strings.Contains(m.Content, "Budget Sheet") {
				if !reflect.DeepEqual(m.Users, []string{user}) {
					t.Errorf("pinged %v, want %s", m.Users, user)
				}
				return
			}
		}
		t.Errorf("no Budget Sheet ping: %+v", w.sentMessages())
	})

	t.Run("sends nothing for a closed event", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := []eventFx{w.event(g, "Spring social", dateOffset(0)), w.event(g, "Spring social", dateOffset(7))}
		w.exec(`UPDATE discord_bot.events SET status = 'closed'`)

		w.run([]guildFx{g})

		if len(w.posts()) != 0 {
			t.Error("a closed event was reminded")
		}
		for _, e := range events {
			if rows := w.eventLogRows(e); len(rows) != 0 {
				t.Errorf("log = %+v", rows)
			}
		}
	})

	t.Run("sends no daily list, and does not catch up a day already past", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		// Every step open and nobody on any, 3 to 6 days out: past the week-before pings.
		var events []eventFx
		for _, days := range []int{3, 4, 5, 6} {
			events = append(events, w.event(g, "Spring social", dateOffset(days)))
		}

		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("status = %s", got)
		}
		if got := sentBesidesSaturday(w, g); len(got) != 0 {
			t.Errorf("sent %+v", got)
		}
		for _, e := range events {
			if rows := besidesSaturday(w.eventLogRows(e)); len(rows) != 0 {
				t.Errorf("log = %+v", rows)
			}
		}
	})

	t.Run("makes no second post, nor any request, on a rerun the same day", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.event(g, "Spring social", dateOffset(0))

		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("status = %s", got)
		}
		w.reset()
		if got := w.run([]guildFx{g}).Status; got != StatusDuplicate || len(w.requestList()) != 0 || len(w.sentMessages()) != 0 {
			t.Errorf("rerun = %s with %d requests", got, len(w.requestList()))
		}
	})
}

func equalIDs(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestFoodPickupReminders(t *testing.T) {
	t.Run("pings every pickup person two days before, with the time", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Movie night", dateOffset(2))
		people := w.readyForPickup(g, e, 2)

		w.run([]guildFx{g})

		messages := sentBesidesSaturday(w, g)
		if len(messages) != 1 {
			t.Fatalf("%d sent besides the Saturday ping", len(messages))
		}
		m := messages[0]
		stamp := "at <t:" + strconv.FormatInt(parseDate(t, dateOffset(2)+"T17:30:00Z"), 10) + ":t>"
		if m.ThreadID != e.ThreadID || !equalIDs(m.Users, people) || len(m.Roles) != 0 || !strings.Contains(m.Content, "Movie night") ||
			!strings.Contains(m.Content, stamp) || !strings.Contains(m.Content, "in 2 days") {
			t.Errorf("sent %+v, want %s", m, stamp)
		}
		if rows := besidesSaturday(w.eventLogRows(e)); len(rows) != 1 || rows[0].Kind != "pickup_before" || rows[0].Date != dateOffset(0) || rows[0].State != "sent" {
			t.Errorf("log = %+v", rows)
		}
	})

	t.Run("pings them again on the day, apart from the event-day ping, before the budget is approved", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(0))
		w.complete(e, "budget_sheet", "engage_post")
		person := w.assign(g, e, "food_pickup")
		w.pickupAt(e, "09:05")

		w.run([]guildFx{g})

		messages := w.sentMessages()
		if len(messages) != 2 {
			t.Fatalf("%d sent, want 2", len(messages))
		}
		stamp := "<t:" + strconv.FormatInt(parseDate(t, dateOffset(0)+"T09:05:00Z"), 10) + ":t>"
		var pickup *sent
		for _, m := range messages {
			if strings.Contains(m.Content, stamp) {
				pickup = &m
			}
		}
		if pickup == nil || !reflect.DeepEqual(pickup.Users, []string{person}) || !strings.Contains(pickup.Content, "today") {
			t.Fatalf("pickup message = %+v", pickup)
		}
		kinds := kindsOf(w.eventLogRows(e))
		slices.Sort(kinds)
		if !reflect.DeepEqual(kinds, []string{"event_today", "pickup_day"}) {
			t.Errorf("kinds = %v", kinds)
		}
	})

	for _, days := range []int{1, 3} {
		t.Run("sends nothing "+strconv.Itoa(days)+" days before, once only Food pickup is open", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			e := w.event(g, "Spring social", dateOffset(days))
			w.readyForPickup(g, e, 1)

			w.run([]guildFx{g})

			if got := sentBesidesSaturday(w, g); len(got) != 0 {
				t.Errorf("sent %+v", got)
			}
			if rows := besidesSaturday(w.eventLogRows(e)); len(rows) != 0 {
				t.Errorf("log = %+v", rows)
			}
		})
	}
}

func parseDate(t *testing.T, iso string) int64 {
	t.Helper()
	at, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		t.Fatal(err)
	}
	return at.Unix()
}

func TestClaimsLeftByAnEarlierRun(t *testing.T) {
	t.Run("takes over a stale claim and sends it once, but waits on a fresh one", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		stale, fresh := w.event(g, "Spring social", dateOffset(0)), w.event(g, "Spring social", dateOffset(0))
		w.claimAgo(stale, dateOffset(0), 90, "event_today")
		w.claimAgo(fresh, dateOffset(0), 1, "event_today")

		if got := w.run([]guildFx{g}); got.Error != "reminders_incomplete" {
			t.Fatalf("result = %+v", got)
		}
		var threads []string
		for _, m := range w.sentMessages() {
			threads = append(threads, m.ThreadID)
		}
		if !reflect.DeepEqual(threads, []string{stale.ThreadID}) {
			t.Errorf("sent to %v, want the stale one alone", threads)
		}
		if rows := w.eventLogRows(stale); len(rows) != 1 || rows[0].State != "sent" || rows[0].Attempts != 2 {
			t.Errorf("stale log = %+v", rows)
		}
		if rows := w.eventLogRows(fresh); len(rows) != 1 || rows[0].State != "claimed" {
			t.Errorf("fresh log = %+v", rows)
		}
	})

	t.Run("closes yesterday's stale claim as skipped, and sends today's", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(0))
		w.claimAgo(e, dateOffset(-1), 24*60, "event_today")

		w.run([]guildFx{g})

		rows := w.eventLogRows(e)
		if len(w.sentMessages()) != 1 || len(rows) != 2 || rows[0].Date != dateOffset(-1) || rows[0].State != "skipped" || rows[1].Date != dateOffset(0) || rows[1].State != "sent" {
			t.Errorf("%d sent, log = %+v", len(w.sentMessages()), rows)
		}
	})

	for _, pause := range pauses {
		t.Run("keeps a stale claim while "+pause.name+", and sends it once that is undone", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			e := w.event(g, "Spring social", dateOffset(0))
			w.claimAgo(e, dateOffset(0), 90, "event_today")
			pause.apply(w, g, false)

			if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
				t.Fatalf("status = %s", got)
			}
			if rows := w.eventLogRows(e); len(w.posts()) != 0 || len(rows) != 1 || rows[0].State != "claimed" {
				t.Fatalf("%d posts, log = %+v", len(w.posts()), rows)
			}

			pause.apply(w, g, true)
			// Lets another run start in this slot, as after a failed run.
			w.exec(`UPDATE discord_bot.job_runs SET status = 'failed', error = 'test' WHERE job_name = 'reminders'`)
			w.run([]guildFx{g})

			if rows := w.eventLogRows(e); len(w.sentMessages()) != 1 || len(rows) != 1 || rows[0].State != "sent" || rows[0].Attempts != 2 {
				t.Errorf("%d sent, log = %+v", len(w.sentMessages()), rows)
			}
		})

		t.Run("keeps a stale Engage picture late claim a week after Engage post while "+pause.name+", and sends it once that is undone", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			// The event is past, so the closer cannot lean on its date: the ping goes out only on
			// the seventh day, and a claim closed as skipped now would never be sent.
			e := w.event(g, "Spring social", dateOffset(-4))
			w.engageDoneOn(e, dateOffset(-7))
			w.claimAgo(e, dateOffset(0), 90, "engage_picture_late")
			pause.apply(w, g, false)

			if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
				t.Fatalf("status = %s", got)
			}
			if rows := w.eventLogRows(e); len(w.posts()) != 0 || len(rows) != 1 || rows[0].State != "claimed" {
				t.Fatalf("%d posts, log = %+v", len(w.posts()), rows)
			}

			pause.apply(w, g, true)
			w.exec(`UPDATE discord_bot.job_runs SET status = 'failed', error = 'test' WHERE job_name = 'reminders'`)
			w.run([]guildFx{g})

			if rows := w.eventLogRows(e); len(w.sentMessages()) != 1 || len(rows) != 1 || rows[0].Kind != "engage_picture_late" || rows[0].State != "sent" || rows[0].Attempts != 2 {
				t.Errorf("%d sent, log = %+v", len(w.sentMessages()), rows)
			}
		})
	}

	t.Run("sends without pings from the third attempt", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(0))
		w.claimAgo(e, dateOffset(0), 90, "event_today")
		w.exec(`UPDATE discord_bot.event_reminder_log SET attempts = 2 WHERE event_id = $1`, e.ID)

		w.run([]guildFx{g})

		messages := w.sentMessages()
		if len(messages) != 1 || len(messages[0].Users) != 0 || len(messages[0].Roles) != 0 || !strings.Contains(messages[0].Content, "<@&"+g.OfficerRoleID+">") {
			t.Errorf("sent %+v, want the text with its mentions and no pings", messages)
		}
	})
}

func TestWhatStopsEventReminders(t *testing.T) {
	t.Run("sends nothing to a guild no longer allowed", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(0))

		w.run(nil)

		if len(w.requestList()) != 0 || len(w.eventLogRows(e)) != 0 {
			t.Error("a guild that is not allowed was reminded")
		}
		if got := w.jobRow().count("event_guilds_not_allowed"); got != 1 {
			t.Errorf("event_guilds_not_allowed = %d", got)
		}
	})

	t.Run("names an event whose post is gone, and sends nothing", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.event(g, "Spring social", dateOffset(0))
		w.exec(`UPDATE discord_bot.events SET thread_status = 'missing' WHERE id = $1`, e.ID)

		w.run([]guildFx{g})

		if len(w.posts()) != 0 {
			t.Error("a post was made")
		}
		if ids, _ := w.jobRow().Results["missing_event_ids"].([]any); len(ids) != 1 || ids[0] != e.ID {
			t.Errorf("results = %v", w.jobRow().Results)
		}
	})

	for _, tc := range []struct {
		name, state  string
		status, code int
		runStatus    string
	}{
		{"refuses the bot", "claimed", 403, 50001, StatusFailed},
		{"will not take the text", "skipped", 400, 50035, StatusSucceeded},
	} {
		t.Run("when a thread "+tc.name+", goes on to the others and leaves the claim "+tc.state, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			made, other := w.event(g, "Spring social", dateOffset(0)), w.event(g, "Spring social", dateOffset(0))
			w.gate = failPost(made.ThreadID, tc.status, tc.code) //nolint:bodyclose // the stub's response is closed by the client that reads it.

			if got := w.run([]guildFx{g}).Status; got != tc.runStatus {
				t.Errorf("status = %s, want %s", got, tc.runStatus)
			}
			var threads []string
			for _, m := range w.sentMessages() {
				threads = append(threads, m.ThreadID)
			}
			if !reflect.DeepEqual(threads, []string{other.ThreadID}) {
				t.Errorf("sent to %v, want the other thread alone", threads)
			}
			if rows := w.eventLogRows(made); len(rows) != 1 || rows[0].State != tc.state {
				t.Errorf("log = %+v, want %s", rows, tc.state)
			}
		})
	}
}
