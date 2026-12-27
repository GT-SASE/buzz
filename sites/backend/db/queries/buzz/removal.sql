-- Removing an account. The buzz_user row stays, so that check-ins, points,
-- election participation and the events an officer made still have their
-- owner, and everything that says who that was goes.
--
-- A removed account is one whose email is at "removed.invalid", a domain no
-- Google sign-in can have. Every query that lists people or writes to them
-- leaves those rows out, and SessionUser refuses them.

-- name: LockUsersForRemoval :many
-- The caller's row and the target's, in id order as LockUsersForRoleChange
-- takes them, so a removal and a role change queue behind each other. NO KEY
-- UPDATE leaves free the foreign-key lock of an RSVP or a check-in: those lock
-- the event first and then this row, the other way round from here.
SELECT id, role, email, name FROM buzz_user
WHERE id = ANY(@ids::text[])
ORDER BY id
FOR NO KEY UPDATE;

-- name: RemovalLockElections :exec
-- The elections the member stands in, locked against a phase flip.
SELECT e.id FROM buzz_election e
WHERE e.id IN (
  SELECT p."electionId"
  FROM buzz_election_position p
  JOIN buzz_election_candidate c ON c."positionId" = p.id
  WHERE c."userId" = @user_id
)
ORDER BY e.id
FOR SHARE;

-- name: RemovalOnBallot :one
-- Whether the member is on a ballot of this school year that is taking votes.
-- One left in voting from an earlier year cannot be closed on the site, so it
-- holds nobody. Read once RemovalLockElections holds the elections.
SELECT EXISTS (
  SELECT 1 FROM buzz_election_candidate c
  JOIN buzz_election_position p ON p.id = c."positionId"
  JOIN buzz_election e ON e.id = p."electionId"
  WHERE c."userId" = @user_id AND c.status = 'approved' AND e.phase = 'voting' AND e.year = @school_year
);

-- name: RemovalActorHistory :one
-- Whether the member did something the audit log records. Only officers do.
SELECT EXISTS (SELECT 1 FROM buzz_audit_log WHERE "actorId" = @user_id);

-- name: RemovalNominations :exec
-- Candidacies in elections still taking nominations are withdrawn, as the
-- member could have withdrawn them. Later ones stay: ballots hang off them.
DELETE FROM buzz_election_candidate c
USING buzz_election_position p, buzz_election e
WHERE c."positionId" = p.id AND p."electionId" = e.id
  AND c."userId" = @user_id AND e.phase = 'nominating';

-- name: RemovalStatements :exec
-- What the member wrote on the ballots they are still on.
UPDATE buzz_election_candidate SET statement = '' WHERE "userId" = @user_id;

-- name: RemovalSignups :exec
-- Before the KIN seat of RemovalDelete: the signup is locked first, as every
-- SASE KIN call does (mentorship_officer.sql).
DELETE FROM buzz_mentorship_enrollment WHERE "userId" = @user_id;

-- name: RemovalDelete :exec
-- Everything else that is the member's alone. Sessions are DeleteSessionsOf and
-- the headshot is DeleteBoardPhoto. RSVPs and the waitlist have been given up as
-- a cancel gives them up. One made while that ran stays for the daily sweep,
-- which gives the seat on; deleting it here would not. The one row a cancel
-- never reaches is a place in line left on an event with no cap.
WITH waiting AS (DELETE FROM buzz_event_waitlist w USING buzz_event e
       WHERE e.id = w."eventId" AND e."maxCheckIns" IS NULL AND w."userId" = @user_id::text),
     account AS (DELETE FROM buzz_account a WHERE a."userId" = @user_id::text),
     token AS (DELETE FROM buzz_verification_token t WHERE lower(t.identifier) = lower(@email::text)),
     profile AS (DELETE FROM buzz_member_profile p WHERE p."userId" = @user_id::text),
     resume AS (DELETE FROM buzz_resume r WHERE r."userId" = @user_id::text),
     notification AS (DELETE FROM buzz_notification_preference n WHERE n."userId" = @user_id::text),
     leaderboard AS (DELETE FROM buzz_leaderboard_preference l WHERE l."userId" = @user_id::text),
     application AS (DELETE FROM buzz_committee_application c WHERE c."userId" = @user_id::text),
     feedback AS (DELETE FROM buzz_event_feedback f WHERE f."userId" = @user_id::text)
DELETE FROM buzz_kin_membership k WHERE k."userId" = @user_id::text;

-- name: RemovalScrubAudit :exec
-- The audit log keeps who did what and when, and loses the removed person's
-- name, email and resume file name. A review row names the candidate's account;
-- an older one has only the name, so every row with that name loses it. The
-- sweep passes the removed address as both, which matches by account alone.
UPDATE buzz_audit_log SET
  "targetLabel" = CASE
    WHEN ("targetType" = 'member' AND "targetId" = @user_id::text) OR lower("targetLabel") = lower(@email::text)
    THEN 'Former member' ELSE "targetLabel" END,
  after = CASE
    WHEN action = 'resume.download' AND "targetId" = @user_id::text
      THEN after || '{"fileName": "removed"}'::jsonb
    WHEN action = 'election.review_candidate'
      AND (after->>'candidateUserId' = @user_id::text
        OR (after->>'candidateUserId' IS NULL AND lower(after->>'candidate') IN (lower(@email::text), lower(@name::text))))
      THEN after || '{"candidate": "Former member"}'::jsonb
    WHEN action = 'export.roster' AND lower(after->>'search') IN (lower(@email::text), lower(@name::text))
      THEN after || '{"search": "removed"}'::jsonb
    ELSE after END
WHERE ("targetType" = 'member' AND "targetId" = @user_id::text)
   OR lower("targetLabel") = lower(@email::text)
   OR (action = 'election.review_candidate'
     AND (after->>'candidateUserId' = @user_id::text OR lower(after->>'candidate') IN (lower(@email::text), lower(@name::text))))
   OR (action = 'export.roster' AND lower(after->>'search') IN (lower(@email::text), lower(@name::text)));

-- name: RemovalAnonymise :exec
UPDATE buzz_user SET
  name = 'Former member',
  email = 'removed-' || gen_random_uuid()::text || '@removed.invalid',
  "emailVerified" = NULL,
  image = NULL
WHERE id = @user_id;

-- name: RemovalLeftovers :many
-- Removed accounts that hold something again, or are named in the audit log: a
-- request that was past its sign-in check can write after the removal. The
-- daily sweep clears these.
SELECT u.id FROM buzz_user u
WHERE u.email LIKE '%@removed.invalid' AND (
     EXISTS (SELECT 1 FROM buzz_event_rsvp x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_event_waitlist x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_event_feedback x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_account x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_session x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_member_profile x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_resume x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_board_photo x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_notification_preference x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_leaderboard_preference x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_committee_application x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_mentorship_enrollment x WHERE x."userId" = u.id)
  OR EXISTS (SELECT 1 FROM buzz_kin_membership x WHERE x."userId" = u.id)
  OR EXISTS (
    SELECT 1 FROM buzz_election_candidate c
    JOIN buzz_election_position p ON p.id = c."positionId"
    JOIN buzz_election e ON e.id = p."electionId"
    WHERE c."userId" = u.id AND (c.statement <> '' OR e.phase = 'nominating')
  )
  OR EXISTS (
    SELECT 1 FROM buzz_audit_log a
    WHERE (a."targetType" = 'member' AND a."targetId" = u.id
        AND (a."targetLabel" <> 'Former member'
          OR (a.action = 'resume.download' AND a.after->>'fileName' <> 'removed')))
      OR (a.action = 'election.review_candidate' AND a.after->>'candidateUserId' = u.id
        AND a.after->>'candidate' <> 'Former member')
  )
)
ORDER BY u.id;
