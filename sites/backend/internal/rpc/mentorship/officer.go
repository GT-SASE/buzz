package mentorship

// The officer side of packages/api/src/routers/mentorship.ts: the signups of a
// school year, the kin groups of a semester, and the points an officer awards.
// Every method here is ACCESS_OFFICER, so the access interceptor has refused a
// member before a handler runs. Rows are locked in one order, here, in the
// member's calls and in the TypeScript router, so instances of both can run at
// once without deadlocking: the group, then the member's signup, then their seat
// (see db/queries/buzz/mentorship_officer.sql).

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const (
	nameMax        = 80
	descriptionMax = 600
)

// awardKey is the limiter key both award calls share, and the TypeScript router
// uses too: the officer's own, so one officer cannot run up the ledger.
func awardKey(officerID string) string { return "mentorship-award:" + officerID }

// List is the signups of the school year a semester falls in, with the seat each
// member holds in that semester.
func (s *Service) List(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceListRequest]) (*connect.Response[buzzv1.MentorshipServiceListResponse], error) {
	_, term := when(s.now())
	if req.Msg.Semester != nil {
		term = *req.Msg.Semester
	}
	rows, err := s.q.MentorshipRoster(ctx, buzz.MentorshipRosterParams{Year: terms.SchoolYearOfSemester(term), Semester: term})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.MentorshipServiceListResponse{Rows: make([]*buzzv1.MentorshipRosterRow, 0, len(rows))}
	for _, r := range rows {
		res.Rows = append(res.Rows, &buzzv1.MentorshipRosterRow{
			UserId:     r.UserId,
			Role:       roleOf(r.Role),
			Status:     statusOf(r.Status),
			Note:       text(r.Note),
			Points:     r.Points,
			EnrolledAt: instant(r.EnrolledAt),
			CreatedAt:  timestamppb.New(r.CreatedAt),
			Name:       text(r.Name),
			Email:      r.Email,
			GroupId:    text(r.GroupId),
		})
	}
	return connect.NewResponse(res), nil
}

// Semesters is every semester with a signup or a group, newest first. The one
// it is now is always there.
func (s *Service) Semesters(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceSemestersRequest]) (*connect.Response[buzzv1.MentorshipServiceSemestersResponse], error) {
	found, err := s.q.MentorshipSemesters(ctx)
	if err != nil {
		return nil, err
	}
	_, term := when(s.now())
	all := append(found, term)
	slices.SortFunc(all, func(a, b string) int {
		return cmp.Or(cmp.Compare(semesterOrder(b), semesterOrder(a)), strings.Compare(b, a))
	})
	return connect.NewResponse(&buzzv1.MentorshipServiceSemestersResponse{Semesters: slices.Compact(all)}), nil
}

// semesterOrder puts fall after spring of the same year: 2026 spring is 4052,
// fall 4053. An id that is not a term and a year sorts last.
func semesterOrder(id string) int {
	term, year, _ := strings.Cut(id, "-")
	n, err := strconv.Atoi(year)
	if err != nil {
		return 0
	}
	if term == "fall" {
		return n*2 + 1
	}
	return n * 2
}

// SetStatus moves a signup to a status. Anything but enrolled also takes the
// member out of this semester's group. Whether the signup exists is read before
// the transaction, as the TypeScript does.
func (s *Service) SetStatus(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceSetStatusRequest]) (*connect.Response[buzzv1.MentorshipServiceSetStatusResponse], error) {
	year, term := when(s.now())
	signedUp, err := s.q.HasSignup(ctx, buzz.HasSignupParams{UserID: req.Msg.UserId, Year: year})
	if err != nil {
		return nil, err
	}
	if !signedUp {
		return nil, notFound("Signup")
	}
	status := strings.ToLower(strings.TrimPrefix(req.Msg.Status.String(), statusPrefix))
	var out *buzzv1.MentorshipSignup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The signup first, which the update locks, then the seat.
		var err error
		out, err = updated(q.SetSignupStatus(ctx, buzz.SetSignupStatusParams{Status: status, UserID: req.Msg.UserId, Year: year}))
		if err != nil {
			return err
		}
		if status != "enrolled" {
			_, err = q.UnseatMember(ctx, buzz.UnseatMemberParams{UserID: req.Msg.UserId, Semester: term})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceSetStatusResponse{Signup: out}), nil
}

// AwardPoints adds to a member's total for the school year and to their seat of
// this semester. The signup row is locked first, then the seat, as in the
// TypeScript, so two awards at once each add their own points and a total is
// never read, then written over by the other. The ledger row and the audit row
// are written in the same transaction, so there is exactly one of each for a
// total that moved. The limiter counts before the transaction and keeps its
// count when the award fails, as the TypeScript's does.
func (s *Service) AwardPoints(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceAwardPointsRequest]) (*connect.Response[buzzv1.MentorshipServiceAwardPointsResponse], error) {
	officer, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, awardKey(officer.ID), ratelimit.MentorshipAward); err != nil {
		return nil, err
	}
	year, term := when(s.now())
	member, points := req.Msg.UserId, req.Msg.Points
	var out *buzzv1.MentorshipSignup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		before, err := q.LockSignupPoints(ctx, buzz.LockSignupPointsParams{UserID: member, Year: year})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Signup")
		}
		if err != nil {
			return err
		}
		if err := q.AddSeatPoints(ctx, buzz.AddSeatPointsParams{Points: points, UserID: member, Semester: term}); err != nil {
			return err
		}
		out, err = updated(q.AddSignupPoints(ctx, buzz.AddSignupPointsParams{Points: points, UserID: member, Year: year}))
		if err != nil {
			return err
		}
		if err := audit.RecordPoints(ctx, q, audit.PointsEntry{
			Delta:         points,
			Reason:        "KIN points awarded by an officer",
			Source:        "kin_award",
			ActedByUserID: officer.ID,
		}, member); err != nil {
			return err
		}
		// Named by email like every other member-targeted entry, so the log still
		// says who it was after the account is renamed or deleted.
		email, err := q.UserEmail(ctx, member)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     officer.ID,
			Action:      "mentorship.award_points",
			TargetType:  "member",
			TargetID:    member,
			TargetLabel: email,
			Before:      map[string]any{"points": before},
			After:       map[string]any{"points": before + points},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceAwardPointsResponse{Signup: out}), nil
}

// groupFields are a kin group's name, description, size and openness as zod
// reads them from a request.
type groupFields struct {
	name        string
	description pgtype.Text
	capacity    pgtype.Int4
	open        bool
}

// parseGroup trims the name and description and counts them in code points, as
// zod does, which protovalidate cannot do because it cannot trim.
// A blank description is stored as none. Every problem is reported, as zod
// reports them, in the form protovalidate would write them (rpc.Invalid).
func parseGroup(name string, description *string, capacity *int32, open bool) (groupFields, error) {
	var found []rpc.Violation
	f := groupFields{name: jstext.Trim(name), open: open}
	switch n := jstext.ZodLen(f.name); {
	case n == 0:
		found = append(found, rpc.Violation{Field: "name", Message: "Enter a name."})
	case n > nameMax:
		found = append(found, rpc.Violation{Field: "name", Message: "Keep the name to 80 characters or fewer."})
	}
	if description != nil {
		d := jstext.Trim(*description)
		if jstext.ZodLen(d) > descriptionMax {
			found = append(found, rpc.Violation{Field: "description", Message: "Keep the description to 600 characters or fewer."})
		}
		f.description = pgtype.Text{String: d, Valid: d != ""}
	}
	if capacity != nil {
		f.capacity = pgtype.Int4{Int32: *capacity, Valid: true}
	}
	if len(found) > 0 {
		return groupFields{}, rpc.Invalid(found...)
	}
	return f, nil
}

// duplicateName is what a second group of one semester with the same name, in
// any letter case, is answered with.
func duplicateName() error {
	return rpc.Refuse(connect.CodeAlreadyExists, "A kin group already has that name this semester.")
}

// isUniqueViolation is SQLSTATE 23505, which buzz_kin_group_semester_name_idx
// raises. The TypeScript checks the code alone, and so does this.
func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func kinGroupRow(g buzz.BuzzKinGroup) *buzzv1.KinGroupRow {
	row := &buzzv1.KinGroupRow{
		Id:          g.ID,
		Year:        g.Year,
		Semester:    g.Semester,
		Name:        g.Name,
		Description: text(g.Description),
		IsOpen:      g.IsOpen,
		CreatedAt:   timestamppb.New(g.CreatedAt),
		UpdatedAt:   instant(g.UpdatedAt),
	}
	if g.Capacity.Valid {
		row.Capacity = &g.Capacity.Int32
	}
	return row
}

// CreateGroup makes a group of this semester, in this school year.
func (s *Service) CreateGroup(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceCreateGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceCreateGroupResponse], error) {
	f, err := parseGroup(req.Msg.Name, req.Msg.Description, req.Msg.Capacity, req.Msg.GetIsOpen())
	if err != nil {
		return nil, err
	}
	year, term := when(s.now())
	row, err := s.q.CreateKinGroup(ctx, buzz.CreateKinGroupParams{
		Year: year, Semester: term, Name: f.name, Description: f.description, Capacity: f.capacity, IsOpen: f.open,
	})
	if isUniqueViolation(err) {
		return nil, duplicateName()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceCreateGroupResponse{Group: kinGroupRow(row)}), nil
}

// CarryForwardGroups copies last semester's groups into this one: name,
// description, seats and openness. Nobody is seated, because a seat is never to
// be filled by someone who did not ask for it. A group whose name is already
// here is left alone, decided by the unique index in one statement, so two calls
// at once create each group once, and only a call that created something writes
// an audit row.
func (s *Service) CarryForwardGroups(ctx context.Context, _ *connect.Request[buzzv1.MentorshipServiceCarryForwardGroupsRequest]) (*connect.Response[buzzv1.MentorshipServiceCarryForwardGroupsResponse], error) {
	officer, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	year, to := when(s.now())
	from := terms.PreviousSemester(to)
	var res *buzzv1.MentorshipServiceCarryForwardGroupsResponse
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.CarryForwardGroups(ctx, buzz.CarryForwardGroupsParams{FromSemester: from, Year: year, ToSemester: to})
		if err != nil {
			return err
		}
		res = &buzzv1.MentorshipServiceCarryForwardGroupsResponse{From: from, To: to, Created: n.Created, Skipped: n.Sources - n.Created}
		if n.Created == 0 {
			return nil
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     officer.ID,
			Action:      "kin_group.carry_forward",
			TargetType:  "kin_group",
			TargetLabel: to,
			After:       map[string]any{"from": from, "to": to, "created": res.Created, "skipped": res.Skipped},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// UpdateGroup changes a group of any semester. With the form it was opened as,
// it does not replace a change made since.
func (s *Service) UpdateGroup(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceUpdateGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceUpdateGroupResponse], error) {
	f, err := parseGroup(req.Msg.Name, req.Msg.Description, req.Msg.Capacity, req.Msg.GetIsOpen())
	if err != nil {
		return nil, err
	}
	params := buzz.UpdateKinGroupParams{
		Name: f.name, Description: f.description, Capacity: f.capacity, IsOpen: f.open, ID: req.Msg.Id,
	}
	var row buzz.BuzzKinGroup
	if o := req.Msg.Opened; o == nil {
		row, err = s.q.UpdateKinGroup(ctx, params)
	} else {
		// As it was read, not parsed: it is compared with the row.
		opened := groupFields{name: o.Name, open: o.IsOpen}
		if o.Description != nil {
			opened.description = pgtype.Text{String: *o.Description, Valid: true}
		}
		if o.Capacity != nil {
			opened.capacity = pgtype.Int4{Int32: *o.Capacity, Valid: true}
		}
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			held, err := q.LockKinGroupForEdit(ctx, req.Msg.Id)
			if err != nil {
				return err
			}
			// The same group again is a retry of a save whose answer was lost.
			now := groupFields{name: held.Name, description: held.Description, capacity: held.Capacity, open: held.IsOpen}
			if now != opened && now != f {
				return rpc.Refuse(connect.CodeAborted, "Someone else changed this group. Copy your text, then open it again.")
			}
			row, err = q.UpdateKinGroup(ctx, params)
			return err
		})
	}
	if isUniqueViolation(err) {
		return nil, duplicateName()
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Kin group")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceUpdateGroupResponse{Group: kinGroupRow(row)}), nil
}

// DeleteGroup removes a group. Its members go back to signed up with their
// points, except those who sit in another semester's group of the same school
// year, who stay enrolled.
func (s *Service) DeleteGroup(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceDeleteGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceDeleteGroupResponse], error) {
	id := req.Msg.Id
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		year, err := q.KinGroupYear(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Kin group")
		}
		if err != nil {
			return err
		}
		// With the group locked nobody can be seated in it, so these are its
		// members. Their signups are locked before their seats.
		if _, err := q.LockGroupYearTotals(ctx, buzz.LockGroupYearTotalsParams{Year: year, GroupID: id}); err != nil {
			return err
		}
		seated, err := q.UnseatGroup(ctx, id)
		if err != nil {
			return err
		}
		if len(seated) > 0 {
			if err := q.ReturnUnseatedToInterested(ctx, buzz.ReturnUnseatedToInterestedParams{Year: year, UserIds: seated}); err != nil {
				return err
			}
		}
		return q.DeleteKinGroup(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceDeleteGroupResponse{Id: id}), nil
}

// AssignGroup seats a member in a group of this semester, whether it is open or
// full, or takes them out of theirs when no group is named. The seat's points
// move with them.
func (s *Service) AssignGroup(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceAssignGroupRequest]) (*connect.Response[buzzv1.MentorshipServiceAssignGroupResponse], error) {
	year, term := when(s.now())
	member := req.Msg.UserId
	signedUp, err := s.q.HasSignup(ctx, buzz.HasSignupParams{UserID: member, Year: year})
	if err != nil {
		return nil, err
	}
	if !signedUp {
		return nil, notFound("Signup")
	}
	if req.Msg.GroupId != nil {
		_, err := s.q.KinGroupOfSemester(ctx, buzz.KinGroupOfSemesterParams{ID: *req.Msg.GroupId, Semester: term})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound("Kin group")
		}
		if err != nil {
			return nil, err
		}
	}
	var out *buzzv1.MentorshipSignup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The group, then the signup, then the seat. A group deleted since the
		// check above is not found, rather than a foreign key's failure.
		if req.Msg.GroupId != nil {
			if _, err := q.LockKinGroupShared(ctx, *req.Msg.GroupId); errors.Is(err, pgx.ErrNoRows) {
				return notFound("Kin group")
			} else if err != nil {
				return err
			}
		}
		if _, err := q.LockSignupStatus(ctx, buzz.LockSignupStatusParams{UserID: member, Year: year}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		points, err := q.TakeSeat(ctx, buzz.TakeSeatParams{UserID: member, Semester: term})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if req.Msg.GroupId == nil {
			out, err = updated(q.ReturnSignupToInterested(ctx, buzz.ReturnSignupToInterestedParams{UserID: member, Year: year}))
			return err
		}
		if err := q.PlaceSeat(ctx, buzz.PlaceSeatParams{UserID: member, Semester: term, GroupID: *req.Msg.GroupId, Points: points}); err != nil {
			return err
		}
		out, err = updated(q.EnrollSignup(ctx, buzz.EnrollSignupParams{UserID: member, Year: year}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceAssignGroupResponse{Signup: out}), nil
}

// AwardGroupPoints is one tap after a group meeting: every member of the group
// gets the points once. The group is locked, then the signups of the group's
// school year, then the seats. A seat with no signup for that year has no
// total to move, so it gets the seat's points and no ledger row, and is not in
// the audit row's count.
func (s *Service) AwardGroupPoints(ctx context.Context, req *connect.Request[buzzv1.MentorshipServiceAwardGroupPointsRequest]) (*connect.Response[buzzv1.MentorshipServiceAwardGroupPointsResponse], error) {
	officer, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, awardKey(officer.ID), ratelimit.MentorshipAward); err != nil {
		return nil, err
	}
	groupID, points := req.Msg.GroupId, req.Msg.Points
	var awarded int32
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		group, err := q.KinGroupNameYear(ctx, groupID)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Kin group")
		}
		if err != nil {
			return err
		}
		// The signups of the members seated now, then their seats. The group is
		// locked, so nobody joins in between; a member who leaves in between is
		// not paid, and has no seat to be counted.
		totals, err := q.LockGroupYearTotals(ctx, buzz.LockGroupYearTotalsParams{Year: group.Year, GroupID: groupID})
		if err != nil {
			return err
		}
		seats, err := q.LockGroupSeats(ctx, groupID)
		if err != nil {
			return err
		}
		if len(seats) == 0 {
			return badRequest("Nobody is in that group yet.")
		}
		seated := make([]string, len(seats))
		for i, seat := range seats {
			seated[i] = seat.UserId
		}
		moved := make([]string, 0, len(totals))
		for _, total := range totals {
			if slices.Contains(seated, total.UserId) {
				moved = append(moved, total.UserId)
			}
		}
		if err := q.AddGroupSeatPoints(ctx, buzz.AddGroupSeatPointsParams{Points: points, GroupID: groupID, UserIds: seated}); err != nil {
			return err
		}
		if err := q.AddYearPoints(ctx, buzz.AddYearPointsParams{Points: points, Year: group.Year, UserIds: moved}); err != nil {
			return err
		}
		// One row per member whose yearly total moved, which is the number every
		// screen reads.
		if err := audit.RecordPoints(ctx, q, audit.PointsEntry{
			Delta:         points,
			Reason:        "KIN group points: " + group.Name,
			Source:        "kin_group_award",
			ActedByUserID: officer.ID,
		}, moved...); err != nil {
			return err
		}
		awarded = int32(len(seats)) //nolint:gosec // G115: the seats of one group, which no chapter has 2^31 of.
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     officer.ID,
			Action:      "mentorship.award_group_points",
			TargetType:  "kin_group",
			TargetID:    groupID,
			TargetLabel: group.Name,
			After:       map[string]any{"points": points, "members": len(moved)},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MentorshipServiceAwardGroupPointsResponse{Awarded: awarded}), nil
}
