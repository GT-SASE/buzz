-- name: GetTask :one
-- A live task in this guild. An ID from another guild reads as an unknown ID.
SELECT * FROM discord_bot.tasks
WHERE id = @id AND guild_id = @guild_id AND deleted_at IS NULL;

-- name: AddTask :one
INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
VALUES (@event_id, @guild_id, @assignee_id, @description, @due_date, @created_by)
RETURNING *;

-- name: LockTaskForEdit :one
-- The task at the version the caller read, if it is still open and live, locked
-- until the transaction ends. Who it is for is what a change of person is counted
-- against.
SELECT assignee_id FROM discord_bot.tasks
WHERE id = @id AND guild_id = @guild_id AND updated_at = @updated_at
  AND status = 'open' AND deleted_at IS NULL
FOR UPDATE;

-- name: InsertTaskReassignment :exec
INSERT INTO discord_bot.task_reassignments (guild_id, actor_id, task_id)
VALUES (@guild_id, @actor_id, @task_id);

-- name: CountEventTasks :one
-- The live tasks an event holds.
SELECT count(*)::int FROM discord_bot.tasks
WHERE event_id = @event_id AND deleted_at IS NULL;

-- name: CountActorActionsToday :one
-- What an officer has made in the last day: tasks, and changes of person.
SELECT (
  (SELECT count(*) FROM discord_bot.tasks t
   WHERE t.guild_id = @guild_id AND t.created_by = @actor_id
     AND t.created_at > now() - interval '24 hours')
  +
  (SELECT count(*) FROM discord_bot.task_reassignments r
   WHERE r.guild_id = @guild_id AND r.actor_id = @actor_id
     AND r.created_at > now() - interval '24 hours')
)::int AS actions;

-- name: TransactionIsolation :one
SELECT current_setting('transaction_isolation');
