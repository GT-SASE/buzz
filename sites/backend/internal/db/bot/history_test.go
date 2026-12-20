package bot

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// What the database's triggers did around a write, which updateRecorded now does:
// the old row kept in row_versions, updated_at moved on a change and only then, a
// deleted row kept deleted, a closed event kept closed, and nothing changed under a
// closed or deleted event. Ports of test/db/history-and-rules.test.ts.
//
// A case that went through a write of events, tasks or steps runs that write, on rows
// the superuser seeded. The two undo guards (a deleted row brought back, a closed event
// reopened) and the time zone check are updateRecorded's own: no write asks for them,
// so they call it. The suite's other cases are run by the tests of the writes:
//   - "adds an event under a removed channel", and not under an unavailable one, and
//     "a new event gets a step of every kind from the bot": TestEventWrites.
//   - "refuses a step's hand-off on a closed event: CF410": TestEventStepWrites.
//   - "counts a task edit against the officer's limit only when the person changes":
//     TestEditTask.
//   - "will not count a quota above read committed: 0A000":
//     TestTaskQuotasAreCountedOnlyAtReadCommitted.

// idRow is the part of a changed row the tests read back.
type idRow struct {
	ID string `json:"id"`
}

// recorded is one updateRecorded in a transaction of its own, as the bot's writes run it.
func recorded[T any](s *Store, table tracked, sets []assign, where sqlText, args ...any) ([]T, error) {
	return transact(context.Background(), s, func(ctx context.Context, _ *Queries, tx pgx.Tx) ([]T, error) {
		return updateRecorded[T](ctx, tx, table, sets, where, args...)
	})
}

// rowOf is the one row of a table as to_jsonb makes it, which is what a history row holds.
func rowOf(t testing.TB, b *testdb.Bot, table, where string, args ...any) map[string]any {
	t.Helper()
	rows := query(t, b, "SELECT to_jsonb(t) AS row FROM discord_bot."+table+" t WHERE "+where, args...)
	if len(rows) != 1 {
		t.Fatalf("%s where %s: %d rows, want 1", table, where, len(rows))
	}
	return rows[0]["row"].(map[string]any)
}

// historyOf is the old versions row_versions holds of a row, oldest first.
func historyOf(t testing.TB, b *testdb.Bot, table, rowID string) []map[string]any {
	t.Helper()
	return query(t, b, `SELECT source_table, operation, row_id, old_row, xid
		FROM discord_bot.row_versions WHERE source_table = $1 AND row_id = $2 ORDER BY id`, table, rowID)
}

// wantOneVersion fails unless the row has exactly one old version, equal to before.
func wantOneVersion(t testing.TB, b *testdb.Bot, table, rowID string, before map[string]any) map[string]any {
	t.Helper()
	history := historyOf(t, b, table, rowID)
	if len(history) != 1 {
		t.Fatalf("%s %s has %d history rows, want 1", table, rowID, len(history))
	}
	if !reflect.DeepEqual(history[0]["old_row"], before) {
		t.Fatalf("%s %s old_row = %v, want %v", table, rowID, history[0]["old_row"], before)
	}
	return history[0]
}

// ports: test/db/history-and-rules.test.ts describe("one history row for each change, whoever writes it")
func TestOneHistoryRowForEachChange(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it events
	t.Run("events", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		before := rowOf(t, b, "events", "id = $1", eventID)

		_, err := s.CloseEvent(ctx, g.GuildID, eventID)
		noError(t, err)

		version := wantOneVersion(t, b, "events", eventID, before)
		if version["operation"] != "UPDATE" || version["xid"] == nil {
			t.Errorf("history row = %v, want an UPDATE with the transaction's xid", version)
		}
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it tasks
	t.Run("tasks", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		taskID := insertTask(t, b, g, insertEvent(t, b, g))
		before := rowOf(t, b, "tasks", "id = $1", taskID)

		_, err := s.MarkOwnTaskDone(ctx, g.GuildID, taskID, before["assignee_id"].(string), time.Now())
		noError(t, err)

		wantOneVersion(t, b, "tasks", taskID, before)
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it event_steps
	t.Run("event_steps", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		before := rowOf(t, b, "event_steps", "event_id = $1 AND kind = 'budget_sheet'", eventID)

		_, err := s.CompleteEventStep(ctx, StepRef{GuildID: g.GuildID, EventID: eventID, Kind: budgetSheet}, fakeID())
		noError(t, err)

		wantOneVersion(t, b, "event_steps", eventID+":budget_sheet", before)
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it event_step_assignees
	t.Run("event_step_assignees", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		userID := fakeID()
		ref := StepRef{GuildID: g.GuildID, EventID: eventID, Kind: budgetSheet}
		_, err := s.AssignEventStep(ctx, ref, userID, userID)
		noError(t, err)
		before := rowOf(t, b, "event_step_assignees", "event_id = $1 AND user_id = $2", eventID, userID)

		_, err = s.UnassignEventStep(ctx, ref, userID, userID)
		noError(t, err)

		wantOneVersion(t, b, "event_step_assignees", before["id"].(string), before)
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it guild_config and managed_channels
	t.Run("guild_config and managed_channels", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		configBefore := rowOf(t, b, "guild_config", "guild_id = $1", g.GuildID)
		channelBefore := rowOf(t, b, "managed_channels", "guild_id = $1 AND channel_id = $2", g.GuildID, g.ChannelID)
		kept := len(historyOf(t, b, "guild_config", g.GuildID))

		off := false
		_, err := s.ApplyConfigChange(ctx, ConfigChangeInput{
			GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 2,
			RemindersEnabled: &off, RemoveChannelIDs: []string{g.ChannelID},
		})
		noError(t, err)

		config := historyOf(t, b, "guild_config", g.GuildID)
		if len(config) != kept+1 || !reflect.DeepEqual(config[len(config)-1]["old_row"], configBefore) {
			t.Errorf("guild_config history = %v, want %d rows ending in %v", config, kept+1, configBefore)
		}
		wantOneVersion(t, b, "managed_channels", g.GuildID+":"+g.ChannelID, channelBefore)
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it setup_drafts
	t.Run("setup_drafts", func(t *testing.T) {
		t.Parallel()
		guildID, person := fakeID(), fakeID()
		save := func() {
			t.Helper()
			_, err := s.SaveSetupDraft(ctx, guildID, person, SetupRoles{fakeID(), fakeID(), fakeID(), fakeID(), fakeID(), fakeID()})
			noError(t, err)
		}

		save()
		if n := len(historyOf(t, b, "setup_drafts", guildID)); n != 0 {
			t.Fatalf("the first draft left %d history rows, want 0", n)
		}
		before := rowOf(t, b, "setup_drafts", "guild_id = $1", guildID)
		save()
		wantOneVersion(t, b, "setup_drafts", guildID, before)
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it several rows at once: one history row each, with the trigger or without
	t.Run("several rows at once: one history row each, with the trigger or without", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		taskIDs := []string{insertTask(t, b, g, eventID), insertTask(t, b, g, eventID), insertTask(t, b, g, eventID)}

		deleted, err := s.SoftDeleteEvent(ctx, g.GuildID, eventID)
		noError(t, err)

		if deleted != len(taskIDs) {
			t.Fatalf("deleted %d tasks, want %d", deleted, len(taskIDs))
		}
		for _, taskID := range taskIDs {
			if n := len(historyOf(t, b, "tasks", taskID)); n != 1 {
				t.Errorf("task %s has %d history rows, want 1", taskID, n)
			}
		}
		if n := len(historyOf(t, b, "events", eventID)); n != 1 {
			t.Errorf("the event has %d history rows, want 1", n)
		}
	})

	// A row that goes A, B, A, X in one transaction leaves all three old versions.
	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it a row changed A to B, B to A and A to X in one transaction keeps three old versions
	t.Run("a row changed A to B, B to A and A to X in one transaction keeps three old versions", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		taskID := insertTask(t, b, g, insertEvent(t, b, g))

		_, err := transact(ctx, s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (struct{}, error) {
			for _, description := range []string{"B", "A", "X"} {
				if _, err := updateRecorded[idRow](ctx, tx, tableTasks, []assign{set("description", description)}, "id = $1", taskID); err != nil {
					return struct{}{}, err
				}
			}
			return struct{}{}, nil
		})
		noError(t, err)

		var got []any
		for _, version := range historyOf(t, b, "tasks", taskID) {
			got = append(got, version["old_row"].(map[string]any)["description"])
		}
		if want := []any{"Book the room", "B", "A"}; !reflect.DeepEqual(got, want) {
			t.Errorf("old descriptions = %v, want %v", got, want)
		}
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it keeps nothing for a write that changes nothing, and leaves updated_at alone
	t.Run("keeps nothing for a write that changes nothing, and leaves updated_at alone", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		message := fakeID()
		write := func() DiscordBotEvent {
			t.Helper()
			changed, err := s.SetEventOverviewMessage(ctx, g.GuildID, eventID, message)
			noError(t, err)
			return changed
		}

		write()
		before := rowOf(t, b, "events", "id = $1", eventID)
		kept := len(historyOf(t, b, "events", eventID))
		time.Sleep(5 * time.Millisecond)

		if changed := write(); changed.ID != eventID {
			t.Errorf("the write returned event %q, want the one it matched, %s", changed.ID, eventID)
		}
		if n := len(historyOf(t, b, "events", eventID)); n != kept {
			t.Errorf("history rows = %d, want %d", n, kept)
		}
		if after := rowOf(t, b, "events", "id = $1", eventID); !reflect.DeepEqual(after, before) {
			t.Errorf("row = %v, want it left as %v", after, before)
		}
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it moves updated_at when something changes
	t.Run("moves updated_at when something changes", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		eventID := insertEvent(t, b, g)
		before := rowOf(t, b, "events", "id = $1", eventID)
		time.Sleep(5 * time.Millisecond)

		_, err := s.CloseEvent(ctx, g.GuildID, eventID)
		noError(t, err)

		if after := rowOf(t, b, "events", "id = $1", eventID); after["updated_at"] == before["updated_at"] {
			t.Errorf("updated_at = %v, want it moved from %v", after["updated_at"], before["updated_at"])
		}
	})
}

// ports: test/db/history-and-rules.test.ts describe("what the triggers refused, the bot's writes refuse")
func TestRefusals(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db/history-and-rules.test.ts what the triggers refused, the bot's writes refuse brings a deleted row back: 42501
	t.Run("brings a deleted row back: 42501", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		taskID := insertTask(t, b, g, insertEvent(t, b, g))
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1", taskID)
		_, err := recorded[idRow](s, tableTasks, []assign{set("deleted_at", nil)}, "id = $1", taskID)
		wantError(t, err, Forbidden, "42501")

		eventID := insertEvent(t, b, g)
		exec(t, b, "UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1", eventID)
		_, err = recorded[idRow](s, tableEvents, []assign{set("deleted_at", nil)}, "id = $1", eventID)
		wantError(t, err, Forbidden, "42501")
	})

	// ports: test/db/history-and-rules.test.ts what the triggers refused, the bot's writes refuse reopens a closed event: 42501
	t.Run("reopens a closed event: 42501", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, insertGuild(t, s))
		exec(t, b, "UPDATE discord_bot.events SET status = 'closed' WHERE id = $1", eventID)
		_, err := recorded[idRow](s, tableEvents, []assign{set("status", "active")}, "id = $1", eventID)
		wantError(t, err, Forbidden, "42501")
	})

	// ports: test/db/history-and-rules.test.ts what the triggers refused, the bot's writes refuse adds or changes a task under a closed or deleted event: CF410
	t.Run("adds or changes a task under a closed or deleted event: CF410", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		// under is an event with a task, changed as asked after the task is on it, and the
		// task's person.
		under := func(eventChange string) (string, string, string) {
			eventID := insertEvent(t, b, g)
			taskID := insertTask(t, b, g, eventID)
			if eventChange != "" {
				exec(t, b, "UPDATE discord_bot.events SET "+eventChange+" WHERE id = $1", eventID)
			}
			return eventID, rowOf(t, b, "tasks", "id = $1", taskID)["assignee_id"].(string), taskID
		}
		refused := func(eventChange string) {
			t.Helper()
			eventID, assignee, taskID := under(eventChange)
			_, err := s.CreateTask(ctx, fixtureTask(g, eventID))
			wantError(t, err, ParentUnavailable, "CF410")
			_, err = s.MarkOwnTaskDone(ctx, g.GuildID, taskID, assignee, time.Now())
			wantError(t, err, ParentUnavailable, "CF410")
		}

		refused("status = 'closed'")
		refused("deleted_at = now()")

		eventID, assignee, taskID := under("")
		_, err := s.CreateTask(ctx, fixtureTask(g, eventID))
		noError(t, err)
		_, err = s.MarkOwnTaskDone(ctx, g.GuildID, taskID, assignee, time.Now())
		noError(t, err)
	})

	// ports: test/db/history-and-rules.test.ts what the triggers refused, the bot's writes refuse sets a time zone the server does not know: 22023
	t.Run("sets a time zone the server does not know: 22023", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		_, err := recorded[idRow](s, tableGuildConfig, []assign{set("timezone", "Mars/Phobos")}, "guild_id = $1", g.GuildID)
		wantError(t, err, Constraint, "22023")
	})
}
