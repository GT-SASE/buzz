package bot

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// MaxTaskDescriptionLength is the longest task description, in UTF-16 code units.
// The table's check asks only for some text, so this is the only copy.
const MaxTaskDescriptionLength = 1000

var snowflakePattern = regexp.MustCompile(`^[1-9][0-9]{16,19}$`)

func isSnowflake(value string) bool { return snowflakePattern.MatchString(value) }

// minDBDate and maxDBDate bound the dates the date columns accept.
var (
	minDBDate = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	maxDBDate = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
)

// dbDate reads a strict YYYY-MM-DD date inside the range the date columns accept.
func dbDate(value string) (pgtype.Date, bool) {
	t, err := time.Parse(time.DateOnly, value)
	if err != nil || t.Format(time.DateOnly) != value || t.Before(minDBDate) || t.After(maxDBDate) {
		return pgtype.Date{}, false
	}
	return pgtype.Date{Time: t, Valid: true}, true
}

// dateText is a date column as YYYY-MM-DD.
func dateText(d pgtype.Date) string { return d.Time.Format(time.DateOnly) }

// Task is a task row. DueDate is YYYY-MM-DD.
type Task struct {
	ID          string
	EventID     string
	GuildID     string
	AssigneeID  string
	Description string
	DueDate     string
	Status      DiscordBotTaskStatus
	CompletedAt *time.Time
	CreatedBy   string
	DeletedAt   *time.Time
	// UpdatedAt is the version to send back when editing, so a later edit is not
	// overwritten.
	UpdatedAt time.Time
}

func taskOf(row DiscordBotTask) Task {
	return Task{
		ID: row.ID, EventID: row.EventID, GuildID: row.GuildID, AssigneeID: row.AssigneeID,
		Description: row.Description, DueDate: dateText(row.DueDate), Status: row.Status,
		CompletedAt: row.CompletedAt, CreatedBy: row.CreatedBy, DeletedAt: row.DeletedAt,
		UpdatedAt: row.UpdatedAt,
	}
}

// taskJSON is a task as a recorded update returns it: the row as to_jsonb makes it.
type taskJSON struct {
	ID          string               `json:"id"`
	EventID     string               `json:"event_id"`
	GuildID     string               `json:"guild_id"`
	AssigneeID  string               `json:"assignee_id"`
	Description string               `json:"description"`
	DueDate     string               `json:"due_date"`
	Status      DiscordBotTaskStatus `json:"status"`
	CompletedAt *time.Time           `json:"completed_at"`
	CreatedBy   string               `json:"created_by"`
	DeletedAt   *time.Time           `json:"deleted_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
}

// changedTask is the one task a recorded update changed. Nothing changed is NotFound,
// covering a row that is absent, in another guild, or no longer meets the write's
// conditions.
func changedTask(rows []taskJSON, err error) (Task, error) {
	if err != nil {
		return Task{}, err
	}
	switch len(rows) {
	case 0:
		return Task{}, fail(NotFound, "")
	case 1:
		return Task(rows[0]), nil
	}
	return Task{}, fail(Unexpected, "")
}

// changeTask changes the tasks where names and returns the one it changes.
func (s *Store) changeTask(ctx context.Context, sets []assign, where sqlText, args ...any) (Task, error) {
	return transact(ctx, s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (Task, error) {
		return changedTask(updateRecorded[taskJSON](ctx, tx, tableTasks, sets, where, args...))
	})
}

// GetTask is nil for an ID that is not a live task in this guild.
func (s *Store) GetTask(ctx context.Context, guildID, taskID string) (*Task, error) {
	if !isSnowflake(guildID) || !isUUID(taskID) {
		return nil, fail(InvalidInput, "")
	}
	row, err := read(ctx, s, func(ctx context.Context, q *Queries) (*DiscordBotTask, error) {
		return optional(q.GetTask(ctx, GetTaskParams{ID: taskID, GuildID: guildID}))
	})
	if err != nil || row == nil {
		return nil, err
	}
	task := taskOf(*row)
	return &task, nil
}

// NewTask is a task to create.
type NewTask struct {
	GuildID     string
	EventID     string
	AssigneeID  string
	ActorID     string
	Description string
	DueDate     string
}

// CreateTask fails as ParentUnavailable if the event is closed or deleted, as
// EventTaskLimit if the event is full, and as ActorTaskLimit if this officer has
// reached the daily limit. Any later change to the task but a soft delete also fails
// as ParentUnavailable once its event is closed.
func (s *Store) CreateTask(ctx context.Context, in NewTask) (Task, error) {
	due, ok := dbDate(in.DueDate)
	if !ok || !isStoredText(in.Description, MaxTaskDescriptionLength) {
		return Task{}, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (Task, error) {
		if err := admitTask(ctx, tx, in.EventID, in.GuildID, in.ActorID); err != nil {
			return Task{}, err
		}
		row, err := q.AddTask(ctx, AddTaskParams{
			EventID: in.EventID, GuildID: in.GuildID, AssigneeID: in.AssigneeID,
			Description: in.Description, DueDate: due, CreatedBy: in.ActorID,
		})
		return taskOf(row), err
	})
}

// MarkOwnTaskDone marks a member's own task done. It fails as NotFound if the task
// was reassigned, finished or deleted after the caller last read it.
func (s *Store) MarkOwnTaskDone(ctx context.Context, guildID, taskID, assigneeID string, now time.Time) (Task, error) {
	if !isSnowflake(guildID) || !isUUID(taskID) {
		return Task{}, fail(InvalidInput, "")
	}
	return s.changeTask(ctx,
		[]assign{set("status", "done"), set("completed_at", now)},
		"id = $1 AND guild_id = $2 AND assignee_id = $3 AND status = 'open' AND deleted_at IS NULL",
		taskID, guildID, assigneeID)
}

// MarkTaskDoneAsOfficer marks any open task in the guild done. Only for a caller
// checked as an officer.
func (s *Store) MarkTaskDoneAsOfficer(ctx context.Context, guildID, taskID string, now time.Time) (Task, error) {
	if !isSnowflake(guildID) || !isUUID(taskID) {
		return Task{}, fail(InvalidInput, "")
	}
	return s.changeTask(ctx,
		[]assign{set("status", "done"), set("completed_at", now)},
		"id = $1 AND guild_id = $2 AND status = 'open' AND deleted_at IS NULL",
		taskID, guildID)
}

// ReopenTask reopens a done task, for an officer's undo. Its reminders follow the due
// date again, as for any open task. It fails as NotFound if it is open or deleted,
// and as ParentUnavailable on a closed event.
func (s *Store) ReopenTask(ctx context.Context, guildID, taskID string) (Task, error) {
	if !isSnowflake(guildID) || !isUUID(taskID) {
		return Task{}, fail(InvalidInput, "")
	}
	return s.changeTask(ctx,
		[]assign{set("status", "open"), set("completed_at", nil)},
		"id = $1 AND guild_id = $2 AND status = 'done' AND deleted_at IS NULL",
		taskID, guildID)
}

// SoftDeleteTaskIfUnchanged soft-deletes one live task, only if it is still the
// version the caller read. An earlier edit, or a delete already done, fails as
// NotFound.
func (s *Store) SoftDeleteTaskIfUnchanged(ctx context.Context, guildID, taskID string, expected, now time.Time) (Task, error) {
	if !isSnowflake(guildID) || !isUUID(taskID) {
		return Task{}, fail(InvalidInput, "")
	}
	return s.changeTask(ctx,
		[]assign{set("deleted_at", now)},
		"id = $1 AND guild_id = $2 AND updated_at = $3 AND deleted_at IS NULL",
		taskID, guildID, expected)
}

// TaskEdit is an edit of a task's three editable fields. Fields left unchanged are
// passed as they were read, which is safe because the write only matches the version
// of the row the caller read.
type TaskEdit struct {
	GuildID           string
	TaskID            string
	ExpectedUpdatedAt time.Time
	Description       string
	DueDate           string
	AssigneeID        string
	// ActorID is the officer a change of person counts against.
	ActorID string
}

// EditTask sets all three fields in one write, so an edit of several either lands
// whole or not at all. A new person counts against the officer's daily limit in the
// same write: at the limit, nothing changes and the edit fails as ActorTaskLimit. It
// fails as NotFound when the task is not at the version read, or is no longer open
// and live.
func (s *Store) EditTask(ctx context.Context, in TaskEdit) (Task, error) {
	due, ok := dbDate(in.DueDate)
	if !ok || !isStoredText(in.Description, MaxTaskDescriptionLength) || !isSnowflake(in.GuildID) || !isUUID(in.TaskID) {
		return Task{}, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (Task, error) {
		current, err := q.LockTaskForEdit(ctx, LockTaskForEditParams{ID: in.TaskID, GuildID: in.GuildID, UpdatedAt: in.ExpectedUpdatedAt})
		if errors.Is(err, pgx.ErrNoRows) {
			return Task{}, fail(NotFound, "")
		}
		if err != nil {
			return Task{}, err
		}
		// The officer is locked and counted first, and the change refused at the
		// limit, which fails the whole edit.
		if current != in.AssigneeID {
			if err := admitReassignment(ctx, tx, in.GuildID, in.ActorID); err != nil {
				return Task{}, err
			}
			if err := q.InsertTaskReassignment(ctx, InsertTaskReassignmentParams{GuildID: in.GuildID, ActorID: in.ActorID, TaskID: in.TaskID}); err != nil {
				return Task{}, err
			}
		}
		return changedTask(updateRecorded[taskJSON](ctx, tx, tableTasks, []assign{
			set("description", in.Description), set("due_date", due.Time), set("assignee_id", in.AssigneeID),
		}, "id = $1", in.TaskID))
	})
}
