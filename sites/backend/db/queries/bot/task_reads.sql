-- name: SearchTasks :many
-- The choices an autocomplete offers over tasks on open events: live tasks whose
-- event is live and active. Every filter that is NULL is off. row_limit is Discord's
-- limit on choices.
--
-- sort 'id' is by ID (a search by the start of one), 'due' is soonest first, and
-- 'status' puts open ones before done ones and then the soonest.
SELECT t.id, t.description, t.due_date, t.status
FROM discord_bot.tasks t
JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
WHERE t.guild_id = @guild_id
  AND t.deleted_at IS NULL
  AND e.status = 'active'
  AND e.deleted_at IS NULL
  AND (NOT @open_only::bool OR t.status = 'open')
  AND (sqlc.narg(assignee_id)::text IS NULL OR t.assignee_id = sqlc.narg(assignee_id)::text)
  AND (sqlc.narg(pattern)::text IS NULL OR t.description ILIKE sqlc.narg(pattern)::text)
  AND (sqlc.narg(low)::uuid IS NULL OR (t.id >= sqlc.narg(low)::uuid AND t.id <= sqlc.narg(high)::uuid))
ORDER BY
  CASE WHEN @sort::text = 'status' THEN t.status END ASC,
  CASE WHEN @sort::text <> 'id' THEN t.due_date END ASC,
  t.id ASC
LIMIT @row_limit::int;

-- name: GetEvent :one
-- A live event in this guild, open or closed.
SELECT * FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id AND deleted_at IS NULL;

-- name: FindEventByThread :one
-- The live event a thread belongs to in this guild, whether open or closed.
SELECT * FROM discord_bot.events
WHERE thread_id = @thread_id AND guild_id = @guild_id AND deleted_at IS NULL
LIMIT 1;

-- name: SearchEvents :many
-- Autocomplete over a guild's live events. open_only keeps those a task can still be
-- added to. sort 'id' is by ID, 'date' is the latest date first: nothing closes a past
-- event by itself, so the oldest first would crowd out the current ones. 'status' is
-- active events first (the enum's order), then the latest date.
SELECT id, name, event_date, status
FROM discord_bot.events
WHERE guild_id = @guild_id
  AND deleted_at IS NULL
  AND (NOT @open_only::bool OR status = 'active')
  AND (sqlc.narg(pattern)::text IS NULL OR name ILIKE sqlc.narg(pattern)::text)
  AND (sqlc.narg(low)::uuid IS NULL OR (id >= sqlc.narg(low)::uuid AND id <= sqlc.narg(high)::uuid))
ORDER BY
  CASE WHEN @sort::text = 'status' THEN status END ASC,
  CASE WHEN @sort::text IN ('date', 'status') THEN event_date END DESC,
  id ASC
LIMIT @row_limit::int;
