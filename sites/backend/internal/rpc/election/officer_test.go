// ports: tests/api/election-router.test.ts (describe "election officer procedures")
// ports: tests/integration/elections.integration.test.ts (the officer's calls of
// "runs nominations, approval, voting, and published results", and "only deletes an
// election that is still taking nominations")
// ports: tests/integration/election-nomination-race.integration.test.ts (the approval)
// ports: tests/integration/election-phases.integration.test.ts (officer list)
// ports: tests/integration/elections-v2.integration.test.ts (configure, the tally
// export, positions, officer audit rows, the lazy flip of the officer list)
package election

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// officer is a signed-in officer, and the client that calls as them.
func (r rig) officer(t *testing.T, id string) buzzv1connect.ElectionServiceClient {
	t.Helper()
	rpctest.User(t, r.pool, id, "ADMIN")
	return buzzv1connect.NewElectionServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, "ADMIN"))
}

// auditRow is a row of buzz_audit_log.
type auditRow struct {
	Actor, Action, TargetType, TargetID, Label string
	Before, After                              map[string]any
}

// audits are the audit rows with the action, for the target when it is not empty.
func (r rig) audits(t *testing.T, action, target string) []auditRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT "actorId", action, "targetType", COALESCE("targetId", ''), COALESCE("targetLabel", ''), before, after
		FROM buzz_audit_log WHERE action = $1 AND ($2 = '' OR "targetId" = $2) ORDER BY at, id`, action, target)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(&a.Actor, &a.Action, &a.TargetType, &a.TargetID, &a.Label, &a.Before, &a.After); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// onlyAudit is the one audit row with the action for the target.
func (r rig) onlyAudit(t *testing.T, action, target string) auditRow {
	t.Helper()
	rows := r.audits(t, action, target)
	if len(rows) != 1 {
		t.Fatalf("audit rows %s for %s = %d, want 1", action, target, len(rows))
	}
	return rows[0]
}

func listOf(t *testing.T, c buzzv1connect.ElectionServiceClient, year string) []*buzzv1.ElectionServiceListResponse_Election {
	t.Helper()
	req := &buzzv1.ElectionServiceListRequest{}
	if year != "" {
		req.Year = &year
	}
	return do(t, c.List, req).Elections
}

func listed(t *testing.T, c buzzv1connect.ElectionServiceClient, id string) *buzzv1.ElectionServiceListResponse_Election {
	t.Helper()
	for _, e := range listOf(t, c, "") {
		if e.Id == id {
			return e
		}
	}
	t.Fatalf("election %s is not in the officer list", id)
	return nil
}

func when(d time.Duration) *timestamppb.Timestamp { return timestamppb.New(time.Now().Add(d)) }

const day = 24 * time.Hour

func setPhase(c buzzv1connect.ElectionServiceClient, id string, to buzzv1.ElectionPhase) error {
	return try(c.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: id, Phase: to})
}

func review(c buzzv1connect.ElectionServiceClient, candidate string, status buzzv1.CandidateStatus) error {
	return try(c.SetCandidateStatus, &buzzv1.ElectionServiceSetCandidateStatusRequest{CandidateId: candidate, Status: status})
}

// violated fails the test unless err is invalid_argument with violations of
// exactly these fields, so the form can show them.
func violated(t *testing.T, what string, err error, fields ...string) {
	t.Helper()
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("%s answered %v, want invalid_argument", what, err)
		return
	}
	var got []string
	var ce *connect.Error
	if !errors.As(err, &ce) {
		t.Fatalf("%s: %v is not a Connect error", what, err)
	}
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if derr != nil {
			t.Fatal(derr)
		}
		violations, ok := v.(*validate.Violations)
		if !ok {
			continue
		}
		for _, violation := range violations.Violations {
			got = append(got, violation.GetField().GetElements()[0].GetFieldName())
		}
	}
	slices.Sort(got)
	want := slices.Clone(fields)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s names the fields %v, want %v", what, got, want)
	}
}

func TestOfficerCallsRefuseAMember(t *testing.T) {
	// ports: election-router "election officer procedures refuse a MEMBER session before touching the database"
	// No pool: a call that reached the database would panic, and the failure
	// interceptor would answer internal, not permission_denied.
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewElectionServiceHandler(New(nil, flow.New(nil, nil), nil), opts...)
	})
	methods := buzzv1.File_buzz_v1_election_proto.Services().ByName("ElectionService").Methods()
	var officer, member []string
	for i := range methods.Len() {
		m := methods.Get(i)
		switch proto.GetExtension(m.Options(), buzzv1.E_Access) {
		case buzzv1.Access_ACCESS_OFFICER:
			officer = append(officer, string(m.Name()))
		case buzzv1.Access_ACCESS_MEMBER:
			member = append(member, string(m.Name()))
		default:
			t.Errorf("%s is neither a member's call nor an officer's", m.Name())
		}
	}
	// A new method is a reviewed change to these lists.
	slices.Sort(officer)
	slices.Sort(member)
	wantOfficer := []string{"AddPosition", "Configure", "Create", "Delete", "ExportTally", "List", "RemovePosition", "RenamePosition", "SetCandidateStatus", "SetPhase", "Years"}
	if !slices.Equal(officer, wantOfficer) {
		t.Fatalf("officer methods = %v, want %v", officer, wantOfficer)
	}
	if want := []string{"Current", "Nominate", "Vote", "WithdrawNomination"}; !slices.Equal(member, want) {
		t.Fatalf("member methods = %v, want %v", member, want)
	}

	for _, name := range officer {
		procedure := "/buzz.v1.ElectionService/" + name
		reply := srv.Post(t, procedure, "member-1", "MEMBER", `{}`)
		if reply.Status != http.StatusForbidden || reply.Body["code"] != "permission_denied" || reply.Body["message"] != "Officer access required." {
			t.Errorf("%s as a member answered %d %v, want 403 permission_denied \"Officer access required.\"", name, reply.Status, reply.Body)
		}
		if anonymous := srv.Post(t, procedure, "", "", `{}`); anonymous.Status != http.StatusUnauthorized {
			t.Errorf("%s signed out answered %d %v, want 401", name, anonymous.Status, anonymous.Body)
		}
	}
}

func TestOfficerRunsAnElectionFromCreateToPublished(t *testing.T) {
	// ports: elections.integration "runs nominations, approval, voting, and published results" (the officer's calls)
	r := newRig(t)
	boss := r.officer(t, "boss")
	runner, voter := r.member(t, "runner", 0), r.member(t, "voter", 1)

	created := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "Board", Positions: []string{"President", "Treasurer"}})
	mine := listed(t, boss, created.Id)
	if len(mine.Positions) != 2 || mine.Positions[0].Title != "President" || mine.Positions[1].Title != "Treasurer" {
		t.Fatalf("positions = %v, want President then Treasurer", mine.Positions)
	}
	president := mine.Positions[0].Id

	nominated := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: president, Statement: "I will run great GBMs."})
	rpctest.Refused(t, "opening with nobody approved", setPhase(boss, created.Id, buzzv1.ElectionPhase_ELECTION_PHASE_VOTING), connect.CodeInvalidArgument, flow.NotReady)
	if err := review(boss, nominated.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED); err != nil {
		t.Fatal(err)
	}
	opened := do(t, boss.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: created.Id, Phase: buzzv1.ElectionPhase_ELECTION_PHASE_VOTING})
	if opened.Id != created.Id || opened.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING || opened.Notice.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("setPhase answered %v, want the election, voting, and the notice of the announcement", opened)
	}
	rpctest.Refused(t, "approving once voting has opened", review(boss, nominated.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_REJECTED), connect.CodeInvalidArgument, "The ballot is locked once voting opens.")

	if err := vote(voter, president, nominated.Id); err != nil {
		t.Fatal(err)
	}
	during := listed(t, boss, created.Id)
	if c := during.Positions[0]; c.Voters != 1 || c.Candidates[0].Votes != nil {
		t.Errorf("list while voting = %d voters and %v votes, want turnout and no count", c.Voters, c.Candidates[0].Votes)
	}
	if during.RollSize == nil || *during.RollSize != 1 {
		t.Errorf("roll size = %v, want the one member on the frozen list", during.RollSize)
	}
	rpctest.Refused(t, "reopening nominations with a vote cast", setPhase(boss, created.Id, buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING), connect.CodeInvalidArgument,
		"Votes have been cast, so voting cannot be reopened for nominations.")

	if err := setPhase(boss, created.Id, buzzv1.ElectionPhase_ELECTION_PHASE_CLOSED); err != nil {
		t.Fatal(err)
	}
	closed := listed(t, boss, created.Id)
	if votes := closed.Positions[0].Candidates[0].Votes; votes == nil || *votes != 1 {
		t.Errorf("votes once closed = %v, want 1", votes)
	}
	rpctest.Refused(t, "skipping a phase", setPhase(boss, created.Id, buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING), connect.CodeInvalidArgument, "An election cannot go from closed to nominating.")
	if err := setPhase(boss, created.Id, buzzv1.ElectionPhase_ELECTION_PHASE_PUBLISHED); err != nil {
		t.Fatal(err)
	}
	if got := r.phase(t, created.Id); got != "published" {
		t.Errorf("phase = %q, want published", got)
	}
	rpctest.Refused(t, "an unknown election", setPhase(boss, "nope", buzzv1.ElectionPhase_ELECTION_PHASE_VOTING), connect.CodeNotFound, "Election not found.")
	// Each step audited the officer who took it.
	phases := r.audits(t, "election.set_phase", created.Id)
	if len(phases) != 3 {
		t.Fatalf("phase audit rows = %d, want 3", len(phases))
	}
	for _, a := range phases {
		if a.Actor != "boss" {
			t.Errorf("a phase change was audited as %q, want the officer", a.Actor)
		}
	}
}
