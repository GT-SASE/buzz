-- name: AbandonStaleJobRuns :exec
-- A run that stopped beating, or whose clock is ahead of the server's, is abandoned.
UPDATE discord_bot.job_runs
SET status = 'failed', finished_at = now(), error = 'abandoned'
WHERE job_name = @job_name
  AND status = 'running'
  AND (heartbeat_at < now() - make_interval(secs => @stale_after_seconds::int)
       OR heartbeat_at > clock_timestamp());

-- name: JobSucceededSince :one
SELECT id
FROM discord_bot.job_runs
WHERE job_name = @job_name
  AND status = 'succeeded'
  AND started_at >= @slot_start
  AND started_at <= clock_timestamp()
LIMIT 1;

-- name: InsertJobRun :one
-- No row means another run of the job is open.
INSERT INTO discord_bot.job_runs (job_name)
VALUES ($1)
ON CONFLICT (job_name) WHERE status = 'running' DO NOTHING
RETURNING id;

-- name: GetJobRunName :one
SELECT job_name FROM discord_bot.job_runs WHERE id = $1;

-- name: FinishJobRun :one
-- Only a run that is still open: a second finish changes nothing and finds no row.
UPDATE discord_bot.job_runs
SET status = @status::discord_bot.job_run_status,
    finished_at = least(@finished_at::timestamptz, now()),
    results = @results::jsonb,
    error = sqlc.narg(error)
WHERE id = @id AND status = 'running'
RETURNING id, job_name, status, started_at, heartbeat_at, finished_at, results, error;

-- name: GetLatestJobRun :one
SELECT id, job_name, status, started_at, heartbeat_at, finished_at, results, error
FROM discord_bot.job_runs
WHERE job_name = $1
ORDER BY started_at DESC
LIMIT 1;

-- name: GetLatestSucceededJobRun :one
SELECT id, job_name, status, started_at, heartbeat_at, finished_at, results, error
FROM discord_bot.job_runs
WHERE job_name = $1 AND status = 'succeeded'
ORDER BY started_at DESC
LIMIT 1;

-- name: InsertFinishedJobRun :exec
-- A run recorded after the fact, already succeeded.
INSERT INTO discord_bot.job_runs (job_name, status, finished_at, results)
VALUES ($1, 'succeeded', now(), $2);

-- name: LockJob :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));
