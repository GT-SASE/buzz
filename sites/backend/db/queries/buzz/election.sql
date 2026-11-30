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
SELECT id, "positionId", "userId", status
FROM buzz_election_candidate
WHERE id = $1;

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
-- What was chosen. No voter, no time: the id comes from the column's default.
INSERT INTO buzz_election_ballot ("positionId", "candidateId")
VALUES ($1, $2);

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
  c.id AS "candidateId",
  c."userId" AS "candidateUserId",
  c.statement,
  c.status,
  u.name
FROM buzz_election e
LEFT JOIN buzz_election_position p ON p."electionId" = e.id
LEFT JOIN buzz_election_candidate c ON c."positionId" = p.id
LEFT JOIN buzz_user u ON u.id = c."userId"
WHERE e.year = $1
ORDER BY e."createdAt" DESC, e.id, p."sortOrder", p.id, u.name, c.id;

-- name: ElectionYearTally :many
-- Ballots per candidate across one year's elections, with no phase filter:
-- the caller decides from the phase whether to show counts.
SELECT b."positionId", b."candidateId", count(*)::int AS votes
FROM buzz_election_ballot b
WHERE b."positionId" IN (
  SELECT p.id
  FROM buzz_election_position p
  JOIN buzz_election e ON e.id = p."electionId"
  WHERE e.year = $1
)
GROUP BY b."positionId", b."candidateId";

-- name: ElectionVotedPositions :many
-- The positions this member has voted on, never for whom.
SELECT v."positionId"
FROM buzz_election_voter v
WHERE v."voterId" = $1
  AND v."positionId" IN (
    SELECT p.id
    FROM buzz_election_position p
    JOIN buzz_election e ON e.id = p."electionId"
    WHERE e.year = $2
  );

-- name: ElectionRollsOf :many
SELECT "electionId" FROM buzz_election_roll WHERE "userId" = $1;

-- name: ElectionCheckIns :one
-- Counted check-ins in a school year: events that are not archived.
SELECT count(*)::int AS n
FROM buzz_event_check_in ci
JOIN buzz_event ev ON ev.id = ci."eventId"
WHERE ci."userId" = $1
  AND ci."checkedInAt" >= @from_at
  AND ci."checkedInAt" < @to_at
  AND ev."archivedAt" IS NULL;

-- name: ElectionsDue :many
-- Elections whose open or close time has passed, oldest first.
SELECT id, phase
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
GROUP BY ci."userId"
HAVING count(*) >= @min_check_ins::int
ON CONFLICT DO NOTHING;

-- name: ElectionDeleteRoll :exec
DELETE FROM buzz_election_roll WHERE "electionId" = $1;

-- name: ElectionSetPhase :exec
UPDATE buzz_election
SET phase = @phase,
    "rollFrozenAt" = sqlc.narg(roll_frozen_at)::timestamptz,
    "updatedAt" = now()
WHERE id = @id;

-- name: ElectionTakeBallots :many
-- Every ballot of the election, removed: what shuffling at close starts from.
DELETE FROM buzz_election_ballot
WHERE "positionId" IN (SELECT id FROM buzz_election_position WHERE "electionId" = $1)
RETURNING "positionId", "candidateId";

-- name: ElectionPutBallots :exec
-- The ballots back, in the order given, under new ids from the column's default.
INSERT INTO buzz_election_ballot ("positionId", "candidateId")
SELECT unnest(@position_ids::text[]), unnest(@candidate_ids::text[]);

-- name: ElectionRollRecipients :many
-- Who an announcement goes to once the voter list is frozen.
SELECT u.id, u.email
FROM buzz_election_roll r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."electionId" = $1;

-- name: ElectionRuleRecipients :many
-- Who an announcement goes to before that: the members who meet the rule now.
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
JOIN buzz_user u ON u.id = q."userId";
