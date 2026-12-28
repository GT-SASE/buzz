-- Committee recruiting: packages/api/src/routers/committee.ts. Every UPDATE
-- sets "updatedAt" itself, because Drizzle's $onUpdate has no SQL form, and so
-- does every INSERT: a column with $onUpdate and no default is filled on insert
-- too.
--
-- The application queries return whole rows, officerNotes included. The
-- member-facing handlers convert them without it (convert.go), so a column is
-- never left out of a query by hand.

-- name: CommitteeCyclesInPlay :many
-- The cycles that can be current at $1: those still open, plus the ones named
-- for this semester and the next. currentCommitteeCycle picks among them.
SELECT * FROM buzz_committee_cycle
WHERE "closesAt" > sqlc.arg(now) OR id = sqlc.arg(semester) OR id = sqlc.arg(next_semester);

-- name: LatestCommitteeCycleID :one
SELECT id FROM buzz_committee_cycle ORDER BY "closesAt" DESC LIMIT 1;

-- name: ListCommitteeCycles :many
SELECT * FROM buzz_committee_cycle ORDER BY "closesAt" DESC;

-- name: CountCommitteeApplicationsByCycle :many
SELECT cycle, count(*)::int AS n FROM buzz_committee_application GROUP BY cycle;

-- name: InsertCommitteeCycle :one
-- A cycle that takes every committee, the column's default.
INSERT INTO buzz_committee_cycle (id, "closesAt", "createdById", "updatedAt")
VALUES ($1, $2, $3, now())
RETURNING *;

-- name: InsertCommitteeCycleWith :one
INSERT INTO buzz_committee_cycle (id, "closesAt", "createdById", committees, "updatedAt")
VALUES ($1, $2, $3, $4, now())
RETURNING *;

-- name: SetCommitteeCycleCloses :one
UPDATE buzz_committee_cycle SET "closesAt" = $2, "updatedAt" = now()
WHERE id = $1
RETURNING *;

-- name: LockCommitteeCycleCommittees :one
-- What a change replaces, held so two changes from one copy cannot both pass.
SELECT committees FROM buzz_committee_cycle WHERE id = $1 FOR UPDATE;

-- name: SetCommitteeCycleCommittees :one
UPDATE buzz_committee_cycle SET committees = $2, "updatedAt" = now()
WHERE id = $1
RETURNING *;

-- name: CommitteeApplicationOf :one
-- A member's application to one cycle, by the (userId, cycle) unique key.
SELECT * FROM buzz_committee_application WHERE "userId" = $1 AND cycle = $2;

-- name: InsertCommitteeApplication :one
INSERT INTO buzz_committee_application (
  "userId", cycle, status, "discordHandle",
  "wantsEvents", "wantsMarketing", "wantsTreasury", "wantsWebsite",
  "eventsWhy", "eventsCollabs", "marketingWhy", "marketingConnections",
  "treasuryWhy", "websiteWhy", "websiteLinks", "otherOrgs", comments, "updatedAt"
) VALUES (
  sqlc.arg(user_id), sqlc.arg(cycle), 'submitted', sqlc.arg(discord_handle),
  sqlc.arg(wants_events), sqlc.arg(wants_marketing), sqlc.arg(wants_treasury), sqlc.arg(wants_website),
  sqlc.arg(events_why), sqlc.arg(events_collabs), sqlc.arg(marketing_why), sqlc.arg(marketing_connections),
  sqlc.arg(treasury_why), sqlc.arg(website_why), sqlc.arg(website_links), sqlc.arg(other_orgs), sqlc.arg(comments), now()
)
RETURNING *;

-- name: RewriteCommitteeApplication :one
-- Resubmits the answers. The lock was read earlier and an officer may have
-- decided since, so a locked status matches no row.
UPDATE buzz_committee_application SET
  "discordHandle" = sqlc.arg(discord_handle),
  "wantsEvents" = sqlc.arg(wants_events),
  "wantsMarketing" = sqlc.arg(wants_marketing),
  "wantsTreasury" = sqlc.arg(wants_treasury),
  "wantsWebsite" = sqlc.arg(wants_website),
  "eventsWhy" = sqlc.arg(events_why),
  "eventsCollabs" = sqlc.arg(events_collabs),
  "marketingWhy" = sqlc.arg(marketing_why),
  "marketingConnections" = sqlc.arg(marketing_connections),
  "treasuryWhy" = sqlc.arg(treasury_why),
  "websiteWhy" = sqlc.arg(website_why),
  "websiteLinks" = sqlc.arg(website_links),
  "otherOrgs" = sqlc.arg(other_orgs),
  comments = sqlc.arg(comments),
  status = 'submitted',
  "updatedAt" = now()
WHERE id = sqlc.arg(id) AND NOT (status = ANY(sqlc.arg(locked)::text[]))
RETURNING *;

-- name: WithdrawCommitteeApplication :one
UPDATE buzz_committee_application SET status = 'withdrawn', "updatedAt" = now()
WHERE id = sqlc.arg(id) AND NOT (status = ANY(sqlc.arg(locked)::text[]))
RETURNING *;

-- name: ListCommitteeApplications :many
-- One cycle's applications with the applicant, newest first. A NULL limit is
-- no limit.
SELECT sqlc.embed(a), u.name, u.email
FROM buzz_committee_application a
JOIN buzz_user u ON u.id = a."userId"
WHERE a.cycle = sqlc.arg(cycle)
ORDER BY a."submittedAt" DESC
LIMIT sqlc.narg(max_rows);

-- name: CommitteeApplicationDetail :one
SELECT sqlc.embed(a), u.name, u.email
FROM buzz_committee_application a
JOIN buzz_user u ON u.id = a."userId"
WHERE a.id = $1;

-- name: LockCommitteeApplication :one
-- The application a change replaces, locked so the audit row's "before" is the
-- status the change really replaced, and notes are not saved over unread ones.
SELECT a.id, a.status, a.cycle, a."officerNotes", u.email, u.name
FROM buzz_committee_application a
JOIN buzz_user u ON u.id = a."userId"
WHERE a.id = $1
FOR UPDATE OF a;

-- name: SetCommitteeApplicationStatus :one
UPDATE buzz_committee_application SET status = $2, "updatedAt" = now()
WHERE id = $1
RETURNING *;

-- name: SetCommitteeApplicationNotes :one
UPDATE buzz_committee_application SET "officerNotes" = $2, "updatedAt" = now()
WHERE id = $1
RETURNING *;
