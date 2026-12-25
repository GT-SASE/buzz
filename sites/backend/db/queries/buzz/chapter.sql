-- Ports of packages/api/src/routers/chapter.ts. Every instant is bound by the
-- caller from one clock reading, never read in SQL with now(), so the figures
-- of one call cannot land either side of a tick and disagree.
--
-- "Countable past" is what attendance and turnout share: live events that
-- started in the window, minus campus listings (0 points, check-in never
-- opened, nobody came). An uncapped event never bumps currentCheckIns, so the
-- check-in rows themselves say it happened.
--
-- count(c.id), never count(*): the LEFT JOIN gives an event nobody attended
-- one row, and count(*) would score it as one attendee.

-- name: ChapterMemberCount :one
SELECT count(*)::int AS total FROM buzz_user WHERE email NOT LIKE '%@removed.invalid';

-- name: ChapterLiveTotals :one
-- Every figure over live events and their check-ins comes from this one scan,
-- split with FILTER: the pool holds five connections, and the officer
-- dashboard has four of these calls in flight at once.
SELECT
  count(DISTINCT e.id)::int AS events,
  (count(DISTINCT e.id) FILTER (WHERE e."startsAt" < @now::timestamptz))::int AS past_events,
  (count(DISTINCT e.id) FILTER (WHERE e."startsAt" >= @now::timestamptz))::int AS upcoming_events,
  count(c.id)::int AS check_ins,
  (count(DISTINCT c."userId") FILTER (
    WHERE c."userId" NOT IN (SELECT id FROM buzz_user WHERE email LIKE '%@removed.invalid')))::int AS with_check_ins,
  (count(c.id) FILTER (WHERE c."checkedInAt" >= @since::timestamptz))::int AS check_ins_since,
  (count(c.id) FILTER (WHERE e."startsAt" < @now::timestamptz))::int AS past_check_ins
FROM buzz_event e
LEFT JOIN buzz_event_check_in c ON c."eventId" = e.id
WHERE e."archivedAt" IS NULL;

-- name: ChapterNextEvent :one
-- The soonest upcoming live event. currentCheckIns is counted from the rows,
-- not read from the column of that name, for the one event that is returned
-- (a LEFT JOIN with GROUP BY counted every upcoming event's before the LIMIT).
SELECT e.id, e.title, e."startsAt", e.location, e."checkInEnabled",
  n.current_check_ins, e."maxCheckIns"
FROM buzz_event e
CROSS JOIN LATERAL (
  SELECT count(*)::int AS current_check_ins FROM buzz_event_check_in c WHERE c."eventId" = e.id
) n
WHERE e."archivedAt" IS NULL AND e."startsAt" >= @now::timestamptz
ORDER BY e."startsAt" ASC
LIMIT 1;

-- name: ChapterAttendanceTotals :one
-- since is NULL for the whole history.
SELECT
  count(DISTINCT e.id)::int AS events,
  count(c.id)::int AS check_ins,
  count(DISTINCT c."userId")::int AS unique_members
FROM buzz_event e
LEFT JOIN buzz_event_check_in c ON c."eventId" = e.id
WHERE e."startsAt" < @now::timestamptz
  AND (sqlc.narg('since')::timestamptz IS NULL OR e."startsAt" >= sqlc.narg('since')::timestamptz)
  AND (
    e."checkInEnabled"
    OR e."pointsValue" > 0
    OR EXISTS (SELECT 1 FROM buzz_event_check_in any_check_in WHERE any_check_in."eventId" = e.id)
  )
  AND e."archivedAt" IS NULL;

-- name: ChapterAttendanceSeries :many
-- The newest 48 countable past events. The count runs for those 48 (a LEFT JOIN
-- with GROUP BY counted every countable event's before the LIMIT).
SELECT e.id, e.title, e."startsAt", n.check_ins
FROM buzz_event e
CROSS JOIN LATERAL (
  SELECT count(*)::int AS check_ins FROM buzz_event_check_in c WHERE c."eventId" = e.id
) n
WHERE e."startsAt" < @now::timestamptz
  AND (sqlc.narg('since')::timestamptz IS NULL OR e."startsAt" >= sqlc.narg('since')::timestamptz)
  AND (
    e."checkInEnabled"
    OR e."pointsValue" > 0
    OR EXISTS (SELECT 1 FROM buzz_event_check_in any_check_in WHERE any_check_in."eventId" = e.id)
  )
  AND e."archivedAt" IS NULL
ORDER BY e."startsAt" DESC
LIMIT 48;

-- name: ChapterTurnoutPast :many
-- The newest 48 countable past events, newest first, each check-in split into
-- a first-timer's (no live check-in strictly before it) and a returning
-- member's. An archived event counts for nothing, so it cannot make anyone
-- "returning". The member's earliest live check-in is computed once per member
-- in first_live: probed per check-in with a correlated NOT EXISTS, the event
-- table was re-scanned per row at a semester's volume.
SELECT e.id, e.title, e."startsAt",
  count(c.id)::int AS check_ins,
  (count(c.id) FILTER (WHERE c."checkedInAt" <= first_live.first_at))::int AS first_timers
FROM buzz_event e
LEFT JOIN buzz_event_check_in c ON c."eventId" = e.id
LEFT JOIN (
  SELECT ci."userId", min(ci."checkedInAt") AS first_at
  FROM buzz_event_check_in ci
  JOIN buzz_event ev ON ev.id = ci."eventId"
  WHERE ev."archivedAt" IS NULL
  GROUP BY ci."userId"
) first_live ON first_live."userId" = c."userId"
WHERE e."startsAt" < @now::timestamptz
  AND (sqlc.narg('since')::timestamptz IS NULL OR e."startsAt" >= sqlc.narg('since')::timestamptz)
  AND (
    e."checkInEnabled"
    OR e."pointsValue" > 0
    OR EXISTS (SELECT 1 FROM buzz_event_check_in any_check_in WHERE any_check_in."eventId" = e.id)
  )
  AND e."archivedAt" IS NULL
GROUP BY e.id
ORDER BY e."startsAt" DESC
LIMIT 48;

-- name: ChapterTurnoutUpcoming :many
-- The next 12 live events, soonest first, with their RSVPs.
SELECT e.id, e.title, e."startsAt", count(r."userId")::int AS rsvps
FROM buzz_event e
LEFT JOIN buzz_event_rsvp r ON r."eventId" = e.id
WHERE e."archivedAt" IS NULL AND e."startsAt" >= @now::timestamptz
GROUP BY e.id
ORDER BY e."startsAt" ASC
LIMIT 12;
