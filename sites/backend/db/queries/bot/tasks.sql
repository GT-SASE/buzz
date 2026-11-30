-- name: ListOpenTasksForAssignee :many
-- One member's open tasks in one guild, soonest first, with each event's name. A task on a
-- closed or deleted event is finished with, so it is left out.
SELECT t.id, t.event_id, t.description, t.due_date, e.name AS event_name
FROM discord_bot.tasks t
JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
WHERE t.guild_id = $1
  AND t.assignee_id = $2
  AND t.status = 'open'
  AND t.deleted_at IS NULL
  AND e.status = 'active'
  AND e.deleted_at IS NULL
ORDER BY t.due_date, t.id
LIMIT $3;

-- name: CountOpenTasksInChannel :one
-- The open tasks of a forum's active events, for the warning before it is removed. The
-- inner limit caps the count: a count at the limit means there are more.
SELECT count(*) FROM (
    SELECT 1
    FROM discord_bot.tasks t
    JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
    WHERE t.guild_id = $1
      AND t.status = 'open'
      AND t.deleted_at IS NULL
      AND e.channel_id = $2
      AND e.deleted_at IS NULL
      AND e.status = 'active'
    LIMIT $3
) AS counted;
