-- name: AuditActors :many
-- Everyone who appears in the audit log, for the actor filter. Port of
-- audit.actors in packages/api/src/routers/audit.ts. No tie-break after the
-- name, as there: two actors who sort the same come back in either order.
SELECT a."actorId" AS id, actor.name, actor.email
FROM buzz_audit_log a
LEFT JOIN buzz_user actor ON actor.id = a."actorId"
GROUP BY a."actorId", actor.name, actor.email
ORDER BY lower(coalesce(actor.name, actor.email, a."actorId"))
LIMIT 200;
