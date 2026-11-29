-- name: InsertAuditLog :exec
-- One row of the audit log. id and at come from the column defaults.
INSERT INTO buzz_audit_log ("actorId", action, "targetType", "targetId", "targetLabel", before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: InsertPointsLedger :exec
-- One signed row of the points ledger, which is append-only: a grant that is
-- taken back is a row of its own. id and at come from the column defaults.
INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId", "actedByUserId")
VALUES ($1, $2, $3, $4, $5, $6);
