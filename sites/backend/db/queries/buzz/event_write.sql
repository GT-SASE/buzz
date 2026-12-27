-- The officer's writes of packages/api/src/routers/event.ts, and the waitlist
-- promotion of waitlist.ts that an edit can cause. Every UPDATE sets
-- "updatedAt", as Drizzle's $onUpdate did.
--
-- The member's writes (checkIn, rsvp and cancelRsvp, the last queries below) take
-- the event row first (EventLockMany, FOR UPDATE), as waitlist.ts's lockEvent and
-- checkIn do, and only then the rows that hang off it, so a TypeScript writer and
-- a Go one queue on the same row in the same order. The one exception is a
-- check-in at an event with no seats, which takes it FOR SHARE (EventLockShared).
--
-- The check-in key (checkInCode) is a bearer credential. The queries that write
-- or return it are named in security_test.go: EventInsert, EventLockMany and
-- EventLockShared (whole rows, which a handler never copies the key out of),
-- EventRekey and EventPresentKey.

-- name: EventInsert :one
-- One event. A key that is already taken (or any other conflict) inserts nothing
-- and returns no row, so the caller draws another.
INSERT INTO buzz_event (title, description, location, "startsAt", "pointsValue", "checkInCode", "maxCheckIns", "createdById", "updatedAt")
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
ON CONFLICT DO NOTHING
RETURNING *;

-- name: NewSeriesID :one
SELECT gen_random_uuid()::text;

-- name: EventSeriesAdd :exec
-- Every occurrence of a new series, at its place in the list, counted from 0.
INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position")
SELECT t.event_id, @series_id::text, @cadence::text, (t.place - 1)::int
FROM unnest(@event_ids::text[]) WITH ORDINALITY AS t(event_id, place);

-- name: EventSeriesIDsFrom :many
-- The events of a series at or after a position, the one at it included.
SELECT "eventId" FROM buzz_event_series_member
WHERE "seriesId" = @series_id AND "position" >= @position;

-- name: EventLockMany :many
-- The events an edit reaches, locked together and in one order, so two officers
-- editing the same series queue rather than deadlock.
SELECT * FROM buzz_event
WHERE id = ANY(@ids::text[])
ORDER BY "startsAt" ASC, id ASC
FOR UPDATE;

-- name: EventSavesLanded :many
-- Which of the actor's saves with these ids have landed on this event, and how
-- many events each wrote. The caller holds the event's row, so a send still in
-- flight has committed. Reads buzz_audit_log_actor_at_idx.
SELECT (after->>'saveId')::text AS save_id, action, coalesce((after->>'occurrences')::int, 1)::int AS occurrences
FROM buzz_audit_log
WHERE "actorId" = @actor_id AND at > now() - interval '7 days'
  AND action IN ('event.update', 'event.update_series')
  AND "targetId" = @event_id::text AND after->>'saveId' = ANY(@save_ids::text[]);

-- name: EventLockShared :one
-- The event of a check-in at an event with no seats, locked FOR SHARE: scans
-- share it, so a crowd is admitted side by side, while an officer's close,
-- archive or re-price (an UPDATE) still waits and the next scan reads the
-- result. Postgres lets a new FOR SHARE ahead of a waiting UPDATE, so during a
-- rush that wait lasts until the rush drains (about a second for 150 scans),
-- not just until the scans in flight end. An event with seats takes EventLockMany instead:
-- its counter is read and then written, so only one scan may hold it.
SELECT * FROM buzz_event
WHERE id = $1
FOR SHARE;

-- name: EventEditMany :many
-- The form of every event an edit wrote, in one statement. @edits is a JSON array
-- with one object for each event, as it should be: id, title, description,
-- location, startsAt, pointsValue and maxCheckIns, null where there is none. A
-- later occurrence is written with its own values for what the edit did not
-- change. An event with seats has its counter recounted from the check-ins that
-- exist (the caller holds its row, so none arrive meanwhile), and one without
-- keeps it. Answers the rows as they are now, in no order.
UPDATE buzz_event e SET
  title = v.title,
  description = v.description,
  location = v.location,
  "startsAt" = v."startsAt",
  "pointsValue" = v."pointsValue",
  "maxCheckIns" = v."maxCheckIns",
  "currentCheckIns" = CASE WHEN v."maxCheckIns" IS NULL THEN e."currentCheckIns"
    ELSE (SELECT count(*)::int FROM buzz_event_check_in c WHERE c."eventId" = e.id) END,
  "updatedAt" = now()
FROM jsonb_to_recordset(@edits::jsonb) AS v(
  id text, title text, description text, location text,
  "startsAt" timestamptz, "pointsValue" int, "maxCheckIns" int
)
WHERE e.id = v.id
RETURNING e.*;

-- name: EventStartsAt :one
SELECT "startsAt" FROM buzz_event WHERE id = $1;

-- name: EventSetCheckIn :one
UPDATE buzz_event SET "checkInEnabled" = @enabled, "updatedAt" = now()
WHERE id = @id
RETURNING id, title, "checkInEnabled";

-- name: EventSetArchivedAt :one
-- Archives with a time, or restores with none.
UPDATE buzz_event SET "archivedAt" = sqlc.narg(archived_at), "updatedAt" = now()
WHERE id = @id
RETURNING *;

-- name: EventRekey :one
-- A new stored key: every code shown so far stops admitting people. A key that
-- is taken is a unique violation, and the caller draws another.
UPDATE buzz_event SET "checkInCode" = @check_in_code, "updatedAt" = now()
WHERE id = @id
RETURNING id, title;

-- name: EventPresentKey :one
-- What the projector's code is made of. Sent to nobody: PresentCode answers the
-- code, an officer's, never this.
SELECT id, "checkInCode" FROM buzz_event WHERE id = $1;

-- name: EventUserByEmail :one
-- The caller has lower-cased the address. lower(email) is what buzz_user_email_lower_idx
-- indexes and what makes an address unique, so this reads one index entry
-- instead of every user, and finds a member whose address was stored in capitals.
SELECT id, name, email FROM buzz_user WHERE lower(email) = lower(@email);

-- name: EventUserEmail :one
SELECT email FROM buzz_user WHERE id = $1;

-- name: EventAddManualCheckIn :exec
-- A unique violation is a member who is already checked in.
INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "actedByUserId")
VALUES (@event_id, @user_id, 'manual', @points_earned, @acted_by_user_id);

-- name: EventDropCheckIn :one
-- No row is a member who was not checked in.
DELETE FROM buzz_event_check_in
WHERE "eventId" = @event_id AND "userId" = @user_id
RETURNING id, "pointsEarned", method;

-- name: EventSetCurrent :exec
-- The counter of an event with seats.
UPDATE buzz_event SET "currentCheckIns" = @current_check_ins, "updatedAt" = now()
WHERE id = @id;

-- name: EventRsvpTotal :one
SELECT count(*)::int FROM buzz_event_rsvp WHERE "eventId" = $1;

-- name: EventWaitlistHead :many
-- Who is next in line, first in line first. Missing before the waitlist
-- migration. A row of a member who holds a seat already is inert: an RSVP once
-- left the place in line behind, and such a row is neither counted nor promoted.
SELECT w."userId" AS id, u.email
FROM buzz_event_waitlist w
JOIN buzz_user u ON u.id = w."userId"
WHERE w."eventId" = @event_id
  AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId")
ORDER BY w."createdAt" ASC, w."userId" ASC
LIMIT @max_rows;

-- name: EventWaitlistDrop :exec
DELETE FROM buzz_event_waitlist
WHERE "eventId" = @event_id AND "userId" = ANY(@user_ids::text[]);

-- name: EventRsvpAdd :execrows
-- Seats for members, all joined at one moment: the ones moved off the waitlist,
-- and the member who RSVPs, who is the one the count says was added. The caller
-- cuts the moment to the millisecond, as a JavaScript Date is, so the waitlist
-- place of a TypeScript row counts it the same.
INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
SELECT @event_id::text, u, @at::timestamptz FROM unnest(@user_ids::text[]) AS u
ON CONFLICT DO NOTHING;

-- name: EventPromoteWaitlists :many
-- EventRsvpTotal, EventWaitlistHead, EventWaitlistDrop and EventRsvpAdd for many
-- events at once: each event's line is moved up onto its free seats, first in
-- line first, as many as the seats the event has left (all of them for an
-- event with no limit), never more than @max_rows. Answers who moved, by event
-- and in line order. The caller asks only for events that are neither archived
-- nor started.
WITH picked AS (
  SELECT e.id AS event_id, w."userId" AS user_id, w."createdAt" AS created_at, w.email
  FROM buzz_event e
  CROSS JOIN LATERAL (
    SELECT q."userId", q."createdAt", u.email
    FROM buzz_event_waitlist q
    JOIN buzz_user u ON u.id = q."userId"
    WHERE q."eventId" = e.id
      AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = q."eventId" AND r."userId" = q."userId")
    ORDER BY q."createdAt" ASC, q."userId" ASC
    LIMIT CASE WHEN e."maxCheckIns" IS NULL THEN @max_rows::int
      ELSE least(@max_rows::int, greatest(e."maxCheckIns" - (SELECT count(*)::int FROM buzz_event_rsvp t WHERE t."eventId" = e.id), 0)) END
  ) w
  WHERE e.id = ANY(@event_ids::text[])
), dropped AS (
  DELETE FROM buzz_event_waitlist d USING picked p
  WHERE d."eventId" = p.event_id AND d."userId" = p.user_id
), added AS (
  INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
  SELECT event_id, user_id, @at::timestamptz FROM picked
  ON CONFLICT DO NOTHING
)
SELECT event_id, user_id AS id, email FROM picked ORDER BY event_id, created_at, user_id;

-- name: EventRsvpRecipientsOf :many
-- Who RSVPed to each of the events: the members told when events change or are
-- cancelled, read once for a whole series.
SELECT r."eventId" AS event_id, u.id, u.email
FROM buzz_event_rsvp r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."eventId" = ANY(@event_ids::text[]);

-- name: EventCheckInExists :one
SELECT EXISTS (SELECT 1 FROM buzz_event_check_in WHERE "eventId" = $1 AND "userId" = $2);

-- name: EventAddCodeCheckIn :exec
-- The points are the event's at this moment and are never recomputed. A unique
-- violation is a member who is already checked in.
INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned")
VALUES (@event_id, @user_id, 'code', @points_earned);

-- name: EventRsvpExists :one
SELECT EXISTS (SELECT 1 FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2);

-- name: EventRsvpDrop :execrows
DELETE FROM buzz_event_rsvp WHERE "eventId" = @event_id AND "userId" = @user_id;

-- name: EventWaitlistJoin :exec
-- The place in line, at the millisecond a JavaScript Date holds, so the place the
-- TypeScript counts for this row is the one Go counts.
INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt")
VALUES (@event_id, @user_id, @at)
ON CONFLICT DO NOTHING;

-- name: EventWaitlistJoinedAt :one
SELECT "createdAt" FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = $2;

-- name: EventWaitlistLeave :exec
DELETE FROM buzz_event_waitlist WHERE "eventId" = $1 AND "userId" = $2;

-- name: EventWaitlistOthers :one
-- How many members besides this one are waiting for a seat: a newcomer does not
-- take a free seat ahead of them. Missing before the waitlist migration. A row of
-- a member who holds a seat already is not waiting (see EventWaitlistHead).
SELECT count(*)::int FROM buzz_event_waitlist w
WHERE w."eventId" = $1 AND w."userId" <> $2
  AND NOT EXISTS (SELECT 1 FROM buzz_event_rsvp r WHERE r."eventId" = w."eventId" AND r."userId" = w."userId");

-- name: EventIDsHeldBy :many
-- Every event a member has a seat or a place in line for.
SELECT "eventId" FROM buzz_event_rsvp r WHERE r."userId" = @user_id
UNION
SELECT "eventId" FROM buzz_event_waitlist w WHERE w."userId" = @user_id;

-- name: EventFeedbackSave :exec
-- A member's answer for an event; a second one replaces the first.
INSERT INTO buzz_event_feedback ("eventId", "userId", rating, comment)
VALUES (@event_id, @user_id, @rating, sqlc.narg(comment))
ON CONFLICT ("eventId", "userId") DO UPDATE SET
  rating = EXCLUDED.rating, comment = EXCLUDED.comment, "updatedAt" = now();
