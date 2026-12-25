package election

// The secret ballot, as tests. A ballot must never be linkable to its voter: not
// by the tables, not by what the vote transaction writes, not by the queries
// that read them, and not by anything the service logs or audits.

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func columnsOf(t *testing.T, pool *pgxpool.Pool, table string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT column_name FROM information_schema.columns WHERE table_name = $1 ORDER BY column_name`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func TestBallotsStoreWhatWasChosenWithNoVoter(t *testing.T) {
	// ports: elections-v2 "the secret ballot stores what was chosen with no voter, and a deleted member changes no tally"
	r := newRig(t)
	r.member(t, "runner", 1)
	a, b := r.member(t, "voter-a", 1), r.member(t, "voter-b", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)
	for _, voter := range []buzzv1connect.ElectionServiceClient{a, b} {
		if err := vote(voter, e.Positions[0], e.Candidates[0]); err != nil {
			t.Fatal(err)
		}
	}

	// The ballot has an id, the choice and its points, with no voter and no time; the voter
	// row has the member and where they voted, with no choice and no time.
	if got := columnsOf(t, r.pool, "buzz_election_ballot"); !slices.Equal(got, []string{"candidateId", "id", "points", "positionId"}) {
		t.Errorf("buzz_election_ballot columns = %v", got)
	}
	if got := columnsOf(t, r.pool, "buzz_election_voter"); !slices.Equal(got, []string{"electionId", "positionId", "voterId"}) {
		t.Errorf("buzz_election_voter columns = %v", got)
	}
	rows, err := r.pool.Query(t.Context(), `SELECT row_to_json(b)::text FROM buzz_election_ballot b`)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for rows.Next() {
		var ballot string
		if err := rows.Scan(&ballot); err != nil {
			t.Fatal(err)
		}
		seen++
		for _, voter := range []string{"voter-a", "voter-b"} {
			if strings.Contains(ballot, voter) {
				t.Errorf("a ballot row holds %s: %s", voter, ballot)
			}
		}
	}
	rows.Close()
	if seen != 2 {
		t.Errorf("ballots = %d, want 2", seen)
	}
	if got := r.count(t, `SELECT count(*) FROM buzz_election_voter WHERE "voterId" IN ('voter-a', 'voter-b')`); got != 2 {
		t.Errorf("voter rows = %d, want both members", got)
	}

	// Closing, publishing, then deleting a voter leaves the count alone.
	for _, to := range []flow.Phase{flow.Closed, flow.Published} {
		if err := r.advance(t, e.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	votes := func() int32 {
		res := currentOf(t, r.client("runner"))
		return *electionIn(t, res, e.ID).Positions[0].Candidates[0].Votes
	}
	if before := votes(); before != 2 {
		t.Fatalf("votes = %d, want 2", before)
	}
	r.exec(t, `DELETE FROM buzz_user WHERE id = 'voter-a'`)
	if after := votes(); after != 2 {
		t.Errorf("votes after a voter was deleted = %d, want 2", after)
	}
	if got := r.ballots(t, e.Positions[0]); got != 2 {
		t.Errorf("ballots after a voter was deleted = %d, want 2", got)
	}
}

// tracer records every statement sent and its arguments.
type tracer struct {
	mu    sync.Mutex
	calls []traced
}

type traced struct {
	sql  string
	args []any
}

func (tr *tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.calls = append(tr.calls, traced{sql: d.SQL, args: d.Args})
	return ctx
}

func (tr *tracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (tr *tracer) take() []traced {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := tr.calls
	tr.calls = nil
	return out
}

func TestAVoteWritesVoterAndBallotWithNoValueInCommon(t *testing.T) {
	// A vote writes one row to each table in one transaction. What it sends for
	// the ballot names the position and the choice and nothing of the voter, and
	// what it sends for the voter names the member and nothing of the choice, so
	// no id or time in the two rows can pair them. Read off the wire.
	seed, url := testdb.New(t)
	tr := &tracer{}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Tracer = tr
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	rpctest.User(t, seed, "runner", "MEMBER")
	rpctest.User(t, seed, "voter", "MEMBER")
	electiontest.CheckIn(t, seed, "voter", 1)
	e := electiontest.Elect(t, seed, electiontest.Spec{Candidates: []string{"runner"}})
	f := flow.New(pool, nil)
	if _, err := f.Advance(t.Context(), flow.Options{ElectionID: e.ID, To: flow.Voting, ActorID: "officer"}); err != nil {
		t.Fatal(err)
	}
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewElectionServiceHandler(New(pool, f), opts...)
	})
	voter := buzzv1connect.NewElectionServiceClient(http.DefaultClient, srv.URL, rpctest.As("voter", "MEMBER"))
	tr.take()

	if err := vote(voter, e.Positions[0], e.Candidates[0]); err != nil {
		t.Fatal(err)
	}

	insert := regexp.MustCompile(`INSERT INTO (buzz_election_\w+)`)
	var voterWrite, ballotWrite *traced
	calls := tr.take()
	for i, c := range calls {
		if slices.Contains(c.args, any("voter")) && slices.Contains(c.args, any(e.Candidates[0])) {
			t.Errorf("one statement carries both the voter and the choice: %s %v", c.sql, c.args)
		}
		if strings.Contains(c.sql, "buzz_election_voter") && strings.Contains(c.sql, "buzz_election_ballot") {
			t.Errorf("one statement names both tables: %s", c.sql)
		}
		if m := insert.FindStringSubmatch(c.sql); m != nil && m[1] == "buzz_election_voter" {
			voterWrite = &calls[i]
		} else if m != nil && m[1] == "buzz_election_ballot" {
			ballotWrite = &calls[i]
		}
	}
	if voterWrite == nil || ballotWrite == nil {
		t.Fatalf("the vote wrote voter %v and ballot %v, want both", voterWrite != nil, ballotWrite != nil)
	}
	if !slices.Equal(voterWrite.args, []any{e.ID, e.Positions[0], "voter"}) {
		t.Errorf("voter row = %v, want the election, the position and the member", voterWrite.args)
	}
	if !slices.Equal(ballotWrite.args, []any{e.Positions[0], e.Candidates[0], int32(1)}) {
		t.Errorf("ballot row = %v, want the position, the choice and one point", ballotWrite.args)
	}
}

func TestNoQueryJoinsVoterToBallot(t *testing.T) {
	// The two tables meet in no SQL: not in a query file, not in a statement
	// written by hand in Go. Only the vote transaction writes to both, in two
	// statements (TestAVoteWritesVoterAndBallotWithNoValueInCommon).
	const voter, ballot = "buzz_election_voter", "buzz_election_ballot"
	backend := filepath.Join("..", "..", "..")
	quoted := regexp.MustCompile("(?s)`[^`]*`")
	checked := 0
	err := filepath.WalkDir(backend, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(path)
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "tools" || strings.HasSuffix(slash, "internal/gen") {
				return filepath.SkipDir
			}
			return nil
		}
		// A query file holds statements ended by a semicolon. A Go file is checked
		// for a raw string that holds both names, except the tests, which name
		// both, and the code sqlc wrote, which holds the query files' statements.
		var statements []string
		switch {
		case strings.HasPrefix(slash, "../../../db/queries/") && strings.HasSuffix(slash, ".sql"):
			text, err := os.ReadFile(path) //nolint:gosec // G304: a file of this module, found by the walk.
			if err != nil {
				return err
			}
			statements = strings.Split(string(text), ";")
		case strings.HasSuffix(slash, ".go") && !strings.HasSuffix(slash, "_test.go") && !strings.HasPrefix(slash, "../../../internal/db/buzz/"):
			text, err := os.ReadFile(path) //nolint:gosec // G304: a file of this module, found by the walk.
			if err != nil {
				return err
			}
			statements = quoted.FindAllString(string(text), -1)
		default:
			return nil
		}
		checked++
		for _, s := range statements {
			if strings.Contains(s, voter) && strings.Contains(s, ballot) {
				t.Errorf("%s has a statement that names both %s and %s:\n%s", slash, voter, ballot, strings.TrimSpace(s))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Errorf("checked %d files, want the query files and the Go sources: the walk is not finding them", checked)
	}
}

func TestVotingLeavesNoTraceInTheLogOrTheAudit(t *testing.T) {
	// A vote is not logged and not audited, so neither can pair a ballot with a
	// voter. The log lines of refused votes name the member and the refusal, never
	// the choice; the audit holds the phase changes and a count.
	r := newRig(t)
	r.member(t, "runner", 1)
	a, b, off := r.member(t, "voter-a", 1), r.member(t, "voter-b", 1), r.member(t, "off-list", 0)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	r.open(t, e.ID)
	position, candidate := e.Positions[0], e.Candidates[0]

	for _, voter := range []buzzv1connect.ElectionServiceClient{a, b} {
		if err := vote(voter, position, candidate); err != nil {
			t.Fatal(err)
		}
	}
	// Refused votes of every kind: twice, off the list, for a stranger.
	for _, err := range []error{vote(a, position, candidate), vote(off, position, candidate), vote(b, position, "not-a-candidate")} {
		if err == nil {
			t.Fatal("a vote that must be refused was accepted")
		}
	}

	if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action <> 'election.set_phase'`); n != 0 {
		t.Errorf("audit rows other than a phase change = %d, want none", n)
	}
	rows, err := r.pool.Query(t.Context(), `SELECT row_to_json(l)::text FROM buzz_audit_log l`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{candidate, "voter-a", "voter-b"} {
			if strings.Contains(line, secret) {
				t.Errorf("an audit row holds %s: %s", secret, line)
			}
		}
	}
	rows.Close()

	logged := strings.TrimSpace(r.srv.Log.String())
	if lines := strings.Split(logged, "\n"); logged == "" || len(lines) != 3 {
		t.Fatalf("the three refused votes wrote %d log lines: %q", len(lines), logged)
	}
	for _, line := range strings.Split(logged, "\n") {
		if strings.Contains(line, candidate) || strings.Contains(line, "not-a-candidate") {
			t.Errorf("a log line names the choice: %s", line)
		}
	}
}
