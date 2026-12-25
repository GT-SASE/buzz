// Positions several people win: a member ranks up to as many candidates as there
// are seats, and each choice is worth points.
package election

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

const (
	won  = buzzv1.CandidateOutcome_CANDIDATE_OUTCOME_WON
	tied = buzzv1.CandidateOutcome_CANDIDATE_OUTCOME_TIED
	lost = buzzv1.CandidateOutcome_CANDIDATE_OUTCOME_UNSPECIFIED
)

// directors is an election with an "Events Director" position of that many seats
// and a one-seat "Treasurer", with names standing for the first.
func (r rig) directors(t *testing.T, seats int, names ...string) electiontest.Election {
	t.Helper()
	for _, name := range names {
		rpctest.User(t, r.pool, name, "MEMBER")
	}
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Positions: []string{"Events Director", "Treasurer"}, Candidates: names})
	r.exec(t, `UPDATE buzz_election_position SET seats = $2 WHERE id = $1`, e.Positions[0], seats)
	return e
}

func rankVote(c buzzv1connect.ElectionServiceClient, position string, candidates ...string) error {
	return try(c.Vote, &buzzv1.ElectionServiceVoteRequest{PositionId: position, CandidateIds: candidates})
}

// results is each candidate's count and outcome on the first position, in the
// order of ids, as Current answers.
func results(t *testing.T, c buzzv1connect.ElectionServiceClient, e electiontest.Election) (totals []int32, outcomes []buzzv1.CandidateOutcome) {
	t.Helper()
	candidates := electionIn(t, currentOf(t, c), e.ID).Positions[0].Candidates
	for _, id := range e.Candidates {
		for _, candidate := range candidates {
			if candidate.Id == id {
				totals = append(totals, candidate.GetVotes())
				outcomes = append(outcomes, candidate.Outcome)
			}
		}
	}
	return totals, outcomes
}

func (r rig) finish(t *testing.T, id string) {
	t.Helper()
	for _, to := range []flow.Phase{flow.Closed, flow.Published} {
		if err := r.advance(t, id, to); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThreeWinARankedPosition(t *testing.T) {
	r := newRig(t)
	boss := r.officer(t, "boss")
	voters := []buzzv1connect.ElectionServiceClient{r.member(t, "v1", 1), r.member(t, "v2", 1), r.member(t, "v3", 1), r.member(t, "v4", 1)}
	e := r.directors(t, 3, "ada", "bo", "cy", "di")
	ada, bo, cy, di := e.Candidates[0], e.Candidates[1], e.Candidates[2], e.Candidates[3]
	position := e.Positions[0]
	r.open(t, e.ID)

	// Two rank three, two rank only one.
	for i, choices := range [][]string{{ada, bo, cy}, {bo, ada, di}, {ada}, {cy}} {
		if err := rankVote(voters[i], position, choices...); err != nil {
			t.Fatalf("voter %d: %v", i+1, err)
		}
	}
	stored := func() (rows, points int) {
		return r.ballots(t, position), r.count(t, `SELECT COALESCE(sum(points), 0) FROM buzz_election_ballot WHERE "positionId" = $1`, position)
	}
	if rows, points := stored(); rows != 8 || points != 18 || r.voters(t, position) != 4 {
		t.Fatalf("stored %d rows worth %d for %d voters, want 8, 18 and 4", rows, points, r.voters(t, position))
	}

	// The shuffle at close keeps what each row is worth.
	if err := r.advance(t, e.ID, flow.Closed); err != nil {
		t.Fatal(err)
	}
	if rows, points := stored(); rows != 8 || points != 18 {
		t.Fatalf("after close %d rows worth %d, want 8 and 18", rows, points)
	}
	officer := listed(t, boss, e.ID).Positions[0]
	if officer.Seats != 3 || officer.Voters != 4 {
		t.Errorf("officer sees %d seats and %d ballots, want 3 and 4", officer.Seats, officer.Voters)
	}

	res, err := boss.ExportTally(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceExportTallyRequest{ElectionId: e.ID}))
	if err != nil {
		t.Fatal(err)
	}
	rows := res.Msg.Rows
	if header := rows[0].AsSlice(); header[len(header)-1] != "Points" {
		t.Errorf("header = %v, want Points last", header)
	}
	// Candidates come by name, which none of these has, so find ada by address.
	found := 0
	for _, row := range rows[1:5] {
		cells := row.AsSlice()
		if cells[4] != "ada@gatech.edu" {
			continue
		}
		found++
		// Points alone: how many ballots named ada would tell how ada was ranked.
		if !slices.Equal(cells[5:], []any{"", "", float64(8)}) {
			t.Errorf("ada's row ends %v, want no ballot count or share, and 8 points", cells[5:])
		}
	}
	if found != 1 {
		t.Errorf("rows for ada = %d, want 1", found)
	}
	if turnout := rows[5].AsSlice(); !slices.Equal(turnout[5:], []any{float64(4), "", ""}) {
		t.Errorf("turnout row ends %v, want 4 ballots", turnout[5:])
	}

	if err := r.advance(t, e.ID, flow.Published); err != nil {
		t.Fatal(err)
	}
	totals, outcomes := results(t, voters[0], e)
	if !slices.Equal(totals, []int32{8, 5, 4, 1}) {
		t.Errorf("points = %v, want 8, 5, 4 and 1", totals)
	}
	if !slices.Equal(outcomes, []buzzv1.CandidateOutcome{won, won, won, lost}) {
		t.Errorf("outcomes = %v, want the first three", outcomes)
	}
}

func TestATieAcrossTheLastSeat(t *testing.T) {
	r := newRig(t)
	v1, v2 := r.member(t, "v1", 1), r.member(t, "v2", 1)
	e := r.directors(t, 2, "ada", "bo", "cy")
	ada, bo, cy := e.Candidates[0], e.Candidates[1], e.Candidates[2]
	r.open(t, e.ID)
	if err := rankVote(v1, e.Positions[0], ada, bo); err != nil {
		t.Fatal(err)
	}
	if err := rankVote(v2, e.Positions[0], ada, cy); err != nil {
		t.Fatal(err)
	}
	r.finish(t, e.ID)

	if _, outcomes := results(t, v1, e); !slices.Equal(outcomes, []buzzv1.CandidateOutcome{won, tied, tied}) {
		t.Errorf("outcomes = %v, want ada in and the others tied", outcomes)
	}
	// A removed account holds nothing, and is nobody's rival.
	r.exec(t, `UPDATE buzz_user SET email = 'removed-bo@removed.invalid' WHERE id = 'bo'`)
	if _, outcomes := results(t, v1, e); !slices.Equal(outcomes, []buzzv1.CandidateOutcome{won, lost, won}) {
		t.Errorf("outcomes with bo removed = %v, want ada and cy", outcomes)
	}
}

func TestRankedBallotsThatAreRefused(t *testing.T) {
	r := newRig(t)
	voter := r.member(t, "voter", 1)
	e := r.directors(t, 2, "ada", "bo", "cy")
	rpctest.User(t, r.pool, "tia", "MEMBER")
	var treasurer string
	if err := r.pool.QueryRow(t.Context(), `INSERT INTO buzz_election_candidate ("positionId", "userId", statement, status)
		VALUES ($1, 'tia', 's', 'approved') RETURNING id`, e.Positions[1]).Scan(&treasurer); err != nil {
		t.Fatal(err)
	}
	ada, bo, cy := e.Candidates[0], e.Candidates[1], e.Candidates[2]
	position := e.Positions[0]
	r.open(t, e.ID)

	rpctest.Refused(t, "the same one twice", rankVote(voter, position, ada, ada), connect.CodeInvalidArgument, "Rank each candidate only once.")
	rpctest.Refused(t, "more than the seats", rankVote(voter, position, ada, bo, cy), connect.CodeInvalidArgument, "Choose no more candidates than the position has seats.")
	rpctest.Refused(t, "another position's candidate", rankVote(voter, position, ada, treasurer), connect.CodeInvalidArgument, "That candidate is not on this ballot.")
	rpctest.Refused(t, "an old page's single choice", vote(voter, position, ada), connect.CodeInvalidArgument, "Reload the page to rank your choices.")
	violated(t, "no choice", rankVote(voter, position), "candidate_id")
	violated(t, "both fields", try(voter.Vote, &buzzv1.ElectionServiceVoteRequest{PositionId: position, CandidateId: ada, CandidateIds: []string{bo}}), "candidate_id")
	if r.ballots(t, position) != 0 || r.voters(t, position) != 0 {
		t.Fatalf("a refused ballot left %d rows and %d voters", r.ballots(t, position), r.voters(t, position))
	}

	if err := rankVote(voter, position, ada, bo); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "a second ballot", rankVote(voter, position, cy), connect.CodeAlreadyExists, "You already voted for this position.")
	if r.ballots(t, position) != 2 || r.voters(t, position) != 1 {
		t.Errorf("after a second ballot %d rows and %d voters, want 2 and 1", r.ballots(t, position), r.voters(t, position))
	}

	// One seat: a page from before candidate_ids still votes.
	if err := vote(voter, e.Positions[1], treasurer); err != nil {
		t.Errorf("a single choice on a one-seat position: %v", err)
	}
}

func TestTwoRankedBallotsAtOnceCountOnce(t *testing.T) {
	r := newRig(t)
	voter := r.member(t, "voter", 1)
	e := r.directors(t, 2, "ada", "bo")
	ada, bo := e.Candidates[0], e.Candidates[1]
	position := e.Positions[0]
	r.open(t, e.ID)

	start, done := make(chan struct{}), make(chan error, 2)
	for _, choices := range [][]string{{ada, bo}, {bo, ada}} {
		go func() {
			<-start
			done <- rankVote(voter, position, choices...)
		}()
	}
	close(start)
	first, second := <-done, <-done
	if (first == nil) == (second == nil) {
		t.Fatalf("answers %v and %v, want exactly one ballot accepted", first, second)
	}
	rpctest.Refused(t, "the other", cmp.Or(first, second), connect.CodeAlreadyExists, "You already voted for this position.")
	if r.ballots(t, position) != 2 || r.voters(t, position) != 1 {
		t.Errorf("stored %d rows and %d voters, want 2 and 1", r.ballots(t, position), r.voters(t, position))
	}
}

// The previous version writes ballots without points, during a deploy or after
// a rollback: a position with one seat takes such a ballot as one point, and one
// with several refuses it.
func TestBallotsWrittenWithoutPoints(t *testing.T) {
	r := newRig(t)
	e := r.directors(t, 2, "ada")
	rpctest.User(t, r.pool, "tia", "MEMBER")
	var treasurer string
	if err := r.pool.QueryRow(t.Context(), `INSERT INTO buzz_election_candidate ("positionId", "userId", statement, status)
		VALUES ($1, 'tia', 's', 'approved') RETURNING id`, e.Positions[1]).Scan(&treasurer); err != nil {
		t.Fatal(err)
	}
	insert := func(position, candidate string) error {
		_, err := r.pool.Exec(t.Context(), `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, position, candidate)
		return err
	}

	if err := insert(e.Positions[1], treasurer); err != nil {
		t.Fatalf("a ballot on a one-seat position: %v", err)
	}
	if n := r.count(t, `SELECT points FROM buzz_election_ballot WHERE "positionId" = $1`, e.Positions[1]); n != 1 {
		t.Errorf("points = %d, want 1", n)
	}
	if err := insert(e.Positions[0], e.Candidates[0]); err == nil || !strings.Contains(err.Error(), "needs its points") {
		t.Errorf("a ballot without points on two seats answered %v, want a refusal", err)
	}
	if n := r.ballots(t, e.Positions[0]); n != 0 {
		t.Errorf("ballots on two seats = %d, want none", n)
	}
}

func TestOfficersSetSeatsWhileNominating(t *testing.T) {
	r := newRig(t)
	boss := r.officer(t, "boss")
	rpctest.User(t, r.pool, "ada", "MEMBER")
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"ada"}})
	seats := func() (out []int32) {
		for _, p := range listed(t, boss, e.ID).Positions {
			out = append(out, p.Seats)
		}
		return out
	}

	added := do(t, boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "Events Director", Seats: new(int32(3))})
	if got := seats(); !slices.Equal(got, []int32{1, 3}) {
		t.Fatalf("seats = %v, want 1 and 3", got)
	}
	do(t, boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Events", Seats: new(int32(2))})
	// A page from before the field leaves the seats alone.
	do(t, boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Director"})
	if got := seats(); !slices.Equal(got, []int32{1, 2}) {
		t.Errorf("seats = %v, want 1 and 2", got)
	}
	logged := r.audits(t, "election.edit_positions", e.ID)
	if len(logged) != 3 || logged[0].After["seats"] != float64(3) || logged[1].Before["seats"] != float64(3) || logged[1].After["seats"] != float64(2) {
		t.Errorf("audit rows = %+v, want the change of seats on the second", logged)
	}

	for _, n := range []int32{0, 11} {
		violated(t, "seats out of range", try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Director", Seats: new(n)}), "seats")
	}
	r.open(t, e.ID)
	rpctest.Refused(t, "seats once voting is open",
		try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Director", Seats: new(int32(5))}),
		connect.CodeInvalidArgument, "Positions are locked once voting opens.")
	if got := seats(); !slices.Equal(got, []int32{1, 2}) {
		t.Errorf("seats after the refusal = %v, want 1 and 2 still", got)
	}
}
