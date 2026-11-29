-- The member side of packages/api/src/routers/mentorship.ts. A signup is one
-- row per member per school year; a seat is one row per member per semester.
-- Drizzle's $onUpdate fills a signup's updatedAt on an insert as well as an
-- update, and the column has no SQL default, so every write here sets it.

-- name: MentorshipMine :one
-- This school year's signup and, in the same read, this semester's seat. The
-- primary key (userId, semester) leaves at most one seat to join.
SELECT
  e."userId", e.year, e.role, e.status, e.note, e.points, e."enrolledAt", e."createdAt", e."updatedAt",
  k."groupId"
FROM buzz_mentorship_enrollment e
LEFT JOIN buzz_kin_membership k ON k."userId" = e."userId" AND k.semester = sqlc.arg(semester)::text
WHERE e."userId" = sqlc.arg(user_id)::text AND e.year = sqlc.arg(year)::text;

-- name: HasSignup :one
SELECT EXISTS (
  SELECT 1 FROM buzz_mentorship_enrollment
  WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
);

-- name: HasSeat :one
SELECT EXISTS (
  SELECT 1 FROM buzz_kin_membership
  WHERE "userId" = sqlc.arg(user_id)::text AND semester = sqlc.arg(semester)::text
);

-- name: SaveSignup :one
-- One statement, so a double click (two requests, neither seeing the other's
-- row) converges on one row instead of one hitting the primary key. An
-- enrolled member stays enrolled.
INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, note, "updatedAt")
VALUES (sqlc.arg(user_id)::text, sqlc.arg(year)::text, sqlc.arg(role)::text, 'interested', sqlc.narg(note)::text, now())
ON CONFLICT ("userId", year) DO UPDATE SET
  role = EXCLUDED.role,
  status = CASE WHEN buzz_mentorship_enrollment.status = 'enrolled' THEN 'enrolled' ELSE 'interested' END,
  note = EXCLUDED.note,
  "updatedAt" = now()
RETURNING *;

-- name: WithdrawSignup :one
UPDATE buzz_mentorship_enrollment
SET status = 'withdrawn', "enrolledAt" = NULL, "updatedAt" = now()
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
RETURNING *;

-- name: KinGroupsOf :many
SELECT id, semester, name, description, capacity, "isOpen"
FROM buzz_kin_group
WHERE semester = $1
ORDER BY name ASC;

-- name: KinSeatsOf :many
-- Every seat of a semester, with the seated member's signup for the school
-- year it falls in. A seat with no signup for that year is left out.
SELECT k."groupId", k.points, e.role, u.name
FROM buzz_kin_membership k
JOIN buzz_user u ON u.id = k."userId"
JOIN buzz_mentorship_enrollment e ON e."userId" = k."userId" AND e.year = sqlc.arg(year)::text
WHERE k.semester = sqlc.arg(semester)::text;

-- name: MyKinGroup :one
SELECT g.id, g.name, g.description
FROM buzz_kin_membership k
JOIN buzz_kin_group g ON g.id = k."groupId"
WHERE k."userId" = sqlc.arg(user_id)::text AND k.semester = sqlc.arg(semester)::text;

-- name: MyKinGroupMembers :many
-- Everyone seated in the group the caller sits in this semester. Mentors
-- first, then by name.
SELECT k."userId", e.role, k.points, u.name, u.email
FROM buzz_kin_membership k
JOIN buzz_kin_group g ON g.id = k."groupId"
JOIN buzz_user u ON u.id = k."userId"
JOIN buzz_mentorship_enrollment e ON e."userId" = k."userId" AND e.year = g.year
WHERE k."groupId" IN (
  SELECT m."groupId" FROM buzz_kin_membership m
  WHERE m."userId" = sqlc.arg(user_id)::text AND m.semester = sqlc.arg(semester)::text
)
ORDER BY e.role DESC, u.name ASC;

-- name: LockKinGroup :one
-- The group row is locked before the member's signup, as the TypeScript does,
-- so a member racing for the last seat and an officer editing the group queue
-- in the same order.
SELECT "isOpen", capacity
FROM buzz_kin_group
WHERE id = sqlc.arg(id)::text AND semester = sqlc.arg(semester)::text
FOR UPDATE;

-- name: LockSignupStatus :one
SELECT status
FROM buzz_mentorship_enrollment
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
FOR UPDATE;

-- name: CountKinSeats :one
SELECT count(*) FROM buzz_kin_membership WHERE "groupId" = $1;

-- name: SeatMember :exec
INSERT INTO buzz_kin_membership ("userId", semester, "groupId")
VALUES (sqlc.arg(user_id)::text, sqlc.arg(semester)::text, sqlc.arg(group_id)::text);

-- name: EnrollSignup :one
UPDATE buzz_mentorship_enrollment
SET status = 'enrolled', "enrolledAt" = now(), "updatedAt" = now()
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
RETURNING *;

-- name: UnseatMember :execrows
DELETE FROM buzz_kin_membership
WHERE "userId" = sqlc.arg(user_id)::text AND semester = sqlc.arg(semester)::text;

-- name: ReturnSignupToInterested :one
UPDATE buzz_mentorship_enrollment
SET status = 'interested', "enrolledAt" = NULL, "updatedAt" = now()
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
RETURNING *;
