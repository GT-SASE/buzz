-- The officer side of packages/api/src/routers/mentorship.ts. The tables and
-- the rule that every UPDATE and every INSERT of a signup or a group sets
-- "updatedAt" itself are those of mentorship.sql. The member side's HasSignup,
-- HasSeat and UnseatMember are used here too.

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
WITH source AS (
  SELECT name, description, capacity, "isOpen"
  FROM buzz_kin_group
  WHERE semester = sqlc.arg(from_semester)::text
),
made AS (
  INSERT INTO buzz_kin_group (year, semester, name, description, capacity, "isOpen", "updatedAt")
  SELECT sqlc.arg(year)::text, sqlc.arg(to_semester)::text, name, description, capacity, "isOpen", now()
  FROM source
  ORDER BY name
  ON CONFLICT DO NOTHING
  RETURNING id
)
SELECT
  (SELECT count(*) FROM source)::int AS sources,
  (SELECT count(*) FROM made)::int AS created;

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
SELECT year FROM buzz_kin_group WHERE id = $1;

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
SELECT year, name FROM buzz_kin_group WHERE id = $1;

-- name: LockGroupSeats :many
SELECT "userId", semester, points
FROM buzz_kin_membership
WHERE "groupId" = $1
FOR UPDATE;

-- name: LockYearTotals :many
SELECT "userId", points
FROM buzz_mentorship_enrollment
WHERE year = sqlc.arg(year)::text AND "userId" = ANY(sqlc.arg(user_ids)::text[])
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
