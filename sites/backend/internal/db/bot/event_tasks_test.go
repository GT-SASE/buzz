package bot

import (
	"context"
	"testing"
)

// ports: test/db/access-layer.test.ts what listEventTasks does for the overview
func TestListEventTasks(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	t.Run("lists the live tasks, open ones first and then the soonest", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		insert := func(description, due, status string) string {
			return query(t, b, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by, status, completed_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7::discord_bot.task_status, CASE WHEN $7 = 'done' THEN now() END) RETURNING id::text AS id`,
				eventID, g.GuildID, fakeID(), description, due, fakeID(), status)[0]["id"].(string)
		}
		insert("Done early", "2030-01-02", "done")
		insert("Open late", "2030-01-20", "open")
		insert("Open soon", "2030-01-05", "open")
		gone := insert("Deleted", "2030-01-01", "open")
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1", gone)

		list, err := s.ListEventTasks(ctx, g.GuildID, eventID)
		noError(t, err)
		got := make([]string, len(list.Rows))
		for i, task := range list.Rows {
			got[i] = task.Description
		}
		want := []string{"Open soon", "Open late", "Done early"}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || list.Truncated {
			t.Fatalf("tasks %v truncated %v, want %v", got, list.Truncated, want)
		}
		if list.Rows[0].DueDate.Time.Format("2006-01-02") != "2030-01-05" {
			t.Fatalf("due date %v", list.Rows[0].DueDate)
		}
	})

	t.Run("keeps the open tasks when it is capped", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		exec(t, b, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by, status, completed_at)
			SELECT $1::uuid, $2::text, $3::text, 'Done ' || n, date '2030-01-01', $4::text, 'done', now() FROM generate_series(1, 100) AS n`,
			eventID, g.GuildID, fakeID(), fakeID())
		exec(t, b, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
			VALUES ($1, $2, $3, 'Last open', '2030-12-31', $4)`, eventID, g.GuildID, fakeID(), fakeID())
		list, err := s.ListEventTasks(ctx, g.GuildID, eventID)
		noError(t, err)
		if len(list.Rows) != 100 || !list.Truncated || list.Rows[0].Description != "Last open" {
			t.Fatalf("%d rows, truncated %v, first %q", len(list.Rows), list.Truncated, list.Rows[0].Description)
		}
	})

	t.Run("reads nothing of another guild's event, and refuses a key that names none", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		insertTask(t, b, g, eventID)
		list, err := s.ListEventTasks(ctx, insertGuild(t, s).GuildID, eventID)
		noError(t, err)
		if len(list.Rows) != 0 {
			t.Fatalf("another guild read %d tasks", len(list.Rows))
		}
		_, err = s.ListEventTasks(ctx, g.GuildID, "not-a-uuid")
		wantError(t, err, InvalidInput, "")
	})
}
