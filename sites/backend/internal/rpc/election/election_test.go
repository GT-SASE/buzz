// ports: tests/api/election-router.test.ts (election member procedures)
// ports: tests/integration/election-nomination-race.integration.test.ts (the nomination and
// the withdrawal; the approval is an officer's call and ports with them)
// ports: tests/integration/elections.integration.test.ts (describe "elections", the lifecycle
// as the member sees it; an officer's calls are made through the flow or the tables)
// ports: tests/integration/election-phases.integration.test.ts (member current)
// ports: tests/integration/elections-v2.integration.test.ts (the frozen voter list, the secret
// ballot, a vote racing the phase flip, the lazy flip; the officer calls port with them)
package election

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// do calls a procedure and fails the test when it answers an error.
func do[Req, Res any](t *testing.T, f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) *Res {
	t.Helper()
	res, err := f(t.Context(), connect.NewRequest(msg))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// try calls a procedure and returns the error it answers, nil on success.
func try[Req, Res any](f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) error {
	_, err := f(context.Background(), connect.NewRequest(msg))
	return err
}

func code(err error) connect.Code { return connect.CodeOf(err) }

// rig is the service on a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	flow *flow.Flow
	sent *electiontest.Sender
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	r := rig{pool: pool, sent: electiontest.NewSender(pool)}
	r.flow = flow.New(pool, r.sent)
	svc := New(pool, r.flow)
	svc.limit = rpctest.Limiter(pool)
	r.srv = rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewElectionServiceHandler(svc, opts...)
	})
	return r
}

// drain is the web asking, after a response, for the announcements to be sent:
// a drain with a minute to start batches in.
func (r rig) drain(t *testing.T) flow.Drained {
	t.Helper()
	out, err := r.flow.Drain(t.Context(), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// owedRows is how many announcements are queued and not finished.
func (r rig) owedRows(t *testing.T) int {
	t.Helper()
	return r.count(t, `SELECT count(*) FROM buzz_election_announcement WHERE "sentAt" IS NULL`)
}

// member is a signed-in member with n counted check-ins, and the client that
// calls as them.
func (r rig) member(t *testing.T, id string, checkIns int) buzzv1connect.ElectionServiceClient {
	t.Helper()
	rpctest.User(t, r.pool, id, "MEMBER")
	electiontest.CheckIn(t, r.pool, id, checkIns)
	return r.client(id)
}

func (r rig) client(id string) buzzv1connect.ElectionServiceClient {
	return buzzv1connect.NewElectionServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, "MEMBER"))
}

func (r rig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (r rig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (r rig) phase(t *testing.T, id string) string {
	t.Helper()
	var phase string
	if err := r.pool.QueryRow(t.Context(), `SELECT phase FROM buzz_election WHERE id = $1`, id).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	return phase
}

// advance is an officer's setPhase.
func (r rig) advance(t *testing.T, id string, to flow.Phase) error {
	t.Helper()
	_, err := r.flow.Advance(t.Context(), flow.Options{ElectionID: id, To: to, ActorID: "officer"})
	return err
}

func (r rig) open(t *testing.T, id string) {
	t.Helper()
	if err := r.advance(t, id, flow.Voting); err != nil {
		t.Fatal(err)
	}
}

func (r rig) ballots(t *testing.T, positionID string) int {
	return r.count(t, `SELECT count(*) FROM buzz_election_ballot WHERE "positionId" = $1`, positionID)
}

func (r rig) voters(t *testing.T, positionID string) int {
	return r.count(t, `SELECT count(*) FROM buzz_election_voter WHERE "positionId" = $1`, positionID)
}

func vote(c buzzv1connect.ElectionServiceClient, position, candidate string) error {
	return try(c.Vote, &buzzv1.ElectionServiceVoteRequest{PositionId: position, CandidateId: candidate})
}

func nominate(c buzzv1connect.ElectionServiceClient, position, statement string) error {
	return try(c.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: position, Statement: statement})
}

// whileFlipping holds an officer's flip open (the election row locked FOR
// UPDATE, the new phase not yet committed) while during runs. during starts
// after the lock is held; if it is going to wait on that lock it has had time
// to start waiting before the flip commits.
func whileFlipping(t *testing.T, pool *pgxpool.Pool, electionID, phase string, during func() error) error {
	t.Helper()
	return whileHolding(t, pool, electionID, during, `UPDATE buzz_election SET phase = $2 WHERE id = $1`, phase)
}

// whileHolding is whileFlipping with any change an officer's transaction makes
// while it holds the election row: change is run with the election's id as $1
// and args after it, and commits when during has had its time.
func whileHolding(t *testing.T, pool *pgxpool.Pool, electionID string, during func() error, change string, args ...any) error {
	t.Helper()
	locked, release := make(chan struct{}), make(chan struct{})
	flipped := make(chan error, 1)
	go func() {
		flipped <- pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(context.Background(), `SELECT id FROM buzz_election WHERE id = $1 FOR UPDATE`, electionID); err != nil {
				return err
			}
			if _, err := tx.Exec(context.Background(), change, append([]any{electionID}, args...)...); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-flipped:
		t.Fatalf("the flip failed before it held the lock: %v", err)
	}
	outcome := make(chan error, 1)
	go func() { outcome <- during() }()
	time.Sleep(300 * time.Millisecond)
	close(release)
	if err := <-flipped; err != nil {
		t.Fatal(err)
	}
	return <-outcome
}

func currentOf(t *testing.T, c buzzv1connect.ElectionServiceClient) *buzzv1.ElectionServiceCurrentResponse {
	t.Helper()
	return do(t, c.Current, &buzzv1.ElectionServiceCurrentRequest{})
}

func electionIn(t *testing.T, res *buzzv1.ElectionServiceCurrentResponse, id string) *buzzv1.ElectionServiceCurrentResponse_Election {
	t.Helper()
	for _, e := range res.Elections {
		if e.Id == id {
			return e
		}
	}
	t.Fatalf("election %s is not in %v", id, res)
	return nil
}

func TestElectionLifecycle(t *testing.T) {
	// ports: elections.integration "runs nominations, approval, voting, and published results"
	r := newRig(t)
	runner, voter, newcomer := r.member(t, "runner", 0), r.member(t, "voter", 1), r.member(t, "newcomer", 0)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Positions: []string{"President", "Treasurer"}})
	president, treasurer := e.Positions[0], e.Positions[1]

	nominated := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: president, Statement: "I will run great GBMs."})
	if nominated.Status != buzzv1.CandidateStatus_CANDIDATE_STATUS_PENDING {
		t.Errorf("status = %v, want pending", nominated.Status)
	}
	rpctest.Refused(t, "a second nomination", nominate(runner, president, "again"), connect.CodeAlreadyExists, "You are already running for this position.")
	other := do(t, voter.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: treasurer, Statement: "Spreadsheets."})

	rpctest.Refused(t, "a vote while nominating", vote(voter, president, nominated.Id), connect.CodeInvalidArgument, "Voting is not open for this election.")
	rpctest.Refused(t, "opening with nobody approved", r.advance(t, e.ID, flow.Voting), connect.CodeInvalidArgument, flow.NotReady)

	r.exec(t, `UPDATE buzz_election_candidate SET status = 'approved' WHERE id = $1`, nominated.Id)
	r.open(t, e.ID)

	rpctest.Refused(t, "a nomination after voting opened", nominate(runner, treasurer, "late"), connect.CodeInvalidArgument, "Nominations are closed for this election.")
	rpctest.Refused(t, "a member off the voter list", vote(newcomer, president, nominated.Id), connect.CodePermissionDenied,
		"You were not on the voter list when voting opened. It is frozen at that moment.")
	rpctest.Refused(t, "a candidate who is not approved", vote(voter, treasurer, other.Id), connect.CodeInvalidArgument, "That candidate is not on this ballot.")
	rpctest.Refused(t, "a candidate of another position", vote(voter, treasurer, nominated.Id), connect.CodeInvalidArgument, "That candidate is not on this ballot.")

	cast := do(t, voter.Vote, &buzzv1.ElectionServiceVoteRequest{PositionId: president, CandidateId: nominated.Id})
	if cast.PositionId != president || cast.CandidateId != nominated.Id {
		t.Errorf("vote answered %v, want the position and candidate it was cast for", cast)
	}
	rpctest.Refused(t, "a second vote", vote(voter, president, nominated.Id), connect.CodeAlreadyExists, "You already voted for this position.")
	rpctest.Refused(t, "reopening nominations with a vote cast", r.advance(t, e.ID, flow.Nominating), connect.CodeInvalidArgument,
		"Votes have been cast, so voting cannot be reopened for nominations.")

	// The voter is told that they voted, never for whom, and no count shows.
	view := currentOf(t, voter)
	mine := electionIn(t, view, e.ID)
	if !mine.Eligible || !mine.Positions[0].Voted || mine.Positions[0].Candidates[0].Votes != nil {
		t.Errorf("voter's view = %v, want eligible, voted, no count", mine)
	}
	text := protojson.Format(view)
	for _, leak := range []string{"voterId", "voter_id", "myVote", "my_vote"} {
		if strings.Contains(text, leak) {
			t.Errorf("a member's view mentions %q: %s", leak, text)
		}
	}

	if err := r.advance(t, e.ID, flow.Closed); err != nil {
		t.Fatal(err)
	}
	if votes := electionIn(t, currentOf(t, voter), e.ID).Positions[0].Candidates[0].Votes; votes != nil {
		t.Errorf("votes once closed = %d, want none until published", *votes)
	}
	if err := r.advance(t, e.ID, flow.Published); err != nil {
		t.Fatal(err)
	}
	published := electionIn(t, currentOf(t, newcomer), e.ID)
	if published.Eligible {
		t.Error("a member who was not on the list is eligible once published")
	}
	if votes := published.Positions[0].Candidates[0].Votes; votes == nil || *votes != 1 {
		t.Errorf("votes once published = %v, want 1", votes)
	}
}
