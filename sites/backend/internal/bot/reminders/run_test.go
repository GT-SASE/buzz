package reminders

import (
	"context"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The daily task reminder run against the real schema, with Discord mocked at the
// transport. ports: sites/discord-bot/test/db/reminder-run.test.ts (its job lock and
// claim cases are in internal/db/bot).

// eventWithThread is an event 2030-01-15 with a post. These tests are about task
// reminders, so the event's own reminders have nothing to say.
func (w *world) eventWithThread(g guildFx, name string) eventFx {
	e := w.event(g, name, "2030-01-15")
	w.finishEventSteps(e.ID)
	return e
}

type dueEvent struct {
	eventFx
	TaskID string
}

// eventsDueIn is one event per entry, each holding one task due in that many days.
func (w *world) eventsDueIn(g guildFx, days ...int) []dueEvent {
	var out []dueEvent
	for _, offset := range days {
		e := w.eventWithThread(g, "General meeting")
		out = append(out, dueEvent{e, w.task(g, e.ID, dateOffset(offset), "Book the room", testsupport.FakeID())})
	}
	return out
}

type logRow struct {
	Kind, State       string
	Attempts, Refused int
	MessageID         *string
}

func (w *world) logRows(taskID string) []logRow {
	var out []logRow
	for _, r := range w.rows(`SELECT kind::text AS kind, state::text AS state, attempts, refused_attempts, message_id::text AS message_id
		FROM discord_bot.reminder_log WHERE task_id = $1 ORDER BY kind::text`, taskID) {
		row := logRow{Kind: r["kind"].(string), State: r["state"].(string), Attempts: int(r["attempts"].(int32)), Refused: int(r["refused_attempts"].(int32))}
		if m, ok := r["message_id"].(string); ok {
			row.MessageID = &m
		}
		out = append(out, row)
	}
	return out
}

func (w *world) allLogRows(taskIDs ...string) []logRow {
	var out []logRow
	for _, id := range taskIDs {
		out = append(out, w.logRows(id)...)
	}
	return out
}

func states(rows []logRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.State
	}
	return out
}

func taskIDs(events []dueEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.TaskID
	}
	return out
}

// staleClaim claims a reminder as an earlier run would have, and lets the claim go stale.
func (w *world) staleClaim(taskID, kind, due string, attempts int) {
	w.t.Helper()
	token, err := w.store.ClaimReminder(w.t.Context(), bot.ReminderKey{TaskID: taskID, Kind: kind, DueDate: due}, nil)
	if err != nil || token == "" {
		w.t.Fatalf("claim = %q, %v", token, err)
	}
	w.exec(`UPDATE discord_bot.reminder_log SET attempts = $2, claimed_at = now() - interval '2 hours' WHERE task_id = $1`, taskID, attempts)
}

// staleAllClaims is the 17:00 cron, by which time a morning claim has gone stale.
func (w *world) staleAllClaims() {
	w.exec(`UPDATE discord_bot.reminder_log SET claimed_at = now() - interval '2 hours'`)
}

// nextDay moves the clock on by a day as far as the lock and the claims can tell.
func (w *world) nextDay() {
	w.exec(`UPDATE discord_bot.job_runs SET started_at = started_at - interval '25 hours', heartbeat_at = heartbeat_at - interval '25 hours' WHERE job_name = 'reminders'`)
	w.exec(`UPDATE discord_bot.reminder_log SET claimed_at = claimed_at - interval '25 hours'`)
}

func unavailable503(method, _ string, _ *sent) *http.Response {
	if method == http.MethodPost {
		return jsonResponse(http.StatusServiceUnavailable, map[string]string{"message": "unavailable"})
	}
	return nil
}

func TestANormalRun(t *testing.T) {
	t.Run("claims, sends once to the thread and marks sent", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.eventWithThread(g, "Spring gala")
		assignee := testsupport.FakeID()
		taskID := w.task(g, e.ID, dateOffset(1), "Book it", assignee)
		notYetDue := w.task(g, e.ID, dateOffset(4), "Book the room", testsupport.FakeID())

		result := w.run([]guildFx{g})

		if result.Status != StatusSucceeded {
			t.Fatalf("status = %s (%s)", result.Status, result.Error)
		}
		messages := w.sentMessages()
		if len(messages) != 1 {
			t.Fatalf("%d messages", len(messages))
		}
		m := messages[0]
		if m.ThreadID != e.ThreadID || !reflect.DeepEqual(m.Users, []string{assignee}) || len(m.Parse) != 0 || m.Flags&4 != 4 {
			t.Errorf("sent %+v, want the thread, the assignee only, embeds suppressed", m)
		}
		for _, want := range []string{"Spring gala", "<@" + assignee + ">", "Book it", "1 day left"} {
			if !strings.Contains(m.Content, want) {
				t.Errorf("content %q lacks %q", m.Content, want)
			}
		}
		if !reflect.DeepEqual(m.Buttons, []string{"task.done:" + taskID}) {
			t.Errorf("buttons = %v", m.Buttons)
		}
		rows := w.logRows(taskID)
		if len(rows) != 2 || rows[0].Kind != "one_day" || rows[0].State != "sent" || rows[0].Attempts != 1 || rows[1].Kind != "three_days" || rows[1].State != "skipped" {
			t.Fatalf("log = %+v", rows)
		}
		if rows[0].MessageID == nil || !regexp.MustCompile(`^[0-9]+$`).MatchString(*rows[0].MessageID) {
			t.Errorf("message id = %v", rows[0].MessageID)
		}
		if len(w.logRows(notYetDue)) != 0 {
			t.Error("a task not yet due was logged")
		}
		if row := w.jobRow(); row.count("messages_sent") != 1 || row.count("reminders_sent") != 1 {
			t.Errorf("results = %v", row.Results)
		}
	})

	t.Run("sends nothing to a guild no longer allowed", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3)
		w.run(nil)
		if len(w.requestList()) != 0 || len(w.logRows(events[0].TaskID)) != 0 {
			t.Error("a guild that is not allowed was reminded")
		}
		if got := w.jobRow().count("guilds_not_allowed"); got != 1 {
			t.Errorf("guilds_not_allowed = %d", got)
		}
	})

	t.Run("sends once when invoked twice in a row", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.eventsDueIn(g, 3)
		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("first = %s", got)
		}
		w.reset()
		// The same slot's recovery cron, or a second delivery of the first.
		if got := w.run([]guildFx{g}).Status; got != StatusDuplicate {
			t.Errorf("second = %s", got)
		}
		if len(w.requestList()) != 0 {
			t.Error("the repeat made requests")
		}
	})

	t.Run("leaves what is over the message cap unclaimed for the next day", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3, 3, 3)

		result := w.run([]guildFx{g}, runOpts{Limits: Limits{MaxMessages: 2}})

		if result.Status != StatusSucceeded || len(w.sentMessages()) != 2 {
			t.Fatalf("status %s, %d sent", result.Status, len(w.sentMessages()))
		}
		if row := w.jobRow(); row.count("messages_sent") != 2 || row.count("deferred_cap") != 1 {
			t.Errorf("results = %v", row.Results)
		}
		if !strings.Contains(w.logged(), "message cap") {
			t.Errorf("log = %q", w.logged())
		}
		if got := len(w.allLogRows(taskIDs(events)...)); got != 2 {
			t.Errorf("%d reminders logged, want the two sent", got)
		}
		// A same-day repeat must not send the remainder.
		if got := w.run([]guildFx{g}).Status; got != StatusDuplicate || len(w.sentMessages()) != 2 {
			t.Errorf("repeat = %s with %d sent", got, len(w.sentMessages()))
		}
		w.nextDay()
		w.run([]guildFx{g})
		if got := len(w.sentMessages()); got != 3 {
			t.Errorf("%d sent after the next day, want 3", got)
		}
	})

	t.Run("skips text Discord refuses without blocking the others in its message", func(t *testing.T) {
		const poison = "forbiddenword"
		w := newWorld(t)
		g := w.guildInZone()
		e := w.eventWithThread(g, "General meeting")
		good := w.task(g, e.ID, dateOffset(3), "Good one", testsupport.FakeID())
		bad := w.task(g, e.ID, dateOffset(3), poison, testsupport.FakeID())
		other := w.task(g, e.ID, dateOffset(3), "Good two", testsupport.FakeID())
		w.gate = func(method, _ string, m *sent) *http.Response {
			if method == http.MethodPost && strings.Contains(m.Content, poison) {
				return jsonResponse(http.StatusBadRequest, map[string]int{"code": 200000})
			}
			return nil
		}

		result := w.run([]guildFx{g})

		if result.Status != StatusSucceeded {
			t.Fatalf("status = %s (%s)", result.Status, result.Error)
		}
		for _, m := range w.sentMessages() {
			if strings.Contains(m.Content, poison) {
				t.Errorf("the refused text went out: %q", m.Content)
			}
		}
		if got := states(w.allLogRows(good, other, bad)); !reflect.DeepEqual(got, []string{"sent", "sent", "skipped"}) {
			t.Errorf("states = %v", got)
		}
		if row := w.jobRow(); row.count("items_refused") != 1 || row.count("batches_retried") != 1 || row.count("reminders_sent") != 2 {
			t.Errorf("results = %v", row.Results)
		}
		if logged := w.logged(); !strings.Contains(logged, bad) || strings.Contains(logged, poison) {
			t.Errorf("log %q must name the task and not its text", logged)
		}
	})
}

func TestCrashes(t *testing.T) {
	t.Run("between send and mark, leaves the claim, then resends exactly once the next day", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3)
		taskID := events[0].TaskID
		// After the first send, every database request fails, as if the process died.
		w.gate = func(method, _ string, _ *sent) *http.Response {
			if method == http.MethodPost {
				w.store.Close()
			}
			return nil
		}

		w.run([]guildFx{g})
		w.reopen()
		w.gate = nil

		if len(w.sentMessages()) != 1 {
			t.Fatalf("%d sent", len(w.sentMessages()))
		}
		if got := states(w.logRows(taskID)); !reflect.DeepEqual(got, []string{"claimed"}) {
			t.Fatalf("log = %v", got)
		}
		// The dead run's row is still 'running', and a fresh claim is left alone.
		if got := w.run([]guildFx{g}).Status; got != StatusDuplicate || len(w.sentMessages()) != 1 {
			t.Fatalf("rerun = %s with %d sent", got, len(w.sentMessages()))
		}
		w.nextDay()
		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded || len(w.sentMessages()) != 2 {
			t.Fatalf("next day = %s with %d sent", got, len(w.sentMessages()))
		}
		if rows := w.logRows(taskID); len(rows) != 1 || rows[0].State != "sent" || rows[0].Attempts != 2 {
			t.Fatalf("log = %+v", rows)
		}
		w.nextDay()
		w.run([]guildFx{g})
		if len(w.sentMessages()) != 2 {
			t.Errorf("%d sent after another day, want still 2", len(w.sentMessages()))
		}
	})

	t.Run("counts the time the lock took against the run's budget", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.eventsDueIn(g, 3)
		base := time.Now()
		var reads int
		clock := func() time.Time {
			reads++
			// The first two reads are before the lock, and the lock takes 15 s.
			if reads <= 2 {
				return base
			}
			return base.Add(15 * time.Second)
		}

		result := w.run([]guildFx{g}, runOpts{Now: clock, Limits: Limits{Work: 10 * time.Second, HardStop: 20 * time.Second}})

		if result.Status != StatusFailed || result.Error != "reminders_incomplete" || len(w.sentMessages()) != 0 {
			t.Errorf("result = %+v with %d sent", result, len(w.sentMessages()))
		}
		if got := w.jobRow().count("deferred_deadline"); got != 1 {
			t.Errorf("deferred_deadline = %d", got)
		}
	})

	// The last catch in RunReminders: if it recorded nothing, the crashed run would count
	// as a success and the lock would refuse the recovery cron.
	t.Run("records a panic outside the per-event work as failed, and the next run still sends", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.eventsDueIn(g, 1)
		// The run reads the clock when it begins, for its slot, and first thing in its work,
		// so a panic on the third read lands in the work and nowhere else.
		reads := 0
		clock := func() time.Time {
			reads++
			if reads == 3 {
				panic("clock failure")
			}
			return time.Now()
		}

		result := w.run([]guildFx{g}, runOpts{Now: clock})

		if result.Status != StatusFailed || result.Error != "unexpected" || len(w.posts()) != 0 {
			t.Fatalf("result = %+v with %d posts", result, len(w.posts()))
		}
		if row := w.jobRow(); row.Status != "failed" || row.Error == nil || *row.Error != "unexpected" {
			t.Errorf("job row = %+v", row)
		}
		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded || len(w.sentMessages()) != 1 {
			t.Errorf("next run = %s with %d sent", got, len(w.sentMessages()))
		}
	})
}

func TestFailuresThatStopTheRun(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		answer     func() *http.Response
	}{
		{"the first 401", "discord_unauthorized:401", func() *http.Response { return jsonResponse(http.StatusUnauthorized, map[string]int{"code": 0}) }},
		{"a global rate limit", "discord_rate_limited:429", func() *http.Response {
			r := jsonResponse(http.StatusTooManyRequests, map[string]any{"retry_after": 1, "global": true})
			r.Header.Set("X-RateLimit-Scope", "global")
			return r
		}},
	} {
		t.Run("stops on "+tc.name+" after exactly one request", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			events := w.eventsDueIn(g, 3, 3)
			w.gate = func(string, string, *sent) *http.Response { return tc.answer() }

			result := w.run([]guildFx{g})

			if len(w.requestList()) != 1 || result.Status != StatusFailed || result.Error != tc.want {
				t.Fatalf("%d requests, result %+v", len(w.requestList()), result)
			}
			row := w.jobRow()
			if row.Status != "failed" || row.Error == nil || *row.Error != tc.want || row.count("deferred_halted") != 1 {
				t.Errorf("job row = %+v", row)
			}
			if got := len(w.allLogRows(taskIDs(events)...)); got != 1 {
				t.Errorf("%d claims, want the first alone", got)
			}
		})
	}

	t.Run("stops at a failure that may clear, and the 17:00 run sends what it left", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3, 3, 3)
		ids := taskIDs(events)
		w.gate = unavailable503

		morning := w.run([]guildFx{g})

		if len(w.posts()) != 1 || morning.Status != StatusFailed || morning.Error != "discord_api:503" {
			t.Fatalf("%d posts, morning %+v", len(w.posts()), morning)
		}
		if row := w.jobRow(); row.count("retry_later") != 1 || row.count("deferred_halted") != 2 {
			t.Errorf("results = %v", row.Results)
		}
		if got := len(w.allLogRows(ids...)); got != 1 {
			t.Errorf("%d claims, want the first alone", got)
		}
		// What the health check's freshness alert reads.
		if latest, err := w.store.GetLatestSucceededJobRun(t.Context(), bot.JobReminders); err != nil || latest != nil {
			t.Errorf("latest success = %v, %v, want none", latest, err)
		}

		w.gate = nil
		w.staleAllClaims()
		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("recovery = %s", got)
		}
		if len(w.sentMessages()) != 3 {
			t.Errorf("%d sent, want 3", len(w.sentMessages()))
		}
		if got := states(w.allLogRows(ids...)); !reflect.DeepEqual(got, []string{"sent", "sent", "sent"}) {
			t.Errorf("states = %v", got)
		}
		if latest, err := w.store.GetLatestSucceededJobRun(t.Context(), bot.JobReminders); err != nil || latest == nil || latest.JobName != "reminders" {
			t.Errorf("latest success = %v, %v", latest, err)
		}
	})

	for name, days := range map[string]int{"due today": 0, "due tomorrow": 1} {
		t.Run("after a failed morning and a rerun, leaves the slot to the recovery cron, for a task "+name, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			e := w.eventWithThread(g, "General meeting")
			person := testsupport.FakeID()
			taskID := w.task(g, e.ID, dateOffset(days), "B", person)

			w.gate = unavailable503
			if got := w.run([]guildFx{g}).Status; got != StatusFailed {
				t.Fatalf("morning = %s", got)
			}
			// A second delivery or a by-hand run, with Discord working again.
			w.gate = nil
			if got := w.run([]guildFx{g}); got.Status != StatusFailed || got.Error != "reminders_incomplete" {
				t.Fatalf("rerun = %+v", got)
			}
			if len(w.sentMessages()) != 0 || w.jobRow().count("fresh_claims_waiting") != 1 {
				t.Fatalf("%d sent, results %v", len(w.sentMessages()), w.jobRow().Results)
			}

			w.staleAllClaims()
			if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
				t.Fatalf("recovery = %s", got)
			}
			messages := w.sentMessages()
			if len(messages) != 1 || messages[0].ThreadID != e.ThreadID || !reflect.DeepEqual(messages[0].Users, []string{person}) {
				t.Fatalf("sent %+v", messages)
			}
			sentOne := false
			for _, r := range w.logRows(taskID) {
				sentOne = sentOne || r.State == "sent"
			}
			if !sentOne {
				t.Error("no log row was marked sent")
			}
		})
	}
}

func TestTargetsThatFail(t *testing.T) {
	t.Run("marks the forum, and skips its other events, only when a GET says it is gone", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3, 3)
		w.gate = func(string, string, *sent) *http.Response {
			return jsonResponse(http.StatusNotFound, map[string]int{"code": 10003})
		}

		result := w.run([]guildFx{g})

		if result.Status != StatusSucceeded {
			t.Fatalf("status = %s (%s)", result.Status, result.Error)
		}
		if got := w.text(`SELECT status::text FROM discord_bot.managed_channels WHERE guild_id = $1`, g.GuildID); got != "unavailable" {
			t.Errorf("forum is %s", got)
		}
		if len(w.requestList()) != 2 || len(w.allLogRows(taskIDs(events)...)) != 1 {
			t.Errorf("%d requests, %d claims", len(w.requestList()), len(w.allLogRows(taskIDs(events)...)))
		}
		if row := w.jobRow(); row.count("channels_gone") != 1 || row.count("claim_lost") != 1 {
			t.Errorf("results = %v", row.Results)
		}
	})

	t.Run("does not mark a thread missing when the forum answers from another guild", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3)
		refused := false
		w.gate = func(method, path string, _ *sent) *http.Response {
			if method == http.MethodPost {
				refused = true
				return jsonResponse(http.StatusNotFound, map[string]int{"code": 10003})
			}
			if refused && strings.HasSuffix(path, g.ChannelID) {
				return jsonResponse(http.StatusOK, map[string]any{"id": g.ChannelID, "type": 15, "guild_id": testsupport.FakeID()})
			}
			return nil
		}

		w.run([]guildFx{g})

		if got := w.text(`SELECT thread_status::text FROM discord_bot.events WHERE thread_id = $1`, events[0].ThreadID); got != "active" {
			t.Errorf("thread status = %s, want active", got)
		}
	})

	t.Run("sends nothing to a thread whose parent is not managed, and keeps the claim", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3)
		w.mu.Lock()
		w.channels[events[0].ThreadID] = map[string]any{"id": events[0].ThreadID, "type": 11, "guild_id": g.GuildID, "parent_id": testsupport.FakeID()}
		w.mu.Unlock()

		result := w.run([]guildFx{g})

		if result.Error != "reminders_incomplete" || len(w.posts()) != 0 {
			t.Errorf("result %+v with %d posts", result, len(w.posts()))
		}
		if got := states(w.logRows(events[0].TaskID)); !reflect.DeepEqual(got, []string{"claimed"}) {
			t.Errorf("log = %v", got)
		}
		if got := w.jobRow().count("retry_later"); got != 1 {
			t.Errorf("retry_later = %d", got)
		}
	})
}

func TestTheRepeatPingGuard(t *testing.T) {
	for _, tc := range []struct {
		attempts int
		pings    bool
	}{{1, true}, {2, false}} {
		w := newWorld(t)
		g := w.guildInZone()
		e := w.eventWithThread(g, "General meeting")
		person := testsupport.FakeID()
		taskID := w.task(g, e.ID, dateOffset(3), "Book", person)
		w.staleClaim(taskID, "three_days", dateOffset(3), tc.attempts)

		w.run([]guildFx{g})

		messages := w.sentMessages()
		if len(messages) != 1 {
			t.Fatalf("after %d earlier attempts: %d sent", tc.attempts, len(messages))
		}
		wantUsers := []string(nil)
		if tc.pings {
			wantUsers = []string{person}
		}
		if len(messages[0].Users) != len(wantUsers) || (tc.pings && messages[0].Users[0] != person) {
			t.Errorf("after %d earlier attempts: pings %v, want %v", tc.attempts, messages[0].Users, wantUsers)
		}
		if !strings.Contains(messages[0].Content, "<@"+person+">") {
			t.Errorf("the mention is not shown: %q", messages[0].Content)
		}
		if rows := w.logRows(taskID); len(rows) != 1 || rows[0].State != "sent" || rows[0].Attempts != tc.attempts+1 {
			t.Errorf("log = %+v", rows)
		}
	}

	// A refusal shows the send did not land, so the next send still pings. A failure that
	// may have landed counts as an attempt, and the guard withholds the ping.
	for _, tc := range []struct {
		name    string
		answer  func() *http.Response
		pings   bool
		refused int
	}{
		{"a missing permission", func() *http.Response { return jsonResponse(http.StatusForbidden, map[string]int{"code": 50013}) }, true, 2},
		{"a server error", func() *http.Response { return jsonResponse(http.StatusServiceUnavailable, map[string]string{}) }, false, 0},
	} {
		t.Run("after two runs ending in "+tc.name+", pings on the third", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			person := testsupport.FakeID()
			e := w.eventWithThread(g, "General meeting")
			taskID := w.task(g, e.ID, dateOffset(-5), "Book", person)

			w.gate = func(method, _ string, _ *sent) *http.Response {
				if method == http.MethodPost {
					return tc.answer()
				}
				return nil
			}
			w.run([]guildFx{g})
			w.nextDay()
			w.run([]guildFx{g})
			w.nextDay()
			w.gate = nil
			w.run([]guildFx{g})

			messages := w.sentMessages()
			if len(messages) != 1 {
				t.Fatalf("%d sent", len(messages))
			}
			if pinged := len(messages[0].Users) > 0; pinged != tc.pings {
				t.Errorf("pinged = %v, want %v", pinged, tc.pings)
			}
			found := false
			for _, r := range w.logRows(taskID) {
				found = found || (r.Kind == "overdue" && r.Refused == tc.refused)
			}
			if !found {
				t.Errorf("no overdue row with %d refused attempts: %+v", tc.refused, w.logRows(taskID))
			}
		})
	}

	t.Run("does not ping the old assignee of a task changed after the run read it", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		first, second := w.eventWithThread(g, "General meeting"), w.eventWithThread(g, "General meeting")
		w.task(g, first.ID, dateOffset(1), "Sent first", testsupport.FakeID())
		taskID := w.task(g, second.ID, dateOffset(3), "Old", testsupport.FakeID())
		after := testsupport.FakeID()
		var once sync.Once
		w.gate = func(method, _ string, _ *sent) *http.Response {
			if method == http.MethodPost {
				once.Do(func() {
					w.exec(`UPDATE discord_bot.tasks SET assignee_id = $2, description = 'New text' WHERE id = $1`, taskID, after)
				})
			}
			return nil
		}

		result := w.run([]guildFx{g})

		if result.Status != StatusFailed || result.Error != "reminders_incomplete" || w.jobRow().count("claim_outdated") != 1 {
			t.Fatalf("result %+v, results %v", result, w.jobRow().Results)
		}
		if len(w.sentMessages()) != 1 || len(w.logRows(taskID)) != 0 {
			t.Fatalf("%d sent, %d logged for the changed task", len(w.sentMessages()), len(w.logRows(taskID)))
		}

		// The recovery cron pings the new one.
		if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
			t.Fatalf("recovery = %s", got)
		}
		messages := w.sentMessages()
		last := messages[len(messages)-1]
		if last.ThreadID != second.ThreadID || !reflect.DeepEqual(last.Users, []string{after}) || !strings.Contains(last.Content, "New text") {
			t.Errorf("last = %+v", last)
		}
	})
}

func TestStaleClaimsOnTasksThePlanLeftOut(t *testing.T) {
	t.Run("leaves the claim alone for a guild no longer allowed", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		events := w.eventsDueIn(g, 3)
		w.staleClaim(events[0].TaskID, "three_days", dateOffset(3), 1)
		w.run(nil)
		if rows := w.logRows(events[0].TaskID); len(rows) != 1 || rows[0].State != "claimed" || rows[0].Attempts != 1 {
			t.Errorf("log = %+v", rows)
		}
	})

	for _, tc := range []struct{ name, change string }{
		{"its thread is missing", `UPDATE discord_bot.events SET thread_status = 'missing' WHERE id = $1`},
		{"its task is done", `UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE event_id = $1`},
		{"its forum is no longer managed", `UPDATE discord_bot.managed_channels SET status = 'removed'
			WHERE (guild_id, channel_id) = (SELECT guild_id, channel_id FROM discord_bot.events WHERE id = $1)`},
	} {
		t.Run("closes the claim as skipped when "+tc.name, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			events := w.eventsDueIn(g, 3)
			w.staleClaim(events[0].TaskID, "three_days", dateOffset(3), 1)
			w.exec(tc.change, events[0].ID)

			if got := w.run([]guildFx{g}).Status; got != StatusSucceeded {
				t.Fatalf("status = %s", got)
			}
			if rows := w.logRows(events[0].TaskID); len(rows) != 1 || rows[0].State != "skipped" || rows[0].Attempts != 1 {
				t.Errorf("log = %+v", rows)
			}
			if len(w.posts()) != 0 {
				t.Error("a reminder was posted")
			}
		})
	}
}

func TestEachGuildsOwnZone(t *testing.T) {
	// Midnight in Singapore falls between the two crons: 23:00 and then 01:00 there.
	for _, at := range []string{"2026-11-04T15:00:00Z", "2026-11-04T17:00:00Z"} {
		t.Run("plans the same Singapore day at "+at, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone("Asia/Singapore")
			e := w.eventWithThread(g, "General meeting")
			w.task(g, e.ID, "2026-11-05", "Book the room", testsupport.FakeID())
			instant, _ := time.Parse(time.RFC3339, at)

			w.run([]guildFx{g}, runOpts{Now: func() time.Time { return instant }})

			messages := w.sentMessages()
			if len(messages) != 1 || !strings.Contains(messages[0].Content, "1 day left") {
				t.Errorf("sent %+v", messages)
			}
		})
	}

	t.Run("uses each guild's own date", func(t *testing.T) {
		w := newWorld(t)
		auckland, newYork := w.guildInZone("Pacific/Auckland"), w.guildInZone("America/New_York")
		aucklandEvent, newYorkEvent := w.eventWithThread(auckland, "General meeting"), w.eventWithThread(newYork, "General meeting")
		w.task(auckland, aucklandEvent.ID, "2026-11-05", "Book the room", testsupport.FakeID())
		w.task(newYork, newYorkEvent.ID, "2026-11-05", "Book the room", testsupport.FakeID())
		instant, _ := time.Parse(time.RFC3339, "2026-11-04T15:00:00Z")

		w.run([]guildFx{auckland, newYork}, runOpts{Now: func() time.Time { return instant }})

		byThread := map[string]string{}
		for _, m := range w.sentMessages() {
			byThread[m.ThreadID] = m.Content
		}
		if !strings.Contains(byThread[aucklandEvent.ThreadID], "due today") || !strings.Contains(byThread[newYorkEvent.ThreadID], "1 day left") {
			t.Errorf("messages = %v", byThread)
		}
	})
}

func TestARunsWindowFollowsItsContext(t *testing.T) {
	start := time.Date(2026, 11, 15, 15, 0, 0, 0, time.UTC)
	limits := DefaultLimits()

	// With no end of its own, the limits decide.
	deadline, hardStop := runWindow(t.Context(), start, limits)
	if !deadline.Equal(start.Add(limits.Work)) || !hardStop.Equal(start.Add(limits.HardStop)) {
		t.Errorf("window = %v to %v, want the limits'", deadline, hardStop)
	}

	// A route's own 55 s ends before the 60 s the limits were made for: the last marks
	// need the time of two database calls before it, and the work stops early enough
	// for what is under way to be marked.
	ending, cancel := context.WithDeadline(t.Context(), start.Add(55*time.Second))
	defer cancel()
	deadline, hardStop = runWindow(ending, start, limits)
	if want := start.Add(55*time.Second - 2*DatabaseCall); !hardStop.Equal(want) {
		t.Errorf("hard stop = %v, want %v", hardStop, want)
	}
	if want := hardStop.Add(-(DatabaseCall + DiscordOperation + workMargin)); !deadline.Equal(want) {
		t.Errorf("deadline = %v, want %v", deadline, want)
	}

	// A context that ends later than the limits changes nothing.
	later, cancelLater := context.WithDeadline(t.Context(), start.Add(10*time.Minute))
	defer cancelLater()
	if d, h := runWindow(later, start, limits); !d.Equal(start.Add(limits.Work)) || !h.Equal(start.Add(limits.HardStop)) {
		t.Errorf("window = %v to %v, want the limits'", d, h)
	}
}

func TestAGuildsZoneIsFoundWhateverCaseItIsStoredIn(t *testing.T) {
	// The bot only saves a zone the database lists by that exact spelling, but PostgreSQL
	// and Intl take any case, and the Go zone lookup does not: a setting that was not
	// saved by the bot must not leave a guild without reminders.
	w := newWorld(t)
	g := w.guildInZone("America/New_York")
	w.exec(`UPDATE discord_bot.guild_config SET timezone = 'america/new_york' WHERE guild_id = $1`, g.GuildID)
	e := w.eventWithThread(g, "Spring gala")
	w.task(g, e.ID, dateOffset(1), "Book it", testsupport.FakeID())
	today := w.event(g, "Spring social", dateOffset(0))
	w.exec(`UPDATE discord_bot.events SET pickup_time = '17:30' WHERE id = $1`, today.ID)
	w.exec(`UPDATE discord_bot.event_steps SET status = 'done', completed_at = now(), completed_by = $2 WHERE event_id = $1 AND kind = 'food_pickup'`, today.ID, testsupport.FakeID())
	pickupPerson := w.assign(g, today, "food_pickup")

	result := w.run([]guildFx{g})

	if result.Status != StatusSucceeded || w.jobRow().count("guilds_invalid_zone") != 0 {
		t.Fatalf("result %+v, results %v", result, w.jobRow().Results)
	}
	var task, pickup string
	for _, m := range w.sentMessages() {
		switch {
		case strings.Contains(m.Content, "Book it"):
			task = m.Content
		case slices.Contains(m.Users, pickupPerson):
			pickup = m.Content
		}
	}
	if !strings.Contains(task, "1 day left") {
		t.Errorf("the task reminder = %q", task)
	}
	// The pickup time is a timestamp worked out in the guild's zone.
	if !strings.Contains(pickup, "you are on food pickup at <t:") {
		t.Errorf("the pickup reminder = %q", pickup)
	}
}

func TestAZoneNobodyKnowsLeavesThatGuildAloneAndFailsTheRun(t *testing.T) {
	w := newWorld(t)
	g := w.guildInZone("America/New_York")
	w.exec(`UPDATE discord_bot.guild_config SET timezone = 'Nowhere/Land' WHERE guild_id = $1`, g.GuildID)
	w.eventsDueIn(g, 3)

	result := w.run([]guildFx{g})

	if result.Status != StatusFailed || result.Error != "guild_plan_failed" || len(w.posts()) != 0 {
		t.Errorf("result %+v with %d posts", result, len(w.posts()))
	}
	if row := w.jobRow(); row.count("guilds_invalid_zone") != 1 || row.count("event_guilds_invalid_zone") != 1 {
		t.Errorf("results = %v", row.Results)
	}
}
