package election

import (
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func TestNominationArrivingAsVotingOpensIsRefused(t *testing.T) {
	// ports: election-nomination-race "refuses a nomination that arrives as voting opens"
	r := newRig(t)
	runner := r.member(t, "runner", 0)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{})

	err := whileFlipping(t, r.pool, e.ID, "voting", func() error { return nominate(runner, e.Positions[0], "Too late.") })

	rpctest.Refused(t, "the nomination", err, connect.CodeInvalidArgument, "Nominations are closed for this election.")
	if n := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE "positionId" = $1`, e.Positions[0]); n != 0 {
		t.Errorf("candidates = %d, want 0", n)
	}
}

func TestWithdrawalArrivingAsVotingOpensIsRefused(t *testing.T) {
	// ports: election-nomination-race "refuses a withdrawal that arrives as voting opens"
	r := newRig(t)
	runner := r.member(t, "runner", 0)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{})
	nominated := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: e.Positions[0], Statement: "Staying in."})

	err := whileFlipping(t, r.pool, e.ID, "voting", func() error {
		return try(runner.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: nominated.Id})
	})

	rpctest.Refused(t, "the withdrawal", err, connect.CodeInvalidArgument, "Nominations are closed. Ask an officer.")
	if n := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE id = $1`, nominated.Id); n != 1 {
		t.Errorf("the candidacy rows = %d, want it kept", n)
	}
}

func TestBallotArrivingAsVotingClosesIsRefusedAndRecordsNothing(t *testing.T) {
	// ports: elections-v2 "a vote racing the phase flip refuses, and records nothing, for a ballot that arrives as voting closes"
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)

	err := whileFlipping(t, r.pool, e.ID, "closed", func() error { return vote(voter, e.Positions[0], e.Candidates[0]) })

	rpctest.Refused(t, "the ballot", err, connect.CodeInvalidArgument, "Voting is not open for this election.")
	if r.ballots(t, e.Positions[0]) != 0 || r.voters(t, e.Positions[0]) != 0 {
		t.Errorf("ballots %d and voters %d, want nothing recorded", r.ballots(t, e.Positions[0]), r.voters(t, e.Positions[0]))
	}
}

func TestBallotForACandidateRejectedWhileItWasOnItsWayIsRefused(t *testing.T) {
	// The candidate is read under the election's lock, not before it: a candidate
	// an officer rejects (voting reopened to nominations, which needs that nobody
	// has voted, and opened again) after the request began must not get a ballot.
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)

	err := whileHolding(t, r.pool, e.ID, func() error { return vote(voter, e.Positions[0], e.Candidates[0]) },
		`UPDATE buzz_election_candidate SET status = 'rejected'
		 WHERE "positionId" IN (SELECT id FROM buzz_election_position WHERE "electionId" = $1)`)

	rpctest.Refused(t, "the ballot", err, connect.CodeInvalidArgument, "That candidate is not on this ballot.")
	if r.ballots(t, e.Positions[0]) != 0 || r.voters(t, e.Positions[0]) != 0 {
		t.Errorf("ballots %d and voters %d, want nothing recorded", r.ballots(t, e.Positions[0]), r.voters(t, e.Positions[0]))
	}
}

func TestEveryAcknowledgedBallotIsCountedAndNoneAfterTheClose(t *testing.T) {
	// ports: elections-v2 "a vote racing the phase flip counts every ballot that returned success and none after the close"
	r := newRig(t)
	r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	var voters []string
	for i := range 12 {
		id := "storm-" + string(rune('a'+i))
		r.member(t, id, 1)
		voters = append(voters, id)
	}
	r.open(t, e.ID)

	outcomes := make([]error, len(voters))
	var wg sync.WaitGroup
	for i, id := range voters {
		wg.Go(func() { outcomes[i] = vote(r.client(id), e.Positions[0], e.Candidates[0]) })
	}
	wg.Go(func() {
		time.Sleep(15 * time.Millisecond)
		if err := r.advance(t, e.ID, flow.Closed); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()

	accepted := 0
	for _, err := range outcomes {
		if err == nil {
			accepted++
		}
	}
	// Whatever the interleaving: what was acknowledged is exactly what is
	// counted, voters and ballots agree, and the election ended closed.
	if got := r.ballots(t, e.Positions[0]); got != accepted {
		t.Errorf("ballots = %d, acknowledged = %d", got, accepted)
	}
	if got := r.voters(t, e.Positions[0]); got != accepted {
		t.Errorf("voters = %d, acknowledged = %d", got, accepted)
	}
	if got := r.phase(t, e.ID); got != "closed" {
		t.Errorf("phase = %q, want closed", got)
	}
	// And nothing is accepted once it is closed.
	if err := vote(r.client(voters[0]), e.Positions[0], e.Candidates[0]); err == nil {
		t.Error("a ballot was accepted after the close")
	}
	if got := r.ballots(t, e.Positions[0]); got != accepted {
		t.Errorf("ballots after the close = %d, want %d", got, accepted)
	}
}

func TestBallotsAfterTheClosingTimeAreRefused(t *testing.T) {
	// ports: elections-v2 "a vote racing the phase flip refuses ballots after the closing time, whether or not anything has flipped the phase yet"
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)
	r.exec(t, `UPDATE buzz_election SET "closesAt" = now() - interval '1 second' WHERE id = $1`, e.ID)

	rpctest.Refused(t, "the ballot", vote(voter, e.Positions[0], e.Candidates[0]), connect.CodeInvalidArgument, "Voting is not open for this election.")

	if r.ballots(t, e.Positions[0]) != 0 {
		t.Error("a ballot was recorded after the closing time")
	}
	// The refused request also closed it: the lazy flip, not the cron.
	if got := r.phase(t, e.ID); got != "closed" {
		t.Errorf("phase = %q, want closed", got)
	}
}

func TestSecondVoteIsRefusedHoweverManyArriveTogether(t *testing.T) {
	// ports: elections-v2 "the secret ballot refuses a second vote on a position, however many arrive together"
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)

	outcomes := make([]error, 6)
	var wg sync.WaitGroup
	for i := range outcomes {
		wg.Go(func() { outcomes[i] = vote(voter, e.Positions[0], e.Candidates[0]) })
	}
	wg.Wait()

	ok := 0
	for _, err := range outcomes {
		switch {
		case err == nil:
			ok++
		case code(err) == connect.CodeAlreadyExists || code(err) == connect.CodeResourceExhausted:
			// A rate limit may refuse some before they reach the table.
		default:
			t.Errorf("a repeated vote answered %v, want already_exists", err)
		}
	}
	if ok != 1 {
		t.Errorf("votes acknowledged = %d, want exactly 1", ok)
	}
	if r.ballots(t, e.Positions[0]) != 1 || r.voters(t, e.Positions[0]) != 1 {
		t.Errorf("ballots %d and voters %d, want 1 and 1", r.ballots(t, e.Positions[0]), r.voters(t, e.Positions[0]))
	}
}

func TestOneMemberVotesOnEveryPositionOnce(t *testing.T) {
	// A member has one ballot per position, not one per election.
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Positions: []string{"President", "Treasurer"}, Candidates: []string{"runner"}})
	r.exec(t, `INSERT INTO buzz_election_candidate ("positionId", "userId", statement, status) VALUES ($1, 'runner', 'Treasury', 'approved')`, e.Positions[1])
	var second string
	if err := r.pool.QueryRow(t.Context(), `SELECT id FROM buzz_election_candidate WHERE "positionId" = $1`, e.Positions[1]).Scan(&second); err != nil {
		t.Fatal(err)
	}
	r.open(t, e.ID)

	for position, candidate := range map[string]string{e.Positions[0]: e.Candidates[0], e.Positions[1]: second} {
		if err := vote(voter, position, candidate); err != nil {
			t.Errorf("vote on %s: %v", position, err)
		}
	}
	if !slices.Equal([]int{r.voters(t, e.Positions[0]), r.voters(t, e.Positions[1])}, []int{1, 1}) {
		t.Error("each position should hold one voter row for the member")
	}
}
