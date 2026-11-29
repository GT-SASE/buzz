-- name: ClaimInteraction :execrows
-- One row for the first caller with this interaction ID; a retry changes nothing.
INSERT INTO discord_bot.interaction_claims (interaction_id)
VALUES ($1)
ON CONFLICT (interaction_id) DO NOTHING;

-- name: ExpireInteractionClaims :execrows
-- bot_app may delete only what the table's row policy allows: a day old.
DELETE FROM discord_bot.interaction_claims
WHERE claimed_at < now() - interval '1 day';
