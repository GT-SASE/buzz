-- name: GetManagedChannel :one
SELECT * FROM discord_bot.managed_channels WHERE guild_id = $1 AND channel_id = $2;

-- name: ListManagedChannels :many
SELECT * FROM discord_bot.managed_channels
WHERE guild_id = $1
ORDER BY channel_id
LIMIT $2;

-- name: ListActiveManagedChannels :many
-- Every active channel of every guild, for the health check.
SELECT * FROM discord_bot.managed_channels
WHERE status = 'active'
ORDER BY guild_id, channel_id
LIMIT $1;

-- name: ListActiveChannelIDs :many
SELECT channel_id
FROM discord_bot.managed_channels
WHERE guild_id = $1 AND status = 'active'
ORDER BY channel_id;

-- name: InsertManagedChannels :exec
-- New channels are inserted; one already there is made active again by the caller, with history.
INSERT INTO discord_bot.managed_channels (guild_id, channel_id)
SELECT @guild_id::text, unnest(@channel_ids::text[])
ON CONFLICT DO NOTHING;
