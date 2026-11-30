-- name: ListRecentEventsInChannel :many
-- This channel's live events that have a post, open or closed, last changed first. For
-- redrawing posts when a forum is added back.
SELECT *
FROM discord_bot.events
WHERE guild_id = $1 AND channel_id = $2 AND thread_status = 'active' AND deleted_at IS NULL
ORDER BY updated_at DESC, id
LIMIT $3;
