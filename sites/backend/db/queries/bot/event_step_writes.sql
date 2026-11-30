-- name: LockEventStep :one
-- A step, locked until the transaction ends. A step is always locked before its event, so
-- two writes on one step queue on it and cannot deadlock on the pair.
SELECT * FROM discord_bot.event_steps
WHERE event_id = @event_id AND guild_id = @guild_id AND kind = @kind
FOR UPDATE;

-- name: GetStepStatusForShare :one
SELECT status FROM discord_bot.event_steps
WHERE event_id = @event_id AND guild_id = @guild_id AND kind = @kind
FOR SHARE;

-- name: GetEventForUpdate :one
-- As GetEventForShare, for a write that changes the event's own row.
SELECT status, deleted_at
FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id
FOR UPDATE;

-- name: GetClosedLiveEvent :one
-- The event if it is live and not active.
SELECT id FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id AND deleted_at IS NULL AND status <> 'active';

-- name: GetLiveStepAssignee :one
SELECT id FROM discord_bot.event_step_assignees
WHERE event_id = @event_id AND kind = @kind AND user_id = @user_id AND removed_at IS NULL
LIMIT 1;

-- name: CountStepAssignees :one
SELECT count(*)::int FROM discord_bot.event_step_assignees
WHERE event_id = @event_id AND kind = @kind AND removed_at IS NULL;

-- name: InsertStepAssignee :exec
INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by)
VALUES (@event_id, @guild_id, @kind, @user_id, @assigned_by);

-- name: GetEventPickupTime :one
SELECT pickup_time FROM discord_bot.events WHERE id = @id;

-- name: ListWorkflowEvents :many
-- The live events named, in this guild, with the zone their pickup time is in.
SELECT e.id, e.event_date::text AS event_date, e.pickup_time, gc.timezone
FROM discord_bot.events e
JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
WHERE e.guild_id = @guild_id AND e.id = ANY(sqlc.arg(event_ids)::uuid[]) AND e.deleted_at IS NULL
ORDER BY e.id ASC;

-- name: ListWorkflowSteps :many
-- Every step of the events named, in the order the checklist shows them.
SELECT * FROM discord_bot.event_steps
WHERE guild_id = @guild_id AND event_id = ANY(sqlc.arg(event_ids)::uuid[])
ORDER BY event_id ASC, kind ASC;

-- name: ListWorkflowAssignees :many
-- The live assignments of the events named, oldest first.
SELECT * FROM discord_bot.event_step_assignees
WHERE guild_id = @guild_id AND event_id = ANY(sqlc.arg(event_ids)::uuid[]) AND removed_at IS NULL
ORDER BY created_at ASC, id ASC;
