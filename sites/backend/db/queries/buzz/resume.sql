-- name: ResumeInfo :one
-- A member's resume without its bytes.
SELECT "fileName", "mimeType", "byteSize", "uploadedAt"
FROM buzz_resume
WHERE "userId" = $1;

-- name: DeleteResume :one
DELETE FROM buzz_resume
WHERE "userId" = $1
RETURNING "fileName", "mimeType", "byteSize", "uploadedAt";

-- name: SaveResume :one
-- One resume per member: a new upload replaces the old one. Returns the time
-- both the insert and the update stamp, and no row for a removed account: an
-- upload can still be arriving when the account goes. FOR SHARE makes it wait
-- for a removal that is under way and then read what it left.
INSERT INTO buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
SELECT u.id, $2, $3, $4, $5, now()
FROM buzz_user u
WHERE u.id = $1 AND u.email NOT LIKE '%@removed.invalid'
FOR SHARE
ON CONFLICT ("userId") DO UPDATE SET
  "fileName" = EXCLUDED."fileName",
  "mimeType" = EXCLUDED."mimeType",
  "byteSize" = EXCLUDED."byteSize",
  "fileBytes" = EXCLUDED."fileBytes",
  "uploadedAt" = now()
RETURNING "uploadedAt";

-- name: ResumeFile :one
-- The caller's own file. fileBytes is base64 text, as the TypeScript side
-- stores it.
SELECT "fileName", "fileBytes"
FROM buzz_resume
WHERE "userId" = $1;

-- name: MemberResumeFile :one
-- Another member's file with what the audit row records about its owner.
SELECT r."userId", r."fileName", r."byteSize", r."fileBytes", u.email
FROM buzz_resume r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."userId" = $1;
