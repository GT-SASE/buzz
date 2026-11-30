package bot

import (
	"context"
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
