-- name: BoardElections :many
-- The elections whose results make the board, newest first: the main election
-- and every published one newer than it. The main one is the newest with at
-- least a third as many positions as the largest published election of the two
-- years before the newest. So a special election never replaces the board,
-- however late it comes, and a new main election replaces the old one.
-- sites/web/src/data/board-seats.ts runs the same query.
WITH published AS (
  SELECT e.id, e.title, e.year, e."createdAt",
    (SELECT count(*) FROM buzz_election_position p WHERE p."electionId" = e.id) AS positions
  FROM buzz_election e
  WHERE e.phase = 'published'
),
board_main AS (
  SELECT m."createdAt"
  FROM published m
  WHERE m.positions * 3 >= (
    SELECT max(w.positions) FROM published w
    WHERE w."createdAt" >= (SELECT max(n."createdAt") FROM published n) - interval '2 years'
  )
  ORDER BY m."createdAt" DESC
  LIMIT 1
)
SELECT b.id, b.title, b.year
FROM published b
JOIN board_main ON b."createdAt" >= board_main."createdAt"
ORDER BY b."createdAt" DESC;

-- name: BoardPositions :many
SELECT id, title, seats, "electionId" AS election_id
FROM buzz_election_position
WHERE "electionId" = ANY(@election_ids::text[])
ORDER BY "sortOrder" ASC;

-- name: BoardCandidates :many
-- Each approved candidate with their points (their ballots, on a position with
-- one seat), their stored photo's etag and whether they have officer access.
SELECT
  c."positionId" AS position_id,
  u.id AS user_id,
  u.name,
  ph.etag AS photo_version,
  (u.email LIKE '%@removed.invalid')::boolean AS removed,
  (u.role <> 'MEMBER')::boolean AS officer,
  COALESCE(sum(b.points), 0)::bigint AS votes
FROM buzz_election_candidate c
JOIN buzz_election_position p ON p.id = c."positionId"
JOIN buzz_user u ON u.id = c."userId"
LEFT JOIN buzz_election_ballot b ON b."candidateId" = c.id
LEFT JOIN buzz_board_photo ph ON ph."userId" = u.id
WHERE p."electionId" = ANY(@election_ids::text[]) AND c.status = 'approved'
GROUP BY c.id, u.id, ph.etag
ORDER BY u.name ASC;

-- name: SaveBoardPhoto :exec
-- One photo per member, replaced on every upload.
INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag, "updatedAt")
VALUES ($1, $5, $2, $3, $4, now())
ON CONFLICT ("userId") DO UPDATE SET
  "contentType" = EXCLUDED."contentType",
  "byteSize" = EXCLUDED."byteSize",
  bytes = EXCLUDED.bytes,
  etag = EXCLUDED.etag,
  "updatedAt" = now();

-- name: DeleteBoardPhoto :execrows
DELETE FROM buzz_board_photo WHERE "userId" = $1;

-- name: BoardPhotoOwnerEmail :one
SELECT email FROM buzz_user WHERE id = $1;
