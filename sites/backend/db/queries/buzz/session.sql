-- name: SessionUser :one
-- The user behind an Auth.js session token while the session lives: one
-- primary-key read per call. A demotion, or revokeSessions deleting the rows,
-- therefore takes effect on the very next call.
SELECT u.id, u.email, u.name, u.role
FROM buzz_session s
JOIN buzz_user u ON u.id = s."userId"
WHERE s."sessionToken" = $1 AND s.expires > now() AND u.email NOT LIKE '%@removed.invalid';
