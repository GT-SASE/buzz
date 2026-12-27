-- The officer side of packages/api/src/routers/mentorship.ts. The tables and
-- the rule that every UPDATE and every INSERT of a signup or a group sets
-- "updatedAt" itself are those of mentorship.sql. The member side's HasSignup,
-- HasSeat and UnseatMember are used here too.
--
-- Lock order, in every call of both backends that takes more than one of these
-- rows: the group, then the member's signup, then the member's seat. A call that
-- holds a later row and waits for an earlier one can deadlock with one that does
-- the reverse. A call that locks several signups takes them by member id.

-- name: MentorshipRoster :many
-- Every signup of a school year with the member and, in the same read, the seat
-- of one semester (the primary key leaves at most one). Newest change first;
-- the member id settles a tie, which the TypeScript left to the plan.
SELECT
  e."userId", e.role, e.status, e.note, e.points, e."enrolledAt", e."createdAt",
  u.name, u.email,
  k."groupId"
FROM buzz_mentorship_enrollment e
JOIN buzz_user u ON u.id = e."userId"
LEFT JOIN buzz_kin_membership k ON k."userId" = e."userId" AND k.semester = sqlc.arg(semester)::text
WHERE e.year = sqlc.arg(year)::text
ORDER BY e."updatedAt" DESC, e."userId";

-- name: MentorshipSemesters :many
-- The semesters that have a group, and the fall of each school year that has a
-- signup.
SELECT semester::text AS semester FROM buzz_kin_group
UNION
SELECT ('fall-' || left(year, 4))::text FROM buzz_mentorship_enrollment;

-- name: SetSignupStatus :one
UPDATE buzz_mentorship_enrollment
SET status = sqlc.arg(status)::text,
    "enrolledAt" = CASE WHEN sqlc.arg(status)::text = 'enrolled' THEN now() ELSE NULL END,
    "updatedAt" = now()
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
RETURNING *;

-- name: LockSignupPoints :one
SELECT points
FROM buzz_mentorship_enrollment
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
FOR UPDATE;

-- name: AddSeatPoints :exec
-- Adds to the member's seat of a semester, if they have one.
UPDATE buzz_kin_membership
SET points = points + sqlc.arg(points)::int
WHERE "userId" = sqlc.arg(user_id)::text AND semester = sqlc.arg(semester)::text;

-- name: AddSignupPoints :one
UPDATE buzz_mentorship_enrollment
SET points = points + sqlc.arg(points)::int, "updatedAt" = now()
WHERE "userId" = sqlc.arg(user_id)::text AND year = sqlc.arg(year)::text
RETURNING *;

-- name: UserEmail :one
SELECT email FROM buzz_user WHERE id = $1;

-- name: CreateKinGroup :one
INSERT INTO buzz_kin_group (year, semester, name, description, capacity, "isOpen", "updatedAt")
VALUES (sqlc.arg(year)::text, sqlc.arg(semester)::text, sqlc.arg(name)::text, sqlc.narg(description)::text, sqlc.narg(capacity)::int, sqlc.arg(is_open)::boolean, now())
RETURNING *;

-- name: CarryForwardGroups :one
-- Copies the groups of one semester into another, once each: a name that is
-- already there in any letter case is left alone, decided by the unique index,
-- so two calls at once cannot both insert it. Nobody is seated. One statement,
-- so the count of what there was to copy and the count of what was made are of
-- the same snapshot.
-- The rows go in by lower(name), the unique index's key. Ordered by name, a
-- rename of letter case between two calls at once could put two keys in one
-- order for one call and the other order for the other, and each would wait on
-- the key the other holds (40P01).
WITH source AS (
  SELECT name, description, capacity, "isOpen"
  FROM buzz_kin_group
  WHERE semester = sqlc.arg(from_semester)::text
),
made AS (
  INSERT INTO buzz_kin_group (year, semester, name, description, capacity, "isOpen", "updatedAt")
  SELECT sqlc.arg(year)::text, sqlc.arg(to_semester)::text, name, description, capacity, "isOpen", now()
  FROM source
  ORDER BY lower(name)
  ON CONFLICT DO NOTHING
  RETURNING id
)
SELECT
  (SELECT count(*) FROM source)::int AS sources,
  (SELECT count(*) FROM made)::int AS created;

-- name: LockKinGroupForEdit :one
-- The group an edit replaces, held so two saves from one copy cannot both pass.
SELECT * FROM buzz_kin_group WHERE id = $1 FOR NO KEY UPDATE;

-- name: UpdateKinGroup :one
UPDATE buzz_kin_group
SET name = sqlc.arg(name)::text,
    description = sqlc.narg(description)::text,
    capacity = sqlc.narg(capacity)::int,
    "isOpen" = sqlc.arg(is_open)::boolean,
    "updatedAt" = now()
WHERE id = sqlc.arg(id)::text
RETURNING *;

-- name: KinGroupYear :one
-- Locks the group, so nobody joins or is placed in it while it is deleted.
SELECT year FROM buzz_kin_group WHERE id = $1 FOR UPDATE;

-- name: LockKinGroupShared :one
-- What a placement holds on the group it seats someone in, before the signup:
-- the lock the foreign key would take at the insert, taken early, so the order
-- is the one JoinGroup keeps.
SELECT id FROM buzz_kin_group WHERE id = $1 FOR KEY SHARE;

-- name: UnseatGroup :many
-- Empties a group and says who was in it.
DELETE FROM buzz_kin_membership WHERE "groupId" = $1 RETURNING "userId";

-- name: ReturnUnseatedToInterested :exec
-- Seats are per semester and a signup is per school year: someone still seated
-- in another semester's group of the year stays enrolled.
UPDATE buzz_mentorship_enrollment e
SET status = 'interested', "enrolledAt" = NULL, "updatedAt" = now()
WHERE e.year = sqlc.arg(year)::text
  AND e."userId" = ANY(sqlc.arg(user_ids)::text[])
  AND NOT EXISTS (
    SELECT 1
    FROM buzz_kin_membership k
    JOIN buzz_kin_group g ON g.id = k."groupId"
    WHERE k."userId" = e."userId" AND g.year = sqlc.arg(year)::text
  );

-- name: DeleteKinGroup :exec
DELETE FROM buzz_kin_group WHERE id = $1;

-- name: KinGroupOfSemester :one
SELECT id FROM buzz_kin_group
WHERE id = sqlc.arg(id)::text AND semester = sqlc.arg(semester)::text;

-- name: TakeSeat :one
-- Removes the member's seat of a semester and answers the points it held.
DELETE FROM buzz_kin_membership
WHERE "userId" = sqlc.arg(user_id)::text AND semester = sqlc.arg(semester)::text
RETURNING points;

-- name: PlaceSeat :exec
INSERT INTO buzz_kin_membership ("userId", semester, "groupId", points)
VALUES (sqlc.arg(user_id)::text, sqlc.arg(semester)::text, sqlc.arg(group_id)::text, sqlc.arg(points)::int);

-- name: KinGroupNameYear :one
-- Locks the group, so nobody joins or is placed in it while it is paid.
SELECT year, name FROM buzz_kin_group WHERE id = $1 FOR UPDATE;

-- name: LockGroupYearTotals :many
-- The signups of a school year of the members who sit in a group now, locked by
-- member id before their seats are.
SELECT e."userId", e.points
FROM buzz_mentorship_enrollment e
WHERE e.year = sqlc.arg(year)::text
  AND e."userId" IN (SELECT k."userId" FROM buzz_kin_membership k WHERE k."groupId" = sqlc.arg(group_id)::text)
ORDER BY e."userId"
FOR UPDATE OF e;

-- name: LockGroupSeats :many
SELECT "userId", semester, points
FROM buzz_kin_membership
WHERE "groupId" = $1
ORDER BY "userId"
FOR UPDATE;

-- name: AddGroupSeatPoints :exec
-- Only the seats that were locked: a member who joined since is not in user_ids.
UPDATE buzz_kin_membership
SET points = points + sqlc.arg(points)::int
WHERE "groupId" = sqlc.arg(group_id)::text AND "userId" = ANY(sqlc.arg(user_ids)::text[]);

-- name: AddYearPoints :exec
UPDATE buzz_mentorship_enrollment
SET points = points + sqlc.arg(points)::int, "updatedAt" = now()
WHERE year = sqlc.arg(year)::text AND "userId" = ANY(sqlc.arg(user_ids)::text[]);
