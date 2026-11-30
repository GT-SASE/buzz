-- name: ListEventReminderEvents :many
-- Every live active event dated from_date or later, or whose Engage picture ping may still
-- be due after the event, across all guilds, whose channel is active and whose guild has
-- reminders on. Soonest first.
SELECT e.id, e.guild_id, e.name, e.event_date::text AS event_date, e.thread_id, e.thread_status,
       e.created_by, e.pickup_time, gc.timezone,
       gc.officer_role_id AS events_director_role_id, gc.marketing_role_id, gc.events_committee_role_id
FROM discord_bot.events e
JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
WHERE e.status = 'active'
  AND e.deleted_at IS NULL
  AND (
    e.event_date >= sqlc.arg(from_date)::date
    OR EXISTS (
      SELECT 1 FROM discord_bot.event_steps post
      WHERE post.event_id = e.id AND post.kind = 'engage_post' AND post.status = 'done'
        AND post.completed_at >= (sqlc.arg(from_date)::date - 9)::timestamptz
        AND NOT EXISTS (
          SELECT 1 FROM discord_bot.event_steps picture
          WHERE picture.event_id = e.id AND picture.kind = 'engage_picture' AND picture.status = 'done'
        )
    )
  )
  AND mc.status = 'active'
  AND gc.reminders_enabled
ORDER BY e.event_date, e.id
LIMIT @row_limit;

-- name: ListEventReminderSteps :many
SELECT event_id, kind, status, completed_at, (not_needed_at IS NOT NULL)::boolean AS not_needed
FROM discord_bot.event_steps
WHERE event_id = ANY(sqlc.arg(event_ids)::uuid[]);

-- name: ListEventReminderAssignees :many
SELECT event_id, kind, user_id
FROM discord_bot.event_step_assignees
WHERE event_id = ANY(sqlc.arg(event_ids)::uuid[]) AND removed_at IS NULL
ORDER BY created_at, id;

-- name: ListEventReminderLogs :many
SELECT event_id, kind, reminder_date::text AS reminder_date, state, claimed_at
FROM discord_bot.event_reminder_log
WHERE event_id = ANY(sqlc.arg(event_ids)::uuid[]) AND reminder_date >= sqlc.arg(from_date)::date;

-- name: ListStaleEventReminderClaims :many
-- Event reminder claims left unfinished since before the cutoff, oldest first.
SELECT event_id, kind, reminder_date::text AS reminder_date, claim_token, attempts, claimed_at
FROM discord_bot.event_reminder_log
WHERE state = 'claimed' AND claimed_at < sqlc.arg(claimed_before)::timestamptz
ORDER BY claimed_at, event_id, kind, reminder_date
LIMIT @row_limit;

-- name: ClaimEventReminder :one
-- One statement: the row is inserted only for an event the reminder is allowed for, and a
-- row already there, whoever holds it, is left as it is. The event is live and active, its
-- channel is managed and active, the guild's reminders are on, the date suits the kind (any
-- date up to the event, except Engage picture late, which may follow it), the date is today
-- or yesterday in the guild's zone, and a pickup reminder needs Food pickup done.
INSERT INTO discord_bot.event_reminder_log (event_id, kind, reminder_date, state, claim_token, attempts, claimed_at, sent_at, message_id)
SELECT e.id, sqlc.arg(kind)::discord_bot.event_reminder_kind, sqlc.arg(reminder_date)::date, 'claimed', gen_random_uuid(), 1, now(), NULL, NULL
FROM discord_bot.events e
JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
WHERE e.id = @event_id AND e.status = 'active' AND e.deleted_at IS NULL
  AND mc.status = 'active' AND gc.reminders_enabled
  AND (sqlc.arg(kind)::discord_bot.event_reminder_kind = 'engage_picture_late' OR sqlc.arg(reminder_date)::date <= e.event_date)
  AND sqlc.arg(reminder_date)::date >= (now() AT TIME ZONE gc.timezone)::date - 1
  AND sqlc.arg(reminder_date)::date <= (now() AT TIME ZONE gc.timezone)::date
  AND (
    sqlc.arg(kind)::discord_bot.event_reminder_kind NOT IN ('pickup_before', 'pickup_day')
    OR EXISTS (
      SELECT 1 FROM discord_bot.event_steps s
      WHERE s.event_id = e.id AND s.kind = 'food_pickup' AND s.status = 'done'
    )
  )
ON CONFLICT (event_id, kind, reminder_date) DO NOTHING
RETURNING claim_token;

-- name: ReclaimEventReminder :one
-- Takes over a stale claim given its last token. No row comes back if that is not possible.
UPDATE discord_bot.event_reminder_log l
SET claim_token = gen_random_uuid(), claimed_at = now(), attempts = l.attempts + 1
WHERE l.event_id = @event_id AND l.kind = @kind AND l.reminder_date = sqlc.arg(reminder_date)::date
  AND l.state = 'claimed' AND l.claim_token = @claim_token
  AND l.claimed_at < now() - make_interval(secs => sqlc.arg(stale_seconds)::int)
  AND EXISTS (
    SELECT 1
    FROM discord_bot.events e
    JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
    JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
    WHERE e.id = l.event_id AND e.status = 'active' AND e.deleted_at IS NULL
      AND mc.status = 'active' AND gc.reminders_enabled
      AND (l.kind = 'engage_picture_late' OR l.reminder_date <= e.event_date)
      AND l.reminder_date >= (now() AT TIME ZONE gc.timezone)::date - 1
      AND l.reminder_date <= (now() AT TIME ZONE gc.timezone)::date
      AND (
        l.kind NOT IN ('pickup_before', 'pickup_day')
        OR EXISTS (
          SELECT 1 FROM discord_bot.event_steps s
          WHERE s.event_id = e.id AND s.kind = 'food_pickup' AND s.status = 'done'
        )
      )
  )
RETURNING claim_token;

-- name: MarkEventReminderSent :execrows
-- No row changed means the token no longer holds the claim.
UPDATE discord_bot.event_reminder_log
SET state = 'sent', sent_at = now(), message_id = @message_id
WHERE event_id = @event_id AND kind = @kind AND reminder_date = sqlc.arg(reminder_date)::date
  AND state = 'claimed' AND claim_token = @claim_token;

-- name: MarkEventReminderSkipped :execrows
-- For a claimed reminder deliberately not sent.
UPDATE discord_bot.event_reminder_log
SET state = 'skipped'
WHERE event_id = @event_id AND kind = @kind AND reminder_date = sqlc.arg(reminder_date)::date
  AND state = 'claimed' AND claim_token = @claim_token;

-- name: CloseStaleEventClaim :execrows
-- Closes a stale event reminder claim that no plan named, once its event is read again and
-- shows it can never go out: the event is gone, deleted or closed, its post is gone, or it
-- was dated before before_date, a day already past in every guild. A kind that may go out
-- after its event, Engage picture late, is judged by its own day instead. Anything else is
-- left as it is: a guild with reminders off, whatever its events, and a live event the
-- candidate read left out, which may be added back. Decided and written in one statement.
UPDATE discord_bot.event_reminder_log l
SET state = 'skipped'
WHERE l.event_id = @event_id AND l.kind = @kind AND l.reminder_date = sqlc.arg(reminder_date)::date
  AND l.state = 'claimed' AND l.claim_token = @claim_token
  AND NOT EXISTS (
    SELECT 1
    FROM discord_bot.events e
    JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
    WHERE e.id = @event_id AND NOT gc.reminders_enabled
  )
  AND NOT EXISTS (
    SELECT 1
    FROM discord_bot.events e
    WHERE e.id = @event_id AND e.status = 'active' AND e.deleted_at IS NULL AND e.thread_status <> 'missing'
      AND (
        e.event_date >= sqlc.arg(before_date)::date
        OR (
          sqlc.arg(reminder_date)::date >= sqlc.arg(before_date)::date
          AND (sqlc.arg(kind)::discord_bot.event_reminder_kind = 'engage_picture_late' OR sqlc.arg(reminder_date)::date <= e.event_date)
        )
      )
  );
