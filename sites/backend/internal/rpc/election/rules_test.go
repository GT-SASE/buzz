package election

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func TestEachCallWorksOnlyInItsPhase(t *testing.T) {
	// Nominating and withdrawing are for nominations, voting is for voting.
	for _, phase := range []string{"nominating", "voting", "closed", "published"} {
		t.Run(phase, func(t *testing.T) {
			r := newRig(t)
			r.member(t, "runner", 1)
			me, newbie := r.member(t, "me", 1), r.member(t, "newbie", 1)
			e := electiontest.Elect(t, r.pool, electiontest.Spec{Phase: phase, Candidates: []string{"runner"}})
			var mine string
			if err := r.pool.QueryRow(t.Context(), `INSERT INTO buzz_election_candidate ("positionId", "userId", statement) VALUES ($1, 'me', 'me') RETURNING id`, e.Positions[0]).Scan(&mine); err != nil {
				t.Fatal(err)
			}
			if phase != "nominating" {
				// The voter list was frozen when voting opened.
				r.exec(t, `INSERT INTO buzz_election_roll ("electionId", "userId") VALUES ($1, 'me')`, e.ID)
			}

			nominating, voting := phase == "nominating", phase == "voting"
			check := func(call string, err error, allowed bool, message string) {
				t.Helper()
				if allowed {
					if err != nil {
						t.Errorf("%s in %s: %v, want it to work", call, phase, err)
					}
					return
				}
				rpctest.Refused(t, call+" in "+phase, err, connect.CodeInvalidArgument, message)
			}
			check("nominate", nominate(newbie, e.Positions[0], "Pick me."), nominating, "Nominations are closed for this election.")
			check("withdrawNomination", try(me.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: mine}), nominating, "Nominations are closed. Ask an officer.")
			check("vote", vote(me, e.Positions[0], e.Candidates[0]), voting, "Voting is not open for this election.")
			if !nominating && r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE id = $1`, mine) != 1 {
				t.Error("a candidacy was withdrawn outside nominations")
			}
		})
	}
}

func TestAMemberActsOnlyAsThemselves(t *testing.T) {
	r := newRig(t)
	r.member(t, "runner", 1)
	a, b := r.member(t, "a", 1), r.member(t, "b", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	position := e.Positions[0]

	// A body that names another member is read as the caller's: the request has
	// no field for it, and a field it does not know is dropped.
	reply := r.srv.Post(t, buzzv1connect.ElectionServiceNominateProcedure, "a", "MEMBER",
		`{"positionId":"`+position+`","statement":"Mine.","userId":"b","user_id":"b","candidateUserId":"b"}`)
	if reply.Status != http.StatusOK {
		t.Fatalf("nominate with extra fields answered %d %v", reply.Status, reply.Body)
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE "positionId" = $1 AND "userId" = 'a' AND statement = 'Mine.'`, position); got != 1 {
		t.Errorf("candidacies of a = %d, want 1", got)
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE "userId" = 'b'`); got != 0 {
		t.Errorf("candidacies of b = %d, want none", got)
	}
	var theirs string
	if err := r.pool.QueryRow(t.Context(), `SELECT id FROM buzz_election_candidate WHERE "userId" = 'a'`).Scan(&theirs); err != nil {
		t.Fatal(err)
	}

	// Another member's candidacy, and one that does not exist, are the same.
	for _, id := range []string{theirs, "nope"} {
		err := try(b.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: id})
		rpctest.Refused(t, "withdrawing "+id, err, connect.CodeNotFound, "Nomination not found.")
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE id = $1`, theirs); got != 1 {
		t.Errorf("a's candidacy rows = %d after b tried to withdraw it, want 1", got)
	}

	// A vote is cast as the caller whatever the body says.
	r.open(t, e.ID)
	reply = r.srv.Post(t, buzzv1connect.ElectionServiceVoteProcedure, "a", "MEMBER",
		`{"positionId":"`+position+`","candidateId":"`+e.Candidates[0]+`","voterId":"b","voter_id":"b","userId":"b"}`)
	if reply.Status != http.StatusOK {
		t.Fatalf("vote with extra fields answered %d %v", reply.Status, reply.Body)
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_voter WHERE "voterId" = 'a'`); got != 1 {
		t.Errorf("voter rows of a = %d, want 1", got)
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_voter WHERE "voterId" = 'b'`); got != 0 {
		t.Errorf("voter rows of b = %d, want none: a voted as themselves", got)
	}
	// b has not voted, so b still can.
	if err := vote(b, position, e.Candidates[0]); err != nil {
		t.Errorf("b's own vote: %v", err)
	}
	_ = a
}

func TestNoElectionRequestNamesAMember(t *testing.T) {
	// Beyond TestMemberRequestsCarryNoUserID: no field of an election request could
	// carry the member to act as under another name. A new field is a reviewed
	// change to this list.
	want := map[string][]string{
		"Current":            nil,
		"Nominate":           {"position_id", "statement"},
		"WithdrawNomination": {"candidate_id"},
		"Vote":               {"position_id", "candidate_id", "candidate_ids"},
		// An officer's calls name an election, a position or a candidate, never a
		// member to act as.
		"Years":              nil,
		"List":               {"year"},
		"Create":             {"title", "positions", "opens_at", "closes_at", "min_check_ins"},
		"Configure":          {"election_id", "opens_at", "clear_opens_at", "closes_at", "clear_closes_at", "min_check_ins"},
		"AddPosition":        {"election_id", "title", "seats"},
		"RenamePosition":     {"position_id", "title", "seats"},
		"RemovePosition":     {"position_id"},
		"SetCandidateStatus": {"candidate_id", "status"},
		"SetPhase":           {"election_id", "phase"},
		"ExportTally":        {"election_id"},
		"Delete":             {"election_id"},
	}
	methods := buzzv1.File_buzz_v1_election_proto.Services().ByName("ElectionService").Methods()
	if methods.Len() != len(want) {
		t.Fatalf("ElectionService has %d methods, want %d", methods.Len(), len(want))
	}
	for i := range methods.Len() {
		method := methods.Get(i)
		var got []string
		fields := method.Input().Fields()
		for j := range fields.Len() {
			got = append(got, string(fields.Get(j).Name()))
		}
		if !slices.Equal(got, want[string(method.Name())]) {
			t.Errorf("%s takes %v, want %v", method.Name(), got, want[string(method.Name())])
		}
	}
}

func TestSignedOutCallersAreRefused(t *testing.T) {
	// ports: election-router "election member procedures refuse a signed-out caller"
	r := newRig(t)
	anonymous := buzzv1connect.NewElectionServiceClient(http.DefaultClient, r.srv.URL)
	for name, err := range map[string]error{
		"current":            try(anonymous.Current, &buzzv1.ElectionServiceCurrentRequest{}),
		"nominate":           nominate(anonymous, "p1", "Vote for me"),
		"withdrawNomination": try(anonymous.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: "c1"}),
		"vote":               vote(anonymous, "p1", "c1"),
	} {
		if code(err) != connect.CodeUnauthenticated {
			t.Errorf("%s answered %v, want unauthenticated", name, err)
		}
	}
}

func TestNominationStatement(t *testing.T) {
	// ports: election-router "rejects an empty nomination statement before reading"
	t.Run("an empty statement is refused before the database is read", func(t *testing.T) {
		srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
			// No pool: a call that reached the database would panic, and the
			// failure interceptor would answer internal, not invalid_argument.
			return buzzv1connect.NewElectionServiceHandler(New(nil, flow.New(nil, nil)), opts...)
		})
		member := buzzv1connect.NewElectionServiceClient(http.DefaultClient, srv.URL, rpctest.As("member-1", "MEMBER"))
		for _, statement := range []string{"", "   ", string([]rune{10, 9, 0xa0, 0xfeff})} {
			err := nominate(member, "p1", statement)
			if code(err) != connect.CodeInvalidArgument {
				t.Fatalf("statement %q answered %v, want invalid_argument", statement, err)
			}
			var ce *connect.Error
			if !errors.As(err, &ce) || len(ce.Details()) != 1 {
				t.Fatalf("statement %q: error %v, want one violations detail so the form shows the field", statement, err)
			}
			value, err := ce.Details()[0].Value()
			if err != nil {
				t.Fatal(err)
			}
			violations, ok := value.(*validate.Violations)
			if !ok || len(violations.Violations) != 1 || violations.Violations[0].GetField().GetElements()[0].GetFieldName() != "statement" {
				t.Errorf("statement %q: details %v, want a violation of the field statement", statement, value)
			}
		}
	})

	t.Run("the statement is trimmed and held to 1000 characters", func(t *testing.T) {
		r := newRig(t)
		e := electiontest.Elect(t, r.pool, electiontest.Spec{})
		cases := []struct {
			who, statement string
			ok             bool
		}{
			{"m1", "  Vote for me.\n", true},
			{"m2", strings.Repeat("a", 1000), true},
			{"m3", strings.Repeat("a", 1001), false},
			// An emoji is one code point, as zod counts them, though two UTF-16 units.
			{"m4", strings.Repeat("\U0001F600", 1000), true},
			{"m5", strings.Repeat("\U0001F600", 1001), false},
			{"m6", "  " + strings.Repeat("a", 1000) + "  ", true},
		}
		for _, tc := range cases {
			err := nominate(r.member(t, tc.who, 0), e.Positions[0], tc.statement)
			if tc.ok != (err == nil) || (!tc.ok && code(err) != connect.CodeInvalidArgument) {
				t.Errorf("%s: %d bytes answered %v, want ok = %v", tc.who, len(tc.statement), err, tc.ok)
			}
		}
		var stored string
		if err := r.pool.QueryRow(t.Context(), `SELECT statement FROM buzz_election_candidate WHERE "userId" = 'm1'`).Scan(&stored); err != nil || stored != "Vote for me." {
			t.Errorf("stored statement = %q (%v), want it trimmed", stored, err)
		}
	})
}

func TestUnknownRowsAreNotFound(t *testing.T) {
	r := newRig(t)
	m := r.member(t, "m", 1)
	rpctest.Refused(t, "nominating for an unknown position", nominate(m, "nope", "Hi"), connect.CodeNotFound, "Position not found.")
	rpctest.Refused(t, "voting in an unknown position", vote(m, "nope", "c"), connect.CodeNotFound, "Position not found.")
}

func TestElectionActionsAreRateLimited(t *testing.T) {
	// Twenty a minute, counted under the key the TypeScript used so both backends share it.
	r := newRig(t)
	m := r.member(t, "m", 1)
	for i := range 20 {
		err := try(m.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: "nope"})
		if code(err) != connect.CodeNotFound {
			t.Fatalf("call %d answered %v, want not_found", i+1, err)
		}
	}
	err := try(m.WithdrawNomination, &buzzv1.ElectionServiceWithdrawNominationRequest{CandidateId: "nope"})
	rpctest.Refused(t, "the 21st call", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit WHERE key = 'election:m'`); n != 1 {
		t.Errorf("rows under the key election:m = %d, want 1", n)
	}
}

func TestFrozenVoterListDecidesWhoMayVote(t *testing.T) {
	// ports: elections-v2 "the frozen voter list is taken when voting opens from the election's own rule, and never changes after" (the member's half)
	r := newRig(t)
	once, twice, runner := r.member(t, "once", 1), r.member(t, "twice", 2), r.member(t, "runner", 2)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}, MinCheckIns: 2})
	eligible := func(c buzzv1connect.ElectionServiceClient) bool { return electionIn(t, currentOf(t, c), e.ID).Eligible }

	// Before voting opens the rule decides.
	if eligible(once) || !eligible(twice) || !eligible(runner) {
		t.Error("before voting opens: eligible should follow the rule of two check-ins")
	}

	r.open(t, e.ID)
	// A check-in after voting opened changes nothing.
	late := r.member(t, "late", 2)
	if code(vote(late, e.Positions[0], e.Candidates[0])) != connect.CodePermissionDenied {
		t.Error("a member who checked in after voting opened voted")
	}
	if code(vote(once, e.Positions[0], e.Candidates[0])) != connect.CodePermissionDenied {
		t.Error("a member under the rule voted")
	}
	if err := vote(twice, e.Positions[0], e.Candidates[0]); err != nil {
		t.Errorf("a member on the list: %v", err)
	}
	if eligible(late) || !eligible(twice) {
		t.Error("after voting opens: eligible should follow the frozen list")
	}
}

func TestCurrentOpensADueElectionAndAnnouncesAfterTheResponse(t *testing.T) {
	// ports: elections-v2 "the lazy flip opens a due election on the first request, sends the notice only after the response, and once"
	r := newRig(t)
	r.member(t, "runner", 1)
	first, second := r.member(t, "first", 1), r.member(t, "second", 1)
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Lazy", Candidates: []string{"runner"}, OpensAt: &past})

	// Two requests arrive together; neither is the cron.
	views := make([]*buzzv1.ElectionServiceCurrentResponse, 2)
	var wg sync.WaitGroup
	for i, c := range []buzzv1connect.ElectionServiceClient{first, second} {
		wg.Go(func() { views[i] = currentOf(t, c) })
	}
	wg.Wait()

	for _, view := range views {
		if got := electionIn(t, view, e.ID).Phase; got != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING {
			t.Errorf("the request that triggered the flip saw phase %v, want voting", got)
		}
	}
	if got := r.phase(t, e.ID); got != "voting" {
		t.Fatalf("phase = %q, want voting", got)
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE "targetId" = $1 AND action = 'election.set_phase'`, e.ID); n != 1 {
		t.Errorf("phase audit rows = %d, want 1", n)
	}
	// Nothing was sent inside either request; exactly one notice is queued.
	if r.sent.Count() != 0 || r.owedRows(t) != 1 {
		t.Fatalf("announced %d, queued %d; want 0 and 1", r.sent.Count(), r.owedRows(t))
	}
	r.drain(t)
	if r.sent.Count() != 1 || r.sent.Calls[0].Stored != "voting" {
		t.Errorf("announcements = %+v, want one, with the voting phase stored", r.sent.Calls)
	}

	// A later request finds nothing left to do.
	currentOf(t, first)
	if n := r.count(t, `SELECT count(*) FROM buzz_election_announcement`); n != 1 || r.owedRows(t) != 0 {
		t.Errorf("announcement rows = %d with %d owed, want the one, sent", n, r.owedRows(t))
	}
}

func TestBallotLetThroughAtTheScheduledMoment(t *testing.T) {
	// ports: elections-v2 "the lazy flip lets a ballot through at the scheduled moment, before any cron"
	r := newRig(t)
	r.member(t, "runner", 1)
	voter := r.member(t, "voter", 1)
	past := time.Now().Add(-time.Second)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}, OpensAt: &past})
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Fatalf("phase = %q before the vote, want nominating", got)
	}

	if err := vote(voter, e.Positions[0], e.Candidates[0]); err != nil {
		t.Fatal(err)
	}

	if got := r.phase(t, e.ID); got != "voting" {
		t.Errorf("phase = %q, want voting", got)
	}
	if got := r.ballots(t, e.Positions[0]); got != 1 {
		t.Errorf("ballots = %d, want 1", got)
	}
}

func TestCurrentShowsCountsOnlyOncePublishedAndNoneAcrossElections(t *testing.T) {
	// ports: election-phases "member current shows counts only once published, with no cross-election leak"
	r := newRig(t)
	a, b, c := r.member(t, "voter-a", 0), r.member(t, "voter-b", 0), r.member(t, "voter-c", 0)
	_, _ = a, b
	both := []string{"voter-a", "voter-b"}
	voting := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "voting", Phase: "voting", Candidates: both})
	published := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "published", Phase: "published", Candidates: both})
	cast := []struct {
		e              electiontest.Election
		voter          string
		candidateIndex int
	}{
		{voting, "voter-a", 0}, {voting, "voter-b", 0}, {voting, "voter-c", 1},
		{published, "voter-a", 1}, {published, "voter-b", 1},
	}
	for _, v := range cast {
		r.exec(t, `INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ($1, $2, $3)`, v.e.ID, v.e.Positions[0], v.voter)
		r.exec(t, `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, v.e.Positions[0], v.e.Candidates[v.candidateIndex])
	}

	view := currentOf(t, c)
	votingView, publishedView := electionIn(t, view, voting.ID), electionIn(t, view, published.ID)
	for _, cand := range votingView.Positions[0].Candidates {
		if cand.Votes != nil {
			t.Errorf("a candidate of an election that is voting shows %d votes", *cand.Votes)
		}
	}
	var counts []int32
	for _, cand := range publishedView.Positions[0].Candidates {
		if cand.Votes == nil {
			t.Fatal("a candidate of a published election shows no count")
		}
		counts = append(counts, *cand.Votes)
	}
	slices.Sort(counts)
	if !slices.Equal(counts, []int32{0, 2}) {
		t.Errorf("published counts = %v, want 0 and 2", counts)
	}
	// voter-c voted only in the voting election.
	if !votingView.Positions[0].Voted || publishedView.Positions[0].Voted {
		t.Errorf("voted = %v in the voting election and %v in the published one, want true and false", votingView.Positions[0].Voted, publishedView.Positions[0].Voted)
	}
}
