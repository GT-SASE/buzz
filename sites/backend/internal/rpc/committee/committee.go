// Package committee is buzz.v1.CommitteeService: committee recruiting. It ports
// packages/api/src/routers/committee.ts and committee-cycle.ts, with the same
// rules, messages, audit rows and rate-limit keys.
package committee

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// COMMITTEE_APPLY_LIMIT and EXPORT_COMMITTEE_LIMIT of rate-limit.ts, on the same
// keys, so the TypeScript and Go backends count into one limit.
var (
	applyLimit  = ratelimit.Options{Limit: 10, Interval: time.Minute}
	exportLimit = ratelimit.Options{Limit: 5, Interval: time.Minute}
)

// exportMax is how many rows ExportCycle reads at most.
const exportMax = 5000

// Service is the handlers of buzz.v1.CommitteeService.
type Service struct {
	pool   *pgxpool.Pool
	q      *buzz.Queries
	limits *ratelimit.Limiter
	notify *notify.Notifier
	now    func() time.Time
}

// New returns the service on pool. n sends the decision emails; nil sends
// nothing.
func New(pool *pgxpool.Pool, n *notify.Notifier) *Service {
	if n == nil {
		n = &notify.Notifier{}
	}
	return &Service{pool: pool, q: buzz.New(pool), limits: ratelimit.New(pool), notify: n, now: time.Now}
}

func notFound(subject string) error {
	return rpc.Refuse(connect.CodeNotFound, subject+" not found.")
}

func badRequest(message string) error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}

func answersLocked() error {
	return badRequest("This application is already in review. Ask an officer if something should change.")
}

// uniqueViolation is SQLSTATE 23505.
func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// cyclesInPlay are the cycles that can be the one members see now, found by date
// window rather than by Semester(now): those still open plus those named for
// this semester and the next.
func (s *Service) cyclesInPlay(ctx context.Context, now time.Time) ([]buzz.BuzzCommitteeCycle, error) {
	current := terms.Semester(now)
	rows, err := s.q.CommitteeCyclesInPlay(ctx, buzz.CommitteeCyclesInPlayParams{Now: now, Semester: current, NextSemester: terms.NextSemester(current)})
	if db.IsUndefinedTable(err) {
		return nil, nil // the migration has not run: no cycle has been opened
	}
	return rows, err
}

// findCurrent is the cycle members see now (see CurrentCycle).
func (s *Service) findCurrent(ctx context.Context, now time.Time) (*buzz.BuzzCommitteeCycle, error) {
	rows, err := s.cyclesInPlay(ctx, now)
	if err != nil {
		return nil, err
	}
	return CurrentCycle(rows, now), nil
}

// findMine is the current cycle and the caller's application to it, or
// pgx.ErrNoRows with the cycle when they have none. When next semester's cycle
// has already closed, somebody who applied only to this semester's keeps theirs.
func (s *Service) findMine(ctx context.Context, now time.Time, userID string) (*buzz.BuzzCommitteeCycle, buzz.BuzzCommitteeApplication, error) {
	rows, err := s.cyclesInPlay(ctx, now)
	if err != nil {
		return nil, buzz.BuzzCommitteeApplication{}, err
	}
	// The application is keyed by user and cycle id, not by the cycle row.
	semester := terms.Semester(now)
	cycle, id := CurrentCycle(rows, now), semester
	if cycle != nil {
		id = cycle.ID
	}
	row, err := s.q.CommitteeApplicationOf(ctx, buzz.CommitteeApplicationOfParams{UserId: userID, Cycle: id})
	if !noRows(err) || id == semester || isCycleOpen(cycle.ClosesAt, now) {
		return cycle, row, err
	}
	i := slices.IndexFunc(rows, func(c buzz.BuzzCommitteeCycle) bool { return c.ID == semester })
	if i < 0 {
		return cycle, row, err
	}
	own, ownErr := s.q.CommitteeApplicationOf(ctx, buzz.CommitteeApplicationOfParams{UserId: userID, Cycle: semester})
	if noRows(ownErr) {
		return cycle, row, err
	}
	return &rows[i], own, ownErr
}

// defaultCycleID is the cycle an officer screen shows when none is picked: the
// current one if it exists, else the one that closed most recently.
func (s *Service) defaultCycleID(ctx context.Context, now time.Time) (string, error) {
	current, err := s.findCurrent(ctx, now)
	if err != nil {
		return "", err
	}
	if current != nil {
		return current.ID, nil
	}
	id, err := s.q.LatestCommitteeCycleID(ctx)
	if noRows(err) {
		return terms.Semester(now), nil
	}
	return id, err
}

func (s *Service) Mine(ctx context.Context, _ *connect.Request[buzzv1.CommitteeServiceMineRequest]) (*connect.Response[buzzv1.CommitteeServiceMineResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	cycle, row, err := s.findMine(ctx, now, caller.ID)
	res := &buzzv1.CommitteeServiceMineResponse{Label: terms.SemesterLabel(terms.Semester(now))}
	switch {
	case err == nil:
		res.Application = application(row)
	case !noRows(err) && !db.IsUndefinedTable(err):
		return nil, err
	}
	if cycle != nil {
		res.Label = terms.SemesterLabel(cycle.ID)
		res.Cycle = &cycle.ID
		res.ClosesAt = timestamppb.New(cycle.ClosesAt)
		res.Committees = committeeEnumList(cycle.Committees)
		res.Open = isCycleOpen(cycle.ClosesAt, now)
	}
	return connect.NewResponse(res), nil
}

func (s *Service) Submit(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceSubmitRequest]) (*connect.Response[buzzv1.CommitteeServiceSubmitResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in, err := parseApply(req.Msg)
	if err != nil {
		return nil, err
	}
	if err := s.limits.Assert(ctx, "committee-apply:"+caller.ID, applyLimit); err != nil {
		return nil, err
	}
	now := s.now()
	cycle, err := s.findCurrent(ctx, now)
	if err != nil {
		return nil, err
	}
	if cycle == nil || !isCycleOpen(cycle.ClosesAt, now) {
		return nil, badRequest("Committee applications are closed.")
	}

	existing, err := s.q.CommitteeApplicationOf(ctx, buzz.CommitteeApplicationOfParams{UserId: caller.ID, Cycle: cycle.ID})
	var saved *picks
	switch {
	case err == nil:
		if isLocked(existing.Status) {
			return nil, answersLocked()
		}
		p := picksOf(existing)
		saved = &p
	case !noRows(err):
		return nil, err
	}
	if len(closedPicks(in.picks, cycle.Committees, saved)) > 0 {
		return nil, badRequest("That committee is not taking applications right now.")
	}

	var row buzz.BuzzCommitteeApplication
	if saved == nil {
		row, err = s.q.InsertCommitteeApplication(ctx, buzz.InsertCommitteeApplicationParams{
			UserID:               caller.ID,
			Cycle:                cycle.ID,
			DiscordHandle:        in.handle,
			WantsEvents:          in.picks[0],
			WantsMarketing:       in.picks[1],
			WantsTreasury:        in.picks[2],
			WantsWebsite:         in.picks[3],
			EventsWhy:            pgText(in.eventsWhy),
			EventsCollabs:        pgText(in.eventsCollabs),
			MarketingWhy:         pgText(in.marketingWhy),
			MarketingConnections: pgText(in.marketingConnections),
			TreasuryWhy:          pgText(in.treasuryWhy),
			WebsiteWhy:           pgText(in.websiteWhy),
			WebsiteLinks:         pgText(in.websiteLinks),
			OtherOrgs:            pgText(in.otherOrgs),
			Comments:             pgText(in.comments),
		})
		if uniqueViolation(err) {
			return nil, rpc.Refuse(connect.CodeAlreadyExists, "You already applied this cycle.")
		}
	} else {
		// The lock was read earlier; an officer may have decided since.
		row, err = s.q.RewriteCommitteeApplication(ctx, buzz.RewriteCommitteeApplicationParams{
			ID:                   existing.ID,
			Locked:               lockedStatuses,
			DiscordHandle:        in.handle,
			WantsEvents:          in.picks[0],
			WantsMarketing:       in.picks[1],
			WantsTreasury:        in.picks[2],
			WantsWebsite:         in.picks[3],
			EventsWhy:            pgText(in.eventsWhy),
			EventsCollabs:        pgText(in.eventsCollabs),
			MarketingWhy:         pgText(in.marketingWhy),
			MarketingConnections: pgText(in.marketingConnections),
			TreasuryWhy:          pgText(in.treasuryWhy),
			WebsiteWhy:           pgText(in.websiteWhy),
			WebsiteLinks:         pgText(in.websiteLinks),
			OtherOrgs:            pgText(in.otherOrgs),
			Comments:             pgText(in.comments),
		})
		if noRows(err) {
			return nil, answersLocked()
		}
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(fill(&buzzv1.CommitteeServiceSubmitResponse{}, application(row))), nil
}

func (s *Service) Withdraw(ctx context.Context, _ *connect.Request[buzzv1.CommitteeServiceWithdrawRequest]) (*connect.Response[buzzv1.CommitteeServiceWithdrawResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limits.Assert(ctx, "committee-apply:"+caller.ID, applyLimit); err != nil {
		return nil, err
	}
	_, existing, err := s.findMine(ctx, s.now(), caller.ID)
	if noRows(err) {
		return nil, notFound("Application")
	}
	if err != nil {
		return nil, err
	}
	if isLocked(existing.Status) {
		return nil, answersLocked()
	}
	row, err := s.q.WithdrawCommitteeApplication(ctx, buzz.WithdrawCommitteeApplicationParams{ID: existing.ID, Locked: lockedStatuses})
	if noRows(err) {
		return nil, answersLocked()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(fill(&buzzv1.CommitteeServiceWithdrawResponse{}, application(row))), nil
}

func (s *Service) List(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceListRequest]) (*connect.Response[buzzv1.CommitteeServiceListResponse], error) {
	// Where the tables are not there yet, as the TypeScript does, the list is empty.
	empty := connect.NewResponse(&buzzv1.CommitteeServiceListResponse{})
	cycleID := req.Msg.GetCycle()
	if req.Msg.Cycle == nil {
		var err error
		if cycleID, err = s.defaultCycleID(ctx, s.now()); db.IsUndefinedTable(err) {
			return empty, nil
		} else if err != nil {
			return nil, err
		}
	}
	rows, err := s.q.ListCommitteeApplications(ctx, buzz.ListCommitteeApplicationsParams{Cycle: cycleID})
	if db.IsUndefinedTable(err) {
		return empty, nil
	}
	if err != nil {
		return nil, err
	}
	res := &buzzv1.CommitteeServiceListResponse{Rows: make([]*buzzv1.CommitteeApplicationRow, len(rows))}
	for i, r := range rows {
		res.Rows[i] = rowOf(r.BuzzCommitteeApplication, r.Name, r.Email)
	}
	return connect.NewResponse(res), nil
}

func (s *Service) ById(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceByIdRequest]) (*connect.Response[buzzv1.CommitteeServiceByIdResponse], error) {
	r, err := s.q.CommitteeApplicationDetail(ctx, req.Msg.Id)
	if noRows(err) {
		return nil, notFound("Application")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(fill(&buzzv1.CommitteeServiceByIdResponse{}, rowOf(r.BuzzCommitteeApplication, r.Name, r.Email))), nil
}

func (s *Service) SetStatus(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceSetStatusRequest]) (*connect.Response[buzzv1.CommitteeServiceSetStatusResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, status := req.Msg.Id, statusText(req.Msg.Status)

	var updated buzz.BuzzCommitteeApplication
	var applicant *notify.Applicant
	var cycle string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Locked, so the logged "before" is the status this change replaces.
		existing, err := q.LockCommitteeApplication(ctx, id)
		if noRows(err) {
			return notFound("Application")
		}
		if err != nil {
			return err
		}
		// Only the member applying again reopens it.
		if existing.Status == "withdrawn" && status != existing.Status {
			return rpc.Refuse(connect.CodeFailedPrecondition, "This application was withdrawn.")
		}
		// The same status again is a retry of a change whose answer was lost.
		if e := req.Msg.ExpectedStatus; e != nil && existing.Status != statusText(*e) && existing.Status != status {
			return rpc.Refuse(connect.CodeAborted, "Someone else changed the status after you opened this application. Check it, then choose again.")
		}
		if updated, err = q.SetCommitteeApplicationStatus(ctx, buzz.SetCommitteeApplicationStatusParams{ID: id, Status: status}); err != nil {
			return err
		}
		// Only a change of status tells the applicant anything.
		if existing.Status == status {
			return nil
		}
		applicant, cycle = &notify.Applicant{Email: existing.Email, Name: existing.Name.String}, existing.Cycle
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     caller.ID,
			Action:      "committee.set_status",
			TargetType:  "application",
			TargetID:    id,
			TargetLabel: existing.Email,
			Before:      map[string]any{"status": existing.Status, "cycle": existing.Cycle},
			After:       map[string]any{"status": status, "cycle": existing.Cycle},
		})
	})
	if err != nil {
		return nil, err
	}

	// After the commit: a failed send never undoes the decision.
	notice := notify.NoNotice
	if applicant != nil {
		notice = s.notify.ApplicationDecision(ctx, *applicant, status, cycle)
	}
	res := fill(&buzzv1.CommitteeServiceSetStatusResponse{}, application(updated))
	res.Notice = notice.Proto()
	return connect.NewResponse(res), nil
}

// SetNotes saves the interview notes. Notes someone else saved since these were
// read are not replaced: there is no copy to bring them back from.
func (s *Service) SetNotes(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceSetNotesRequest]) (*connect.Response[buzzv1.CommitteeServiceSetNotesResponse], error) {
	notes, err := parseNotes(req.Msg.OfficerNotes)
	if err != nil {
		return nil, err
	}
	var row buzz.BuzzCommitteeApplication
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		existing, err := q.LockCommitteeApplication(ctx, req.Msg.Id)
		if noRows(err) {
			return notFound("Application")
		}
		if err != nil {
			return err
		}
		// The same notes again are a retry of a save whose answer was lost.
		held := existing.OfficerNotes.String
		if e := req.Msg.ExpectedNotes; e != nil && *e != held && pgText(notes).String != held {
			return rpc.Refuse(connect.CodeAborted, "Someone else saved these notes after you opened them. Copy your text, then load their version.")
		}
		row, err = q.SetCommitteeApplicationNotes(ctx, buzz.SetCommitteeApplicationNotesParams{ID: req.Msg.Id, OfficerNotes: pgText(notes)})
		return err
	})
	if err != nil {
		return nil, err
	}
	res := fill(&buzzv1.CommitteeServiceSetNotesResponse{}, application(row))
	res.OfficerNotes = textPtr(row.OfficerNotes)
	return connect.NewResponse(res), nil
}

func (s *Service) ExportCycle(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceExportCycleRequest]) (*connect.Response[buzzv1.CommitteeServiceExportCycleResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limits.Assert(ctx, "export-committee:"+caller.ID, exportLimit); err != nil {
		return nil, err
	}
	cycleID := req.Msg.GetCycle()
	if req.Msg.Cycle == nil {
		if cycleID, err = s.defaultCycleID(ctx, s.now()); err != nil {
			return nil, err
		}
	}
	rows, err := s.q.ListCommitteeApplications(ctx, buzz.ListCommitteeApplicationsParams{
		Cycle:   cycleID,
		MaxRows: pgtype.Int4{Int32: exportMax, Valid: true},
	})
	if err != nil {
		return nil, err
	}
	truncated := len(rows) >= exportMax
	if err := audit.Record(ctx, s.q, audit.Entry{
		ActorID:    caller.ID,
		Action:     "export.committee",
		TargetType: "cycle",
		TargetID:   cycleID,
		After:      map[string]any{"rows": len(rows), "truncated": truncated},
	}); err != nil {
		return nil, err
	}
	res := &buzzv1.CommitteeServiceExportCycleResponse{Cycle: cycleID, Truncated: truncated, Rows: make([]*buzzv1.CommitteeExportRow, len(rows))}
	for i, r := range rows {
		res.Rows[i] = exportRow(r)
	}
	return connect.NewResponse(res), nil
}

// Cycles is every recruiting window, newest first, with how many applied.
func (s *Service) Cycles(ctx context.Context, _ *connect.Request[buzzv1.CommitteeServiceCyclesRequest]) (*connect.Response[buzzv1.CommitteeServiceCyclesResponse], error) {
	now := s.now()
	cycles, err := s.q.ListCommitteeCycles(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.q.CountCommitteeApplicationsByCycle(ctx)
	if err != nil {
		return nil, err
	}
	current := terms.Semester(now)
	if c := CurrentCycle(cycles, now); c != nil {
		current = c.ID
	}
	res := &buzzv1.CommitteeServiceCyclesResponse{
		Current:      current,
		CurrentLabel: terms.SemesterLabel(current),
		// The semesters an officer can still open: this one and the next.
		Cycles: make([]*buzzv1.CommitteeCycleSummary, len(cycles)),
	}
	for _, id := range openable(now) {
		if !slices.ContainsFunc(cycles, func(c buzz.BuzzCommitteeCycle) bool { return c.ID == id }) {
			res.Openable = append(res.Openable, &buzzv1.CommitteeOpenableSemester{Id: id, Label: terms.SemesterLabel(id)})
		}
	}
	for i, c := range cycles {
		summary := &buzzv1.CommitteeCycleSummary{
			Id:         c.ID,
			Label:      terms.SemesterLabel(c.ID),
			ClosesAt:   timestamppb.New(c.ClosesAt),
			Committees: committeeEnumList(c.Committees),
			Open:       isCycleOpen(c.ClosesAt, now),
		}
		for _, n := range counts {
			if n.Cycle == c.ID {
				summary.Applications = n.N
			}
		}
		res.Cycles[i] = summary
	}
	return connect.NewResponse(res), nil
}

func (s *Service) OpenCycle(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceOpenCycleRequest]) (*connect.Response[buzzv1.CommitteeServiceOpenCycleResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	closesAt := req.Msg.ClosesAt.AsTime()
	if !closesAt.After(now) {
		return nil, badRequest("Pick a close date in the future.")
	}
	id := terms.Semester(closesAt)
	if req.Msg.Semester != nil {
		id = *req.Msg.Semester
	}
	if !slices.Contains(openable(now), id) {
		return nil, badRequest("Open applications for this semester or the next one.")
	}
	createdBy := pgtype.Text{String: caller.ID, Valid: true}
	var row buzz.BuzzCommitteeCycle
	if req.Msg.Committees == nil {
		row, err = s.q.InsertCommitteeCycle(ctx, buzz.InsertCommitteeCycleParams{ID: id, ClosesAt: closesAt, CreatedById: createdBy})
	} else {
		row, err = s.q.InsertCommitteeCycleWith(ctx, buzz.InsertCommitteeCycleWithParams{
			ID: id, ClosesAt: closesAt, CreatedById: createdBy, Committees: committeeTexts(req.Msg.Committees.Ids),
		})
	}
	if uniqueViolation(err) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("%s applications already exist. Change the close date instead.", terms.SemesterLabel(id)))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.CommitteeServiceOpenCycleResponse{
		Id: row.ID, ClosesAt: timestamppb.New(row.ClosesAt), Committees: committeeEnumList(row.Committees),
		CreatedById: textPtr(row.CreatedById), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: stamp(row.UpdatedAt),
	}), nil
}

// SetCycleCloses moves the close date. A date in the past closes applications now.
func (s *Service) SetCycleCloses(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceSetCycleClosesRequest]) (*connect.Response[buzzv1.CommitteeServiceSetCycleClosesResponse], error) {
	row, err := s.q.SetCommitteeCycleCloses(ctx, buzz.SetCommitteeCycleClosesParams{ID: req.Msg.Id, ClosesAt: req.Msg.ClosesAt.AsTime()})
	if noRows(err) {
		return nil, notFound("Committee cycle")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.CommitteeServiceSetCycleClosesResponse{
		Id: row.ID, ClosesAt: timestamppb.New(row.ClosesAt), Committees: committeeEnumList(row.Committees),
		CreatedById: textPtr(row.CreatedById), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: stamp(row.UpdatedAt),
	}), nil
}

// SetCycleCommittees is which committees this cycle takes applications for.
// With the committees it was changed from, it does not replace a change made
// since.
func (s *Service) SetCycleCommittees(ctx context.Context, req *connect.Request[buzzv1.CommitteeServiceSetCycleCommitteesRequest]) (*connect.Response[buzzv1.CommitteeServiceSetCycleCommitteesResponse], error) {
	params := buzz.SetCommitteeCycleCommitteesParams{ID: req.Msg.Id, Committees: committeeTexts(req.Msg.Committees.Ids)}
	var row buzz.BuzzCommitteeCycle
	var err error
	if opened := req.Msg.Opened; opened == nil {
		row, err = s.q.SetCommitteeCycleCommittees(ctx, params)
	} else {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			held, err := q.LockCommitteeCycleCommittees(ctx, req.Msg.Id)
			if err != nil {
				return err
			}
			// The same committees again are a retry of a save whose answer was lost.
			now := committeeTexts(committeeEnumList(held))
			if !slices.Equal(now, committeeTexts(opened.Ids)) && !slices.Equal(now, params.Committees) {
				return rpc.Refuse(connect.CodeAborted, "Someone else changed these committees. Check them, then choose again.")
			}
			row, err = q.SetCommitteeCycleCommittees(ctx, params)
			return err
		})
	}
	if noRows(err) {
		return nil, notFound("Committee cycle")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.CommitteeServiceSetCycleCommitteesResponse{
		Id: row.ID, ClosesAt: timestamppb.New(row.ClosesAt), Committees: committeeEnumList(row.Committees),
		CreatedById: textPtr(row.CreatedById), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: stamp(row.UpdatedAt),
	}), nil
}
