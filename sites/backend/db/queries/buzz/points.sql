-- name: InsertPointsLedger :exec
-- One signed row for each member in user_ids, in one statement, as recordPoints
-- in audit.ts writes them. event_id and acted_by are NULL when unset; id and at
-- come from the column defaults. The source is held to the table's list by its
-- CHECK.
INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId", "actedByUserId")
SELECT u, sqlc.arg(delta)::int, sqlc.arg(reason)::text, sqlc.arg(source)::text, sqlc.narg(event_id)::text, sqlc.narg(acted_by)::text
FROM unnest(sqlc.arg(user_ids)::text[]) AS u;
