-- +goose Up

-- A position may have several winners, such as three Events Directors elected
-- on one ballot. Voters rank up to that many candidates and each choice is
-- worth points (internal/election/count.go). Every earlier position has one
-- seat and every earlier ballot is one vote.
ALTER TABLE buzz_election_position
  ADD COLUMN seats integer NOT NULL DEFAULT 1 CHECK (seats BETWEEN 1 AND 10);

-- A ballot row still names no voter, and once the election is closed nothing
-- records which rows were cast together: points say only where the candidate
-- stood on one ballot.
ALTER TABLE buzz_election_ballot
  ADD COLUMN points integer NOT NULL DEFAULT 1 CHECK (points >= 1);

-- That default was for the rows already there. The previous version writes
-- ballots without points, during a deploy or after a rollback, and rewrites all
-- of an election's ballots when it closes. On a position with one seat such a
-- ballot is one point. On one with several it would flatten the ranking, so it
-- is refused and the ballots stay as they are.
ALTER TABLE buzz_election_ballot ALTER COLUMN points DROP DEFAULT;

-- +goose StatementBegin
CREATE FUNCTION buzz_election_ballot_points() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.points IS NULL THEN
    IF EXISTS (SELECT 1 FROM buzz_election_position WHERE id = NEW."positionId" AND seats > 1) THEN
      RAISE EXCEPTION 'a ballot on a position with several seats needs its points';
    END IF;
    NEW.points := 1;
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

-- Nobody calls it directly. A trigger fires without EXECUTE on its function,
-- which is checked only when the trigger is created, by its owner.
REVOKE ALL ON FUNCTION buzz_election_ballot_points() FROM PUBLIC;

CREATE TRIGGER buzz_election_ballot_points BEFORE INSERT ON buzz_election_ballot
  FOR EACH ROW EXECUTE FUNCTION buzz_election_ballot_points();
