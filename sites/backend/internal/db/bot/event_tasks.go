package bot

import "context"

// maxEventTasks is how many of an event's tasks an overview reads.
const maxEventTasks = 100

// ListEventTasks is every live task on one event, open ones first, then the soonest. The
// list is capped, so this decides what is left out: never an open task in favour of
// finished ones. Port of listEventTasks in src/db/tasks.ts.
func (s *Store) ListEventTasks(ctx context.Context, guildID, eventID string) (Capped[DiscordBotTask], error) {
	if !eventKeyValid(guildID, eventID) {
		return Capped[DiscordBotTask]{}, fail(InvalidInput, "")
	}
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]DiscordBotTask, error) {
		return q.ListEventTasks(ctx, ListEventTasksParams{GuildID: guildID, EventID: eventID, RowLimit: maxEventTasks + 1})
	})
	return capped(rows, maxEventTasks), err
}
