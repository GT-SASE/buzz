-- +goose Up
--
-- Two indexes that a query was written for and the schema lacked. Both tables
-- grow for good, so the cost of a read that cannot use an index grows with them.

-- ElectionRollsOf asks which elections list a member ("userId" = $1), on every
-- election page view. The roll's primary key is ("electionId", "userId"), which
-- cannot find a member without reading the whole index: PostgreSQL 18 skips between
-- the few electionIds, 17 and older read every entry (or the whole table).
CREATE INDEX IF NOT EXISTS buzz_election_roll_user_idx ON public.buzz_election_roll USING btree ("userId");

-- Leaderboard sums the ledger rows of the events of one semester, on the portal
-- home and the leaderboard page. With only ("eventId") to go by, the planner reads
-- the whole ledger and hashes it against the semester's events. Carrying what the
-- query reads (userId, delta, source, at) lets it visit just those events' rows,
-- from the index alone. It replaces buzz_points_ledger_event_idx, which it serves
-- the same way, so the ledger still has one index on the event.
CREATE INDEX IF NOT EXISTS buzz_points_ledger_event_cover_idx ON public.buzz_points_ledger USING btree ("eventId") INCLUDE ("userId", delta, source, at);
DROP INDEX IF EXISTS public.buzz_points_ledger_event_idx;
