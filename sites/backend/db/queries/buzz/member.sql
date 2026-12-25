-- The member router (packages/api/src/routers/member.ts). "Live" check-ins are
-- the ones on an event that is not archived: an archived event counts for
-- nothing, read-time only, so restoring it brings its check-ins back.

-- name: Roster :many
-- One page of the roster. Everyone who has signed in appears, attendance or
-- not: the check-ins are left-joined and counted by their own key, never
-- count(*), so a member with none has 0 events and 0 points.
--
-- Of the three CASE terms only the requested sort's is not constant, so the
-- others add nothing. NULLS LAST puts a member who never came after everyone
-- who did, whichever way the sort runs, and the email makes the order total so
-- that paging cannot repeat or drop a member.
SELECT u.id, u.name, u.email, u.role,
       coalesce(sum(live."pointsEarned"), 0)::int AS total_points,
       count(live."userId")::int AS total_events,
       max(live."checkedInAt") AS last_check_in_at
FROM buzz_user u
LEFT JOIN (
  SELECT ci."userId", ci."pointsEarned", ci."checkedInAt"
  FROM buzz_event_check_in ci
  JOIN buzz_event e ON e.id = ci."eventId"
  WHERE e."archivedAt" IS NULL
) live ON live."userId" = u.id
WHERE u.email NOT LIKE '%@removed.invalid'
  AND (sqlc.narg(pattern)::text IS NULL
    OR u.name ILIKE sqlc.narg(pattern)::text
    OR u.email ILIKE sqlc.narg(pattern)::text)
GROUP BY u.id
ORDER BY
  CASE WHEN sqlc.arg(sort)::text = 'points' THEN sum(live."pointsEarned") END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'recent' THEN max(live."checkedInAt") END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'name' THEN u.name END ASC NULLS LAST,
  u.email ASC
LIMIT sqlc.arg(row_limit)::int
OFFSET sqlc.arg(row_offset)::int;

-- name: RosterCount :one
-- The members a search matches, counted once each: the total of the roster, not
-- of its joined rows.
SELECT count(*)::int
FROM buzz_user u
WHERE u.email NOT LIKE '%@removed.invalid'
  AND (sqlc.narg(pattern)::text IS NULL
    OR u.name ILIKE sqlc.narg(pattern)::text
    OR u.email ILIKE sqlc.narg(pattern)::text);

-- name: OfficerCount :one
-- Super admins hold officer access, so the roster counts them as officers.
SELECT count(*)::int FROM buzz_user WHERE role IN ('ADMIN', 'SUPER_ADMIN');

-- name: AttendedMembers :many
-- One row per member who has attended anything live. Members with no attendance
-- are the difference against the roster count.
SELECT sum(live."pointsEarned") AS points,
       min(live."checkedInAt") AS first_check_in_at,
       max(live."checkedInAt") AS last_check_in_at
FROM buzz_user u
JOIN (
  SELECT ci."userId", ci."pointsEarned", ci."checkedInAt"
  FROM buzz_event_check_in ci
  JOIN buzz_event e ON e.id = ci."eventId"
  WHERE e."archivedAt" IS NULL
) live ON live."userId" = u.id
WHERE u.email NOT LIKE '%@removed.invalid'
GROUP BY u.id;

-- name: MemberCard :one
SELECT id, name, email, role, image FROM buzz_user WHERE id = $1 AND email NOT LIKE '%@removed.invalid';

-- name: MemberTotals :one
-- A member's live check-ins in total. "Member since" is the earliest of them:
-- the user has no createdAt, so it is the first event they turned up to.
SELECT count(ci.id)::int AS total_events,
       coalesce(sum(ci."pointsEarned"), 0)::int AS total_points,
       min(ci."checkedInAt") AS member_since
FROM buzz_event_check_in ci
JOIN buzz_event e ON e.id = ci."eventId"
WHERE ci."userId" = $1 AND e."archivedAt" IS NULL;

-- name: MemberHistory :many
-- Newest first, 200 at most.
SELECT e.id AS event_id, e.title, e."startsAt", e.location,
       ci."pointsEarned", ci.method, ci."checkedInAt"
FROM buzz_event_check_in ci
JOIN buzz_event e ON e.id = ci."eventId"
WHERE ci."userId" = $1 AND e."archivedAt" IS NULL
ORDER BY ci."checkedInAt" DESC
LIMIT 200;

-- name: UserRole :one
SELECT role, email FROM buzz_user WHERE id = $1;

-- name: DeleteSessionsOf :execrows
-- Every session of one account. The next call that carries one of the tokens
-- finds no row and is anonymous.
DELETE FROM buzz_session WHERE "userId" = $1;

-- name: LockUsersForRoleChange :many
-- The caller's row and the target's, locked in id order. The target is locked
-- so the logged "before" is the role this change replaces, not one a concurrent
-- change has already moved. The caller is locked so that their role cannot
-- change between the access check and the write: two super admins demoting each
-- other queue up in the same order, and the second finds itself demoted when its
-- turn comes. The lock is taken in the order of the sort, which every writer of
-- a role shares; a row that no longer exists is absent from the answer.
SELECT id, role, email FROM buzz_user
WHERE id = ANY(sqlc.arg(ids)::text[])
ORDER BY id
FOR UPDATE;

-- name: SetUserRole :one
UPDATE buzz_user SET role = $2 WHERE id = $1 RETURNING id, role;

-- name: Leaderboard :many
-- The standings of the events that started in [from_at, to_at), or of all of
-- them when both are NULL, ranked from the points ledger: the check-in rows net
-- of removals, on events that are not archived. A check-in belongs to the period
-- its event started in, not the moment it was recorded or taken back, so a
-- removal logged next semester still nets against the grant it undoes. A member
-- whose every check-in was removed is off the board.
--
-- rank is the competition rank (1, 1, 1, 4). position is the place in the
-- stable listing order (points, earlier first row, id), which the limit cuts
-- at. Only the first top_n positions and the viewer's own row leave the
-- database. hide_name is whether the member chose to hide their name; one who
-- never saved a choice is shown.
WITH totals AS (
  SELECT l."userId" AS user_id,
         sum(l.delta) AS total_points,
         sum(CASE WHEN l.source = 'check_in_removed' THEN -1 ELSE 1 END) AS total_events,
         min(l.at) AS first_at
  FROM buzz_points_ledger l
  JOIN buzz_event e ON e.id = l."eventId"
  WHERE l.source IN ('check_in', 'manual_check_in', 'check_in_removed')
    AND e."archivedAt" IS NULL
    AND (sqlc.narg(from_at)::timestamptz IS NULL OR e."startsAt" >= sqlc.narg(from_at)::timestamptz)
    AND (sqlc.narg(to_at)::timestamptz IS NULL OR e."startsAt" < sqlc.narg(to_at)::timestamptz)
  GROUP BY l."userId"
  HAVING sum(CASE WHEN l.source = 'check_in_removed' THEN -1 ELSE 1 END) > 0
), ranked AS (
  SELECT t.user_id, t.total_points, t.total_events,
         rank() OVER (ORDER BY t.total_points DESC) AS rank,
         row_number() OVER (ORDER BY t.total_points DESC, t.first_at ASC, t.user_id ASC) AS position
  FROM totals t
  WHERE t.user_id NOT IN (SELECT id FROM buzz_user WHERE email LIKE '%@removed.invalid')
)
SELECT r.user_id, r.rank::int AS rank, r.position::int AS position, u.name,
       r.total_points::int AS total_points, r.total_events::int AS total_events,
       coalesce(p."hideName", false) AS hide_name
FROM ranked r
JOIN buzz_user u ON u.id = r.user_id
LEFT JOIN buzz_leaderboard_preference p ON p."userId" = r.user_id
WHERE r.position <= sqlc.arg(top_n)::int OR r.user_id = sqlc.arg(viewer)::text
ORDER BY r.position ASC
LIMIT sqlc.arg(row_limit)::int;

-- name: ProfileYear :one
SELECT "graduationYear" FROM buzz_member_profile WHERE "userId" = $1;

-- name: GraduationYears :many
SELECT "userId", "graduationYear" FROM buzz_member_profile
WHERE "userId" = ANY(sqlc.arg(user_ids)::text[]);

-- name: LockProfileYear :one
-- Locked so the logged "before" is the year this edit replaces.
SELECT "graduationYear" FROM buzz_member_profile WHERE "userId" = $1 FOR UPDATE;

-- name: SaveGraduationYear :exec
-- NULL clears the year and keeps the row.
INSERT INTO buzz_member_profile ("userId", "graduationYear", "updatedAt")
VALUES ($1, $2, now())
ON CONFLICT ("userId") DO UPDATE SET
  "graduationYear" = EXCLUDED."graduationYear",
  "updatedAt" = now();

-- name: HideName :one
SELECT "hideName" FROM buzz_leaderboard_preference WHERE "userId" = $1;

-- name: SaveHideName :exec
INSERT INTO buzz_leaderboard_preference ("userId", "hideName", "updatedAt")
VALUES ($1, $2, now())
ON CONFLICT ("userId") DO UPDATE SET
  "hideName" = EXCLUDED."hideName",
  "updatedAt" = now();

-- name: HandoverPeople :many
-- Everyone with officer access, and the listed members without it (the winners
-- of this school year's published elections): super admins, officers, then the
-- rest.
SELECT u.id, u.name, u.email, u.role, p."graduationYear", latest."checkedInAt" AS last_check_in_at
FROM buzz_user u
LEFT JOIN buzz_member_profile p ON p."userId" = u.id
LEFT JOIN buzz_event_check_in latest ON latest.id = (
  SELECT ci.id
  FROM buzz_event_check_in ci
  JOIN buzz_event e ON e.id = ci."eventId"
  WHERE ci."userId" = u.id AND e."archivedAt" IS NULL
  ORDER BY ci."checkedInAt" DESC
  LIMIT 1
)
WHERE u.role IN ('ADMIN', 'SUPER_ADMIN') OR u.id = ANY(@winner_ids::text[])
ORDER BY CASE u.role WHEN 'SUPER_ADMIN' THEN 0 WHEN 'ADMIN' THEN 1 ELSE 2 END, u.name, u.email;
