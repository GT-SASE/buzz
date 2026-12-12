-- name: EventFeed :many
-- The public calendar, for the .ics feed: what has not settled yet (the next 80
-- from the cutoff, soonest first) and what has (the last 200 before it), both
-- without the archived. checkInCode, the bearer credential, is not a column here.
(SELECT
  id, title, description, location, "startsAt", "pointsValue", "checkInEnabled",
  "createdAt", "updatedAt"
FROM buzz_event
WHERE "archivedAt" IS NULL AND "startsAt" >= @cutoff::timestamptz
ORDER BY "startsAt" ASC
LIMIT 80)
UNION ALL
(SELECT
  id, title, description, location, "startsAt", "pointsValue", "checkInEnabled",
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
  id, title, description, location, "startsAt", "pointsValue", "checkInEnabled",
  "createdAt", "updatedAt"
FROM buzz_event
WHERE id = $1 AND "archivedAt" IS NULL;
