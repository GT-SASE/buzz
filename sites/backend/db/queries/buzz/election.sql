-- name: ElectionLock :one
-- The election, locked FOR UPDATE for the rest of the transaction. A phase flip
-- takes it, so a ballot (FOR SHARE) either lands before the flip or sees the
-- new phase.
SELECT id, title, phase, "opensAt", "closesAt", "minCheckIns", "rollFrozenAt"
FROM buzz_election
WHERE id = $1
FOR UPDATE;

-- name: ElectionLockShared :one
-- The election's phase under a shared lock, which a flip waits for. over is a
-- closing time that has passed, before anything has moved the phase.
SELECT phase, title, ("closesAt" IS NOT NULL AND "closesAt" <= now())::boolean AS over
FROM buzz_election
WHERE id = $1
FOR SHARE;

-- name: ElectionPositionWithElection :one
SELECT p.id AS "positionId", e.id AS "electionId", e.phase
FROM buzz_election_position p
JOIN buzz_election e ON e.id = p."electionId"
WHERE p.id = $1;

-- name: ElectionCandidate :one
-- With how many seats their position has.
SELECT c.id, c."positionId", c."userId", c.status, p.seats
FROM buzz_election_candidate c
JOIN buzz_election_position p ON p.id = c."positionId"
WHERE c.id = $1;

-- name: ElectionInsertCandidate :one
INSERT INTO buzz_election_candidate ("positionId", "userId", statement)
VALUES ($1, $2, $3)
RETURNING id, status;

-- name: ElectionDeleteCandidate :exec
DELETE FROM buzz_election_candidate WHERE id = $1;

-- name: ElectionOnRoll :one
SELECT EXISTS (
  SELECT 1 FROM buzz_election_roll WHERE "electionId" = $1 AND "userId" = $2
)::boolean AS listed;

-- name: ElectionInsertVoter :exec
-- Its primary key (position, voter) refuses a second vote.
INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId")
VALUES ($1, $2, $3);

-- name: ElectionInsertBallot :exec
-- What was chosen, and what it is worth. No voter, no time: the id comes from
-- the column's default.
INSERT INTO buzz_election_ballot ("positionId", "candidateId", points)
VALUES ($1, $2, $3);

-- name: ElectionTree :many
-- One year's elections, positions and candidates in a single statement: one
-- snapshot, one round trip. Elections come newest first, positions by sortOrder,
-- candidates by name; the ids only break ties.
SELECT
  e.id AS "electionId",
  e.title AS "electionTitle",
  e.phase,
  e."opensAt",
  e."closesAt",
  e."minCheckIns",
  e."rollFrozenAt",
  p.id AS "positionId",
  p.title AS "positionTitle",
  p.seats,
  c.id AS "candidateId",
  c."userId" AS "candidateUserId",
  c.statement,
  c.status,
  u.name,
  u.email
FROM buzz_election e
LEFT JOIN buzz_election_position p ON p."electionId" = e.id
LEFT JOIN buzz_election_candidate c ON c."positionId" = p.id
LEFT JOIN buzz_user u ON u.id = c."userId"
WHERE e.year = $1
ORDER BY e."createdAt" DESC, e.id, p."sortOrder", p.id, u.name, c.id;

-- name: ElectionYearTurnout :many
-- How many members voted on each position of one year's elections. Never who.
SELECT v."positionId", count(*)::int AS voters
FROM buzz_election_voter v
JOIN buzz_election e ON e.id = v."electionId"
WHERE e.year = $1
GROUP BY v."positionId";

-- name: ElectionYearTally :many
-- Each candidate's points across one year's elections, which on a position with
-- one seat is their ballots. No phase filter: the caller decides from the phase
-- whether to show counts.
SELECT b."positionId", b."candidateId", sum(b.points)::int AS votes
FROM buzz_election_ballot b
WHERE b."positionId" IN (
  SELECT p.id
  FROM buzz_election_position p
  JOIN buzz_election e ON e.id = p."electionId"
  WHERE e.year = $1
)
GROUP BY b."positionId", b."candidateId";

-- name: ElectionMine :one
-- What one member has done in one school year, read in one statement and so from
-- one snapshot: the positions they voted on (never for whom), the elections whose
-- frozen voter list holds them, and their counted check-ins (events that are not
-- archived). The voter and roll rows are looked up by their primary keys, one
-- probe for each position or election of the year.
SELECT
  ARRAY(
    SELECT p.id
    FROM buzz_election_position p
    JOIN buzz_election e ON e.id = p."electionId"
    WHERE e.year = @year
      AND EXISTS (
        SELECT 1 FROM buzz_election_voter v
        WHERE v."positionId" = p.id AND v."voterId" = @user_id
      )
  )::text[] AS voted_positions,
  ARRAY(
    SELECT e.id
    FROM buzz_election e
    WHERE e.year = @year
      AND EXISTS (
        SELECT 1 FROM buzz_election_roll r
        WHERE r."electionId" = e.id AND r."userId" = @user_id
      )
  )::text[] AS rolled_elections,
  (
    SELECT count(*)
    FROM buzz_event_check_in ci
    JOIN buzz_event ev ON ev.id = ci."eventId"
    WHERE ci."userId" = @user_id
      AND ci."checkedInAt" >= @from_at
      AND ci."checkedInAt" < @to_at
      AND ev."archivedAt" IS NULL
  )::int AS check_ins;

-- name: ElectionsDue :many
-- Elections whose open or close time has passed, oldest first, and whether the
-- closing time has.
SELECT id, phase, COALESCE("closesAt" <= @now, false)::boolean AS "pastClosing"
FROM buzz_election
WHERE (phase = 'nominating' AND "opensAt" <= @now)
   OR (phase = 'voting' AND "closesAt" <= @now)
ORDER BY "createdAt" ASC;

-- name: ElectionsWithApproved :many
-- Which of these elections have at least one approved candidate.
SELECT DISTINCT p."electionId"
FROM buzz_election_candidate c
JOIN buzz_election_position p ON p.id = c."positionId"
WHERE c.status = 'approved'
  AND p."electionId" = ANY(@election_ids::text[]);

-- name: ElectionPhase :one
SELECT phase FROM buzz_election WHERE id = $1;

-- name: ElectionVoterCount :one
SELECT count(*)::int AS n FROM buzz_election_voter WHERE "electionId" = $1;

-- name: ElectionApprovedCount :one
SELECT count(*)::int AS n
FROM buzz_election_candidate c
JOIN buzz_election_position p ON p.id = c."positionId"
WHERE p."electionId" = $1 AND c.status = 'approved';

-- name: ElectionFreezeRoll :execrows
-- The voter list: members with at least min counted check-ins in the school
-- year, written once when voting opens. Answers how many were listed.
INSERT INTO buzz_election_roll ("electionId", "userId")
SELECT @election_id::text, ci."userId"
FROM buzz_event_check_in ci
JOIN buzz_event ev ON ev.id = ci."eventId"
WHERE ci."checkedInAt" >= @from_at
  AND ci."checkedInAt" < @to_at
  AND ev."archivedAt" IS NULL
  AND ci."userId" NOT IN (SELECT id FROM buzz_user WHERE email LIKE '%@removed.invalid')
GROUP BY ci."userId"
HAVING count(*) >= @min_check_ins::int
ON CONFLICT DO NOTHING;

-- name: ElectionDeleteRoll :exec
DELETE FROM buzz_election_roll WHERE "electionId" = $1;

-- name: ElectionSetPhase :exec
-- clear_opens_at drops an opening time that has passed, on the way back to
-- nominations: the schedule would otherwise open voting again at once.
UPDATE buzz_election
SET phase = @phase,
    "rollFrozenAt" = sqlc.narg(roll_frozen_at)::timestamptz,
    "opensAt" = CASE WHEN @clear_opens_at::boolean THEN NULL ELSE "opensAt" END,
    "updatedAt" = now()
WHERE id = @id;

-- name: ElectionTakeBallots :many
-- Every ballot of the election, removed: what shuffling at close starts from.
DELETE FROM buzz_election_ballot
WHERE "positionId" IN (SELECT id FROM buzz_election_position WHERE "electionId" = $1)
RETURNING "positionId", "candidateId", points;

-- name: ElectionPutBallots :exec
-- The ballots back, in the order given, under new ids from the column's default.
INSERT INTO buzz_election_ballot ("positionId", "candidateId", points)
SELECT unnest(@position_ids::text[]), unnest(@candidate_ids::text[]), unnest(@points::int[]);

-- name: ElectionRollRecipients :many
-- Who an announcement goes to once the voter list is frozen, in bytewise id order:
-- the order an announcement's place is kept in, which a collation would change.
SELECT u.id, u.email
FROM buzz_election_roll r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."electionId" = $1 AND u.email NOT LIKE '%@removed.invalid'
ORDER BY u.id COLLATE "C";

-- name: ElectionRuleRecipients :many
-- Who an announcement goes to before that: the members who meet the rule now, in
-- bytewise id order.
SELECT u.id, u.email
FROM (
  SELECT ci."userId"
  FROM buzz_event_check_in ci
  JOIN buzz_event ev ON ev.id = ci."eventId"
  WHERE ci."checkedInAt" >= @from_at
    AND ci."checkedInAt" < @to_at
    AND ev."archivedAt" IS NULL
  GROUP BY ci."userId"
  HAVING count(*) >= @min_check_ins::int
) q
JOIN buzz_user u ON u.id = q."userId"
WHERE u.email NOT LIKE '%@removed.invalid'
ORDER BY u.id COLLATE "C";

-- name: ElectionYears :many
-- Every school year that has an election.
SELECT DISTINCT year FROM buzz_election;

-- name: ElectionRollSizes :many
-- How many members each election's frozen voter list holds, for one school year.
SELECT r."electionId", count(*)::int AS n
FROM buzz_election_roll r
JOIN buzz_election e ON e.id = r."electionId"
WHERE e.year = $1
GROUP BY r."electionId";

-- name: ElectionGet :one
SELECT * FROM buzz_election WHERE id = $1;

-- name: ElectionInsert :one
-- A new election, taking nominations. A minimum of check-ins left out is the
-- column's default, 1; updatedAt is set on insert as Drizzle's $onUpdate does.
INSERT INTO buzz_election (year, title, "opensAt", "closesAt", "minCheckIns", "createdById", "updatedAt")
VALUES (@year, @title, sqlc.narg(opens_at)::timestamptz, sqlc.narg(closes_at)::timestamptz, COALESCE(sqlc.narg(min_check_ins)::int, 1), @created_by_id, now())
RETURNING *;

-- name: ElectionInsertPositions :exec
-- The titles as positions, numbered from 0 in the order given.
INSERT INTO buzz_election_position ("electionId", title, "sortOrder")
SELECT @election_id::text, unnest(@titles::text[]), unnest(@sort_orders::int[]);

-- name: ElectionConfigure :one
UPDATE buzz_election
SET "opensAt" = sqlc.narg(opens_at)::timestamptz,
    "closesAt" = sqlc.narg(closes_at)::timestamptz,
    "minCheckIns" = @min_check_ins,
    "updatedAt" = now()
WHERE id = @id
RETURNING id, "opensAt", "closesAt", "minCheckIns";

-- name: ElectionPositionStats :one
-- The highest sortOrder (-1 with no positions) and how many there are.
SELECT COALESCE(max("sortOrder"), -1)::int AS top, count(*)::int AS n
FROM buzz_election_position
WHERE "electionId" = $1;

-- name: ElectionInsertPosition :one
INSERT INTO buzz_election_position ("electionId", title, "sortOrder", seats)
VALUES (@election_id, @title, @sort_order, COALESCE(sqlc.narg(seats)::int, 1))
RETURNING id, title;

-- name: ElectionPositionNow :one
SELECT title, seats FROM buzz_election_position WHERE id = $1;

-- name: ElectionRenamePosition :exec
-- Seats left out stay as they are.
UPDATE buzz_election_position
SET title = @title, seats = COALESCE(sqlc.narg(seats)::int, seats)
WHERE id = @id;

-- name: ElectionPositionCount :one
SELECT count(*)::int AS n FROM buzz_election_position WHERE "electionId" = $1;

-- name: ElectionDeletePosition :one
DELETE FROM buzz_election_position WHERE id = $1 RETURNING title;

-- name: ElectionCandidateReview :one
-- The candidate's status and who they are, for the audit row of a review.
SELECT c.status, c."userId" AS user_id, u.name, u.email
FROM buzz_election_candidate c
JOIN buzz_user u ON u.id = c."userId"
WHERE c.id = $1;

-- name: ElectionSetCandidateStatus :one
UPDATE buzz_election_candidate SET status = $2 WHERE id = $1 RETURNING id, status;

-- name: ElectionDelete :exec
DELETE FROM buzz_election WHERE id = $1;

-- name: ElectionTallyPositions :many
SELECT id, title, seats FROM buzz_election_position WHERE "electionId" = $1 ORDER BY "sortOrder";

-- name: ElectionTallyCandidates :many
-- The approved candidates of an election, by name. One whose account was
-- removed keeps their votes and has no address.
SELECT c.id, c."positionId", u.name,
  (CASE WHEN u.email LIKE '%@removed.invalid' THEN '' ELSE u.email END)::text AS email
FROM buzz_election_candidate c
JOIN buzz_election_position p ON p.id = c."positionId"
JOIN buzz_user u ON u.id = c."userId"
WHERE p."electionId" = $1 AND c.status = 'approved'
ORDER BY u.name, c.id;

-- name: ElectionTallyBallots :many
-- For each candidate of an election, the ballots that name them and their
-- points.
SELECT b."candidateId", count(*)::int AS votes, sum(b.points)::int AS points
FROM buzz_election_ballot b
JOIN buzz_election_position p ON p.id = b."positionId"
WHERE p."electionId" = $1
GROUP BY b."candidateId";

-- name: ElectionTallyTurnout :many
-- How many members voted on each position. Never who.
SELECT "positionId", count(*)::int AS voters
FROM buzz_election_voter
WHERE "electionId" = $1
GROUP BY "positionId";

-- name: ElectionRollSize :one
SELECT count(*)::int AS n FROM buzz_election_roll WHERE "electionId" = $1;
