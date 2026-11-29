-- name: GetGuildConfig :one
SELECT * FROM discord_bot.guild_config WHERE guild_id = $1;

-- name: LockGuildConfig :one
-- The first lock of a config save. Everything else of the save is taken after it.
SELECT * FROM discord_bot.guild_config WHERE guild_id = $1 FOR UPDATE;

-- name: InsertGuildConfig :one
-- A concurrent first setup returns no row, which the caller reports as a stale version.
INSERT INTO discord_bot.guild_config (guild_id, officer_role_id, admin_role_id, eboard_role_id,
                                      events_committee_role_id, treasury_role_id, marketing_role_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (guild_id) DO NOTHING
RETURNING version;

-- name: InsertConfigAudit :exec
INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, old_values, new_values, version_after)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListRecentConfigChanges :many
SELECT *
FROM discord_bot.config_audit
WHERE guild_id = $1
ORDER BY id DESC
LIMIT $2;

-- name: InsertSetupDraft :execrows
-- A draft already there is changed with its history; two first drafts at once leave one row.
INSERT INTO discord_bot.setup_drafts (guild_id, actor_id, officer_role_id, admin_role_id, eboard_role_id,
                                      events_committee_role_id, treasury_role_id, marketing_role_id, fingerprint)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (guild_id) DO NOTHING;

-- name: GetSetupDraft :one
SELECT guild_id, actor_id, officer_role_id, admin_role_id, eboard_role_id, events_committee_role_id,
       treasury_role_id, marketing_role_id, fingerprint, created_at
FROM discord_bot.setup_drafts
WHERE guild_id = $1 AND actor_id = $2 AND fingerprint = $3 AND created_at > $4;
