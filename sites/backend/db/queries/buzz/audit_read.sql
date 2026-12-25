-- name: AuditActors :many
-- Everyone who appears in the audit log, for the actor filter. Port of
-- audit.actors in packages/api/src/routers/audit.ts. No tie-break after the
-- name, as there: two actors who sort the same come back in either order.
-- Each actor is found by hopping from the last one along buzz_audit_log_actor_at_idx,
-- so the cost is the number of actors, not of audit rows (a GROUP BY read the whole log).
WITH RECURSIVE actors(id) AS (
  (SELECT "actorId" FROM buzz_audit_log ORDER BY "actorId" LIMIT 1)
  UNION ALL
  SELECT (SELECT "actorId" FROM buzz_audit_log WHERE "actorId" > actors.id ORDER BY "actorId" LIMIT 1)
  FROM actors
  WHERE actors.id IS NOT NULL
)
SELECT a.id::text AS id, actor.name, actor.email
FROM actors a
LEFT JOIN buzz_user actor ON actor.id = a.id
-- A removed account is not offered: its rows still name it 'Former member'.
WHERE a.id IS NOT NULL AND coalesce(actor.email, '') NOT LIKE '%@removed.invalid'
ORDER BY lower(coalesce(actor.name, actor.email, a.id))
LIMIT 200;
