package bot

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// maxTasks is how many tasks a list reads before it says there are more.
const maxTasks = 100

// dateText is a date column as YYYY-MM-DD.
func dateText(d pgtype.Date) string { return d.Time.Format(time.DateOnly) }

// OpenTask is one of a member's open tasks, with the name of its event. DueDate is
// YYYY-MM-DD.
type OpenTask struct {
	ID          string
	EventID     string
	Description string
	DueDate     string
	EventName   string
}

// ListOpenTasksForAssignee is one member's open tasks in one guild, soonest first. A
// task on a closed or deleted event is finished with, so it is left out.
func (s *Store) ListOpenTasksForAssignee(ctx context.Context, guildID, assigneeID string) (Capped[OpenTask], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ListOpenTasksForAssigneeRow, error) {
		return q.ListOpenTasksForAssignee(ctx, ListOpenTasksForAssigneeParams{
			GuildID: guildID, AssigneeID: assigneeID, Limit: maxTasks + 1,
		})
	})
	tasks := make([]OpenTask, len(rows))
	for i, row := range rows {
		tasks[i] = OpenTask{
			ID: row.ID, EventID: row.EventID, Description: row.Description,
			DueDate: dateText(row.DueDate), EventName: row.EventName,
		}
	}
	return capped(tasks, maxTasks), err
}

// OpenTaskCount is how many open tasks a forum holds. Truncated means there are more
// than Count: the read stops at a cap.
type OpenTaskCount struct {
	Count     int
	Truncated bool
}

// CountOpenTasksInChannel is the open tasks of a forum's active events, for the
// warning before the forum is removed.
func (s *Store) CountOpenTasksInChannel(ctx context.Context, guildID, channelID string) (OpenTaskCount, error) {
	n, err := read(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.CountOpenTasksInChannel(ctx, CountOpenTasksInChannelParams{
			GuildID: guildID, ChannelID: channelID, Limit: maxTasks + 1,
		})
	})
	return OpenTaskCount{Count: int(min(n, maxTasks)), Truncated: n > maxTasks}, err
}
