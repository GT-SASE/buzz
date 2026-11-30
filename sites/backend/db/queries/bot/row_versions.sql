-- name: InsertRowVersions :exec
-- The old rows of one update, kept as history. versions is a JSON array of
-- {row_id, old_row}; the xid column fills itself from the transaction.
INSERT INTO discord_bot.row_versions (source_table, operation, row_id, old_row)
SELECT @source_table::text, 'UPDATE', v.row_id, v.old_row
FROM jsonb_to_recordset(@versions::jsonb) AS v(row_id text, old_row jsonb);

-- name: GetEventForShare :one
-- The event a task sits under, locked FOR SHARE for the rest of the transaction.
SELECT status, deleted_at
FROM discord_bot.events
WHERE id = @id AND guild_id = @guild_id
FOR SHARE;
