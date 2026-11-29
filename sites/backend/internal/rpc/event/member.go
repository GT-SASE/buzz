package event

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/aggregates"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Every method here is the caller's own: the member is rpc.CallerFrom and no
// request names one, so a member cannot read another's RSVPs, check-ins or
// totals. None selects an event's check-in key.

func attended(rows []buzz.EventAttendedByRow) ([]*buzzv1.EventAttended, error) {
	out := make([]*buzzv1.EventAttended, 0, len(rows))
	for _, r := range rows {
		m, err := methodOf(r.Method)
		if err != nil {
			return nil, err
		}
		out = append(out, &buzzv1.EventAttended{
			Id: r.ID, Title: r.Title, Location: textOf(r.Location), StartsAt: ts(r.StartsAt),
			PointsEarned: r.PointsEarned, Method: m, CheckedInAt: ts(r.CheckedInAt),
		})
	}
	return out, nil
}

// MyEvents is what the caller has attended that still counts (archived events
// are left out), newest first, with the points each earned when it was
// stamped.
func (s *Service) MyEvents(ctx context.Context, _ *connect.Request[buzzv1.EventServiceMyEventsRequest]) (*connect.Response[buzzv1.EventServiceMyEventsResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.EventAttendedBy(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	events, err := attended(rows)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceMyEventsResponse{Events: events}), nil
}

// memberSince is the first counted check-in, which min() hands back untyped.
func memberSince(v any) *timestamppb.Timestamp {
	if t, ok := aggregates.AsDate(v); ok {
		return ts(t)
	}
	return nil
}

// MyStats is one aggregate row, one index scan. Nothing sums here.
func (s *Service) MyStats(ctx context.Context, _ *connect.Request[buzzv1.EventServiceMyStatsRequest]) (*connect.Response[buzzv1.EventServiceMyStatsResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.q.EventTotalsFor(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceMyStatsResponse{
		TotalEvents: t.TotalEvents, TotalPoints: t.TotalPoints, MemberSince: memberSince(t.MemberSince),
	}), nil
}

// MyRsvps is which of these events the caller has RSVPed to. The public event
// pages are static, so they ask after paint instead of reading the session.
func (s *Service) MyRsvps(ctx context.Context, req *connect.Request[buzzv1.EventServiceMyRsvpsRequest]) (*connect.Response[buzzv1.EventServiceMyRsvpsResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceMyRsvpsResponse{EventIds: []string{}}
	if len(req.Msg.EventIds) == 0 {
		return connect.NewResponse(res), nil
	}
	going, err := s.q.EventRsvpedAmong(ctx, buzz.EventRsvpedAmongParams{UserId: c.ID, EventIds: req.Msg.EventIds})
	if err != nil {
		return nil, err
	}
	res.EventIds = going
	return connect.NewResponse(res), nil
}

// RsvpState is what the public pages need to draw an RSVP button for each
// event: which the caller is going to, which they are waiting on (and their
// place in line), and which are full.
func (s *Service) RsvpState(ctx context.Context, req *connect.Request[buzzv1.EventServiceRsvpStateRequest]) (*connect.Response[buzzv1.EventServiceRsvpStateResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceRsvpStateResponse{}
	if len(req.Msg.EventIds) == 0 {
		return connect.NewResponse(res), nil
	}
	going, err := s.q.EventRsvpedAmong(ctx, buzz.EventRsvpedAmongParams{UserId: c.ID, EventIds: req.Msg.EventIds})
	if err != nil {
		return nil, err
	}
	seats, err := s.seatStates(ctx, c.ID, req.Msg.EventIds)
	if err != nil {
		return nil, err
	}
	mine := map[string]bool{}
	for _, id := range going {
		if !mine[id] {
			mine[id] = true
			res.Going = append(res.Going, id)
		}
	}
	for _, id := range seats.order {
		st := seats.get(id)
		switch {
		case st.waitlistPosition != nil:
			res.Waitlisted = append(res.Waitlisted, &buzzv1.EventServiceRsvpStateResponse_Waiting{EventId: id, Position: *st.waitlistPosition})
		case st.seats != nil && st.taken >= *st.seats && !mine[id]:
			res.Full = append(res.Full, id)
		}
	}
	return connect.NewResponse(res), nil
}

// upcomingEvent is an event still open to the caller, marked with whether they went
// or RSVPed, and where they stand at its seats.
type upcomingEvent struct {
	row   buzz.EventUpcomingForRow
	left  *int32
	place *int32
	full  bool
}

func (s *Service) upcomingFor(ctx context.Context, userID string, now time.Time) ([]upcomingEvent, error) {
	rows, err := s.q.EventUpcomingFor(ctx, buzz.EventUpcomingForParams{
		UserId: userID, Cutoff: pgtype.Timestamptz{Time: now.Add(-checkInWindow), Valid: true},
	})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	seats, err := s.seatStates(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]upcomingEvent, len(rows))
	for i, r := range rows {
		u := upcomingEvent{row: r}
		u.left, u.place, u.full = seatView(seats.get(r.ID), r.RsvpedAt.Valid)
		out[i] = u
	}
	return out, nil
}

// Upcoming is what is still open, marked with whether the caller has been or
// RSVPed. RSVPs close at the start time; the list keeps an event a day longer.
func (s *Service) Upcoming(ctx context.Context, _ *connect.Request[buzzv1.EventServiceUpcomingRequest]) (*connect.Response[buzzv1.EventServiceUpcomingResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	list, err := s.upcomingFor(ctx, c.ID, now)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceUpcomingResponse{Events: make([]*buzzv1.EventUpcoming, 0, len(list))}
	for _, u := range list {
		r := u.row
		res.Events = append(res.Events, &buzzv1.EventUpcoming{
			Id: r.ID, Title: r.Title, Description: textOf(r.Description), Location: textOf(r.Location),
			StartsAt: ts(r.StartsAt), PointsValue: r.PointsValue, CheckInEnabled: r.CheckInEnabled,
			MaxCheckIns: intOf(r.MaxCheckIns), AttendedAt: tsOf(r.AttendedAt), RsvpedAt: tsOf(r.RsvpedAt),
			SeatsLeft: u.left, WaitlistPosition: u.place, Full: u.full,
			RsvpOpen:    r.StartsAt.UnixMilli() > now.UnixMilli(),
			CheckInOpen: checkInOpen(r.CheckInEnabled, r.StartsAt, now),
		})
	}
	return connect.NewResponse(res), nil
}

// Home is the member home screen. The reads share one call, so the page makes
// one round trip rather than three. The semester totals come from the points
// ledger, the definition the leaderboard uses, so the card and the board agree.
func (s *Service) Home(ctx context.Context, _ *connect.Request[buzzv1.EventServiceHomeRequest]) (*connect.Response[buzzv1.EventServiceHomeResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rows, err := s.q.EventAttendedBy(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	past, err := attended(rows)
	if err != nil {
		return nil, err
	}
	t, err := s.q.EventTotalsFor(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	semester, err := s.semesterNow(ctx, c.ID, now)
	if err != nil {
		return nil, err
	}
	list, err := s.upcomingFor(ctx, c.ID, now)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceHomeResponse{
		Attended: past,
		Upcoming: make([]*buzzv1.EventHomeUpcoming, 0, len(list)),
		Stats: &buzzv1.EventServiceHomeResponse_Stats{
			TotalEvents: t.TotalEvents, TotalPoints: t.TotalPoints, MemberSince: memberSince(t.MemberSince),
			Semester: &buzzv1.EventServiceHomeResponse_Stats_Semester{TotalPoints: semester.Points, TotalEvents: semester.Events},
		},
	}
	for _, u := range list {
		r := u.row
		res.Upcoming = append(res.Upcoming, &buzzv1.EventHomeUpcoming{
			Id: r.ID, Title: r.Title, Description: textOf(r.Description), Location: textOf(r.Location),
			StartsAt: ts(r.StartsAt), PointsValue: r.PointsValue, CheckInEnabled: r.CheckInEnabled,
			MaxCheckIns: intOf(r.MaxCheckIns), AttendedAt: tsOf(r.AttendedAt), RsvpedAt: tsOf(r.RsvpedAt),
			SeatsLeft: u.left, WaitlistPosition: u.place, Full: u.full,
			// What CheckIn will accept right now: an officer can turn check-in on
			// hours before the window opens.
			CheckInOpen: checkInOpen(r.CheckInEnabled, r.StartsAt, now),
		})
	}
	return connect.NewResponse(res), nil
}
