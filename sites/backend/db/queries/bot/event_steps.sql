-- name: ListOpenStepsForUser :many
-- For /mytasks: a member's open Budget Sheet, Engage post and Slides steps, Slides only
-- while it is needed, and their Food pickups from today on, on live active events in one
-- guild. Events from today on come first, soonest first, then the open steps of events
-- already past, most recent first. The cap keeps the events from today on before any that
-- are past.
SELECT a.id AS assignment_id, a.kind, e.id AS event_id, e.name AS event_name, e.event_date,
       e.pickup_time, s.status AS step_status
FROM discord_bot.event_step_assignees a
JOIN discord_bot.events e ON e.id = a.event_id AND e.guild_id = a.guild_id
JOIN discord_bot.event_steps s ON s.event_id = e.id AND s.guild_id = e.guild_id AND s.kind = a.kind
WHERE a.guild_id = $1
  AND a.user_id = $2
  AND a.removed_at IS NULL
  AND e.status = 'active'
  AND e.deleted_at IS NULL
  AND (
    (a.kind = 'food_pickup' AND e.event_date >= @today::date)
    OR (a.kind <> 'food_pickup' AND s.status = 'open' AND s.not_needed_at IS NULL)
  )
ORDER BY (e.event_date < @today::date), abs(e.event_date - @today::date), a.kind, e.id, a.id
LIMIT $3;
