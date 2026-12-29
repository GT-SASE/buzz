-- name: EventFeed :many
-- The public calendar, for the .ics feed: what has not settled yet (the next 80
-- from the cutoff, soonest first) and what has (the last 200 before it), both
-- without the archived. checkInCode, the bearer credential, is not a column here.
-- A reminder is a campus listing, as public.sql has it.
(SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  "createdAt", "updatedAt"
FROM buzz_event
WHERE "archivedAt" IS NULL AND "startsAt" >= @cutoff::timestamptz
ORDER BY "startsAt" ASC
LIMIT 80)
UNION ALL
(SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  "createdAt", "updatedAt"
FROM buzz_event
WHERE "archivedAt" IS NULL AND "startsAt" < @cutoff::timestamptz
ORDER BY "startsAt" DESC
LIMIT 200);

-- name: EventFeedByID :one
-- One event of the public calendar, for its own .ics download: the columns of
-- EventFeed, for an event that is not archived (what the public event page shows).
-- checkInCode, the bearer credential, is not a column here.
SELECT
  id, title, description, location, "startsAt",
  ("pointsValue" = 0 AND NOT "checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = buzz_event.id))::boolean AS reminder,
  "createdAt", "updatedAt"
FROM buzz_event
WHERE buzz_event.id = $1 AND "archivedAt" IS NULL;
