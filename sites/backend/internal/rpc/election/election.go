// Package election is buzz.v1.ElectionService, a port of
// packages/api/src/routers/election.ts: the member's calls here, and the
// officer's in officer.go. Phases change in internal/election, which every call
// that reads or votes in an election runs first, so a time that has passed takes
// effect on the request and not at the next cron run.
//
// The ballot is secret. buzz_election_voter says who voted and
// buzz_election_ballot says what was chosen. The ballot has no voter, no time
// and no value the voter row holds, and the vote transaction writes the two in
// separate statements that share none. Nothing here reads the two tables
// together, logs a vote or audits one, and no response returns the choice of a
// ballot to anyone but the member who has just cast it. A ranked ballot is
// several rows, and once the election is closed nothing records that they belong
// together.
package election

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/timestamppb"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Service serves the election tables to a signed-in member.
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
	flow  *flow.Flow
}

// owe says that n announcements wait for a drain that this call did not make:
// the response, or the error, carries rpc.DrainHeader, and the web then asks
// for it (after it has answered the member), which cmd/server serves.
func owe(ctx context.Context, n int) {
	if n > 0 {
		rpc.Owe(ctx, "election")
	}
}

// New serves from pool, with phases changed by f. A nil pool is for tests of the
// Mux, which refuse every call before a handler runs.
func New(pool *pgxpool.Pool, f *flow.Flow) *Service {
	return &Service{pool: pool, q: buzz.New(pool), limit: ratelimit.New(pool), flow: f}
}

// ts is an instant as the TypeScript read it from the driver: whole
// milliseconds. It is unset for a NULL.
func ts(t pgtype.Timestamptz) *timestamppb.Timestamp {
	if !t.Valid {
		return nil
	}
	return timestamppb.New(t.Time.Truncate(time.Millisecond))
}

// isUniqueViolation is SQLSTATE 23505: the primary key of buzz_election_voter
// when a member votes twice on a position, or the unique key of
// buzz_election_candidate when they stand twice.
func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// whileNominating runs write while the election is still nominating, under a
// shared lock on its row. The flow takes the same row FOR UPDATE, so a phase
// flip waits for the write or the write sees the new phase: no nomination,
// withdrawal, approval or position edit lands in an election after voting
// opened. Vote does the same for ballots. write is given the election's title,
// which an officer's audit row names.
func (s *Service) whileNominating(ctx context.Context, electionID, closedMessage string, write func(q *buzz.Queries, title string) error) error {
	return s.holdNominating(ctx, closedMessage, func(q *buzz.Queries) (phase, title string, err error) {
		locked, err := q.ElectionLockShared(ctx, electionID)
		return locked.Phase, locked.Title, err
	}, write)
}

// holdNominating runs write in a transaction after lock has taken its lock on the
// election's row and answered the phase and title it saw. An election that is
// not found or not nominating is closedMessage.
func (s *Service) holdNominating(ctx context.Context, closedMessage string, lock func(q *buzz.Queries) (phase, title string, err error), write func(q *buzz.Queries, title string) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		phase, title, err := lock(q)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || flow.Phase(phase) != flow.Nominating {
			return flow.BadRequest(closedMessage)
		}
		return write(q, title)
	})
}

func phaseEnum(phase string) buzzv1.ElectionPhase {
	return buzzv1.ElectionPhase(buzzv1.ElectionPhase_value["ELECTION_PHASE_"+strings.ToUpper(phase)])
}

func statusEnum(status string) buzzv1.CandidateStatus {
	return buzzv1.CandidateStatus(buzzv1.CandidateStatus_value["CANDIDATE_STATUS_"+strings.ToUpper(status)])
}

// tallied is a position whose counts are shown: its seats, and each approved
// candidate's total with where their outcome goes.
type tallied struct {
	seats     int32
	standings []flow.Standing
	outcomes  []*buzzv1.CandidateOutcome
}

func (p *tallied) add(total int32, email string, outcome *buzzv1.CandidateOutcome) {
	p.standings = append(p.standings, flow.Standing{Total: int64(total), Removed: removedAccount(email)})
	p.outcomes = append(p.outcomes, outcome)
}

// decide says how each candidate of these positions came out, by the rule of
// flow.Outcomes. A removed account holds nothing.
func decide(positions map[string]*tallied) {
	for _, p := range positions {
		for i, o := range flow.Outcomes(p.seats, p.standings) {
			if !p.standings[i].Removed {
				*p.outcomes[i] = buzzv1.CandidateOutcome(o)
			}
		}
	}
}

// Current is this school year's elections as a member sees them: approved
// candidates only, the caller's own candidacies, whether they have voted on
// each position (never for whom, because a ballot carries no voter), and counts
// only once an officer has published.
func (s *Service) Current(ctx context.Context, _ *connect.Request[buzzv1.ElectionServiceCurrentRequest]) (*connect.Response[buzzv1.ElectionServiceCurrentResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	// A scheduled time that has passed takes effect on this request, not at the
	// next cron run. Its announcement is drained after the response, on the
	// web's say-so (DrainHeader).
	run, err := s.flow.RunScheduledFlips(ctx, time.Now())
	owe(ctx, run.Queued)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	year := terms.SchoolYear(now)
	window := terms.SchoolYearWindow(now)

	// The year's elections, and the member's own footprint on them (voted, on the
	// voter list, checked in) in one statement, so that it agrees with itself.
	// Two connections at once, of the pool's five.
	var (
		tree []buzz.ElectionTreeRow
		mine buzz.ElectionMineRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { tree, err = s.q.ElectionTree(gctx, year); return })
	g.Go(func() (err error) {
		mine, err = s.q.ElectionMine(gctx, buzz.ElectionMineParams{UserID: c.ID, Year: year, FromAt: window.From, ToAt: window.To})
		return
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	// Counts show once an officer has published and not before, so the ballots
	// are not read until an election has been. They are a statement of their own,
	// because none may name both the voter rows and the ballots.
	var tally []buzz.ElectionYearTallyRow
	if slices.ContainsFunc(tree, func(row buzz.ElectionTreeRow) bool { return flow.Phase(row.Phase) == flow.Published }) {
		if tally, err = s.q.ElectionYearTally(ctx, year); err != nil {
			return nil, err
		}
	}

	counts := make(map[string]int32, len(tally))
	for _, row := range tally {
		counts[row.CandidateId] = row.Votes
	}
	votedOn := make(map[string]bool, len(mine.VotedPositions))
	for _, id := range mine.VotedPositions {
		votedOn[id] = true
	}
	frozenFor := make(map[string]bool, len(mine.RolledElections))
	for _, id := range mine.RolledElections {
		frozenFor[id] = true
	}

	res := &buzzv1.ElectionServiceCurrentResponse{Year: year, CheckIns: mine.CheckIns}
	elections := map[string]*buzzv1.ElectionServiceCurrentResponse_Election{}
	positions := map[string]*buzzv1.ElectionServiceCurrentResponse_Position{}
	shown := map[string]*tallied{}
	for _, row := range tree {
		e := elections[row.ElectionId]
		if e == nil {
			e = &buzzv1.ElectionServiceCurrentResponse_Election{
				Id:          row.ElectionId,
				Title:       row.ElectionTitle,
				Phase:       phaseEnum(row.Phase),
				OpensAt:     ts(row.OpensAt),
				ClosesAt:    ts(row.ClosesAt),
				MinCheckIns: row.MinCheckIns,
				RollFrozen:  row.RollFrozenAt.Valid,
				// Once voting has opened the frozen list decides; before, the rule.
				Eligible: mine.CheckIns >= row.MinCheckIns,
			}
			if row.RollFrozenAt.Valid {
				e.Eligible = frozenFor[row.ElectionId]
			}
			elections[row.ElectionId] = e
			res.Elections = append(res.Elections, e)
		}
		if !row.PositionId.Valid {
			continue
		}
		p := positions[row.PositionId.String]
		if p == nil {
			p = &buzzv1.ElectionServiceCurrentResponse_Position{
				Id: row.PositionId.String, Title: row.PositionTitle.String, Voted: votedOn[row.PositionId.String],
				Seats: row.Seats.Int32,
			}
			positions[row.PositionId.String] = p
			e.Positions = append(e.Positions, p)
		}
		if !row.CandidateId.Valid {
			continue
		}
		if row.CandidateUserId.String == c.ID {
			p.Mine = &buzzv1.ElectionServiceCurrentResponse_Mine{
				Id: row.CandidateId.String, Status: statusEnum(row.Status.String), Statement: row.Statement.String,
			}
		}
		if row.Status.String != "approved" {
			continue
		}
		cand := &buzzv1.ElectionServiceCurrentResponse_Candidate{
			Id: row.CandidateId.String, Name: "Member", Statement: row.Statement.String,
		}
		if row.Name.Valid {
			cand.Name = row.Name.String
		}
		if flow.Phase(row.Phase) == flow.Published {
			votes := counts[row.CandidateId.String]
			cand.Votes = &votes
			if shown[p.Id] == nil {
				shown[p.Id] = &tallied{seats: p.Seats}
			}
			shown[p.Id].add(votes, row.Email.String, &cand.Outcome)
		}
		p.Candidates = append(p.Candidates, cand)
	}
	decide(shown)
	return connect.NewResponse(res), nil
}

// Nominate puts the caller forward for a position, as themselves: the body
// names no member. A statement is one to 1000 characters once trimmed, counted
// in code points as zod counts them (z.string().trim().min(1).max(1000)), which
// the schema cannot say, so it is checked here.
func (s *Service) Nominate(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceNominateRequest]) (*connect.Response[buzzv1.ElectionServiceNominateResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	statement := jstext.Trim(req.Msg.Statement)
	switch {
	case statement == "":
		return nil, rpc.Invalid(rpc.Violation{Field: "statement", Message: "Enter a statement."})
	case jstext.ZodLen(statement) > 1000:
		return nil, rpc.Invalid(rpc.Violation{Field: "statement", Message: "Keep the statement to 1000 characters or fewer."})
	}
	if err := s.limit.Assert(ctx, "election:"+c.ID, ratelimit.ElectionAction); err != nil {
		return nil, err
	}
	position, err := s.q.ElectionPositionWithElection(ctx, req.Msg.PositionId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	var created buzz.ElectionInsertCandidateRow
	err = s.whileNominating(ctx, position.ElectionId, "Nominations are closed for this election.", func(q *buzz.Queries, _ string) (err error) {
		created, err = q.ElectionInsertCandidate(ctx, buzz.ElectionInsertCandidateParams{
			PositionId: req.Msg.PositionId, UserId: c.ID, Statement: statement,
		})
		return
	})
	if isUniqueViolation(err) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "You are already running for this position.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceNominateResponse{Id: created.ID, Status: statusEnum(created.Status)}), nil
}

// WithdrawNomination takes back the caller's own candidacy. Another member's is
// not found, so the call does not say whether it exists.
func (s *Service) WithdrawNomination(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceWithdrawNominationRequest]) (*connect.Response[buzzv1.ElectionServiceWithdrawNominationResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "election:"+c.ID, ratelimit.ElectionAction); err != nil {
		return nil, err
	}
	candidate, err := s.q.ElectionCandidate(ctx, req.Msg.CandidateId)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil || candidate.UserId != c.ID {
		return nil, flow.NotFound("Nomination")
	}
	position, err := s.q.ElectionPositionWithElection(ctx, candidate.PositionId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	err = s.whileNominating(ctx, position.ElectionId, "Nominations are closed. Ask an officer.", func(q *buzz.Queries, _ string) error {
		return q.ElectionDeleteCandidate(ctx, candidate.ID)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceWithdrawNominationResponse{Id: candidate.ID}), nil
}

// Vote casts the caller's one ballot for a position: one candidate, or up to as
// many as the position has seats, first choice first. It is all or nothing,
// final, and it returns no tally.
//
// One transaction under a shared lock on the election row: the flow takes it
// FOR UPDATE and waits for the ballot, so a ballot is counted in the voting
// phase or refused, never counted after close. A closing time that has passed
// refuses ballots even before the cron flips the phase. Who voted goes in
// buzz_election_voter, whose primary key refuses a second vote, and what was
// chosen in buzz_election_ballot, which carries no voter.
func (s *Service) Vote(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceVoteRequest]) (*connect.Response[buzzv1.ElectionServiceVoteResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	positionID, choices := req.Msg.PositionId, req.Msg.CandidateIds
	// A page from before candidate_ids sends candidate_id, which says enough only
	// where there is one seat.
	single := req.Msg.CandidateId != ""
	if single == (len(choices) > 0) {
		return nil, rpc.Invalid(rpc.Violation{Field: "candidate_id", Message: "Choose a candidate."})
	}
	if single {
		choices = []string{req.Msg.CandidateId}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(choices)))) != len(choices) {
		return nil, flow.BadRequest("Rank each candidate only once.")
	}
	if err := s.limit.Assert(ctx, "election:"+c.ID, ratelimit.ElectionAction); err != nil {
		return nil, err
	}
	run, err := s.flow.RunScheduledFlips(ctx, time.Now())
	owe(ctx, run.Queued)
	if err != nil {
		return nil, err
	}
	notOpen := func() error { return flow.BadRequest("Voting is not open for this election.") }
	position, err := s.q.ElectionPositionWithElection(ctx, positionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	if flow.Phase(position.Phase) != flow.Voting {
		return nil, notOpen()
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := q.ElectionLockShared(ctx, position.ElectionId)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || flow.Phase(locked.Phase) != flow.Voting || locked.Over {
			return notOpen()
		}
		// The candidates are read under the lock, so one an officer rejected while
		// this request was on its way cannot get a ballot: nothing about the ballot
		// or its seats can change until this transaction ends.
		var seats int32
		for _, id := range choices {
			candidate, err := q.ElectionCandidate(ctx, id)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err != nil || candidate.PositionId != positionID || candidate.Status != "approved" {
				return flow.BadRequest("That candidate is not on this ballot.")
			}
			seats = candidate.Seats
		}
		switch {
		case single && seats > 1:
			return flow.BadRequest("Reload the page to rank your choices.")
		case len(choices) > int(seats):
			return flow.BadRequest("Choose no more candidates than the position has seats.")
		}
		listed, err := q.ElectionOnRoll(ctx, buzz.ElectionOnRollParams{ElectionId: position.ElectionId, UserId: c.ID})
		if err != nil {
			return err
		}
		if !listed {
			return rpc.Refuse(connect.CodePermissionDenied, "You were not on the voter list when voting opened. It is frozen at that moment.")
		}
		if err := q.ElectionInsertVoter(ctx, buzz.ElectionInsertVoterParams{ElectionId: position.ElectionId, PositionId: positionID, VoterId: c.ID}); err != nil {
			return err
		}
		for rank, id := range choices {
			if err := q.ElectionInsertBallot(ctx, buzz.ElectionInsertBallotParams{PositionId: positionID, CandidateId: id, Points: flow.Points(seats, rank)}); err != nil {
				return err
			}
		}
		return nil
	})
	if isUniqueViolation(err) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "You already voted for this position.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceVoteResponse{PositionId: positionID, CandidateId: choices[0]}), nil
}
