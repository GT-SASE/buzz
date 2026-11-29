-- Who switched an optional email off: packages/api/src/notify.ts optedOutOf. A
-- row exists only for a member who saved a choice, so the set is small and is
-- read whole rather than joined against a recipient list.

-- name: EventEmailOptOuts :many
SELECT "userId" FROM buzz_notification_preference WHERE "eventEmails" = false;

-- name: ElectionEmailOptOuts :many
SELECT "userId" FROM buzz_notification_preference WHERE "electionEmails" = false;
