-- name: LockChannelStatus :one
-- A managed channel's status, locked FOR SHARE until the transaction ends: an event is
-- inserted under a channel that has not been removed, and a removal waits for it.
SELECT status FROM discord_bot.managed_channels
WHERE guild_id = @guild_id AND channel_id = @channel_id
FOR SHARE;

-- name: InsertPendingEvent :one
-- An event with no post yet. Its steps are inserted by the caller, in the same transaction.
INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
VALUES (@guild_id, @channel_id, @name, @event_date, @created_by)
RETURNING *;

-- name: InsertLinkedEvent :one
-- An event that starts out attached to an existing post.
INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, thread_id, thread_status)
VALUES (@guild_id, @channel_id, @name, @event_date, @created_by, @thread_id, 'active')
RETURNING *;

-- name: InsertEventSteps :exec
-- One open step of every kind.
INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
SELECT @event_id, @guild_id, kind
FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind
ON CONFLICT DO NOTHING;

-- name: ListEvents :many
-- A guild's live events, active ones first, then the latest date. The caller asks for
-- one more than it shows, so it can say there are more.
SELECT * FROM discord_bot.events
WHERE guild_id = @guild_id AND deleted_at IS NULL
ORDER BY status ASC, event_date DESC, id ASC
LIMIT @row_limit;

-- name: ListEventsNamed :many
-- Live events with exactly this name and date in one forum, oldest ID first.
SELECT * FROM discord_bot.events
WHERE guild_id = @guild_id AND channel_id = @channel_id AND name = @name
  AND event_date = @event_date AND deleted_at IS NULL
ORDER BY id ASC
LIMIT @row_limit;

-- name: LockEventTasks :exec
-- An event's live tasks, locked in a fixed order, so two deletes of the same event, or a
-- delete and an edit, wait on each other and cannot deadlock.
SELECT id FROM discord_bot.tasks
WHERE event_id = @event_id AND guild_id = @guild_id AND deleted_at IS NULL
ORDER BY id ASC
FOR NO KEY UPDATE;

-- name: LockLiveEvent :one
-- A live event as it stands, locked until the transaction ends: nothing can be put under
-- it meanwhile, and what is already being put waits for this to end or is seen.
SELECT * FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id AND deleted_at IS NULL
FOR UPDATE;
