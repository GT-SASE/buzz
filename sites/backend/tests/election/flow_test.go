// ports: tests/integration/elections-v2.integration.test.ts (describe "the frozen voter
// list", "scheduled flips" without its configure and cron route cases, "the ballot shuffle
// at close", and the flow half of "the lazy flip")
// ports: tests/integration/elections.integration.test.ts (the refusals of setPhase)
package election_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

type rig struct {
	pool *pgxpool.Pool
	flow *election.Flow
	sent *electiontest.Sender
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	sent := electiontest.NewSender(pool)
	return rig{pool: pool, flow: election.New(pool, sent), sent: sent}
}

// member is a user with n counted check-ins.
func (r rig) member(t *testing.T, id string, checkIns int) string {
	t.Helper()
	rpctest.User(t, r.pool, id, "MEMBER")
	electiontest.CheckIn(t, r.pool, id, checkIns)
	return id
}

func (r rig) phase(t *testing.T, id string) string {
	t.Helper()
	var phase string
	if err := r.pool.QueryRow(t.Context(), `SELECT phase FROM buzz_election WHERE id = $1`, id).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	return phase
}

func (r rig) rollOf(t *testing.T, id string) []string {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT "userId" FROM buzz_election_roll WHERE "electionId" = $1 ORDER BY 1`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			t.Fatal(err)
		}
		out = append(out, u)
	}
	return out
}

func (r rig) officerAdvance(t *testing.T, id string, to election.Phase) election.Result {
	t.Helper()
	res, err := r.flow.Advance(t.Context(), election.Options{ElectionID: id, To: to, ActorID: "officer"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// audit is the one phase row of an election: who did it, what it called the
// election, and the JSON before and after.
func (r rig) audit(t *testing.T, id string) (actor, label string, before, after map[string]any) {
	t.Helper()
	var b, a []byte
	err := r.pool.QueryRow(t.Context(), `SELECT "actorId", "targetLabel", "before"::text, "after"::text FROM buzz_audit_log
		WHERE "targetId" = $1 AND action = 'election.set_phase'`, id).Scan(&actor, &label, &b, &a)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(a, &after); err != nil {
		t.Fatal(err)
	}
	return
}

func refused(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, "Advance", err, code, message)
}

func TestFrozenVoterList(t *testing.T) {
	// ports: elections-v2 "the frozen voter list is taken when voting opens from the election's own rule, and never changes after"
	r := newRig(t)
	rpctest.User(t, r.pool, "officer", "ADMIN")
	once, twice, runner := r.member(t, "once", 1), r.member(t, "twice", 2), r.member(t, "runner", 2)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}, MinCheckIns: 2})

	r.officerAdvance(t, e.ID, election.Voting)

	roll := r.rollOf(t, e.ID)
	if !slices.Equal(roll, []string{runner, twice}) {
		t.Errorf("roll = %v, want runner and twice; one check-in is under this election's rule of two (%s)", roll, once)
	}
	var frozen bool
	if err := r.pool.QueryRow(t.Context(), `SELECT "rollFrozenAt" IS NOT NULL FROM buzz_election WHERE id = $1`, e.ID).Scan(&frozen); err != nil || !frozen {
		t.Errorf("rollFrozenAt set = %v, %v; want true", frozen, err)
	}

	// A check-in after voting opened changes nothing.
	late := r.member(t, "late", 2)
	if got := r.rollOf(t, e.ID); !slices.Equal(got, roll) {
		t.Errorf("roll after a late check-in = %v, want %v (%s)", got, roll, late)
	}

	// Reopening nominations, with nobody voted, unfreezes it; the roll is then
	// taken again from the rule at the moment voting reopens.
	r.officerAdvance(t, e.ID, election.Nominating)
	if got := r.rollOf(t, e.ID); got != nil {
		t.Errorf("roll after reopening nominations = %v, want none", got)
	}
	r.officerAdvance(t, e.ID, election.Voting)
	if got := r.rollOf(t, e.ID); !slices.Equal(got, []string{late, runner, twice}) {
		t.Errorf("roll after voting reopened = %v, want late, runner and twice", got)
	}

	// With a vote cast it is refused, and nothing moves.
	if _, err := r.pool.Exec(t.Context(), `INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ($1, $2, $3)`, e.ID, e.Positions[0], twice); err != nil {
		t.Fatal(err)
	}
	_, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Nominating, ActorID: "officer"})
	refused(t, err, connect.CodeInvalidArgument, "Votes have been cast, so voting cannot be reopened for nominations.")
	if got := r.phase(t, e.ID); got != "voting" {
		t.Errorf("phase after the refusal = %q, want voting", got)
	}
}

func TestAdvanceRefusals(t *testing.T) {
	// ports: elections.integration "runs nominations, approval, voting, and published results" (the setPhase refusals)
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	empty := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Empty"})
	ready := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Ready", Candidates: []string{runner}})

	for _, tc := range []struct {
		name    string
		id      string
		to      election.Phase
		message string
		code    connect.Code
	}{
		{"nobody approved", empty.ID, election.Voting, election.NotReady, connect.CodeInvalidArgument},
		{"a phase skipped", ready.ID, election.Closed, "An election cannot go from nominating to closed.", connect.CodeInvalidArgument},
		{"the phase it is in", ready.ID, election.Nominating, "An election cannot go from nominating to nominating.", connect.CodeInvalidArgument},
		{"an unknown election", "nope", election.Voting, "Election not found.", connect.CodeNotFound},
	} {
		_, err := r.flow.Advance(t.Context(), election.Options{ElectionID: tc.id, To: tc.to, ActorID: "officer"})
		rpctest.Refused(t, tc.name, err, tc.code, tc.message)
	}

	r.officerAdvance(t, ready.ID, election.Voting)
	r.officerAdvance(t, ready.ID, election.Closed)
	r.officerAdvance(t, ready.ID, election.Published)
	for _, to := range []election.Phase{election.Nominating, election.Voting, election.Closed} {
		_, err := r.flow.Advance(t.Context(), election.Options{ElectionID: ready.ID, To: to, ActorID: "officer"})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("published to %s: got %v, want invalid_argument", to, err)
		}
	}
	if got := r.phase(t, ready.ID); got != "published" {
		t.Errorf("phase = %q, want published", got)
	}
}

func TestScheduledFlips(t *testing.T) {
	// ports: elections-v2 "scheduled flips open and close on schedule, audit as the scheduler and announce after the commit"
	r := newRig(t)
	runner, voter := r.member(t, "runner", 1), r.member(t, "voter", 1)
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	due := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Due", Candidates: []string{runner}, OpensAt: &past})
	notDue := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Not due", Candidates: []string{runner}, OpensAt: &future})
	manual := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Manual", Candidates: []string{runner}})

	first, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(first.Flipped, election.Flip{ID: due.ID, Phase: election.Voting}) || len(first.Flipped) != 1 {
		t.Errorf("flipped = %v, want only the due election, opened", first.Flipped)
	}
	for id, want := range map[string]string{due.ID: "voting", notDue.ID: "nominating", manual.ID: "nominating"} {
		if got := r.phase(t, id); got != want {
			t.Errorf("phase of %s = %q, want %q", id, got, want)
		}
	}
	// The voter list was frozen by the flip.
	if roll := r.rollOf(t, due.ID); !slices.Contains(roll, voter) {
		t.Errorf("roll = %v, want it to hold %s", roll, voter)
	}

	// The notice is the same as a manual flip, sent after the phase committed: the
	// flip queued it, and the drain the cron runs next sends it.
	if first.Queued != 1 || r.sent.Count() != 0 {
		t.Fatalf("queued %d and sent %d, want the flip to queue one announcement and send none", first.Queued, r.sent.Count())
	}
	r.drain(t)
	if len(r.sent.Calls) != 1 {
		t.Fatalf("announcements = %d, want 1", len(r.sent.Calls))
	}
	call := r.sent.Calls[0]
	if call.Title != "Due" || call.Phase != election.Voting || call.Stored != "voting" {
		t.Errorf("announcement = %+v, want Due, voting, with the new phase already stored", call)
	}
	if !slices.Contains(call.Recipients, voter) {
		t.Errorf("recipients = %v, want the frozen voter list", call.Recipients)
	}

	actor, _, before, after := r.audit(t, due.ID)
	if actor != "system:cron" || !reflect.DeepEqual(before, map[string]any{"phase": "nominating"}) {
		t.Errorf("audit actor %q before %v, want system:cron and nominating", actor, before)
	}
	if want := (map[string]any{"phase": "voting", "scheduled": true, "voters": 2.0}); !reflect.DeepEqual(after, want) {
		t.Errorf("audit after %v, want %v", after, want)
	}

	// A second run does nothing until the closing time passes.
	again, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || len(again.Flipped) != 0 {
		t.Errorf("second run flipped %v (%v), want nothing", again.Flipped, err)
	}
	if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_election SET "closesAt" = now() - interval '1 second' WHERE id = $1`, due.ID); err != nil {
		t.Fatal(err)
	}
	second, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || !slices.Contains(second.Flipped, election.Flip{ID: due.ID, Phase: election.Closed}) {
		t.Errorf("run after the closing time flipped %v (%v), want it closed", second.Flipped, err)
	}
	if got := r.phase(t, due.ID); got != "closed" {
		t.Errorf("phase = %q, want closed", got)
	}
}

func TestOfficerFlipAuditsTheOfficer(t *testing.T) {
	// ports: elections-v2 "officer audit rows" (the phase change)
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}})
	r.officerAdvance(t, e.ID, election.Voting)

	actor, label, _, after := r.audit(t, e.ID)
	if want := (map[string]any{"phase": "voting", "voters": 1.0}); actor != "officer" || label != "Board" || !reflect.DeepEqual(after, want) {
		t.Errorf("audit = %q %q %v, want officer, Board, %v with no scheduled flag", actor, label, after, want)
	}
}

func TestNobodyApprovedIsLeftAlone(t *testing.T) {
	// ports: elections-v2 "leaves an election with nobody approved alone and says so"
	r := newRig(t)
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{OpensAt: &past})

	run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(run.Skipped, election.Skip{ID: e.ID, Reason: "Approve at least one candidate before opening voting."}) {
		t.Errorf("skipped = %v, want the election with the reason", run.Skipped)
	}
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Errorf("phase = %q, want nominating", got)
	}
}

func TestManualFlipOnAScheduledElection(t *testing.T) {
	// ports: elections-v2 "keeps a manual flip working on a scheduled election"
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	future := time.Now().Add(time.Hour)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}, OpensAt: &future})

	r.officerAdvance(t, e.ID, election.Voting)

	if got := r.phase(t, e.ID); got != "voting" {
		t.Errorf("phase = %q, want voting", got)
	}
	// The cron has nothing to do for it now.
	run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || len(run.Flipped) != 0 {
		t.Errorf("run flipped %v (%v), want nothing", run.Flipped, err)
	}
}

func TestBackToNominationsStaysThereAfterTheOpeningTime(t *testing.T) {
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}, OpensAt: &past})
	if _, err := r.flow.RunScheduledFlips(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	r.drain(t)

	r.officerAdvance(t, e.ID, election.Nominating)
	run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())

	if err != nil || len(run.Flipped) != 0 || run.Queued != 0 || r.owedRows(t) != 0 {
		t.Errorf("run flipped %v and queued %d (%v), want nothing", run.Flipped, run.Queued, err)
	}
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Errorf("phase = %q, want nominating", got)
	}
}

func TestOfficerCannotOpenVotingAfterTheClosingTime(t *testing.T) {
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}})
	if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_election SET "closesAt" = now() - interval '1 minute' WHERE id = $1`, e.ID); err != nil {
		t.Fatal(err)
	}

	_, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer"})

	refused(t, err, connect.CodeInvalidArgument, "The closing time has passed. Change it before opening voting.")
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Errorf("phase = %q, want nominating", got)
	}
	if got := r.rollOf(t, e.ID); got != nil {
		t.Errorf("roll = %v, want none", got)
	}
}

func TestScheduleDoesNotOpenAnElectionPastItsClosingTime(t *testing.T) {
	r := newRig(t)
	runner := r.member(t, "runner", 1)
	past := time.Now().Add(-time.Hour)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}, OpensAt: &past})
	closeAt := func(at time.Time) {
		if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_election SET "closesAt" = $2 WHERE id = $1`, e.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	closeAt(time.Now().Add(-time.Minute))

	run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || len(run.Flipped) != 0 || !slices.Contains(run.Skipped, election.Skip{ID: e.ID, Reason: election.PastClosing}) {
		t.Errorf("run = %+v (%v), want it skipped for its closing time", run, err)
	}
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Errorf("phase = %q, want nominating", got)
	}

	// A later closing time lets the next read open it, and only open it.
	closeAt(time.Now().Add(time.Hour))
	run, err = r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || !slices.Equal(run.Flipped, []election.Flip{{ID: e.ID, Phase: election.Voting}}) {
		t.Errorf("run flipped %v (%v), want it opened", run.Flipped, err)
	}
}

// counting is a pool that counts the transactions begun on it.
type counting struct {
	*pgxpool.Pool
	mu     sync.Mutex
	begins int
}

func (c *counting) Begin(ctx context.Context) (pgx.Tx, error) {
	c.mu.Lock()
	c.begins++
	c.mu.Unlock()
	return c.Pool.Begin(ctx)
}

func TestElectionThatCannotOpenTakesNoLock(t *testing.T) {
	// ports: elections-v2 "the lazy flip passes over an election that cannot open without taking a lock" (the flow half)
	r := newRig(t)
	past := time.Now().Add(-time.Second)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{OpensAt: &past})
	pool := &counting{Pool: r.pool}
	flow := election.New(pool, nil)

	for range 3 {
		run, err := flow.RunScheduledFlips(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(run.Skipped, election.Skip{ID: e.ID, Reason: election.NotReady}) {
			t.Errorf("skipped = %v, want the election with the reason", run.Skipped)
		}
	}
	// Not one transaction, so no row lock and no failed write, per read.
	if pool.begins != 0 {
		t.Errorf("transactions = %d, want 0", pool.begins)
	}
	if got := r.phase(t, e.ID); got != "nominating" {
		t.Errorf("phase = %q, want nominating", got)
	}

	// Approving someone clears it, and the next read opens it.
	runner := r.member(t, "runner", 1)
	if _, err := r.pool.Exec(t.Context(), `INSERT INTO buzz_election_candidate ("positionId", "userId", statement, status) VALUES ($1, $2, 'Ready.', 'approved')`, e.Positions[0], runner); err != nil {
		t.Fatal(err)
	}
	run, err := flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || !slices.Contains(run.Flipped, election.Flip{ID: e.ID, Phase: election.Voting}) {
		t.Errorf("run flipped %v (%v), want it opened", run.Flipped, err)
	}
}

func TestLazyFlipQueuesTheAnnouncementOnceAndADrainSendsIt(t *testing.T) {
	// ports: elections-v2 "the lazy flip opens a due election on the first request, sends the notice only after the response, and once"
	r := newRig(t)
	runner, first, second := r.member(t, "runner", 1), r.member(t, "first", 1), r.member(t, "second", 1)
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Lazy", Candidates: []string{runner}, OpensAt: &past})

	// Two requests arrive together; neither is the cron.
	var queued atomic.Int64
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
			if err != nil {
				t.Error(err)
			}
			queued.Add(int64(run.Queued))
		})
	}
	wg.Wait()

	if got := r.phase(t, e.ID); got != "voting" {
		t.Fatalf("phase = %q, want voting", got)
	}
	var audits int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_audit_log WHERE "targetId" = $1 AND action = 'election.set_phase'`, e.ID).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("phase audit rows = %d (%v), want 1", audits, err)
	}
	// Nothing was sent inside either request, and one of them, not both, owes the
	// announcement: it is the one that is told to ask for a drain.
	if r.sent.Count() != 0 || queued.Load() != 1 || r.owedRows(t) != 1 {
		t.Fatalf("announced %d, queued by %d requests, %d rows owed; want 0, 1 and 1", r.sent.Count(), queued.Load(), r.owedRows(t))
	}

	if out := r.drain(t); out.Finished != 1 || out.Owed != 0 {
		t.Fatalf("drain = %+v, want the one announcement finished", out)
	}
	if r.sent.Count() != 1 {
		t.Fatalf("announcements after the drain = %d, want 1", r.sent.Count())
	}
	call := r.sent.Calls[0]
	if call.Stored != "voting" || len(call.Recipients) != 3 {
		t.Errorf("announcement = %+v, want the voting phase stored and the three members on the roll (%s, %s, %s)", call, runner, first, second)
	}

	// A later request, or the cron, finds nothing left to do.
	run, err := r.flow.RunScheduledFlips(t.Context(), time.Now())
	if err != nil || len(run.Flipped) != 0 || run.Queued != 0 || r.drain(t).Finished != 0 {
		t.Errorf("later run flipped %v and queued %d (%v), want nothing", run.Flipped, run.Queued, err)
	}
}

func TestBallotShuffleAtClose(t *testing.T) {
	// ports: elections-v2 "the ballot shuffle at close gives every ballot a new id and leaves every tally identical"
	r := newRig(t)
	var candidates []string
	for i := range 10 {
		candidates = append(candidates, r.member(t, "runner-"+string(rune('a'+i)), 1))
	}
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: candidates})
	r.officerAdvance(t, e.ID, election.Voting)
	// Ten ballots, each for a different candidate, cast in candidate order. Each
	// ballot is written beside its voter in one transaction, as a vote is.
	for i, candidate := range e.Candidates {
		voter := r.member(t, "voter-"+string(rune('a'+i)), 1)
		err := pgx.BeginFunc(t.Context(), r.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), `INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ($1, $2, $3)`, e.ID, e.Positions[0], voter); err != nil {
				return err
			}
			_, err := tx.Exec(t.Context(), `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, e.Positions[0], candidate)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ballots := func() (ids, order []string) {
		rows, err := r.pool.Query(t.Context(), `SELECT id, "candidateId" FROM buzz_election_ballot ORDER BY ctid`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, candidate string
			if err := rows.Scan(&id, &candidate); err != nil {
				t.Fatal(err)
			}
			ids, order = append(ids, id), append(order, candidate)
		}
		return
	}
	idsBefore, orderBefore := ballots()
	if !slices.Equal(orderBefore, e.Candidates) {
		t.Fatalf("before the close the rows are in the order the votes were cast: got %v want %v", orderBefore, e.Candidates)
	}

	r.officerAdvance(t, e.ID, election.Closed)

	idsAfter, orderAfter := ballots()
	if len(idsAfter) != 10 {
		t.Fatalf("ballots after = %d, want 10", len(idsAfter))
	}
	for _, id := range idsAfter {
		if slices.Contains(idsBefore, id) {
			t.Errorf("ballot id %s survived the close", id)
		}
	}
	// Every tally is identical: one ballot for each candidate.
	if sorted := slices.Sorted(slices.Values(orderAfter)); !slices.Equal(sorted, slices.Sorted(slices.Values(e.Candidates))) {
		t.Errorf("candidates after = %v, want each once", sorted)
	}
	// The rows no longer follow the order the votes were cast (a chance of one
	// in ten factorial, 3.6 million, that a shuffle leaves it).
	if slices.Equal(orderAfter, orderBefore) {
		t.Errorf("the order of the ballots after the close is still the order they were cast in")
	}
	// The voters are untouched: only the choices were rewritten.
	var voters int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_election_voter`).Scan(&voters); err != nil || voters != 10 {
		t.Errorf("voter rows = %d (%v), want 10", voters, err)
	}
	// One transaction wrote them all, so no ballot stands out by xmin.
	var xmins int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(DISTINCT xmin::text) FROM buzz_election_ballot`).Scan(&xmins); err != nil || xmins != 1 {
		t.Errorf("distinct xmin = %d (%v), want 1", xmins, err)
	}
}

func TestAFailedNoticeNeverFailsTheCall(t *testing.T) {
	// A flip has committed by the time anyone is told, so a send that fails is
	// counted in the notice and nothing more: the call succeeds, the phase stays.
	t.Run("in place", func(t *testing.T) {
		r := newRig(t)
		runner := r.member(t, "runner", 1)
		e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{runner}})
		r.sent.Failed, r.sent.Channel = true, "failed"

		res, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer", Inline: 5 * time.Second})

		if err != nil || !res.Changed || res.Phase != election.Voting {
			t.Fatalf("Advance = %+v, %v; want the flip, with no error", res, err)
		}
		if res.Notice.Failed != 1 || res.Notice.Channel != "failed" || res.Pending {
			t.Errorf("notice = %+v (pending %v), want the one failure counted and nothing left owed", res.Notice, res.Pending)
		}
		if r.sent.Calls[0].Stored != "voting" || r.phase(t, e.ID) != "voting" {
			t.Errorf("the announcement saw %q and the phase is %q, want voting, committed before the announcement", r.sent.Calls[0].Stored, r.phase(t, e.ID))
		}
	})

	t.Run("after the request has ended", func(t *testing.T) {
		r := newRig(t)
		r.opened(t, 12)
		r.sent.Failed = true
		request, endRequest := context.WithCancel(t.Context())
		// The response has gone out, and the request with it, after the first batch.
		r.sent.Each = func(context.Context, []string) { endRequest() }

		out, err := r.flow.Drain(request, time.Now().Add(time.Minute))

		if err != nil || out.Finished != 1 {
			t.Fatalf("Drain = %+v, %v; want the announcement finished, with no error", out, err)
		}
		if r.sent.Ended != nil {
			t.Errorf("a batch began on a context that had ended with the request: %v", r.sent.Ended)
		}
		for _, left := range r.sent.Deadlines {
			if left <= 0 || left > 6*time.Second {
				t.Errorf("a batch had %v to run, want a deadline within 6 s", left)
			}
		}
		if got := r.row(t); got.Failed != 12 || got.Sent != 0 {
			t.Errorf("row = %+v, want every email counted as failed", got)
		}
	})
}

func TestOnlyOpeningAndClosingAreScheduled(t *testing.T) {
	// ports: election-flow.ts advanceElection: the due time is the opening time while
	// nominating and the closing time while voting, and no other phase has one.
	past := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name  string
		phase string
		to    election.Phase
		opens bool // opensAt is in the past
		close bool // closesAt is in the past
	}{
		{"closed has no due time, whatever the columns hold", "closed", election.Published, true, true},
		{"voting is due at its closing time, not its opening time", "voting", election.Closed, true, false},
		{"nominating is due at its opening time, not its closing time", "nominating", election.Voting, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			runner := r.member(t, "runner", 1)
			spec := electiontest.Spec{Candidates: []string{runner}, Phase: tc.phase}
			if tc.opens {
				spec.OpensAt = &past
			}
			e := electiontest.Elect(t, r.pool, spec)
			if tc.close {
				if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_election SET "closesAt" = $2 WHERE id = $1`, e.ID, past); err != nil {
					t.Fatal(err)
				}
			}

			res, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: tc.to, Scheduled: true})

			if err != nil || res.Changed || res.Reason != "not due" {
				t.Errorf("Advance = %+v, %v; want nothing changed, not due", res, err)
			}
			if got := r.phase(t, e.ID); got != tc.phase {
				t.Errorf("phase = %q, want it left at %q", got, tc.phase)
			}
		})
	}
}
