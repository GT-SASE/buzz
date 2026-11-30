-- name: ElectionAnnouncementSupersede :exec
-- A new announcement of an election makes the ones before it that nobody has
-- finished stale: what they say is no longer so. Written in the same transaction
-- as the new row, and it cuts off a drainer that is still working on one (its next
-- write, which carries its token, changes nothing).
UPDATE buzz_election_announcement
SET "sentAt" = now(), "claimedAt" = NULL, "claimToken" = NULL
WHERE "electionId" = $1 AND "sentAt" IS NULL;

-- name: ElectionAnnouncementEnqueue :one
-- The announcement a phase change owes, written in the transaction of the change.
INSERT INTO buzz_election_announcement ("electionId", phase, title)
VALUES ($1, $2, $3)
RETURNING id;

-- name: ElectionAnnouncementClaim :one
-- Takes the oldest announcement nobody holds, or the one named, and holds it for a
-- lease: its holder lapses after two minutes without saving its place, and the
-- next drainer resumes from the place saved. SKIP LOCKED means two drainers never
-- take the same row. The token is what every later write of the holder must carry,
-- so a holder whose lease lapsed, or whose row was finished or deleted, changes
-- nothing.
UPDATE buzz_election_announcement a
SET "claimedAt" = now(), "claimToken" = gen_random_uuid()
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
RETURNING a.id, a."claimToken", a."electionId", a.phase, a.title, a."createdAt", a."lastMemberId", a.channel;

-- name: ElectionAnnouncementProgress :execrows
-- A batch is done: the place reached, what it sent, and the lease renewed. The
-- place only moves forward (bytewise, as the recipients are ordered). No row
-- changed means the holder no longer holds the row.
UPDATE buzz_election_announcement
SET "lastMemberId" = sqlc.arg(last_member_id)::text,
    sent = sent + @sent,
    failed = failed + @failed,
    skipped = skipped + @skipped,
    "claimedAt" = now()
WHERE id = @id AND "claimToken" = @token AND "sentAt" IS NULL
  AND ("lastMemberId" IS NULL OR "lastMemberId" COLLATE "C" < sqlc.arg(last_member_id)::text COLLATE "C");

-- name: ElectionAnnouncementClaimPost :execrows
-- The right to post to the channel, taken before the post is made: the post goes
-- out once even if the holder dies after it, whose result is then never saved.
-- One row changed means the post is this holder's to make.
UPDATE buzz_election_announcement
SET channel = 'pending'
WHERE id = @id AND "claimToken" = @token AND "sentAt" IS NULL AND channel IS NULL;

-- name: ElectionAnnouncementChannel :execrows
-- How the post to the channel went.
UPDATE buzz_election_announcement
SET channel = @channel
WHERE id = @id AND "claimToken" = @token AND "sentAt" IS NULL;

-- name: ElectionAnnouncementFinish :execrows
UPDATE buzz_election_announcement
SET "sentAt" = now(), "claimedAt" = NULL, "claimToken" = NULL
WHERE id = @id AND "claimToken" = @token AND "sentAt" IS NULL;

-- name: ElectionAnnouncementRelease :exec
-- Gives the lease up with the place kept, so the next drainer takes it at once.
-- Only the holder's own: a stale release must not clear a lease taken since.
UPDATE buzz_election_announcement
SET "claimedAt" = NULL, "claimToken" = NULL
WHERE id = @id AND "claimToken" = @token AND "sentAt" IS NULL;

-- name: ElectionAnnouncementTotals :one
-- What an announcement has sent so far, and whether it is done.
SELECT sent, failed, skipped, channel, ("sentAt" IS NOT NULL)::boolean AS done
FROM buzz_election_announcement
WHERE id = $1;

-- name: ElectionAnnouncementsOwed :one
SELECT count(*)::int AS n FROM buzz_election_announcement WHERE "sentAt" IS NULL;
