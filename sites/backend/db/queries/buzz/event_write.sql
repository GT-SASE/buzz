-- The officer's writes of packages/api/src/routers/event.ts. Every UPDATE sets
-- "updatedAt", as Drizzle's $onUpdate did.
--
-- The member's writes (checkIn, rsvp and cancelRsvp, the last queries below) take
-- the event row first (EventLockMany, FOR UPDATE), and only then the rows that
-- hang off it, so every writer queues on the same row in the same order. The one
-- exception is a check-in by code, which takes it FOR SHARE (EventLockShared).
--
-- The check-in key (checkInCode) is a bearer credential. The queries that write
-- or return it are named in security_test.go: EventInsert, EventLockMany and
-- EventLockShared (whole rows, which a handler never copies the key out of),
-- EventRekey and EventPresentKey.

-- name: EventInsert :one
-- One event. A key that is already taken (or any other conflict) inserts nothing
-- and returns no row, so the caller draws another.
INSERT INTO buzz_event (title, description, location, "startsAt", "pointsValue", "checkInCode", "createdById", "updatedAt")
VALUES ($1, $2, $3, $4, $5, $6, $7, now())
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
-- The event of a check-in by code, locked FOR SHARE: scans share it, so a crowd
-- is admitted side by side, while an officer's close, archive or re-price (an
-- UPDATE) still waits and the next scan reads the result. Postgres lets a new FOR
-- SHARE ahead of a waiting UPDATE, so during a rush that wait lasts until the
-- rush drains (about a second for 150 scans), not just until the scans in flight
-- end.
SELECT * FROM buzz_event
WHERE id = $1
FOR SHARE;

-- name: EventEditMany :many
-- The form of every event an edit wrote, in one statement. @edits is a JSON array
-- with one object for each event, as it should be: id, title, description,
-- location, startsAt and pointsValue, null where there is none. A later
-- occurrence is written with its own values for what the edit did not change.
-- Answers the rows as they are now, in no order.
UPDATE buzz_event e SET
  title = v.title,
  description = v.description,
  location = v.location,
  "startsAt" = v."startsAt",
  "pointsValue" = v."pointsValue",
  "updatedAt" = now()
FROM jsonb_to_recordset(@edits::jsonb) AS v(
  id text, title text, description text, location text,
  "startsAt" timestamptz, "pointsValue" int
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

-- name: EventRsvpRecipientsOf :many
-- Who RSVPed to each of the events: the members told when events change or are
-- cancelled, read once for a whole series.
SELECT r."eventId" AS event_id, u.id, u.email
FROM buzz_event_rsvp r
JOIN buzz_user u ON u.id = r."userId"
WHERE r."eventId" = ANY(@event_ids::text[]);

-- name: EventAddCodeCheckIn :exec
-- The points are the event's at this moment and are never recomputed. A unique
-- violation is a member who is already checked in.
INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned")
VALUES (@event_id, @user_id, 'code', @points_earned);

-- name: EventRsvpExists :one
SELECT EXISTS (SELECT 1 FROM buzz_event_rsvp WHERE "eventId" = $1 AND "userId" = $2);

-- name: EventRsvpAdd :execrows
-- The member's RSVP, at the caller's clock. A repeat adds nothing.
INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt")
VALUES (@event_id, @user_id, @at)
ON CONFLICT DO NOTHING;

-- name: EventRsvpDrop :execrows
DELETE FROM buzz_event_rsvp WHERE "eventId" = @event_id AND "userId" = @user_id;

-- name: EventFeedbackSave :exec
-- A member's answer for an event; a second one replaces the first.
INSERT INTO buzz_event_feedback ("eventId", "userId", rating, comment)
VALUES (@event_id, @user_id, @rating, sqlc.narg(comment))
ON CONFLICT ("eventId", "userId") DO UPDATE SET
  rating = EXCLUDED.rating, comment = EXCLUDED.comment, "updatedAt" = now();
