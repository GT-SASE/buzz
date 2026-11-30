-- name: TakeToken :one
-- One hit in a fixed window: the count after it. Port of the upsert in
-- packages/api/src/rate-limit.ts.
INSERT INTO buzz_rate_limit (key, "windowStart", count)
VALUES ($1, $2, 1)
ON CONFLICT (key, "windowStart") DO UPDATE SET count = buzz_rate_limit.count + 1
RETURNING count;

-- name: PruneRateLimits :exec
DELETE FROM buzz_rate_limit WHERE "windowStart" < $1;
