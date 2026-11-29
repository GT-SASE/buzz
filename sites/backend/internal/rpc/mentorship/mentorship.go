// Package mentorship is buzz.v1.MentorshipService, a port of
// packages/api/src/routers/mentorship.ts. This file is the member side: the
// calls any signed-in member makes about their own signup and group.
package mentorship

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// noteMax is the longest note, in UTF-16 code units once trimmed: zod's count.
const noteMax = 400

// Service reads and writes buzz_mentorship_enrollment (a member's signup for a
// school year) and buzz_kin_membership (their seat for a semester).
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
	// now is the clock the officer's calls read, which a test of the school year
	// and semester moves.
	now func() time.Time
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse every
// call before a handler runs.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: buzz.New(pool), limit: ratelimit.New(pool), now: time.Now}
}

// The refusals are built per call: a connect error allocates its headers on
// first use, so one shared value would race between requests.
func notFound(what string) error { return rpc.Refuse(connect.CodeNotFound, what+" not found.") }
func badRequest(message string) error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}
func inGroupThisSemester() error {
	return badRequest("You are in a kin group this semester. Leave it first.")
}

// enrollKey is the limiter key every member call that changes a signup or a
// seat shares, and the TypeScript router uses too.
func enrollKey(userID string) string { return "mentorship-enroll:" + userID }

// when is the school year and the semester of now, the two keys a member's rows
// are read by.
func when(now time.Time) (year, semester string) {
	return terms.SchoolYear(now), terms.Semester(now)
}

// Mine is this school year's signup with this semester's seat, or nothing.
func (s *Service) Mine(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceMineRequest]) (*connect.Response[buzzv1.MentorshipServiceMineResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	year, term := when(time.Now())
	row, err := s.q.MentorshipMine(ctx, buzz.MentorshipMineParams{UserID: c.ID, Year: year, Semester: term})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&buzzv1.MentorshipServiceMineResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceMineResponse{Signup: &buzzv1.MentorshipSeat{
		UserId:     row.UserId,
		Year:       row.Year,
		Role:       roleOf(row.Role),
		Status:     statusOf(row.Status),
		Note:       text(row.Note),
		Points:     row.Points,
		EnrolledAt: instant(row.EnrolledAt),
		CreatedAt:  timestamppb.New(row.CreatedAt),
		UpdatedAt:  instant(row.UpdatedAt),
		GroupId:    text(row.GroupId),
	}}), nil
}

// ExpressInterest signs the caller up for this school year. It is one upsert,
// so a double click converges on one row, and an enrolled member stays enrolled.
func (s *Service) ExpressInterest(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceExpressInterestRequest]) (*connect.Response[buzzv1.MentorshipServiceExpressInterestResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	// The input is checked before anything is counted, as zod runs first.
	note, err := parseNote(req.Msg.Note)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, enrollKey(c.ID), ratelimit.MentorshipEnroll); err != nil {
		return nil, err
	}
	year, term := when(time.Now())
	var out *buzzv1.MentorshipSignup
	// The signup is locked before the seat is read, so a join cannot seat the
	// member between the check and the write.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockSignupStatus(ctx, buzz.LockSignupStatusParams{UserID: c.ID, Year: year}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		seated, err := q.HasSeat(ctx, buzz.HasSeatParams{UserID: c.ID, Semester: term})
		if err != nil {
			return err
		}
		if seated {
			return inGroupThisSemester()
		}
		row, err := q.SaveSignup(ctx, buzz.SaveSignupParams{
			UserID: c.ID,
			Year:   year,
			Role:   strings.ToLower(strings.TrimPrefix(req.Msg.Role.String(), rolePrefix)),
			Note:   note,
		})
		out = signup(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceExpressInterestResponse{Signup: out}), nil
}

// Withdraw marks the caller's signup withdrawn. A member in a group leaves it
// first.
func (s *Service) Withdraw(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceWithdrawRequest]) (*connect.Response[buzzv1.MentorshipServiceWithdrawResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, enrollKey(c.ID), ratelimit.MentorshipEnroll); err != nil {
		return nil, err
	}
	year, term := when(time.Now())
	var out *buzzv1.MentorshipSignup
	// The signup is locked before the seat is read, so a join cannot seat the
	// member between the check and the write.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockSignupStatus(ctx, buzz.LockSignupStatusParams{UserID: c.ID, Year: year}); errors.Is(err, pgx.ErrNoRows) {
			return notFound("Signup")
		} else if err != nil {
			return err
		}
		seated, err := q.HasSeat(ctx, buzz.HasSeatParams{UserID: c.ID, Semester: term})
		if err != nil {
			return err
		}
		if seated {
			return inGroupThisSemester()
		}
		out, err = updated(q.WithdrawSignup(ctx, buzz.WithdrawSignupParams{UserID: c.ID, Year: year}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceWithdrawResponse{Signup: out}), nil
}

// seatTally is what Groups adds up for one group.
type seatTally struct {
	members, points int32
	mentors         []string
}

// Groups is one semester's groups with headcount and points. A mentor is shown
// by name so a mentee can choose; mentees' names and emails are not read here.
func (s *Service) Groups(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceGroupsRequest]) (*connect.Response[buzzv1.MentorshipServiceGroupsResponse], error) {
	_, term := when(time.Now())
	if req.Msg.Semester != nil {
		term = *req.Msg.Semester
	}
	groups, err := s.q.KinGroupsOf(ctx, term)
	if err != nil {
		return nil, err
	}
	seats, err := s.q.KinSeatsOf(ctx, buzz.KinSeatsOfParams{Year: terms.SchoolYearOfSemester(term), Semester: term})
	if err != nil {
		return nil, err
	}
	tally := map[string]*seatTally{}
	for _, seat := range seats {
		t := tally[seat.GroupId]
		if t == nil {
			t = &seatTally{}
			tally[seat.GroupId] = t
		}
		t.members++
		t.points += seat.Points
		if seat.Role == "mentor" {
			name := "Mentor"
			if seat.Name.Valid {
				name = seat.Name.String
			}
			t.mentors = append(t.mentors, name)
		}
	}
	res := &buzzv1.MentorshipServiceGroupsResponse{Groups: make([]*buzzv1.KinGroupSummary, 0, len(groups))}
	for _, g := range groups {
		t := tally[g.ID]
		if t == nil {
			t = &seatTally{}
		}
		summary := &buzzv1.KinGroupSummary{
			Id:          g.ID,
			Semester:    g.Semester,
			Name:        g.Name,
			Description: text(g.Description),
			IsOpen:      g.IsOpen,
			MemberCount: t.members,
			Points:      t.points,
			Mentors:     t.mentors,
		}
		if g.Capacity.Valid {
			summary.Capacity = &g.Capacity.Int32
		}
		res.Groups = append(res.Groups, summary)
	}
	return connect.NewResponse(res), nil
}

// MyGroup is the caller's group this semester with everyone in it, or nothing.
func (s *Service) MyGroup(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceMyGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceMyGroupResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	_, term := when(time.Now())
	group, err := s.q.MyKinGroup(ctx, buzz.MyKinGroupParams{UserID: c.ID, Semester: term})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&buzzv1.MentorshipServiceMyGroupResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.q.MyKinGroupMembers(ctx, buzz.MyKinGroupMembersParams{UserID: c.ID, Semester: term})
	if err != nil {
		return nil, err
	}
	members := make([]*buzzv1.KinGroupMember, 0, len(rows))
	for _, m := range rows {
		members = append(members, &buzzv1.KinGroupMember{
			UserId: m.UserId,
			Role:   roleOf(m.Role),
			Points: m.Points,
			Name:   text(m.Name),
			Email:  m.Email,
		})
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceMyGroupResponse{Group: &buzzv1.KinGroup{
		Id:          group.ID,
		Name:        group.Name,
		Description: text(group.Description),
		Members:     members,
	}}), nil
}

// JoinGroup seats the caller in an open group of this semester. The group row
// is locked first and the caller's signup second, the order of the TypeScript,
// so two members racing for the last seat cannot both take it and a member
// double clicking cannot take two.
func (s *Service) JoinGroup(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceJoinGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceJoinGroupResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, enrollKey(c.ID), ratelimit.MentorshipEnroll); err != nil {
		return nil, err
	}
	year, term := when(time.Now())
	var out *buzzv1.MentorshipSignup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		group, err := q.LockKinGroup(ctx, buzz.LockKinGroupParams{ID: req.Msg.GroupId, Semester: term})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Kin group")
		}
		if err != nil {
			return err
		}
		if !group.IsOpen {
			return badRequest("That group is invite-only. Ask an officer to place you.")
		}
		status, err := q.LockSignupStatus(ctx, buzz.LockSignupStatusParams{UserID: c.ID, Year: year})
		if errors.Is(err, pgx.ErrNoRows) || status == "withdrawn" {
			return badRequest("Sign up as a mentor or mentee first.")
		}
		if err != nil {
			return err
		}
		seated, err := q.HasSeat(ctx, buzz.HasSeatParams{UserID: c.ID, Semester: term})
		if err != nil {
			return err
		}
		if seated {
			return badRequest("You are already in a kin group. Leave it first.")
		}
		if group.Capacity.Valid {
			taken, err := q.CountKinSeats(ctx, req.Msg.GroupId)
			if err != nil {
				return err
			}
			if taken >= int64(group.Capacity.Int32) {
				return badRequest("That group is full.")
			}
		}
		if err := q.SeatMember(ctx, buzz.SeatMemberParams{UserID: c.ID, Semester: term, GroupID: req.Msg.GroupId}); err != nil {
			return err
		}
		out, err = updated(q.EnrollSignup(ctx, buzz.EnrollSignupParams{UserID: c.ID, Year: year}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceJoinGroupResponse{Signup: out}), nil
}

// LeaveGroup takes the caller out of their group and back to signed up. The
// year's points stay with them.
func (s *Service) LeaveGroup(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceLeaveGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceLeaveGroupResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, enrollKey(c.ID), ratelimit.MentorshipEnroll); err != nil {
		return nil, err
	}
	year, term := when(time.Now())
	var out *buzzv1.MentorshipSignup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The signup first, then the seat, the order of every call that takes both
		// (see db/queries/buzz/mentorship_officer.sql). A seat with no signup is
		// left all the same.
		if _, err := q.LockSignupStatus(ctx, buzz.LockSignupStatusParams{UserID: c.ID, Year: year}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		removed, err := q.UnseatMember(ctx, buzz.UnseatMemberParams{UserID: c.ID, Semester: term})
		if err != nil {
			return err
		}
		if removed == 0 {
			return badRequest("You are not in a kin group.")
		}
		out, err = updated(q.ReturnSignupToInterested(ctx, buzz.ReturnSignupToInterestedParams{UserID: c.ID, Year: year}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceLeaveGroupResponse{Signup: out}), nil
}

// parseNote is the note as zod makes it: trimmed, then at most 400 UTF-16 code
// units. protovalidate counts code points and cannot trim, so the schema does
// not say it. An unset note stays NULL; one that trims to nothing is stored as
// "", as it is today. The problem is written as the violation protovalidate
// would write (rpc.Invalid), so the facade makes the same ZodError of it.
func parseNote(note *string) (pgtype.Text, error) {
	if note == nil {
		return pgtype.Text{}, nil
	}
	trimmed := jstext.Trim(*note)
	n := 0
	for _, r := range trimmed {
		n += utf16.RuneLen(r)
	}
	if n > noteMax {
		return pgtype.Text{}, rpc.Invalid(rpc.Violation{Field: "note", Message: "Keep the note to 400 characters or fewer."})
	}
	return pgtype.Text{String: trimmed, Valid: true}, nil
}

// updated is what an UPDATE ... RETURNING answered. A row that is gone by then
// (the member deleted between the read and the write) is an empty reply, as the
// TypeScript's undefined is, not an error.
func updated(row buzz.BuzzMentorshipEnrollment, err error) (*buzzv1.MentorshipSignup, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return signup(row), nil
}
