-- name: NotificationPreferences :one
-- A member's switches. No row means everything on, which the caller supplies.
SELECT "eventEmails", "electionEmails"
FROM buzz_notification_preference
WHERE "userId" = $1;

-- name: SaveNotificationPreferences :exec
-- One row per member, replaced on every save.
INSERT INTO buzz_notification_preference ("userId", "eventEmails", "electionEmails", "updatedAt")
VALUES ($1, $2, $3, now())
ON CONFLICT ("userId") DO UPDATE SET
  "eventEmails" = EXCLUDED."eventEmails",
  "electionEmails" = EXCLUDED."electionEmails",
  "updatedAt" = now();
