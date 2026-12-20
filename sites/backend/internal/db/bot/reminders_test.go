package bot

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The statements of the reminder runs. The runs themselves are tested in
// internal/bot/reminders.

// staleAfter is how old a claim must be to be taken over.
const staleAfter = 2 * time.Minute

// openTask is a guild with an open task due on fixtureDueDate.
func openTask(t *testing.T, s *Store, b *testdb.Bot) (guild, string) {
	t.Helper()
	g := insertGuild(t, s)
	return g, insertTask(t, b, g, insertEvent(t, b, g))
}

// ports: sites/discord-bot/test/db/reminder-run.test.ts describe("reminder claims check the task's parents")
func TestReminderClaimsCheckTheTasksParents(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	key := func(taskID string) ReminderKey {
		return ReminderKey{TaskID: taskID, Kind: "due_day", DueDate: fixtureDueDate}
	}
	// Each change, given the guild, must stop new claims and takeovers.
	stoppers := []struct{ name, sql string }{
		{"reminders turned off", `UPDATE discord_bot.guild_config SET reminders_enabled = false, version = version + 1 WHERE guild_id = $1`},
		{"the channel removed", `UPDATE discord_bot.managed_channels SET status = 'removed' WHERE guild_id = $1`},
		{"the channel unavailable", `UPDATE discord_bot.managed_channels SET status = 'unavailable' WHERE guild_id = $1`},
		{"the event closed", `UPDATE discord_bot.events SET status = 'closed' WHERE guild_id = $1`},
		{"the event deleted with its task left live", `UPDATE discord_bot.events SET deleted_at = now() WHERE guild_id = $1`},
	}
	claim := func(taskID string) string {
		t.Helper()
		token, err := s.ClaimReminder(ctx, key(taskID), nil)
		noError(t, err)
		return token
	}
	staleThenReclaim := func(taskID, token string) string {
		t.Helper()
		exec(t, b, `UPDATE discord_bot.reminder_log SET claimed_at = now() - interval '2 hours' WHERE task_id = $1`, taskID)
		if token == "" {
			token = "00000000-0000-4000-8000-000000000000"
		}
		got, err := s.reclaim(ctx, key(taskID), token, staleAfter, nil)
		noError(t, err)
		return got
	}

	// ports: reminder-run.test.ts reminder claims check the task's parents: takes over a stale claim when nothing has stopped reminders
	t.Run("takes over a stale claim when nothing has stopped reminders", func(t *testing.T) {
		_, taskID := openTask(t, s, b)
		token := claim(taskID)
		if token == "" {
			t.Fatal("no first claim")
		}
		if staleThenReclaim(taskID, token) == "" {
			t.Error("the stale claim was not taken over")
		}
	})

	for _, stop := range stoppers {
		// ports: reminder-run.test.ts reminder claims check the task's parents: refuses a new claim after %s
		t.Run("refuses a new claim after "+stop.name, func(t *testing.T) {
			g, taskID := openTask(t, s, b)
			exec(t, b, stop.sql, g.GuildID)
			if token := claim(taskID); token != "" {
				t.Errorf("claimed with token %s", token)
			}
			if n := countOf(t, b, `SELECT count(*)::int FROM discord_bot.reminder_log WHERE task_id = $1`, taskID); n != 0 {
				t.Errorf("%d log rows", n)
			}
		})

		// ports: reminder-run.test.ts reminder claims check the task's parents: refuses a takeover after %s
		t.Run("refuses a takeover after "+stop.name, func(t *testing.T) {
			g, taskID := openTask(t, s, b)
			token := claim(taskID)
			exec(t, b, stop.sql, g.GuildID)
			if got := staleThenReclaim(taskID, token); got != "" {
				t.Errorf("taken over with token %s", got)
			}
			rows := query(t, b, `SELECT attempts, claim_token::text AS token FROM discord_bot.reminder_log WHERE task_id = $1`, taskID)
			if len(rows) != 1 || rows[0]["attempts"] != int32(1) || rows[0]["token"] != token {
				t.Errorf("log = %v, want the claim as it was", rows)
			}
		})
	}

	// ports: reminder-run.test.ts reminder claims check the task's parents: is not stopped by another guild turning reminders off
	t.Run("is not stopped by another guild turning reminders off", func(t *testing.T) {
		_, taskID := openTask(t, s, b)
		other := insertGuild(t, s)
		exec(t, b, stoppers[0].sql, other.GuildID)
		if claim(taskID) == "" {
			t.Error("another guild's switch stopped this one")
		}
	})
}

// ports: test/db/error-codes.test.ts the SQLSTATEs of the bot's own errors CF412: a reminder for a task that changed since it was read
func TestAClaimNamesTheTaskItWasReadAs(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	_, taskID := openTask(t, s, b)
	var assignee string
	var updated time.Time
	if err := b.Admin.QueryRow(ctx, `SELECT assignee_id, updated_at FROM discord_bot.tasks WHERE id = $1`, taskID).Scan(&assignee, &updated); err != nil {
		t.Fatal(err)
	}
	key := ReminderKey{TaskID: taskID, Kind: "one_day", DueDate: fixtureDueDate}

	// Reassigned after the read: what the caller rendered is out of date.
	exec(t, b, `UPDATE discord_bot.tasks SET assignee_id = $2 WHERE id = $1`, taskID, fakeID())
	_, err := s.ClaimReminder(ctx, key, &TaskAsRead{AssigneeID: assignee, UpdatedAt: updated})
	wantError(t, err, TaskChanged, "CF412")
	if n := countOf(t, b, `SELECT count(*)::int FROM discord_bot.reminder_log WHERE task_id = $1`, taskID); n != 0 {
		t.Errorf("%d log rows after a refused claim", n)
	}
}

func TestReminderStatementsRefuseWhatIsNotADateOrAnID(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()
	for _, due := range []string{"", "2030-02-30", "1999-12-31", "2030-1-1", strings.Repeat("9", 10)} {
		_, err := s.ClaimReminder(ctx, ReminderKey{TaskID: "00000000-0000-4000-8000-000000000000", Kind: "due_day", DueDate: due}, nil)
		wantError(t, err, InvalidInput, "")
	}
	_, err := s.ClaimReminder(ctx, ReminderKey{TaskID: "not-an-id", Kind: "due_day", DueDate: fixtureDueDate}, nil)
	wantError(t, err, InvalidInput, "")
	_, err = s.ClaimEventReminder(ctx, EventReminderKey{EventID: "x", Kind: "event_today", ReminderDate: fixtureDueDate})
	wantError(t, err, InvalidInput, "")
}

func TestCanonicalTimezoneIsHowTheDatabaseSpellsIt(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()
	for name, want := range map[string]string{
		"America/New_York": "America/New_York",
		"america/new_york": "America/New_York",
		"AMERICA/NEW_YORK": "America/New_York",
		"utc":              "UTC",
		"asia/singapore":   "Asia/Singapore",
		"Nowhere/Land":     "",
		"america/new york": "",
	} {
		got, err := s.CanonicalTimezone(ctx, name)
		noError(t, err)
		if got != want {
			t.Errorf("%q is spelled %q, want %q", name, got, want)
		}
	}
	_, err := s.CanonicalTimezone(ctx, "")
	wantError(t, err, InvalidInput, "")
}

// noToken is a claim token no claim holds.
const noToken = "00000000-0000-4000-8000-000000000000"

// reminderState is the state and the attempts of the task's one reminder_log row.
func reminderState(t testing.TB, b *testdb.Bot, taskID string) (string, int32) {
	t.Helper()
	rows := query(t, b, `SELECT state::text AS state, attempts FROM discord_bot.reminder_log WHERE task_id = $1`, taskID)
	if len(rows) != 1 {
		t.Fatalf("task %s has %d reminder_log rows, want 1", taskID, len(rows))
	}
	return rows[0]["state"].(string), rows[0]["attempts"].(int32)
}

// ports: test/db/db-rules.test.ts describe("task reminder claims")
func TestTaskReminderClaims(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	key := func(taskID, dueDate string) ReminderKey {
		return ReminderKey{TaskID: taskID, Kind: "one_day", DueDate: dueDate}
	}
	claim := func(taskID, dueDate string) string {
		t.Helper()
		token, err := s.ClaimReminder(ctx, key(taskID, dueDate), nil)
		noError(t, err)
		return token
	}
	// claimed is a claim that must be given.
	claimed := func(taskID string) string {
		t.Helper()
		token := claim(taskID, fixtureDueDate)
		if token == "" {
			t.Fatal("no claim on an open task")
		}
		return token
	}
	reclaim := func(taskID, token string) string {
		t.Helper()
		got, err := s.reclaim(ctx, key(taskID, fixtureDueDate), token, staleAfter, nil)
		noError(t, err)
		return got
	}
	sent := func(taskID, token string) bool {
		t.Helper()
		ok, err := s.MarkReminderSent(ctx, key(taskID, fixtureDueDate), token, fakeID())
		noError(t, err)
		return ok
	}
	skipped := func(taskID, token string) bool {
		t.Helper()
		ok, err := s.MarkReminderSkipped(ctx, key(taskID, fixtureDueDate), token)
		noError(t, err)
		return ok
	}
	age := func(taskID, interval string) {
		t.Helper()
		exec(t, b, `UPDATE discord_bot.reminder_log SET claimed_at = now() - $2::interval WHERE task_id = $1`, taskID, interval)
	}

	// ports: test/db/db-rules.test.ts task reminder claims claims the new due date after a move, and refuses the old one
	t.Run("claims the new due date after a move, and refuses the old one", func(t *testing.T) {
		t.Parallel()
		_, taskID := openTask(t, s, b)
		const moved = "2030-03-01"
		exec(t, b, `UPDATE discord_bot.tasks SET due_date = $2 WHERE id = $1`, taskID, moved)

		if token := claim(taskID, fixtureDueDate); token != "" {
			t.Errorf("the old due date was claimed with %s", token)
		}
		if claim(taskID, moved) == "" {
			t.Error("the new due date was not claimed")
		}
	})

	// ports: test/db/db-rules.test.ts task reminder claims marks sent or skipped only with the right token, and both are final
	t.Run("marks sent or skipped only with the right token, and both are final", func(t *testing.T) {
		t.Parallel()
		_, sentTask := openTask(t, s, b)
		sentToken := claimed(sentTask)
		if sent(sentTask, noToken) {
			t.Error("marked sent with a token that holds no claim")
		}
		if !sent(sentTask, sentToken) {
			t.Error("not marked sent with the claim's token")
		}
		if skipped(sentTask, sentToken) {
			t.Error("a reminder that was sent was marked skipped")
		}
		if state, _ := reminderState(t, b, sentTask); state != "sent" {
			t.Errorf("state %q, want sent", state)
		}

		_, skippedTask := openTask(t, s, b)
		skipToken := claimed(skippedTask)
		if !skipped(skippedTask, skipToken) {
			t.Error("not marked skipped with the claim's token")
		}
		if token := claim(skippedTask, fixtureDueDate); token != "" {
			t.Errorf("a skipped reminder was claimed again with %s", token)
		}
		if sent(skippedTask, skipToken) {
			t.Error("a reminder that was skipped was marked sent")
		}
		age(skippedTask, "2 hours")
		if token := reclaim(skippedTask, skipToken); token != "" {
			t.Errorf("a skipped reminder was taken over with %s", token)
		}
		if state, _ := reminderState(t, b, skippedTask); state != "skipped" {
			t.Errorf("state %q, want skipped", state)
		}
	})

	// ports: test/db/db-rules.test.ts task reminder claims reclaims a stale claim once with a new token, and the old worker can no longer finish
	t.Run("reclaims a stale claim once with a new token, and the old worker can no longer finish", func(t *testing.T) {
		t.Parallel()
		_, taskID := openTask(t, s, b)
		oldToken := claimed(taskID)

		age(taskID, "100 seconds")
		if token := reclaim(taskID, oldToken); token != "" {
			t.Errorf("a claim of 100 seconds was taken over with %s", token)
		}

		age(taskID, "3 minutes")
		if token := reclaim(taskID, noToken); token != "" {
			t.Errorf("a stale claim was taken over by a token that does not hold it: %s", token)
		}
		newToken := reclaim(taskID, oldToken)
		if newToken == "" || newToken == oldToken {
			t.Fatalf("takeover token %q, want a new one", newToken)
		}
		if _, attempts := reminderState(t, b, taskID); attempts != 2 {
			t.Errorf("attempts %d, want 2", attempts)
		}
		if token := reclaim(taskID, newToken); token != "" {
			t.Errorf("a claim just taken over was taken over again with %s", token)
		}

		if sent(taskID, oldToken) {
			t.Error("the worker that lost the claim marked it sent")
		}
		if !sent(taskID, newToken) {
			t.Error("the worker that took the claim could not mark it sent")
		}
	})
}

// ports: test/db/db-rules.test.ts describe("closing a stale claim")
func TestClosingAStaleClaim(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db/db-rules.test.ts closing a stale claim leaves a claim whose task can still be sent, and closes it once it cannot
	t.Run("leaves a claim whose task can still be sent, and closes it once it cannot", func(t *testing.T) {
		t.Parallel()
		_, taskID := openTask(t, s, b)
		key := ReminderKey{TaskID: taskID, Kind: "one_day", DueDate: fixtureDueDate}
		token, err := s.ClaimReminder(ctx, key, nil)
		noError(t, err)
		closed := func(claimToken string) bool {
			t.Helper()
			outcome, err := s.CloseStaleClaim(ctx, key, claimToken)
			noError(t, err)
			return outcome == StaleClosed
		}

		if closed(token) {
			t.Error("closed the claim of a task that can still be sent")
		}
		if state, _ := reminderState(t, b, taskID); state != "claimed" {
			t.Errorf("state %q, want claimed", state)
		}

		exec(t, b, `UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1`, taskID)
		if closed(noToken) {
			t.Error("closed a claim with a token that does not hold it")
		}
		if !closed(token) {
			t.Error("did not close the claim of a task that is done")
		}
		if state, _ := reminderState(t, b, taskID); state != "skipped" {
			t.Errorf("state %q, want skipped", state)
		}
		if closed(token) {
			t.Error("closed a claim twice")
		}
	})

	const eventDay = "2030-01-15" // the date of insertEvent's event
	// claimOn is a claim of the event's reminder, as an earlier run left it, and its token.
	claimOn := func(t *testing.T, eventID, kind, day string) string {
		t.Helper()
		exec(t, b, `INSERT INTO discord_bot.event_reminder_log (event_id, kind, reminder_date)
			VALUES ($1, $2::discord_bot.event_reminder_kind, $3)`, eventID, kind, day)
		return column(t, b, `SELECT claim_token::text FROM discord_bot.event_reminder_log
			WHERE event_id = $1 AND kind = $2::discord_bot.event_reminder_kind AND reminder_date = $3`, eventID, kind, day).(string)
	}
	closeOf := func(t *testing.T, eventID, kind, day, token, before string) bool {
		t.Helper()
		outcome, err := s.CloseStaleEventClaim(ctx, EventReminderKey{EventID: eventID, Kind: kind, ReminderDate: day}, token, before)
		noError(t, err)
		return outcome == StaleClosed
	}
	eventState := func(t *testing.T, eventID string) string {
		t.Helper()
		return column(t, b, `SELECT state::text FROM discord_bot.event_reminder_log WHERE event_id = $1`, eventID).(string)
	}

	// ports: test/db/db-rules.test.ts closing a stale claim leaves an event's claim while it is live and the guild has reminders on, and closes it otherwise
	t.Run("leaves an event's claim while it is live and the guild has reminders on, and closes it otherwise", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		token := claimOn(t, eventID, "event_today", eventDay)

		if closeOf(t, eventID, "event_today", eventDay, token, "2030-01-01") {
			t.Error("closed the claim of an event that is yet to come")
		}

		setReminders := func(on bool) {
			t.Helper()
			exec(t, b, `UPDATE discord_bot.guild_config SET reminders_enabled = $2, version = version + 1 WHERE guild_id = $1`, g.GuildID, on)
		}
		setReminders(false)
		if closeOf(t, eventID, "event_today", eventDay, token, "2031-01-01") {
			t.Error("closed a claim while the guild has reminders off")
		}
		setReminders(true)
		if closeOf(t, eventID, "event_today", eventDay, noToken, "2031-01-01") {
			t.Error("closed a claim with a token that does not hold it")
		}
		if state := eventState(t, eventID); state != "claimed" {
			t.Errorf("state %q, want claimed", state)
		}
		if !closeOf(t, eventID, "event_today", eventDay, token, "2031-01-01") {
			t.Error("did not close the claim of an event that is past")
		}
		if state := eventState(t, eventID); state != "skipped" {
			t.Errorf("state %q, want skipped", state)
		}
	})

	// ports: test/db/db-rules.test.ts closing a stale claim leaves an Engage picture late claim whose own day is not past, though its event is, and closes the rest
	t.Run("leaves an Engage picture late claim whose own day is not past, though its event is, and closes the rest", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, insertGuild(t, s))
		// The event was a week before the ping's day, 2030-01-15, so the ping is today and
		// 2030-01-14 is the earliest a guild's today can be.
		exec(t, b, `UPDATE discord_bot.events SET event_date = '2030-01-08' WHERE id = $1`, eventID)
		const before = "2030-01-14"
		late := claimOn(t, eventID, "engage_picture_late", "2030-01-15")
		lateGone := claimOn(t, eventID, "engage_picture_late", "2030-01-12")
		today := claimOn(t, eventID, "event_today", "2030-01-08")

		if closeOf(t, eventID, "engage_picture_late", "2030-01-15", late, before) {
			t.Error("closed an Engage picture late claim whose own day is not past")
		}
		// A day already past in every guild, and a kind that stops with the event.
		if !closeOf(t, eventID, "engage_picture_late", "2030-01-12", lateGone, before) {
			t.Error("did not close an Engage picture late claim whose own day is past")
		}
		if !closeOf(t, eventID, "event_today", "2030-01-08", today, before) {
			t.Error("did not close an event day claim for a day that is past")
		}

		rows := query(t, b, `SELECT kind::text AS kind, state::text AS state FROM discord_bot.event_reminder_log
			WHERE event_id = $1 ORDER BY kind, reminder_date`, eventID)
		want := []map[string]any{
			{"kind": "engage_picture_late", "state": "skipped"},
			{"kind": "engage_picture_late", "state": "claimed"},
			{"kind": "event_today", "state": "skipped"},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("reminder_log rows %v, want %v", rows, want)
		}
	})
}

// ports: test/db/db-rules.test.ts describe("event reminder claims")
func TestEventReminderClaims(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	claim := func(t *testing.T, eventID, kind, day string) string {
		t.Helper()
		token, err := s.ClaimEventReminder(ctx, EventReminderKey{EventID: eventID, Kind: kind, ReminderDate: day})
		noError(t, err)
		return token
	}
	// daysAgo is a day as the guild counts them, which is the zone it keeps its reminders in.
	daysAgo := func(t *testing.T, g guild, days int) string {
		t.Helper()
		return column(t, b, `SELECT ((now() AT TIME ZONE timezone)::date - $2::int)::text FROM discord_bot.guild_config WHERE guild_id = $1`,
			g.GuildID, days).(string)
	}

	// ports: test/db/db-rules.test.ts event reminder claims sets up Food pickup and its reminders without waiting for the budget
	t.Run("sets up Food pickup and its reminders without waiting for the budget", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		actor := fakeID()
		today := daysAgo(t, g, 0)
		if token := claim(t, eventID, "pickup_day", today); token != "" {
			t.Fatalf("a pickup reminder was claimed before Food pickup was set up: %s", token)
		}

		_, err := s.AssignEventStep(ctx, StepRef{GuildID: g.GuildID, EventID: eventID, Kind: foodPickup}, actor, actor)
		noError(t, err)
		done, err := s.SetEventPickupTime(ctx, g.GuildID, eventID, "17:30", actor)
		noError(t, err)
		if !done {
			t.Fatal("Food pickup is not done with a time and a person")
		}

		// The event is on 2030-01-15, and a reminder is claimed for today.
		if claim(t, eventID, "pickup_before", today) == "" || claim(t, eventID, "pickup_day", today) == "" {
			t.Error("a pickup reminder was not claimed, though Budget approved is still open")
		}
	})

	// ports: test/db/db-rules.test.ts event reminder claims claims a day's step reminder only for today or yesterday, never a day to come
	t.Run("claims a day's step reminder only for today or yesterday, never a day to come", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g) // years away, so only the bound on today refuses a day
		for _, c := range []struct {
			days int
			want bool
		}{{2, false}, {-1, false}, {0, true}, {1, true}} {
			token := claim(t, eventID, "daily_steps", daysAgo(t, g, c.days))
			if (token != "") != c.want {
				t.Errorf("the reminder of %d days ago was claimed = %v, want %v", c.days, token != "", c.want)
			}
		}
	})
}
