-- name: InsertAuditLog :exec
-- One row of the audit log. id and at come from the column defaults.
INSERT INTO buzz_audit_log ("actorId", action, "targetType", "targetId", "targetLabel", before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7);
