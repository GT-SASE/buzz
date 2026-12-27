package election

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// The officer's side of ElectionService: the calls of routers/election.ts that
// are adminProcedure. Every one is ACCESS_OFFICER, which the access interceptor
// enforces before a handler runs, so none of them checks the role again.

// exportLimit is EXPORT_ROSTER_LIMIT of rate-limit.ts, on the same key
// (export-tally:<id>), so the TypeScript and Go backends count into one limit.
var exportLimit = ratelimit.Options{Limit: 5, Interval: time.Minute}

const (
	electionTitleMax = 120
	positionTitleMax = 80
	positionsMax     = 20
	positionsLocked  = "Positions are locked once voting opens."
)

// instant is a time of a request as the TypeScript held it, a Date of whole
// milliseconds. Nil is unset.
func instant(t *timestamppb.Timestamp) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.AsTime().Truncate(time.Millisecond), Valid: true}
}

// iso is toISOString() of a stored time, or nil (JSON null) for NULL: how an
// audit row writes a time.
func iso(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}

// sameInstant is a.getTime() === b.getTime(), with two NULLs equal.
func sameInstant(a, b pgtype.Timestamptz) bool {
	if a.Valid != b.Valid {
		return false
	}
	return !a.Valid || a.Time.Truncate(time.Millisecond).Equal(b.Time.Truncate(time.Millisecond))
}

// jsNow is the clock of a TypeScript call: a Date, whole milliseconds.
func jsNow() time.Time { return time.Now().Truncate(time.Millisecond) }

// checkSchedule is checkSchedule of routers/election.ts: closing must follow
// opening, and still be ahead.
func checkSchedule(opensAt, closesAt pgtype.Timestamptz, at time.Time) error {
	if closesAt.Valid && !closesAt.Time.After(at) {
		return flow.BadRequest("The closing time has to be in the future.")
	}
	if opensAt.Valid && closesAt.Valid && !closesAt.Time.After(opensAt.Time) {
		return flow.BadRequest("Voting has to close after it opens.")
	}
	return nil
}

// checkTitle is z.string().trim().min(1).max(max) of a title: trimmed, and
// counted as zod 4 counts a string (jstext.ZodLen: code points, a surrogate pair is one), not
// in the UTF-16 units of .length. Every problem with a value is a violation of
// the field.
func checkTitle(raw, field, noun string, max int) (string, *rpc.Violation) {
	title := jstext.Trim(raw)
	switch {
	case title == "":
		return "", &rpc.Violation{Field: field, Message: "Enter " + noun + "."}
	case jstext.ZodLen(title) > max:
		return "", &rpc.Violation{Field: field, Message: "Keep the " + noun + " to " + strconv.Itoa(max) + " characters or fewer."}
	}
	return title, nil
}

// officerInline is how long an officer's own call sends the announcement it
// started, so the counts it answers with are those of a list that fits (the
// legacy behaviour). A longer list is finished by a drain, after the answer.
const officerInline = 5 * time.Second

// pendingN is the count owed of a flag.
func pendingN(b bool) int {
	if b {
		return 1
	}
	return 0
}

// noticeOf is the Notice an officer reads after a change that told people.
func noticeOf(n flow.Notice) *buzzv1.Notice {
	return &buzzv1.Notice{
		Sent: n.Sent, Failed: n.Failed, Skipped: n.Skipped,
		Channel: buzzv1.NoticeChannel(buzzv1.NoticeChannel_value["NOTICE_CHANNEL_"+strings.ToUpper(n.Channel)]),
	}
}

// phaseOf is the phase an enum names.
func phaseOf(p buzzv1.ElectionPhase) flow.Phase {
	return flow.Phase(strings.ToLower(strings.TrimPrefix(p.String(), "ELECTION_PHASE_")))
}

func candidateStatusText(s buzzv1.CandidateStatus) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "CANDIDATE_STATUS_"))
}

func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// whileNominatingAlone is whileNominating under FOR UPDATE: only the one write
// holds the election's row. The count of positions a write checks (at most 20,
// at least 1) is read under the lock, because under the shared lock two writes
// both read 19 and both add, or both read 2 and both remove. The TypeScript
// checks it under the shared lock and has that race.
func (s *Service) whileNominatingAlone(ctx context.Context, electionID, closedMessage string, write func(q *buzz.Queries, title string) error) error {
	return s.holdNominating(ctx, closedMessage, func(q *buzz.Queries) (phase, title string, err error) {
		locked, err := q.ElectionLock(ctx, electionID)
		return locked.Phase, locked.Title, err
	}, write)
}

// Years is every school year with an election, and this one, newest first.
func (s *Service) Years(ctx context.Context, _ *connect.Request[buzzv1.ElectionServiceYearsRequest]) (*connect.Response[buzzv1.ElectionServiceYearsResponse], error) {
	stored, err := s.q.ElectionYears(ctx)
	if err != nil {
		return nil, err
	}
	years := stored
	if current := terms.SchoolYear(time.Now()); !slices.Contains(years, current) {
		years = append(years, current)
	}
	slices.Sort(years)
	slices.Reverse(years)
	return connect.NewResponse(&buzzv1.ElectionServiceYearsResponse{Years: years}), nil
}

// List is one school year's elections as an officer sees them. Counts per
// candidate show only once voting is closed, so nobody running the election
// watches the race; turnout shows throughout. Like Current it starts the phase
// changes that are due.
func (s *Service) List(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceListRequest]) (*connect.Response[buzzv1.ElectionServiceListResponse], error) {
	run, err := s.flow.RunScheduledFlips(ctx, time.Now())
	owe(ctx, run.Queued)
	if err != nil {
		return nil, err
	}
	year := terms.SchoolYear(time.Now())
	if req.Msg.Year != nil {
		year = *req.Msg.Year
	}

	var (
		tree  []buzz.ElectionTreeRow
		tally []buzz.ElectionYearTallyRow
		rolls []buzz.ElectionRollSizesRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { tree, err = s.q.ElectionTree(gctx, year); return })
	g.Go(func() (err error) { tally, err = s.q.ElectionYearTally(gctx, year); return })
	g.Go(func() (err error) { rolls, err = s.q.ElectionRollSizes(gctx, year); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}

	perCandidate := make(map[string]int32, len(tally))
	// Ballots cast on each position: the sum of its counts, where each ballot is
	// one row. A ranked ballot is several, so those positions count their voters.
	perPosition := map[string]int32{}
	for _, row := range tally {
		perCandidate[row.CandidateId] = row.Votes
		perPosition[row.PositionId] += row.Votes
	}
	if slices.ContainsFunc(tree, func(row buzz.ElectionTreeRow) bool { return row.Seats.Int32 > 1 }) {
		turnout, err := s.q.ElectionYearTurnout(ctx, year)
		if err != nil {
			return nil, err
		}
		voters := make(map[string]int32, len(turnout))
		for _, row := range turnout {
			voters[row.PositionId] = row.Voters
		}
		for _, row := range tree {
			if row.Seats.Int32 > 1 {
				perPosition[row.PositionId.String] = voters[row.PositionId.String]
			}
		}
	}
	rollSize := make(map[string]int32, len(rolls))
	for _, row := range rolls {
		rollSize[row.ElectionId] = row.N
	}

	at := time.Now()
	res := &buzzv1.ElectionServiceListResponse{}
	elections := map[string]*buzzv1.ElectionServiceListResponse_Election{}
	approved := map[string]bool{} // elections with an approved candidate
	positions := map[string]*buzzv1.ElectionServiceListResponse_Position{}
	shown := map[string]*tallied{}
	for _, row := range tree {
		e := elections[row.ElectionId]
		if e == nil {
			e = &buzzv1.ElectionServiceListResponse_Election{
				Id: row.ElectionId, Year: year, Title: row.ElectionTitle, Phase: phaseEnum(row.Phase),
				OpensAt: ts(row.OpensAt), ClosesAt: ts(row.ClosesAt), MinCheckIns: row.MinCheckIns, RollFrozenAt: ts(row.RollFrozenAt),
			}
			if row.RollFrozenAt.Valid {
				size := rollSize[row.ElectionId]
				e.RollSize = &size
			}
			elections[row.ElectionId] = e
			res.Elections = append(res.Elections, e)
		}
		if !row.PositionId.Valid {
			continue
		}
		p := positions[row.PositionId.String]
		if p == nil {
			p = &buzzv1.ElectionServiceListResponse_Position{Id: row.PositionId.String, Title: row.PositionTitle.String, Voters: perPosition[row.PositionId.String], Seats: row.Seats.Int32}
			positions[row.PositionId.String] = p
			e.Positions = append(e.Positions, p)
		}
		if !row.CandidateId.Valid {
			continue
		}
		c := &buzzv1.ElectionServiceListResponse_Candidate{
			Id: row.CandidateId.String, Email: shownEmail(row.Email.String), Statement: row.Statement.String, Status: statusEnum(row.Status.String),
		}
		if row.Name.Valid {
			c.Name = &row.Name.String
		}
		if phase := flow.Phase(row.Phase); phase == flow.Closed || phase == flow.Published {
			votes := perCandidate[row.CandidateId.String]
			c.Votes = &votes
			if row.Status.String == "approved" {
				if shown[p.Id] == nil {
					shown[p.Id] = &tallied{seats: p.Seats}
				}
				shown[p.Id].add(votes, row.Email.String, &c.Outcome)
			}
		}
		if row.Status.String == "approved" {
			approved[row.ElectionId] = true
		}
		p.Candidates = append(p.Candidates, c)
	}
	decide(shown)
	// Its opening time has passed but it cannot open: say why.
	for _, e := range res.Elections {
		if e.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING || e.OpensAt == nil || e.OpensAt.AsTime().After(at) {
			continue
		}
		stuck := ""
		if e.ClosesAt != nil && !e.ClosesAt.AsTime().After(at) {
			stuck = flow.PastClosing
		} else if !approved[e.Id] {
			stuck = flow.NotReady
		}
		if stuck != "" {
			e.Stuck = &stuck
		}
	}
	return connect.NewResponse(res), nil
}

// Create opens a new election for this school year, taking nominations, with
// its positions in the order given. The members who may take part are told after
// it commits.
func (s *Service) Create(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceCreateRequest]) (*connect.Response[buzzv1.ElectionServiceCreateResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	var problems []rpc.Violation
	title, bad := checkTitle(m.Title, "title", "a title", electionTitleMax)
	if bad != nil {
		problems = append(problems, *bad)
	}
	positionTitles := make([]string, len(m.Positions))
	switch {
	case len(m.Positions) == 0:
		problems = append(problems, rpc.Violation{Field: "positions", Message: "Add at least one position."})
	case len(m.Positions) > positionsMax:
		problems = append(problems, rpc.Violation{Field: "positions", Message: "An election has at most 20 positions."})
	default:
		for i, raw := range m.Positions {
			t, problem := checkTitle(raw, "positions", "a position title", positionTitleMax)
			if problem != nil {
				problems = append(problems, *problem)
				break
			}
			positionTitles[i] = t
		}
	}
	if len(problems) > 0 {
		return nil, rpc.Invalid(problems...)
	}

	at := jsNow()
	opensAt, closesAt := instant(m.OpensAt), instant(m.ClosesAt)
	if err := checkSchedule(opensAt, closesAt, at); err != nil {
		return nil, err
	}
	params := buzz.ElectionInsertParams{
		Year: terms.SchoolYear(at), Title: title, OpensAt: opensAt, ClosesAt: closesAt,
		CreatedByID: pgtype.Text{String: caller.ID, Valid: true},
	}
	if m.MinCheckIns != nil {
		params.MinCheckIns = pgtype.Int4{Int32: *m.MinCheckIns, Valid: true}
	}

	var created buzz.BuzzElection
	var queued string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if created, err = q.ElectionInsert(ctx, params); err != nil {
			return err
		}
		// The announcement a new election owes is written with it.
		if queued, err = s.flow.Queue(ctx, q, created.ID, created.Title, flow.Phase(created.Phase)); err != nil {
			return err
		}
		orders := make([]int32, len(positionTitles))
		for i := range orders {
			orders[i] = int32(i)
		}
		if err := q.ElectionInsertPositions(ctx, buzz.ElectionInsertPositionsParams{ElectionID: created.ID, Titles: positionTitles, SortOrders: orders}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.create", TargetType: "election",
			TargetID: created.ID, TargetLabel: created.Title,
			After: map[string]any{
				"positions": len(positionTitles), "opensAt": iso(opensAt), "closesAt": iso(closesAt), "minCheckIns": created.MinCheckIns,
			},
		})
	})
	if err != nil {
		return nil, err
	}

	// A new election opens for nominations, and that is announced: sent here for as
	// long as the inline budget allows, and left to a drain beyond it.
	notice, pending := s.flow.DrainOne(ctx, queued, officerInline)
	owe(ctx, pendingN(pending))
	return connect.NewResponse(&buzzv1.ElectionServiceCreateResponse{
		Id: created.ID, Year: created.Year, Title: created.Title, Phase: phaseEnum(created.Phase),
		OpensAt: ts(created.OpensAt), ClosesAt: ts(created.ClosesAt), MinCheckIns: created.MinCheckIns, RollFrozenAt: ts(created.RollFrozenAt),
		CreatedById: textPtr(created.CreatedById), CreatedAt: ts(pgtype.Timestamptz{Time: created.CreatedAt, Valid: true}), UpdatedAt: ts(created.UpdatedAt),
		Notice: noticeOf(notice),
	}), nil
}

// textPtr is the optional string of a nullable text column.
func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// Configure changes the schedule and the eligibility rule. While nominating all
// three can change; once voting is open only the closing time can (to extend or
// shorten it), since the voter list is already frozen. Nothing after that.
func (s *Service) Configure(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceConfigureRequest]) (*connect.Response[buzzv1.ElectionServiceConfigureResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	var problems []rpc.Violation
	if m.OpensAt != nil && m.ClearOpensAt {
		problems = append(problems, rpc.Violation{Field: "opens_at", Message: "Send a time or clear it, not both."})
	}
	if m.ClosesAt != nil && m.ClearClosesAt {
		problems = append(problems, rpc.Violation{Field: "closes_at", Message: "Send a time or clear it, not both."})
	}
	if len(problems) > 0 {
		return nil, rpc.Invalid(problems...)
	}

	var updated buzz.ElectionConfigureRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		e, err := q.ElectionLock(ctx, m.ElectionId)
		if noRows(err) {
			return flow.NotFound("Election")
		}
		if err != nil {
			return err
		}

		// A time left out is the election's own; one cleared is NULL.
		at := jsNow()
		opensAt, closesAt := e.OpensAt, e.ClosesAt
		if m.OpensAt != nil || m.ClearOpensAt {
			opensAt = instant(m.OpensAt)
		}
		if m.ClosesAt != nil || m.ClearClosesAt {
			closesAt = instant(m.ClosesAt)
		}
		minCheckIns := e.MinCheckIns
		if m.MinCheckIns != nil {
			minCheckIns = *m.MinCheckIns
		}

		switch flow.Phase(e.Phase) {
		case flow.Voting:
			if !sameInstant(opensAt, e.OpensAt) || minCheckIns != e.MinCheckIns {
				return flow.BadRequest("The voter list is frozen once voting opens. Only the closing time can change.")
			}
			if err := checkSchedule(pgtype.Timestamptz{}, closesAt, at); err != nil {
				return err
			}
		case flow.Nominating:
			if err := checkSchedule(opensAt, closesAt, at); err != nil {
				return err
			}
		default:
			return flow.BadRequest("This election is over; its schedule is fixed.")
		}

		if updated, err = q.ElectionConfigure(ctx, buzz.ElectionConfigureParams{ID: e.ID, OpensAt: opensAt, ClosesAt: closesAt, MinCheckIns: minCheckIns}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.configure", TargetType: "election",
			TargetID: e.ID, TargetLabel: e.Title,
			Before: map[string]any{"opensAt": iso(e.OpensAt), "closesAt": iso(e.ClosesAt), "minCheckIns": e.MinCheckIns},
			After:  map[string]any{"opensAt": iso(updated.OpensAt), "closesAt": iso(updated.ClosesAt), "minCheckIns": updated.MinCheckIns},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceConfigureResponse{
		Id: updated.ID, OpensAt: ts(updated.OpensAt), ClosesAt: ts(updated.ClosesAt), MinCheckIns: updated.MinCheckIns,
	}), nil
}

// AddPosition adds a position at the end, while the election is taking
// nominations.
func (s *Service) AddPosition(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceAddPositionRequest]) (*connect.Response[buzzv1.ElectionServiceAddPositionResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	title, bad := checkTitle(req.Msg.Title, "title", "a position title", positionTitleMax)
	if bad != nil {
		return nil, rpc.Invalid(*bad)
	}
	electionID := req.Msg.ElectionId
	var created buzz.ElectionInsertPositionRow
	err = s.whileNominatingAlone(ctx, electionID, positionsLocked, func(q *buzz.Queries, electionTitle string) error {
		stats, err := q.ElectionPositionStats(ctx, electionID)
		if err != nil {
			return err
		}
		if stats.N >= positionsMax {
			return flow.BadRequest("An election has at most 20 positions.")
		}
		if created, err = q.ElectionInsertPosition(ctx, buzz.ElectionInsertPositionParams{ElectionID: electionID, Title: title, SortOrder: stats.Top + 1, Seats: optionalInt4(req.Msg.Seats)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.edit_positions", TargetType: "election",
			TargetID: electionID, TargetLabel: electionTitle,
			After: map[string]any{"added": title, "seats": cmp.Or(req.Msg.GetSeats(), 1)},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceAddPositionResponse{Id: created.ID, Title: created.Title}), nil
}

// optionalInt4 is an optional field as a nullable argument: unset is NULL.
func optionalInt4(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

// RenamePosition changes a position's title, and how many win it, while the
// election is taking nominations.
func (s *Service) RenamePosition(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceRenamePositionRequest]) (*connect.Response[buzzv1.ElectionServiceRenamePositionResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	title, bad := checkTitle(req.Msg.Title, "title", "a position title", positionTitleMax)
	if bad != nil {
		return nil, rpc.Invalid(*bad)
	}
	positionID := req.Msg.PositionId
	position, err := s.q.ElectionPositionWithElection(ctx, positionID)
	if noRows(err) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	err = s.whileNominating(ctx, position.ElectionId, positionsLocked, func(q *buzz.Queries, electionTitle string) error {
		before, after := map[string]any{"renamed": nil}, map[string]any{"renamed": title}
		old, err := q.ElectionPositionNow(ctx, positionID)
		if err != nil && !noRows(err) {
			return err
		}
		if err == nil { // null if it is gone
			before["renamed"] = old.Title
			if seats := req.Msg.Seats; seats != nil && *seats != old.Seats {
				before["seats"], after["seats"] = old.Seats, *seats
			}
		}
		if err := q.ElectionRenamePosition(ctx, buzz.ElectionRenamePositionParams{ID: positionID, Title: title, Seats: optionalInt4(req.Msg.Seats)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.edit_positions", TargetType: "election",
			TargetID: position.ElectionId, TargetLabel: electionTitle,
			Before: before,
			After:  after,
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceRenamePositionResponse{Id: positionID, Title: title}), nil
}

// RemovePosition removes a position, and the candidates under it, while the
// election is taking nominations. An election keeps at least one.
func (s *Service) RemovePosition(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceRemovePositionRequest]) (*connect.Response[buzzv1.ElectionServiceRemovePositionResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	positionID := req.Msg.PositionId
	position, err := s.q.ElectionPositionWithElection(ctx, positionID)
	if noRows(err) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	err = s.whileNominatingAlone(ctx, position.ElectionId, positionsLocked, func(q *buzz.Queries, electionTitle string) error {
		n, err := q.ElectionPositionCount(ctx, position.ElectionId)
		if err != nil {
			return err
		}
		if n <= 1 {
			return flow.BadRequest("An election needs at least one position.")
		}
		var removed any // the title it had, or null if it is already gone
		title, err := q.ElectionDeletePosition(ctx, positionID)
		if err != nil && !noRows(err) {
			return err
		}
		if err == nil {
			removed = title
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.edit_positions", TargetType: "election",
			TargetID: position.ElectionId, TargetLabel: electionTitle,
			Before: map[string]any{"removed": removed},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceRemovePositionResponse{Id: positionID}), nil
}

// SetCandidateStatus approves, rejects or returns a candidate to pending. The
// ballot is fixed once voting opens, so it is refused then, under the same
// shared lock a nomination takes: an approval cannot land after the flip.
func (s *Service) SetCandidateStatus(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceSetCandidateStatusRequest]) (*connect.Response[buzzv1.ElectionServiceSetCandidateStatusResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	candidateID, status := req.Msg.CandidateId, candidateStatusText(req.Msg.Status)
	candidate, err := s.q.ElectionCandidate(ctx, candidateID)
	if noRows(err) {
		return nil, flow.NotFound("Candidate")
	}
	if err != nil {
		return nil, err
	}
	position, err := s.q.ElectionPositionWithElection(ctx, candidate.PositionId)
	if noRows(err) {
		return nil, flow.NotFound("Position")
	}
	if err != nil {
		return nil, err
	}
	var updated buzz.ElectionSetCandidateStatusRow
	err = s.whileNominating(ctx, position.ElectionId, "The ballot is locked once voting opens.", func(q *buzz.Queries, electionTitle string) error {
		// A candidate who withdrew since the check above is not found: the
		// TypeScript would log a review of nobody.
		before, err := q.ElectionCandidateReview(ctx, candidateID)
		if noRows(err) {
			return flow.NotFound("Candidate")
		}
		if err != nil {
			return err
		}
		if updated, err = q.ElectionSetCandidateStatus(ctx, buzz.ElectionSetCandidateStatusParams{ID: candidateID, Status: status}); noRows(err) {
			return flow.NotFound("Candidate")
		} else if err != nil {
			return err
		}
		// Who they are: their name, or their email when they have none.
		who := before.Email
		if before.Name.Valid {
			who = before.Name.String
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.review_candidate", TargetType: "election",
			TargetID: position.ElectionId, TargetLabel: electionTitle,
			Before: map[string]any{"status": before.Status},
			// The id is what a removal of the account scrubs the name by.
			After: map[string]any{"status": status, "candidate": who, "candidateUserId": before.UserID},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceSetCandidateStatusResponse{Id: updated.ID, Status: statusEnum(updated.Status)}), nil
}

// SetPhase moves an election one step, or voting back to nominating while
// nobody has voted: the flow's one way to change a phase, which locks the
// election row FOR UPDATE, freezes the voter list on opening, shuffles the
// ballots on closing and audits the officer.
func (s *Service) SetPhase(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceSetPhaseRequest]) (*connect.Response[buzzv1.ElectionServiceSetPhaseResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.flow.Advance(ctx, flow.Options{ElectionID: req.Msg.ElectionId, To: phaseOf(req.Msg.Phase), ActorID: caller.ID, Inline: officerInline})
	if err != nil {
		return nil, err
	}
	owe(ctx, pendingN(res.Pending))
	// Not scheduled, so it always changes or fails.
	if !res.Changed {
		return nil, flow.BadRequest(res.Reason)
	}
	return connect.NewResponse(&buzzv1.ElectionServiceSetPhaseResponse{Id: res.ID, Phase: phaseEnum(string(res.Phase)), Notice: noticeOf(res.Notice)}), nil
}

// ExportTally is the tally as spreadsheet rows, once voting is closed. Counts
// only: there is no voter anywhere in it. The audit row is written before the
// rows are handed over, and a call that cannot be logged is not answered.
func (s *Service) ExportTally(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceExportTallyRequest]) (*connect.Response[buzzv1.ElectionServiceExportTallyResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "export-tally:"+caller.ID, exportLimit); err != nil {
		return nil, err
	}
	tally, err := s.flow.TallyRows(ctx, req.Msg.ElectionId)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, s.q, audit.Entry{
		ActorID: caller.ID, Action: "export.election_tally", TargetType: "election",
		TargetID: req.Msg.ElectionId, TargetLabel: tally.Title,
		After: map[string]any{"rows": len(tally.Rows) - 1, "truncated": false},
	}); err != nil {
		return nil, err
	}
	res := &buzzv1.ElectionServiceExportTallyResponse{Title: tally.Title, Year: tally.Year, Rows: make([]*structpb.ListValue, len(tally.Rows))}
	for i, row := range tally.Rows {
		list, err := structpb.NewList(row)
		if err != nil {
			return nil, err
		}
		res.Rows[i] = list
	}
	return connect.NewResponse(res), nil
}

// Delete removes an election that is still taking nominations. The phase is read
// under the lock a flip takes, so an election cannot be deleted as voting opens.
func (s *Service) Delete(ctx context.Context, req *connect.Request[buzzv1.ElectionServiceDeleteRequest]) (*connect.Response[buzzv1.ElectionServiceDeleteResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		e, err := q.ElectionLock(ctx, req.Msg.ElectionId)
		if noRows(err) {
			return flow.NotFound("Election")
		}
		if err != nil {
			return err
		}
		if flow.Phase(e.Phase) != flow.Nominating {
			return flow.BadRequest("Only an election still taking nominations can be deleted.")
		}
		if err := q.ElectionDelete(ctx, e.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "election.delete", TargetType: "election",
			TargetID: e.ID, TargetLabel: e.Title,
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ElectionServiceDeleteResponse{Id: req.Msg.ElectionId}), nil
}

// removedAccount is whether the address is the placeholder of a removed account.
func removedAccount(email string) bool { return strings.HasSuffix(email, "@removed.invalid") }

// shownEmail is the address to show for a candidate: none for a removed account.
func shownEmail(email string) string {
	if removedAccount(email) {
		return ""
	}
	return email
}
