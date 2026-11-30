-- name: ListEventTasks :many
-- Every live task on one event, open ones first, then the soonest. The caller asks for one
-- more than it shows, so it can say there are more.
SELECT * FROM discord_bot.tasks
WHERE guild_id = @guild_id AND event_id = @event_id AND deleted_at IS NULL
ORDER BY status ASC, due_date ASC, id ASC
LIMIT @row_limit;
