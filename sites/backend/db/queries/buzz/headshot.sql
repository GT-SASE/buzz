-- name: BoardElections :many
-- The elections whose results make the board: the newest published one and the
-- published ones created in the 11 months before it, newest first. Not by school
-- year: a special election after July 25 is in a new one, and replaces only its
-- own seats.
SELECT id, title, year
FROM buzz_election
WHERE phase = 'published'
  AND "createdAt" > (SELECT max("createdAt") FROM buzz_election WHERE phase = 'published') - interval '11 months'
ORDER BY "createdAt" DESC;

-- name: BoardPositions :many
SELECT id, title, "electionId" AS election_id
FROM buzz_election_position
WHERE "electionId" = ANY(@election_ids::text[])
ORDER BY "sortOrder" ASC;

-- name: BoardCandidates :many
-- Each approved candidate with their ballots and their stored photo's etag.
SELECT
  c."positionId" AS position_id,
  u.id AS user_id,
  u.name,
  ph.etag AS photo_version,
  (u.email LIKE '%@removed.invalid')::boolean AS removed,
  count(b.id) AS votes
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
