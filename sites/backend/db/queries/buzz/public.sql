-- What the public pages read with no session (PublicService). Ported from the
-- web's loaders in sites/web/src/data: pages.ts, chapter-events.ts and
-- committee-recruiting.ts. The board is read by headshot.sql's queries.
--
-- Every column is named, and none is checkInCode: an event's check-in key is a
-- bearer credential that must never reach an anonymous caller.

-- name: PublicPage :one
-- A published page. A draft is no page, and neither is the banner (the caller
-- refuses the reserved slugs).
SELECT title, description, body
FROM buzz_page
WHERE slug = $1 AND published;

-- name: PublicPageList :many
-- Every published page, for the sitemap, except the banner's row.
SELECT slug, "updatedAt"
FROM buzz_page
WHERE published AND slug <> sqlc.arg(banner_slug)
ORDER BY slug ASC;

-- name: PublicPageIsLive :one
SELECT EXISTS (SELECT 1 FROM buzz_page WHERE slug = $1 AND published);

-- name: PublicPageRedirect :one
-- The current slug of the page an old address named. The row names the page,
-- not a target slug, so a page renamed twice is still one hop.
SELECT p.slug
FROM buzz_page_redirect r
JOIN buzz_page p ON p.id = r."pageId"
WHERE r."fromSlug" = $1 AND p.published AND p.slug <> $1
LIMIT 1;

-- name: PublicUpcomingEvents :many
-- Not archived, from the cutoff on, soonest first. A reminder is a campus-wide
-- listing: it earns no points, check-in is closed and nobody checked in.
SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  COALESCE("updatedAt", "createdAt") AS modified_at
FROM buzz_event
WHERE "archivedAt" IS NULL AND "startsAt" >= sqlc.arg(cutoff)
ORDER BY "startsAt" ASC
LIMIT sqlc.arg(row_limit);

-- name: PublicPastEvents :many
-- Not archived, before the cutoff, latest first.
SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  COALESCE("updatedAt", "createdAt") AS modified_at
FROM buzz_event
WHERE "archivedAt" IS NULL AND "startsAt" < sqlc.arg(cutoff)
ORDER BY "startsAt" DESC
LIMIT sqlc.arg(row_limit);

-- name: PublicEvent :one
SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  COALESCE("updatedAt", "createdAt") AS modified_at
FROM buzz_event
WHERE buzz_event.id = $1 AND "archivedAt" IS NULL
LIMIT 1;

-- name: PublicRecentCommitteeCycles :many
-- The newest few cycles, not one found by the semester of now: which of them
-- is current depends on the clock, and the caller decides.
SELECT id, "createdAt", "closesAt", committees
FROM buzz_committee_cycle
ORDER BY "createdAt" DESC
LIMIT sqlc.arg(row_limit);
