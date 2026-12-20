package bot

import (
	"context"
	"slices"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The readers behind /mytasks and /config, over rows put in as the superuser, so that a
// reader's case does not depend on the write that makes its rows and can date them as it
// needs. The writes (tasks, steps) have their own tests: task_writes_test.go,
// event_step_writes_test.go.

// insertDatedEvent puts a live active event in the guild's channel on a date, with its steps.
func insertDatedEvent(t testing.TB, b *testdb.Bot, g guild, date string) string {
	t.Helper()
	id := query(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
		VALUES ($1, $2, 'Workflow', $3, $4) RETURNING id::text AS id`,
		g.GuildID, g.ChannelID, date, fakeID())[0]["id"].(string)
	exec(t, b, `INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
		SELECT $1::uuid, $2::discord_bot.discord_id, kind FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind`,
		id, g.GuildID)
	return id
}

func assignStep(t testing.TB, b *testdb.Bot, g guild, eventID, kind, userID string) {
	t.Helper()
	exec(t, b, `INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by)
		VALUES ($1, $2, $3::discord_bot.event_step_kind, $4, $4)`, eventID, g.GuildID, kind, userID)
}

// ports: test/db/access-layer.test.ts describe("tasks") it("lists a member's open tasks soonest first, with the event's name")
func TestListOpenTasksForAssignee(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	eventID := insertEvent(t, b, g)
	assignee := fakeID()
	newTask := func() string {
		return query(t, b, insertTaskSQL+" RETURNING id::text AS id", eventID, g.GuildID, assignee, fakeID())[0]["id"].(string)
	}
	later, sooner := newTask(), newTask()
	exec(t, b, `UPDATE discord_bot.tasks SET due_date = '2030-01-05' WHERE id = $1`, sooner)
	// Not listed: another member's, a done one, a deleted one, and one on a closed event.
	insertTask(t, b, g, eventID)
	exec(t, b, `UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1`, newTask())
	exec(t, b, `UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1`, newTask())
	closed := insertEvent(t, b, g)
	query(t, b, insertTaskSQL+" RETURNING id", closed, g.GuildID, assignee, fakeID())
	exec(t, b, `UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, closed)

	got, err := s.ListOpenTasksForAssignee(ctx, g.GuildID, assignee)
	noError(t, err)
	ids := make([]string, len(got.Rows))
	for i, row := range got.Rows {
		ids[i] = row.ID
	}
	if got.Truncated || !slices.Equal(ids, []string{sooner, later}) {
		t.Fatalf("tasks = %v (truncated %v), want %v", ids, got.Truncated, []string{sooner, later})
	}
	if got.Rows[0].EventName != "General meeting" || got.Rows[0].DueDate != "2030-01-05" || got.Rows[0].EventID != eventID {
		t.Fatalf("first task = %+v", got.Rows[0])
	}
	other, err := s.ListOpenTasksForAssignee(ctx, fakeID(), assignee)
	noError(t, err)
	if len(other.Rows) != 0 {
		t.Fatalf("another guild lists %d tasks", len(other.Rows))
	}
}

// ports: test/db/access-layer.test.ts describe("events") it("counts only the open tasks of active events when a forum is removed")
func TestCountOpenTasksInChannel(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	forum := insertGuild(t, s)
	active, closed := insertEvent(t, b, forum), insertEvent(t, b, forum)
	insertTask(t, b, forum, active)
	insertTask(t, b, forum, closed)
	exec(t, b, `UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, closed)

	got, err := s.CountOpenTasksInChannel(ctx, forum.GuildID, forum.ChannelID)
	noError(t, err)
	if got != (OpenTaskCount{Count: 1}) {
		t.Fatalf("count = %+v, want 1 and not truncated", got)
	}

	exec(t, b, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		SELECT $1::uuid, $2, $3, 'Book the room', '2030-01-10', $3 FROM generate_series(1, 120)`,
		active, forum.GuildID, fakeID())
	got, err = s.CountOpenTasksInChannel(ctx, forum.GuildID, forum.ChannelID)
	noError(t, err)
	if got != (OpenTaskCount{Count: maxTasks, Truncated: true}) {
		t.Fatalf("count past the cap = %+v, want %d and truncated", got, maxTasks)
	}
}

// ports: test/db/access-layer.test.ts "lists a member's open steps and upcoming pickups for /mytasks"
func TestListOpenStepsForUser(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	user := fakeID()
	upcoming := insertDatedEvent(t, b, g, "2030-02-01")
	past := insertDatedEvent(t, b, g, "2030-01-05")
	closed := insertDatedEvent(t, b, g, "2030-02-02")
	doneEngage := insertDatedEvent(t, b, g, "2030-02-03")
	for _, kind := range []string{"budget_sheet", "engage_post", "food_pickup"} {
		assignStep(t, b, g, upcoming, kind, user)
	}
	assignStep(t, b, g, past, "food_pickup", user)
	assignStep(t, b, g, past, "budget_sheet", user)
	assignStep(t, b, g, closed, "budget_sheet", user)
	assignStep(t, b, g, doneEngage, "engage_post", user)
	exec(t, b, `UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, closed)
	exec(t, b, `UPDATE discord_bot.events SET pickup_time = '17:30' WHERE id = $1`, upcoming)
	for _, eventID := range []string{doneEngage, upcoming} {
		exec(t, b, `UPDATE discord_bot.event_steps SET status = 'done', completed_at = now(), completed_by = $2
			WHERE event_id = $1 AND kind = 'engage_post'`, eventID, fakeID())
	}

	got, err := s.ListOpenStepsForUser(ctx, g.GuildID, user, "2030-01-10")
	noError(t, err)
	type step struct{ event, kind, status string }
	var steps []step
	for _, row := range got.Rows {
		steps = append(steps, step{row.EventID, string(row.Kind), string(row.StepStatus)})
	}
	want := []step{{upcoming, "budget_sheet", "open"}, {upcoming, "food_pickup", "open"}, {past, "budget_sheet", "open"}}
	if !slices.Equal(steps, want) || got.Truncated {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
	if got.Rows[0].EventName != "Workflow" || got.Rows[0].EventDate != "2030-02-01" ||
		got.Rows[1].PickupTime == nil || *got.Rows[1].PickupTime != "17:30" || got.Rows[0].PickupTime == nil {
		t.Fatalf("rows = %+v", got.Rows)
	}

	other, err := s.ListOpenStepsForUser(ctx, fakeID(), user, "2030-01-10")
	noError(t, err)
	if len(other.Rows) != 0 {
		t.Fatalf("another guild lists %d steps", len(other.Rows))
	}
	for _, today := range []string{"", "2030-02-30", "2030-1-10", "1999-12-31", "10000-01-01", "now"} {
		_, err := s.ListOpenStepsForUser(ctx, g.GuildID, user, today)
		wantError(t, err, InvalidInput, "")
	}
}

func TestListRecentEventsInChannel(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	stale, fresh, noPost, deleted := insertEvent(t, b, g), insertEvent(t, b, g), insertEvent(t, b, g), insertEvent(t, b, g)
	elsewhere := insertEvent(t, b, guild{GuildID: g.GuildID, ChannelID: g.ChannelID})
	other := fakeID()
	exec(t, b, `INSERT INTO discord_bot.managed_channels (guild_id, channel_id) VALUES ($1, $2)`, g.GuildID, other)
	exec(t, b, `UPDATE discord_bot.events SET channel_id = $2 WHERE id = $1`, elsewhere, other)
	for _, id := range []string{stale, fresh, deleted, elsewhere} {
		exec(t, b, `UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1`, id, fakeID())
	}
	exec(t, b, `UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, deleted)
	exec(t, b, `UPDATE discord_bot.events SET updated_at = now() - interval '1 day' WHERE id = $1`, stale)
	if noPost == "" {
		t.Fatal("an event with no post was not made")
	}

	got, err := s.ListRecentEventsInChannel(ctx, g.GuildID, g.ChannelID, 10)
	noError(t, err)
	ids := make([]string, len(got.Rows))
	for i, row := range got.Rows {
		ids[i] = row.ID
	}
	if !slices.Equal(ids, []string{fresh, stale}) || got.Truncated {
		t.Fatalf("events = %v (truncated %v), want %v", ids, got.Truncated, []string{fresh, stale})
	}
	one, err := s.ListRecentEventsInChannel(ctx, g.GuildID, g.ChannelID, 1)
	noError(t, err)
	if len(one.Rows) != 1 || one.Rows[0].ID != fresh || !one.Truncated {
		t.Fatalf("limited = %+v", one)
	}
}
