-- name: ElectionAnnouncementEnqueue :one
-- The announcement a phase change owes, written in the change's own transaction.
INSERT INTO buzz_election_announcement ("electionId", phase, title)
VALUES ($1, $2, $3)
RETURNING id;

-- name: ElectionAnnouncementClaim :one
-- Takes the oldest announcement nobody holds, or the one named, and holds it for a
-- lease: its holder lapses after two minutes without saving its place, and the
-- next drainer resumes from the place saved. SKIP LOCKED means two drainers never
-- take the same row.
UPDATE buzz_election_announcement a
SET "claimedAt" = now()
WHERE a.id = (
  SELECT c.id
  FROM buzz_election_announcement c
  WHERE c."sentAt" IS NULL
    AND (c."claimedAt" IS NULL OR c."claimedAt" < now() - interval '2 minutes')
    AND (sqlc.narg(only_id)::text IS NULL OR c.id = sqlc.narg(only_id)::text)
  ORDER BY c."createdAt", c.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING a.id, a."electionId", a.phase, a.title, a."lastMemberId", a.channel;

-- name: ElectionAnnouncementProgress :exec
-- A batch is done: the place reached, what it sent, and the lease renewed.
UPDATE buzz_election_announcement
SET "lastMemberId" = @last_member_id,
    sent = sent + @sent,
    failed = failed + @failed,
    skipped = skipped + @skipped,
    "claimedAt" = now()
WHERE id = @id AND "sentAt" IS NULL;

-- name: ElectionAnnouncementChannel :exec
-- How the post to the channel went. It is made once.
UPDATE buzz_election_announcement SET channel = @channel WHERE id = @id AND "sentAt" IS NULL;

-- name: ElectionAnnouncementFinish :exec
UPDATE buzz_election_announcement SET "sentAt" = now(), "claimedAt" = NULL WHERE id = @id;

-- name: ElectionAnnouncementRelease :exec
-- Gives the lease up with the place kept, so the next drainer takes it at once.
UPDATE buzz_election_announcement SET "claimedAt" = NULL WHERE id = @id AND "sentAt" IS NULL;

-- name: ElectionAnnouncementTotals :one
-- What an announcement has sent so far, and whether it is done.
SELECT sent, failed, skipped, channel, ("sentAt" IS NOT NULL)::boolean AS done
FROM buzz_election_announcement
WHERE id = $1;

-- name: ElectionAnnouncementsOwed :one
SELECT count(*)::int AS n FROM buzz_election_announcement WHERE "sentAt" IS NULL;
