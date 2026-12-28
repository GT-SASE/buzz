-- name: EventListPage :many
-- The officer's list: every event with its check-in count in one query. The
-- count runs for the events of the page only (a LEFT JOIN with GROUP BY counted
-- every check-in of every event before the LIMIT), and an event nobody attended
-- is 0, as count(*) of no rows is.
SELECT
  e.id, e.title, e.description, e.location, e."startsAt", e."pointsValue",
  e."checkInEnabled", e."maxCheckIns", e."archivedAt",
  n.attendees
FROM buzz_event e
CROSS JOIN LATERAL (
  SELECT count(*)::int AS attendees FROM buzz_event_check_in c WHERE c."eventId" = e.id
) n
ORDER BY e."startsAt" DESC
LIMIT $1 OFFSET $2;

-- name: EventCount :one
SELECT count(*)::int FROM buzz_event;

-- name: EventSeriesOf :many
-- Which series each event belongs to. Missing before the series migration.
SELECT "eventId", "seriesId", cadence, "position"
FROM buzz_event_series_member
WHERE "eventId" = ANY(@event_ids::text[]);

-- name: EventDetailByID :one
-- Every column of the event but checkInCode, the bearer credential.
SELECT
  id, title, description, location, "startsAt", "pointsValue", "checkInEnabled",
  "maxCheckIns", "currentCheckIns", "archivedAt", "createdById", "createdAt", "updatedAt"
FROM buzz_event
WHERE id = $1;

-- name: EventRoster :many
-- A removed account stays on the door list, so it adds up to the count, with no
-- address.
SELECT c."userId", u.name,
  (CASE WHEN u.email LIKE '%@removed.invalid' THEN '' ELSE u.email END)::text AS email, c.method, c."pointsEarned", c."checkedInAt"
FROM buzz_event_check_in c
JOIN buzz_user u ON u.id = c."userId"
WHERE c."eventId" = $1
ORDER BY c."checkedInAt" DESC
LIMIT $2 OFFSET $3;

-- name: EventRosterCount :one
SELECT count(*)::int FROM buzz_event_check_in WHERE "eventId" = $1;

-- name: EventRsvpList :many
SELECT r."userId", u.name, u.email, r."createdAt"
FROM buzz_event_rsvp r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."eventId" = $1
ORDER BY r."createdAt" ASC;

-- name: EventWaitlistList :many
-- In line order. Missing before the waitlist migration. A row of a member who
-- holds a seat is inert (see EventWaitlistHead), and they are listed as going.
SELECT w."userId", u.name, u.email, w."createdAt"
FROM buzz_event_waitlist w
JOIN buzz_user u ON u.id = w."userId"
WHERE w."eventId" = $1
  AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")
ORDER BY w."createdAt" ASC, w."userId" ASC;

-- name: EventTitleByID :one
SELECT id, title FROM buzz_event WHERE id = $1;

-- name: EventExportRows :many
-- The door list of one event for the CSV, capped by the caller. A removed
-- account stays, as on EventRoster, so the file adds up to the count.
SELECT c."userId", u.name,
  (CASE WHEN u.email LIKE '%@removed.invalid' THEN '' ELSE u.email END)::text AS email, c.method, c."pointsEarned", c."checkedInAt"
FROM buzz_event_check_in c
JOIN buzz_user u ON u.id = c."userId"
WHERE c."eventId" = $1
ORDER BY c."checkedInAt" DESC
LIMIT $2;

-- name: EventAttendedBy :many
-- What a member has attended that still counts, newest first. The member is
-- the caller, never a request field. The last three columns are the totals of
-- every such check-in, as EventTotalsFor counts them: the window functions run
-- before LIMIT, so they cover rows the list cuts, and the same three values
-- come on every row. A member with no rows has none to read, and no check-ins.
SELECT e.id, e.title, e.location, e."startsAt", c."pointsEarned", c.method, c."checkedInAt",
  (count(*) OVER ())::int AS total_events,
  coalesce(sum(c."pointsEarned") OVER (), 0)::int AS total_points,
  min(c."checkedInAt") OVER () AS member_since
FROM buzz_event_check_in c
JOIN buzz_event e ON e.id = c."eventId"
WHERE c."userId" = $1 AND e."archivedAt" IS NULL
ORDER BY c."checkedInAt" DESC
LIMIT 100;

-- name: EventTotalsFor :one
-- One aggregate row over the events that still count. min() has no static
-- type, so memberSince goes through aggregates.AsDate.
SELECT
  count(*)::int AS total_events,
  coalesce(sum(c."pointsEarned"), 0)::int AS total_points,
  min(c."checkedInAt") AS member_since
FROM buzz_event_check_in c
JOIN buzz_event e ON e.id = c."eventId"
WHERE c."userId" = $1 AND e."archivedAt" IS NULL;

-- name: EventRsvpedAmong :many
-- Which of the given events the member has RSVPed to.
SELECT "eventId" FROM buzz_event_rsvp
WHERE "userId" = $1 AND "eventId" = ANY(@event_ids::text[]);

-- name: EventUpcomingFor :many
-- Events still open to the member, marked with whether they went or RSVPed, and
-- where they stand at its seats. taken is the RSVPs so far, counted for a capped
-- event only (0 for the rest). waitlist_place is the member's place in line, 1
-- for next, or 0 when they are not waiting: an event without seats has no line,
-- and a row left behind by a seat the member holds is not a place in line. The
-- line ahead is EventWaitlistAhead's count. The list is the next 80, and any
-- later one the member has an RSVP or a waitlist place on. A reminder is a
-- campus listing, as public.sql has it.
SELECT
  e.id, e.title, e.description, e.location, e."startsAt", e."pointsValue",
  e."checkInEnabled", e."maxCheckIns",
  (e."pointsValue" = 0 AND NOT e."checkInEnabled" AND NOT EXISTS (
    SELECT 1 FROM buzz_event_check_in x WHERE x."eventId" = e.id))::boolean AS reminder,
  c."checkedInAt" AS attended_at,
  r."createdAt" AS rsvped_at,
  CASE WHEN e."maxCheckIns" IS NOT NULL
    THEN (SELECT count(*) FROM buzz_event_rsvp t WHERE t."eventId" = e.id)
    ELSE 0 END::int AS taken,
  CASE WHEN w."userId" IS NOT NULL
    THEN (SELECT greatest(count(*), 1) FROM buzz_event_waitlist a
          WHERE a."eventId" = e.id AND a."createdAt" <= w."createdAt"
            AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp s WHERE s."eventId" = a."eventId" AND s."userId" = a."userId"))
    ELSE 0 END::int AS waitlist_place
FROM buzz_event e
LEFT JOIN buzz_event_check_in c ON c."eventId" = e.id AND c."userId" = $1
LEFT JOIN buzz_event_rsvp r ON r."eventId" = e.id AND r."userId" = $1
LEFT JOIN buzz_event_waitlist w ON w."eventId" = e.id AND w."userId" = $1
  AND e."maxCheckIns" IS NOT NULL AND r."userId" IS NULL
WHERE e."archivedAt" IS NULL AND e."startsAt" >= @cutoff::timestamptz
  AND (r."userId" IS NOT NULL OR w."userId" IS NOT NULL OR e.id IN (
    SELECT n.id FROM buzz_event n
    WHERE n."archivedAt" IS NULL AND n."startsAt" >= @cutoff::timestamptz
    ORDER BY n."startsAt" ASC
    LIMIT 80))
ORDER BY e."startsAt" ASC;

-- name: EventSemesterPoints :one
-- This semester's attendance from the points ledger: the attendance rows net of
-- removals, on events that are not archived, in the window the event started
-- in. The leaderboard builds its totals from the same definition.
SELECT
  coalesce(sum(l.delta), 0)::int AS points,
  coalesce(sum(CASE WHEN l.source = 'check_in_removed' THEN -1 ELSE 1 END), 0)::int AS events
FROM buzz_points_ledger l
JOIN buzz_event e ON e.id = l."eventId"
WHERE l."userId" = $1
  AND l.source IN ('check_in', 'manual_check_in', 'check_in_removed')
  AND e."archivedAt" IS NULL
  AND e."startsAt" >= @window_from::timestamptz
  AND e."startsAt" < @window_to::timestamptz;

-- name: EventSeatStates :many
-- Where the member stands at each of the given events that exist: the seats, the
-- seat they hold (going), and taken and waitlist_place as EventUpcomingFor has
-- them. Not a place left behind by a seat the member holds.
SELECT
  e.id, e."maxCheckIns",
  (r."userId" IS NOT NULL)::bool AS going,
  CASE WHEN e."maxCheckIns" IS NOT NULL
    THEN (SELECT count(*) FROM buzz_event_rsvp t WHERE t."eventId" = e.id)
    ELSE 0 END::int AS taken,
  CASE WHEN w."userId" IS NOT NULL
    THEN (SELECT greatest(count(*), 1) FROM buzz_event_waitlist a
          WHERE a."eventId" = e.id AND a."createdAt" <= w."createdAt"
            AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp s WHERE s."eventId" = a."eventId" AND s."userId" = a."userId"))
    ELSE 0 END::int AS waitlist_place
FROM buzz_event e
LEFT JOIN buzz_event_rsvp r ON r."eventId" = e.id AND r."userId" = $1
LEFT JOIN buzz_event_waitlist w ON w."eventId" = e.id AND w."userId" = $1
  AND e."maxCheckIns" IS NOT NULL AND r."userId" IS NULL
WHERE e.id = ANY(@event_ids::text[])
ORDER BY e.id;

-- name: EventWaitlistAhead :one
-- How many joined at or before a moment: 1 is next in line. A member who holds
-- a seat is not in line.
SELECT count(*)::int FROM buzz_event_waitlist w
WHERE w."eventId" = $1 AND w."createdAt" <= @joined_at::timestamptz
  AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId");

-- name: EventByCheckInKey :one
-- The event a code's key belongs to. Every column the door needs, never sent on.
-- maxCheckIns is read without a lock, so it only picks the lock CheckIn takes.
SELECT id, title, "startsAt", location, "pointsValue", "checkInCode", "checkInEnabled", "archivedAt", "maxCheckIns"
FROM buzz_event
WHERE "checkInCode" = $1;

-- name: EventFeedbackPending :many
-- What a member checked in to and has not rated, among the events that started
-- between the two times (feedback.go: those still taking feedback), newest
-- first. Archived events are left out.
SELECT e.id, e.title, e."startsAt"
FROM buzz_event_check_in c
JOIN buzz_event e ON e.id = c."eventId"
WHERE c."userId" = @user_id AND e."archivedAt" IS NULL
  AND e."startsAt" BETWEEN @started_from::timestamptz AND @started_to::timestamptz
  AND NOT EXISTS (SELECT 1 FROM buzz_event_feedback f WHERE f."eventId" = e.id AND f."userId" = c."userId")
ORDER BY e."startsAt" DESC, e.id;

-- name: EventFeedbackGate :one
-- What feedbackRefusal decides from: the event, and whether the member checked
-- in to it.
SELECT e."startsAt", e."archivedAt",
  EXISTS (SELECT 1 FROM buzz_event_check_in c WHERE c."eventId" = e.id AND c."userId" = @user_id) AS attended
FROM buzz_event e
WHERE e.id = @event_id;

-- name: EventFeedbackAnswers :many
-- Every answer of an event and nothing of who gave it or when. Ordered by the
-- comment, which says nothing of the order they came in.
SELECT rating, comment FROM buzz_event_feedback
WHERE "eventId" = @event_id
ORDER BY comment;
