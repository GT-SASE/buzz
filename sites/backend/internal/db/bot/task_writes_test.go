package bot

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The task writes, on the real schema and as bot_app. Ports of what test/db/task-manage.test.ts,
// task-done.test.ts and test/db-concurrency/clicks-and-retries.test.ts ask of the
// database: the commands' own text and replies are tested where the commands are
// (internal/bot/handlers).

// fixtureTask is a task to create on an event, with the fields a case varies.
func fixtureTask(g guild, eventID string) NewTask {
	return NewTask{
		GuildID: g.GuildID, EventID: eventID, AssigneeID: fakeID(), ActorID: fakeID(),
		Description: "Book the room", DueDate: "2030-01-10",
	}
}

// mustCreate creates a task through the store and fails the test unless it works.
func mustCreate(t testing.TB, s *Store, in NewTask) Task {
	t.Helper()
	task, err := s.CreateTask(context.Background(), in)
	noError(t, err)
	return task
}

// readTask is the live task as the store reads it.
func readTask(t testing.TB, s *Store, g guild, id string) Task {
	t.Helper()
	task, err := s.GetTask(context.Background(), g.GuildID, id)
	noError(t, err)
	if task == nil {
		t.Fatalf("task %s is not live", id)
	}
	return *task
}

// column is one column of one row, read as the superuser.
func column(t testing.TB, b *testdb.Bot, sql string, args ...any) any {
	t.Helper()
	rows := query(t, b, sql, args...)
	if len(rows) != 1 {
		t.Fatalf("%s: %d rows, want 1", sql, len(rows))
	}
	for _, v := range rows[0] {
		return v
	}
	return nil
}

func closeEvent(t testing.TB, b *testdb.Bot, eventID string) {
	t.Helper()
	exec(t, b, "UPDATE discord_bot.events SET status = 'closed' WHERE id = $1", eventID)
}

// fillEvent puts n more live tasks on the event, created by creator, as the superuser.
func fillEvent(t testing.TB, b *testdb.Bot, g guild, eventID, creator string, n int) {
	t.Helper()
	exec(t, b, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		SELECT $1::uuid, $2::discord_bot.discord_id, $3::discord_bot.discord_id, 'filler ' || i, '2030-01-10', $4::discord_bot.discord_id
		FROM generate_series(1, $5::int) AS i`, eventID, g.GuildID, fakeID(), creator, n)
}

// ports: test/db/task-manage.test.ts describe("/task assign")
func TestCreateTask(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	// ports: test/db/task-manage.test.ts /task assign takes the event from the post, saves the task, and pings only the assignee
	t.Run("saves an open task on the event", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		in := fixtureTask(g, eventID)
		task := mustCreate(t, s, in)
		if task.EventID != eventID || task.GuildID != g.GuildID || task.AssigneeID != in.AssigneeID || task.CreatedBy != in.ActorID ||
			task.Description != "Book the room" || task.DueDate != "2030-01-10" || task.Status != DiscordBotTaskStatusOpen ||
			task.CompletedAt != nil || task.DeletedAt != nil || task.ID == "" {
			t.Errorf("task = %+v, want an open task as given", task)
		}
		if got := readTask(t, s, g, task.ID); !got.UpdatedAt.Equal(task.UpdatedAt) {
			t.Errorf("read version %v, created version %v", got.UpdatedAt, task.UpdatedAt)
		}
	})

	// ports: test/db/task-manage.test.ts /task assign the event refuses a closed event, named or from its post
	t.Run("refuses a closed event, a deleted one and an unknown one", func(t *testing.T) {
		closed := insertEvent(t, b, g)
		closeEvent(t, b, closed)
		_, err := s.CreateTask(ctx, fixtureTask(g, closed))
		wantError(t, err, ParentUnavailable, "CF410")

		deleted := insertEvent(t, b, g)
		exec(t, b, "UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1", deleted)
		_, err = s.CreateTask(ctx, fixtureTask(g, deleted))
		wantError(t, err, ParentUnavailable, "CF410")

		// No such event is a foreign key failure, not an open event.
		_, err = s.CreateTask(ctx, fixtureTask(g, "00000000-0000-4000-8000-000000000000"))
		wantError(t, err, Constraint, "23503")
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.tasks WHERE event_id IN ($1, $2)", closed, deleted); n != 0 {
			t.Errorf("%d tasks on the refused events", n)
		}
	})

	// A failure here means no request is sent, and the caller can refuse politely.
	t.Run("refuses text and dates the database would refuse, before any query", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		astral := strings.Repeat("😀", 501) // 1002 UTF-16 units, 501 code points
		for name, mutate := range map[string]func(*NewTask){
			"a blank description":        func(in *NewTask) { in.Description = " \t\n" },
			"an empty description":       func(in *NewTask) { in.Description = "" },
			"a NUL":                      func(in *NewTask) { in.Description = "a\x00b" },
			"invalid UTF-8":              func(in *NewTask) { in.Description = "a\xffb" },
			"1001 characters":            func(in *NewTask) { in.Description = strings.Repeat("a", 1001) },
			"501 astral characters":      func(in *NewTask) { in.Description = astral },
			"a date before 2000":         func(in *NewTask) { in.DueDate = "1999-12-31" },
			"a date that is not a date":  func(in *NewTask) { in.DueDate = "2030-02-30" },
			"a date in another shape":    func(in *NewTask) { in.DueDate = "2030-1-10" },
			"a date with a time":         func(in *NewTask) { in.DueDate = "2030-01-10T00:00:00Z" },
			"a date past the year 9999 ": func(in *NewTask) { in.DueDate = "10000-01-01" },
		} {
			in := fixtureTask(g, eventID)
			mutate(&in)
			_, err := s.CreateTask(ctx, in)
			if err == nil {
				t.Errorf("%s: saved", name)
				continue
			}
			wantError(t, err, InvalidInput, "")
		}
		for name, ok := range map[string]string{
			"the first day the column takes": "2000-01-01",
			"the last day the column takes":  "9999-12-31",
		} {
			in := fixtureTask(g, eventID)
			in.DueDate = ok
			if _, err := s.CreateTask(ctx, in); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		// 500 astral characters are 1000 UTF-16 units, which fits.
		in := fixtureTask(g, eventID)
		in.Description = strings.Repeat("😀", 500)
		if _, err := s.CreateTask(ctx, in); err != nil {
			t.Errorf("500 astral characters: %v", err)
		}
	})

	// ports: test/db/task-manage.test.ts /task assign quotas states the event limit in the refusal
	t.Run("refuses a task past the event's limit of 100, counting live tasks only", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		fillEvent(t, b, g, eventID, fakeID(), 100)
		_, err := s.CreateTask(ctx, fixtureTask(g, eventID))
		wantError(t, err, EventTaskLimit, "CF429")

		// A deleted task no longer counts.
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = (SELECT id FROM discord_bot.tasks WHERE event_id = $1 LIMIT 1)", eventID)
		mustCreate(t, s, fixtureTask(g, eventID))
		_, err = s.CreateTask(ctx, fixtureTask(g, eventID))
		wantError(t, err, EventTaskLimit, "CF429")
	})

	// ports: test/db/task-manage.test.ts /task assign quotas says when the officer limit is reached
	t.Run("refuses an officer's 51st task or change of person in a day, whichever event they are on", func(t *testing.T) {
		officer := fakeID()
		first, second := insertEvent(t, b, g), insertEvent(t, b, g)
		fillEvent(t, b, g, first, officer, 40)
		fillEvent(t, b, g, second, officer, 9)
		in := fixtureTask(g, second)
		in.ActorID = officer
		mustCreate(t, s, in) // the 50th action
		_, err := s.CreateTask(ctx, in)
		wantError(t, err, ActorTaskLimit, "CF430")

		// Another officer is not held to it, and neither is the same one a day later.
		other := fixtureTask(g, second)
		mustCreate(t, s, other)
		exec(t, b, "UPDATE discord_bot.tasks SET created_at = now() - interval '25 hours' WHERE created_by = $1 AND event_id = $2 AND description LIKE 'filler%'", officer, first)
		mustCreate(t, s, in)
	})

	// The counts are taken under locks the writers share, so writers that arrive
	// together cannot all pass them.
	t.Run("holds the event's limit when writers arrive together", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		fillEvent(t, b, g, eventID, fakeID(), 95)
		results := together(12, func(int) (Task, error) { return s.CreateTask(ctx, fixtureTask(g, eventID)) })
		won := 0
		for _, r := range results {
			if r.err == nil {
				won++
				continue
			}
			wantError(t, r.err, EventTaskLimit, "CF429")
		}
		if won != 5 {
			t.Errorf("%d tasks saved, want the 5 places left", won)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.tasks WHERE event_id = $1 AND deleted_at IS NULL", eventID); n != 100 {
			t.Errorf("%d live tasks, want 100", n)
		}
	})

	t.Run("holds the officer's limit when writers arrive together", func(t *testing.T) {
		officer := fakeID()
		eventID := insertEvent(t, b, g)
		fillEvent(t, b, g, eventID, officer, 45)
		results := together(12, func(int) (Task, error) {
			in := fixtureTask(g, eventID)
			in.ActorID = officer
			return s.CreateTask(ctx, in)
		})
		won := 0
		for _, r := range results {
			if r.err == nil {
				won++
				continue
			}
			wantError(t, r.err, ActorTaskLimit, "CF430")
		}
		if won != 5 {
			t.Errorf("%d tasks saved, want the 5 actions left", won)
		}
	})
}

// ports: test/db/task-manage.test.ts describe("/task edit")
func TestEditTask(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	// edit is an edit that changes nothing, for a case to vary.
	edit := func(task Task) TaskEdit {
		return TaskEdit{
			GuildID: g.GuildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
			Description: task.Description, DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: fakeID(),
		}
	}
	// A new task on a fresh event, as the store reads it.
	newTask := func(t *testing.T) (Task, string) {
		eventID := insertEvent(t, b, g)
		task := mustCreate(t, s, fixtureTask(g, eventID))
		return readTask(t, s, g, task.ID), eventID
	}
	history := func(taskID string) int {
		return countOf(t, b, "SELECT count(*)::int FROM discord_bot.row_versions WHERE source_table = 'tasks' AND row_id = $1", taskID)
	}
	reassignments := func(taskID string) int {
		return countOf(t, b, "SELECT count(*)::int FROM discord_bot.task_reassignments WHERE task_id = $1", taskID)
	}

	// ports: test/db/task-manage.test.ts /task edit changes the description and says nothing about reminders
	t.Run("sets all three fields in one write and keeps the old row", func(t *testing.T) {
		task, _ := newTask(t)
		in := edit(task)
		in.Description, in.DueDate, in.AssigneeID = "Book a bigger room", "2030-03-04", fakeID()
		saved, err := s.EditTask(ctx, in)
		noError(t, err)
		if saved.Description != in.Description || saved.DueDate != in.DueDate || saved.AssigneeID != in.AssigneeID {
			t.Errorf("saved %+v, want the three fields as given", saved)
		}
		now := readTask(t, s, g, task.ID)
		if !now.UpdatedAt.After(task.UpdatedAt) || !now.UpdatedAt.Equal(saved.UpdatedAt) {
			t.Errorf("version %v after the edit, %v before, the write returned %v", now.UpdatedAt, task.UpdatedAt, saved.UpdatedAt)
		}
		if history(task.ID) != 1 || reassignments(task.ID) != 1 {
			t.Errorf("%d history rows and %d reassignments, want 1 and 1", history(task.ID), reassignments(task.ID))
		}
		old := column(t, b, "SELECT old_row->>'description' FROM discord_bot.row_versions WHERE source_table = 'tasks' AND row_id = $1", task.ID)
		if old != "Book the room" {
			t.Errorf("history holds %v, want the description before the edit", old)
		}
	})

	// ports: test/db/task-manage.test.ts /task edit pings the new assignee alone, and pings nobody for other edits
	t.Run("counts a change of person against the officer, and nothing else", func(t *testing.T) {
		task, _ := newTask(t)
		in := edit(task)
		in.Description = "Another description"
		saved, err := s.EditTask(ctx, in)
		noError(t, err)
		if reassignments(task.ID) != 0 {
			t.Errorf("a description edit made %d reassignments", reassignments(task.ID))
		}
		next := edit(saved)
		next.AssigneeID = fakeID()
		_, err = s.EditTask(ctx, next)
		noError(t, err)
		if reassignments(task.ID) != 1 {
			t.Errorf("%d reassignments after a change of person, want 1", reassignments(task.ID))
		}
	})

	// ports: test/db/task-manage.test.ts /task edit refuses a stale edit, keeping the other person's change
	t.Run("refuses an edit based on a version someone else has since changed", func(t *testing.T) {
		task, _ := newTask(t)
		mine, theirs := edit(task), edit(task)
		mine.Description, theirs.Description = "Mine", "Theirs"
		_, err := s.EditTask(ctx, theirs)
		noError(t, err)
		_, err = s.EditTask(ctx, mine)
		wantError(t, err, NotFound, "")
		if got := readTask(t, s, g, task.ID); got.Description != "Theirs" {
			t.Errorf("description %q, want the first edit's", got.Description)
		}
	})

	// ports: test/db/task-manage.test.ts /task edit refuses a task that is done, or on a closed event
	t.Run("refuses a task that is done or deleted, or on a closed event", func(t *testing.T) {
		done, _ := newTask(t)
		exec(t, b, "UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1", done.ID)
		done = readTask(t, s, g, done.ID)
		_, err := s.EditTask(ctx, edit(done))
		wantError(t, err, NotFound, "")

		gone, _ := newTask(t)
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1", gone.ID)
		_, err = s.EditTask(ctx, edit(gone))
		wantError(t, err, NotFound, "")

		onClosed, eventID := newTask(t)
		closeEvent(t, b, eventID)
		in := edit(onClosed)
		in.Description = "Too late"
		_, err = s.EditTask(ctx, in)
		wantError(t, err, ParentUnavailable, "CF410")
		if got := readTask(t, s, g, onClosed.ID); got.Description != "Book the room" {
			t.Errorf("description %q, want it unchanged", got.Description)
		}
	})

	// ports: test/db/task-manage.test.ts /task assign quotas says when the officer limit is reached ("the officer's limit counts changes of person too")
	t.Run("at the officer's limit refuses a change of person and changes nothing, but not other edits", func(t *testing.T) {
		officer := fakeID()
		task, eventID := newTask(t)
		fillEvent(t, b, g, eventID, officer, 49)
		exec(t, b, `INSERT INTO discord_bot.task_reassignments (guild_id, actor_id, task_id) VALUES ($1, $2, $3)`, g.GuildID, officer, task.ID)

		in := edit(task)
		in.ActorID, in.AssigneeID, in.Description = officer, fakeID(), "Changed with a new person"
		_, err := s.EditTask(ctx, in)
		wantError(t, err, ActorTaskLimit, "CF430")
		if got := readTask(t, s, g, task.ID); got.Description != "Book the room" || got.AssigneeID != task.AssigneeID {
			t.Errorf("task %+v changed by a refused edit", got)
		}
		if reassignments(task.ID) != 1 {
			t.Errorf("%d reassignments, want the one seeded", reassignments(task.ID))
		}

		same := edit(task)
		same.ActorID, same.Description = officer, "Same person, new words"
		if _, err := s.EditTask(ctx, same); err != nil {
			t.Errorf("an edit with the same person at the limit: %v", err)
		}
	})

	t.Run("refuses what the database would refuse, before any query", func(t *testing.T) {
		task, _ := newTask(t)
		for name, mutate := range map[string]func(*TaskEdit){
			"a blank description": func(in *TaskEdit) { in.Description = " " },
			"a bad date":          func(in *TaskEdit) { in.DueDate = "soon" },
			"a task ID":           func(in *TaskEdit) { in.TaskID = "not-a-uuid" },
			"a guild ID":          func(in *TaskEdit) { in.GuildID = "123" },
		} {
			in := edit(task)
			mutate(&in)
			_, err := s.EditTask(ctx, in)
			if err == nil {
				t.Errorf("%s: saved", name)
				continue
			}
			wantError(t, err, InvalidInput, "")
		}
	})

	t.Run("holds the officer's limit when edits arrive together", func(t *testing.T) {
		officer := fakeID()
		eventID := insertEvent(t, b, g)
		fillEvent(t, b, g, eventID, officer, 47)
		tasks := make([]Task, 6)
		for i := range tasks {
			tasks[i] = mustCreate(t, s, fixtureTask(g, eventID))
			tasks[i] = readTask(t, s, g, tasks[i].ID)
		}
		results := together(len(tasks), func(i int) (Task, error) {
			in := edit(tasks[i])
			in.ActorID, in.AssigneeID = officer, fakeID()
			return s.EditTask(ctx, in)
		})
		// 47 tasks and 6 more by other officers: the officer has made 47 actions, so 3 changes fit.
		won := 0
		for _, r := range results {
			if r.err == nil {
				won++
				continue
			}
			wantError(t, r.err, ActorTaskLimit, "CF430")
		}
		if won != 3 {
			t.Errorf("%d changes of person saved, want the 3 actions left", won)
		}
	})
}

// ports: test/db/task-done.test.ts describe("/task done and the button")
func TestMarkDoneAndReopen(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	newTask := func(t *testing.T) (Task, string) {
		eventID := insertEvent(t, b, g)
		task := mustCreate(t, s, fixtureTask(g, eventID))
		return task, eventID
	}

	// ports: test/db/task-done.test.ts /task done and the button lets the assignee finish by command
	t.Run("lets the assignee finish their own task", func(t *testing.T) {
		task, _ := newTask(t)
		now := time.Now()
		done, err := s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, task.AssigneeID, now)
		noError(t, err)
		if done.Status != DiscordBotTaskStatusDone || done.CompletedAt == nil || done.CompletedAt.Sub(now).Abs() > time.Millisecond {
			t.Errorf("task %+v, want done at %v", done, now)
		}
		if got := readTask(t, s, g, task.ID); got.Status != DiscordBotTaskStatusDone {
			t.Errorf("stored status %s", got.Status)
		}
	})

	// ports: test/db/task-done.test.ts /task done and the button refuses a non-assignee who clicks, privately and with no change
	t.Run("finishes nothing for someone who is not the assignee, but does for an officer's write", func(t *testing.T) {
		task, _ := newTask(t)
		_, err := s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, fakeID(), time.Now())
		wantError(t, err, NotFound, "")
		if got := readTask(t, s, g, task.ID); got.Status != DiscordBotTaskStatusOpen {
			t.Errorf("status %s, want open", got.Status)
		}
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		noError(t, err)
	})

	// ports: test/db/task-done.test.ts /task done and the button makes marking twice a friendly no-op, for button and command
	t.Run("finishes a task once, and the second try finds nothing to change", func(t *testing.T) {
		task, _ := newTask(t)
		_, err := s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, task.AssigneeID, time.Now())
		noError(t, err)
		_, err = s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, task.AssigneeID, time.Now())
		wantError(t, err, NotFound, "")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		wantError(t, err, NotFound, "")
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.row_versions WHERE source_table = 'tasks' AND row_id = $1", task.ID); n != 1 {
			t.Errorf("%d history rows, want 1", n)
		}
	})

	// ports: test/db/task-done.test.ts /task done and the button refuses a task on a closed event, with a reason, for those allowed
	t.Run("refuses a task on a closed event", func(t *testing.T) {
		task, eventID := newTask(t)
		closeEvent(t, b, eventID)
		_, err := s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, task.AssigneeID, time.Now())
		wantError(t, err, ParentUnavailable, "CF410")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		wantError(t, err, ParentUnavailable, "CF410")
	})

	// ports: test/db/task-done.test.ts /task done and the button refuses an unknown, another guild's and a deleted task
	t.Run("finds nothing for another guild's task, a deleted one or an unknown one", func(t *testing.T) {
		task, _ := newTask(t)
		other := insertGuild(t, s)
		_, err := s.MarkTaskDoneAsOfficer(ctx, other.GuildID, task.ID, time.Now())
		wantError(t, err, NotFound, "")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, "00000000-0000-4000-8000-000000000000", time.Now())
		wantError(t, err, NotFound, "")
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1", task.ID)
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		wantError(t, err, NotFound, "")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, "not-a-uuid", time.Now())
		wantError(t, err, InvalidInput, "")
	})

	// ports: test/db/task-done.test.ts /task reopen lets an officer reopen a done task, noting it in the post without a ping
	t.Run("reopens a done task, and only a done one", func(t *testing.T) {
		task, _ := newTask(t)
		_, err := s.ReopenTask(ctx, g.GuildID, task.ID)
		wantError(t, err, NotFound, "")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		noError(t, err)
		reopened, err := s.ReopenTask(ctx, g.GuildID, task.ID)
		noError(t, err)
		if reopened.Status != DiscordBotTaskStatusOpen || reopened.CompletedAt != nil {
			t.Errorf("task %+v, want open with no completion time", reopened)
		}
		// Open again, so it can be finished by its assignee as any open task.
		_, err = s.MarkOwnTaskDone(ctx, g.GuildID, task.ID, task.AssigneeID, time.Now())
		noError(t, err)
	})

	t.Run("refuses to reopen a task on a closed event", func(t *testing.T) {
		task, eventID := newTask(t)
		_, err := s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		noError(t, err)
		closeEvent(t, b, eventID)
		_, err = s.ReopenTask(ctx, g.GuildID, task.ID)
		wantError(t, err, ParentUnavailable, "CF410")
	})
}

// ports: test/db/task-manage.test.ts describe("/task delete")
func TestSoftDeleteTask(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	newTask := func(t *testing.T) (Task, string) {
		eventID := insertEvent(t, b, g)
		task := mustCreate(t, s, fixtureTask(g, eventID))
		return readTask(t, s, g, task.ID), eventID
	}

	// ports: test/db/task-manage.test.ts /task delete deletes only on Confirm, softly, keeping the row
	t.Run("deletes softly, keeping the row and its history", func(t *testing.T) {
		task, _ := newTask(t)
		deleted, err := s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, task.ID, task.UpdatedAt, time.Now())
		noError(t, err)
		if deleted.DeletedAt == nil {
			t.Errorf("task %+v has no deletion time", deleted)
		}
		if got, err := s.GetTask(ctx, g.GuildID, task.ID); err != nil || got != nil {
			t.Errorf("a deleted task reads as %v, %v, want nothing", got, err)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.tasks WHERE id = $1", task.ID); n != 1 {
			t.Errorf("%d rows, want the row kept", n)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.row_versions WHERE source_table = 'tasks' AND row_id = $1", task.ID); n != 1 {
			t.Errorf("%d history rows, want 1", n)
		}
	})

	// ports: test/db/task-manage.test.ts /task delete refuses a Confirm for a task edited since it was shown, and keeps the task
	t.Run("deletes nothing for a task edited since it was read", func(t *testing.T) {
		task, _ := newTask(t)
		_, err := s.EditTask(ctx, TaskEdit{
			GuildID: g.GuildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
			Description: "Edited meanwhile", DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: fakeID(),
		})
		noError(t, err)
		_, err = s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, task.ID, task.UpdatedAt, time.Now())
		wantError(t, err, NotFound, "")
		if got := readTask(t, s, g, task.ID); got.Description != "Edited meanwhile" {
			t.Errorf("task %+v, want it kept", got)
		}
	})

	// ports: test/db/task-manage.test.ts /task delete gives a second Confirm and a replay the same quiet result
	t.Run("finds nothing to delete the second time, and a deleted task stays deleted", func(t *testing.T) {
		task, _ := newTask(t)
		_, err := s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, task.ID, task.UpdatedAt, time.Now())
		noError(t, err)
		_, err = s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, task.ID, task.UpdatedAt, time.Now())
		wantError(t, err, NotFound, "")
		_, err = s.MarkTaskDoneAsOfficer(ctx, g.GuildID, task.ID, time.Now())
		wantError(t, err, NotFound, "")
	})

	// A delete is not a change to the task's contents, so it still works once the event is closed.
	t.Run("deletes a task whose event is closed", func(t *testing.T) {
		task, eventID := newTask(t)
		closeEvent(t, b, eventID)
		_, err := s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, task.ID, task.UpdatedAt, time.Now())
		noError(t, err)
	})

	t.Run("reads nothing for another guild's task, and refuses a malformed ID", func(t *testing.T) {
		task, _ := newTask(t)
		other := insertGuild(t, s)
		if got, err := s.GetTask(ctx, other.GuildID, task.ID); err != nil || got != nil {
			t.Errorf("another guild read %v, %v, want nothing", got, err)
		}
		_, err := s.GetTask(ctx, g.GuildID, "not-a-uuid")
		wantError(t, err, InvalidInput, "")
		_, err = s.GetTask(ctx, "123", task.ID)
		wantError(t, err, InvalidInput, "")
		_, err = s.SoftDeleteTaskIfUnchanged(ctx, other.GuildID, task.ID, task.UpdatedAt, time.Now())
		wantError(t, err, NotFound, "")
	})
}

// Clicks, retried deliveries and changes that land on the same row at once.
//
// ports: test/db-concurrency/clicks-and-retries.test.ts describe("a double click on Done")
func TestTaskRaces(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	// A guild with one event holding one task, as the superuser put it there.
	newTask := func(t *testing.T) (taskID, eventID, assignee string) {
		eventID = insertEvent(t, b, g)
		assignee = fakeID()
		id := query(t, b, insertTaskSQL+" RETURNING id::text AS id", eventID, g.GuildID, assignee, fakeID())[0]["id"].(string)
		return id, eventID, assignee
	}

	// ports: test/db-concurrency/clicks-and-retries.test.ts a double click on Done marks a task done once, and the second click finds nothing to change
	t.Run("a double click on Done marks a task done once", func(t *testing.T) {
		taskID, _, assignee := newTask(t)
		r := newRacers(t, b)
		_, err := race(t, r, []stmt{{
			`UPDATE discord_bot.tasks SET status = 'done', completed_at = now()
			 WHERE id = $1 AND guild_id = $2 AND assignee_id = $3 AND status = 'open' AND deleted_at IS NULL RETURNING id`,
			[]any{taskID, g.GuildID, assignee},
		}}, func(ctx context.Context) (Task, error) {
			return s.MarkOwnTaskDone(ctx, g.GuildID, taskID, assignee, time.Now())
		}, "COMMIT")
		wantError(t, err, NotFound, "")
		if status := column(t, b, "SELECT status::text FROM discord_bot.tasks WHERE id = $1", taskID); status != "done" {
			t.Errorf("status %v, want done", status)
		}
	})

	t.Run("two clicks on Done at once finish the task once", func(t *testing.T) {
		taskID, _, assignee := newTask(t)
		wantOneWinner(t, together(6, func(int) (Task, error) {
			return s.MarkOwnTaskDone(ctx, g.GuildID, taskID, assignee, time.Now())
		}), NotFound, "")
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.row_versions WHERE source_table = 'tasks' AND row_id = $1", taskID); n != 1 {
			t.Errorf("%d history rows, want 1", n)
		}
	})

	// ports: test/db-concurrency/clicks-and-retries.test.ts a task change racing another change: a Done click waiting on a reassign finds the task no longer the clicker's
	t.Run("a Done click waiting on a reassign finds the task no longer the clicker's", func(t *testing.T) {
		taskID, _, assignee := newTask(t)
		next := fakeID()
		r := newRacers(t, b)
		_, err := race(t, r, []stmt{{
			"UPDATE discord_bot.tasks SET description = $2, assignee_id = $3 WHERE id = $1 RETURNING id",
			[]any{taskID, "Book the room", next},
		}}, func(ctx context.Context) (Task, error) {
			return s.MarkOwnTaskDone(ctx, g.GuildID, taskID, assignee, time.Now())
		}, "COMMIT")
		wantError(t, err, NotFound, "")
		rows := query(t, b, "SELECT status::text AS status, assignee_id::text AS assignee FROM discord_bot.tasks WHERE id = $1", taskID)
		if rows[0]["status"] != "open" || rows[0]["assignee"] != next {
			t.Errorf("task %v, want it open and the new person's", rows[0])
		}
	})

	// ports: test/db-concurrency/clicks-and-retries.test.ts a task change racing another change: a change waiting on the event's close is refused
	t.Run("a change waiting on the event's close is refused", func(t *testing.T) {
		taskID, eventID, _ := newTask(t)
		task := readTask(t, s, g, taskID)
		r := newRacers(t, b)
		_, err := race(t, r, []stmt{{"UPDATE discord_bot.events SET status = 'closed' WHERE id = $1 RETURNING id", []any{eventID}}},
			func(ctx context.Context) (Task, error) {
				return s.EditTask(ctx, TaskEdit{
					GuildID: g.GuildID, TaskID: taskID, ExpectedUpdatedAt: task.UpdatedAt,
					Description: "New", DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: fakeID(),
				})
			}, "COMMIT")
		wantError(t, err, ParentUnavailable, "CF410")
		if got := column(t, b, "SELECT description FROM discord_bot.tasks WHERE id = $1", taskID); got != "Book the room" {
			t.Errorf("description %v, want it unchanged", got)
		}
	})

	// ports: test/db-concurrency/clicks-and-retries.test.ts a delete racing an insert under it: a task insert waits for its event's soft delete, then is refused
	t.Run("a task insert waits for its event's soft delete, then is refused", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		r := newRacers(t, b)
		_, err := race(t, r, []stmt{{
			"UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1 AND guild_id = $2 AND deleted_at IS NULL RETURNING id",
			[]any{eventID, g.GuildID},
		}}, func(ctx context.Context) (Task, error) {
			return s.CreateTask(ctx, fixtureTask(g, eventID))
		}, "COMMIT")
		wantError(t, err, ParentUnavailable, "CF410")
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.tasks WHERE event_id = $1", eventID); n != 0 {
			t.Errorf("%d tasks on the deleted event", n)
		}
	})

	t.Run("a delete and an edit of the same version at once leave one of them", func(t *testing.T) {
		taskID, _, _ := newTask(t)
		task := readTask(t, s, g, taskID)
		results := together(2, func(i int) (Task, error) {
			if i == 0 {
				return s.SoftDeleteTaskIfUnchanged(ctx, g.GuildID, taskID, task.UpdatedAt, time.Now())
			}
			return s.EditTask(ctx, TaskEdit{
				GuildID: g.GuildID, TaskID: taskID, ExpectedUpdatedAt: task.UpdatedAt,
				Description: "Edited", DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: fakeID(),
			})
		})
		wantOneWinner(t, results, NotFound, "")
	})
}

func TestEditTaskKeepsTheDateInAnyTimeZone(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	// A date that went through a timestamp at UTC midnight would land on the day before in
	// a zone west of UTC, and on the same day east of it. Postgres takes the session's
	// time zone from the connection's parameters.
	for _, zone := range []string{"America/Los_Angeles", "Pacific/Pago_Pago", "Pacific/Kiritimati"} {
		t.Run(zone, func(t *testing.T) {
			task := mustCreate(t, s, fixtureTask(g, insertEvent(t, b, g)))
			cfg, err := pgxpool.ParseConfig(b.BotURL)
			noError(t, err)
			cfg.ConnConfig.RuntimeParams["timezone"] = zone
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			noError(t, err)
			t.Cleanup(pool.Close)

			saved, err := NewStore(pool).EditTask(ctx, TaskEdit{
				GuildID: g.GuildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
				Description: task.Description, DueDate: "2040-06-15", AssigneeID: task.AssigneeID, ActorID: fakeID(),
			})
			noError(t, err)
			if saved.DueDate != "2040-06-15" {
				t.Errorf("the edit returned %q, want 2040-06-15", saved.DueDate)
			}
			if got := column(t, b, "SELECT due_date::text FROM discord_bot.tasks WHERE id = $1", task.ID); got != "2040-06-15" {
				t.Errorf("stored %v, want 2040-06-15", got)
			}
		})
	}
}

// The quotas count rows that other writers are adding, which only a transaction at read
// committed sees. A write that has to count refuses to run at any other isolation level,
// rather than count what it cannot see.
//
// ports: test/db/history-and-rules.test.ts what the bot's calls refuse or count will not count a quota above read committed: 0A000
func TestTaskQuotasAreCountedOnlyAtReadCommitted(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	// A store whose connections open every transaction at repeatable read.
	cfg, err := pgxpool.ParseConfig(b.BotURL)
	noError(t, err)
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	noError(t, err)
	t.Cleanup(pool.Close)
	strict := NewStore(pool)

	t.Run("refuses to add a task", func(t *testing.T) {
		eventID := insertEvent(t, b, g)

		_, err := strict.CreateTask(ctx, fixtureTask(g, eventID))

		wantError(t, err, Unexpected, "0A000")
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.tasks WHERE event_id = $1", eventID); n != 0 {
			t.Errorf("%d tasks saved by the refused write", n)
		}
		mustCreate(t, s, fixtureTask(g, eventID)) // the same write, at read committed
	})

	t.Run("refuses a change of person, and takes an edit that counts nothing", func(t *testing.T) {
		task := mustCreate(t, s, fixtureTask(g, insertEvent(t, b, g)))
		edit := TaskEdit{
			GuildID: g.GuildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
			Description: task.Description, DueDate: task.DueDate, AssigneeID: fakeID(), ActorID: fakeID(),
		}

		_, err := strict.EditTask(ctx, edit)

		wantError(t, err, Unexpected, "0A000")
		if got := readTask(t, s, g, task.ID); got.AssigneeID != task.AssigneeID {
			t.Errorf("assignee %s after the refused edit, want %s", got.AssigneeID, task.AssigneeID)
		}
		edit.AssigneeID, edit.Description = task.AssigneeID, "New words"
		if _, err := strict.EditTask(ctx, edit); err != nil {
			t.Errorf("an edit that keeps the person: %v", err)
		}
	})
}
