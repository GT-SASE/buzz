-- +goose Up

-- A position may have several winners, such as three Events Directors elected
-- on one ballot. Voters rank up to that many candidates and each choice is
-- worth points (internal/election/count.go). Both columns default to 1, so every
-- earlier position has one seat and every earlier ballot is one vote.
ALTER TABLE buzz_election_position
  ADD COLUMN seats integer NOT NULL DEFAULT 1 CHECK (seats BETWEEN 1 AND 10);

-- A ballot row still names no voter, and nothing records which rows were cast
-- together: points say only where the candidate stood on one ballot.
ALTER TABLE buzz_election_ballot
  ADD COLUMN points integer NOT NULL DEFAULT 1 CHECK (points >= 1);
