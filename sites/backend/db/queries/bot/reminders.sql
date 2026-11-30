-- name: ListReminderCandidates :many
-- Open tasks due up to a date, across all guilds, with every condition that can stop a
-- send: the task, its event, its channel and the guild's reminder switch. Pages follow
-- (due_date, id), so a row changed during the read cannot shift a later page.
SELECT t.id, t.event_id, t.guild_id, t.assignee_id, t.description, t.due_date::text AS due_date,
       t.status, t.updated_at, e.name AS event_name, e.thread_id, e.status AS event_status,
       e.thread_status, gc.timezone
FROM discord_bot.tasks t
JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
JOIN discord_bot.guild_config gc ON gc.guild_id = e.guild_id
WHERE t.status = 'open'
  AND t.deleted_at IS NULL
  AND t.due_date <= sqlc.arg(last_due_date)::date
  AND e.status = 'active'
  AND e.deleted_at IS NULL
  AND mc.status = 'active'
  AND gc.reminders_enabled
  AND (t.due_date > sqlc.arg(after_date)::date OR (t.due_date = sqlc.arg(after_date)::date AND t.id > @after_id))
ORDER BY t.due_date, t.id
LIMIT @page_size;

-- name: ListReminderLogs :many
-- The whole log of each task, whatever the due date: the planner decides what has gone out.
SELECT task_id, kind, due_date::text AS due_date, state, claimed_at
FROM discord_bot.reminder_log
WHERE task_id = ANY(sqlc.arg(task_ids)::uuid[]);

-- name: ListStaleClaims :many
-- Claims left unfinished since before the cutoff, oldest first.
SELECT task_id, kind, due_date::text AS due_date, claim_token, attempts, refused_attempts, claimed_at
FROM discord_bot.reminder_log
WHERE state = 'claimed' AND claimed_at < sqlc.arg(claimed_before)::timestamptz
ORDER BY claimed_at, task_id, kind, due_date
LIMIT @row_limit;

-- name: TaskChangedSinceRead :one
-- Whether the task, due that day and open, no longer has the assignee and version a
-- caller read: what it rendered is out of date.
SELECT EXISTS (
  SELECT 1 FROM discord_bot.tasks
  WHERE id = @task_id AND due_date = sqlc.arg(due_date)::date AND status = 'open' AND deleted_at IS NULL
    AND (assignee_id <> @assignee_id OR updated_at <> sqlc.arg(updated_at)::timestamptz)
) AS changed;

-- name: ClaimReminder :one
-- The claim is inserted only for a task a reminder may be claimed for: open and live, due
-- that day, on a live active event, in a managed active channel, in a guild with reminders
-- on. A row already there, whoever holds it, is left as it is: no row comes back.
INSERT INTO discord_bot.reminder_log (task_id, kind, due_date, state, claim_token, attempts, claimed_at, sent_at, message_id, refused_attempts)
SELECT t.id, sqlc.arg(kind)::discord_bot.reminder_kind, t.due_date, 'claimed', gen_random_uuid(), 1, now(), NULL, NULL, 0
FROM discord_bot.tasks t
JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
JOIN discord_bot.guild_config gc ON gc.guild_id = t.guild_id
WHERE t.id = @task_id AND t.due_date = sqlc.arg(due_date)::date AND t.status = 'open' AND t.deleted_at IS NULL
  AND e.status = 'active' AND e.deleted_at IS NULL AND mc.status = 'active' AND gc.reminders_enabled
ON CONFLICT (task_id, kind, due_date) DO NOTHING
RETURNING claim_token;

-- name: ReclaimReminder :one
-- Takes over a stale claim given its last token, if the task may still be reminded.
UPDATE discord_bot.reminder_log l
SET claim_token = gen_random_uuid(), claimed_at = now(), attempts = l.attempts + 1
WHERE l.task_id = @task_id AND l.kind = @kind AND l.due_date = sqlc.arg(due_date)::date
  AND l.state = 'claimed' AND l.claim_token = @claim_token
  AND l.claimed_at < now() - make_interval(secs => sqlc.arg(stale_seconds)::int)
  AND EXISTS (
    SELECT 1
    FROM discord_bot.tasks t
    JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
    JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
    JOIN discord_bot.guild_config gc ON gc.guild_id = t.guild_id
    WHERE t.id = l.task_id AND t.due_date = sqlc.arg(due_date)::date AND t.status = 'open' AND t.deleted_at IS NULL
      AND e.status = 'active' AND e.deleted_at IS NULL AND mc.status = 'active' AND gc.reminders_enabled
  )
RETURNING claim_token;

-- name: CloseStaleClaim :execrows
-- Closes a stale claim as skipped if its task is finished, deleted or moved to another
-- date, or its event is closed or deleted, its forum is no longer managed or its post is
-- gone. Decided and written in one statement, so a task reopened in between does not have
-- its claim closed anyway.
UPDATE discord_bot.reminder_log l
SET state = 'skipped'
WHERE l.task_id = @task_id AND l.kind = @kind AND l.due_date = sqlc.arg(due_date)::date
  AND l.state = 'claimed' AND l.claim_token = @claim_token
  AND NOT EXISTS (
    SELECT 1
    FROM discord_bot.tasks t
    JOIN discord_bot.events e ON e.id = t.event_id AND e.guild_id = t.guild_id
    JOIN discord_bot.managed_channels mc ON mc.guild_id = e.guild_id AND mc.channel_id = e.channel_id
    WHERE t.id = @task_id AND t.status = 'open' AND t.deleted_at IS NULL AND t.due_date = sqlc.arg(due_date)::date
      AND e.status = 'active' AND e.deleted_at IS NULL AND e.thread_status <> 'missing'
      AND mc.status = 'active'
  );

-- name: MarkReminderSent :execrows
-- No row changed means the token no longer holds the claim.
UPDATE discord_bot.reminder_log
SET state = 'sent', sent_at = now(), message_id = @message_id
WHERE task_id = @task_id AND kind = @kind AND due_date = sqlc.arg(due_date)::date
  AND state = 'claimed' AND claim_token = @claim_token;

-- name: MarkReminderSkipped :execrows
UPDATE discord_bot.reminder_log
SET state = 'skipped'
WHERE task_id = @task_id AND kind = @kind AND due_date = sqlc.arg(due_date)::date
  AND state = 'claimed' AND claim_token = @claim_token;

-- name: RecordReminderRefused :execrows
-- Records that this claim's send is known not to have reached anyone, so it does not count
-- as a message someone may have been notified by. No row changed means the token no longer
-- holds the claim, or this attempt has been recorded already.
UPDATE discord_bot.reminder_log
SET refused_attempts = refused_attempts + 1
WHERE task_id = @task_id AND kind = @kind AND due_date = sqlc.arg(due_date)::date
  AND state = 'claimed' AND claim_token = @claim_token
  AND refused_attempts < attempts;

-- name: GetEventChannel :one
-- The forum a live event of this guild is in.
SELECT channel_id
FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id AND deleted_at IS NULL;
