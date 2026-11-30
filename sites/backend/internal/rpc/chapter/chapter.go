// Package chapter is buzz.v1.ChapterService, the officer dashboard's figures.
// It ports packages/api/src/routers/chapter.ts. Every figure is over live
// events: an archived event counts for nothing.
//
// A call reads the clock once, to the millisecond a JavaScript Date holds, and
// binds that one instant to every query: read per query, an event that starts
// between two readings lands in both halves of the past/upcoming split or in
// neither, and the 30-day window opens from a different instant than the split
// used.
package chapter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const thirtyDays = 30 * 24 * time.Hour

// Service is buzz.v1.ChapterService.
type Service struct {
	q   *buzz.Queries
	now func() time.Time
}

// New returns the service on pool. now is the clock every call reads once.
func New(pool *pgxpool.Pool, now func() time.Time) *Service {
	return &Service{q: buzz.New(pool), now: now}
}

// instant is t as a query parameter.
func instant(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// average is a mean to one decimal place, 0 over nothing. Math.round and
// math.Round agree on the non-negative values it takes.
func average(sum, count int32) float64 {
	if count == 0 {
		return 0
	}
	return math.Round(float64(sum)/float64(count)*10) / 10
}

// Overview is the dashboard's totals and its next event.
func (s *Service) Overview(ctx context.Context, _ *connect.Request[buzzv1.ChapterServiceOverviewRequest]) (*connect.Response[buzzv1.ChapterServiceOverviewResponse], error) {
	now := jstime.Millis(s.now())

	members, err := s.q.ChapterMemberCount(ctx)
	if err != nil {
		return nil, fmt.Errorf("chapter.overview: members: %w", err)
	}
	live, err := s.q.ChapterLiveTotals(ctx, buzz.ChapterLiveTotalsParams{Now: instant(now), Since: instant(now.Add(-thirtyDays))})
	if err != nil {
		return nil, fmt.Errorf("chapter.overview: events: %w", err)
	}
	res := &buzzv1.ChapterServiceOverviewResponse{
		Members:  &buzzv1.ChapterServiceOverviewResponse_Members{Total: members, WithCheckIns: live.WithCheckIns},
		CheckIns: &buzzv1.ChapterServiceOverviewResponse_CheckIns{Total: live.CheckIns, Last_30Days: live.CheckInsSince},
		Events: &buzzv1.ChapterServiceOverviewResponse_Events{
			Total:             live.Events,
			Past:              live.PastEvents,
			Upcoming:          live.UpcomingEvents,
			AverageAttendance: average(live.PastCheckIns, live.PastEvents),
		},
	}

	next, err := s.q.ChapterNextEvent(ctx, instant(now))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("chapter.overview: next event: %w", err)
	default:
		res.NextEvent = &buzzv1.ChapterServiceOverviewResponse_NextEvent{
			Id:              next.ID,
			Title:           next.Title,
			StartsAt:        jstime.Timestamp(next.StartsAt),
			CheckInEnabled:  next.CheckInEnabled,
			CurrentCheckIns: next.CurrentCheckIns,
		}
		if next.Location.Valid {
			res.NextEvent.Location = &next.Location.String
		}
		if next.MaxCheckIns.Valid {
			res.NextEvent.MaxCheckIns = &next.MaxCheckIns.Int32
		}
	}
	return connect.NewResponse(res), nil
}

// window resolves a request's period, one of terms.Period's four names that
// protovalidate has checked, at now. An unset period is the school year so
// far, as the zod default is.
func window(p *string, now time.Time) (period string, since pgtype.Timestamptz) {
	period = string(terms.PeriodSemester)
	if p != nil {
		period = *p
	}
	if t, ok := terms.PeriodSince(terms.Period(period), now); ok {
		since = instant(t)
	}
	return period, since
}

// Attendance is past events in a window, newest first.
func (s *Service) Attendance(ctx context.Context, req *connect.Request[buzzv1.ChapterServiceAttendanceRequest]) (*connect.Response[buzzv1.ChapterServiceAttendanceResponse], error) {
	now := jstime.Millis(s.now())
	period, since := window(req.Msg.Period, now)

	totals, err := s.q.ChapterAttendanceTotals(ctx, buzz.ChapterAttendanceTotalsParams{Now: instant(now), Since: since})
	if err != nil {
		return nil, fmt.Errorf("chapter.attendance: totals: %w", err)
	}
	series, err := s.q.ChapterAttendanceSeries(ctx, buzz.ChapterAttendanceSeriesParams{Now: instant(now), Since: since})
	if err != nil {
		return nil, fmt.Errorf("chapter.attendance: series: %w", err)
	}

	res := &buzzv1.ChapterServiceAttendanceResponse{
		Period:            period,
		Until:             jstime.Timestamp(now),
		Events:            totals.Events,
		CheckIns:          totals.CheckIns,
		UniqueMembers:     totals.UniqueMembers,
		AverageAttendance: average(totals.CheckIns, totals.Events),
		Series:            make([]*buzzv1.ChapterServiceAttendanceResponse_Event, 0, len(series)),
	}
	if since.Valid {
		res.Since = jstime.Timestamp(since.Time)
	}
	for _, e := range series {
		res.Series = append(res.Series, &buzzv1.ChapterServiceAttendanceResponse_Event{
			Id: e.ID, Title: e.Title, StartsAt: jstime.Timestamp(e.StartsAt), CheckIns: e.CheckIns,
		})
	}
	return connect.NewResponse(res), nil
}

// Turnout is the officer events chart: per past event, check-ins split into
// first-timers and returning members, and RSVPs for what is coming up.
func (s *Service) Turnout(ctx context.Context, req *connect.Request[buzzv1.ChapterServiceTurnoutRequest]) (*connect.Response[buzzv1.ChapterServiceTurnoutResponse], error) {
	now := jstime.Millis(s.now())
	_, since := window(req.Msg.Period, now)

	past, err := s.q.ChapterTurnoutPast(ctx, buzz.ChapterTurnoutPastParams{Now: instant(now), Since: since})
	if err != nil {
		return nil, fmt.Errorf("chapter.turnout: past: %w", err)
	}
	upcoming, err := s.q.ChapterTurnoutUpcoming(ctx, instant(now))
	if err != nil {
		return nil, fmt.Errorf("chapter.turnout: upcoming: %w", err)
	}

	// Oldest first: the chart reads left to right in time.
	slices.Reverse(past)
	res := &buzzv1.ChapterServiceTurnoutResponse{
		Events:   make([]*buzzv1.ChapterServiceTurnoutResponse_PastEvent, 0, len(past)),
		Upcoming: make([]*buzzv1.ChapterServiceTurnoutResponse_UpcomingEvent, 0, len(upcoming)),
	}
	for _, e := range past {
		res.Events = append(res.Events, &buzzv1.ChapterServiceTurnoutResponse_PastEvent{
			Id:          e.ID,
			Title:       e.Title,
			StartsAt:    jstime.Timestamp(e.StartsAt),
			CheckIns:    e.CheckIns,
			FirstTimers: e.FirstTimers,
			Returning:   e.CheckIns - e.FirstTimers,
		})
	}
	for _, e := range upcoming {
		res.Upcoming = append(res.Upcoming, &buzzv1.ChapterServiceTurnoutResponse_UpcomingEvent{
			Id: e.ID, Title: e.Title, StartsAt: jstime.Timestamp(e.StartsAt), Rsvps: e.Rsvps,
		})
	}
	return connect.NewResponse(res), nil
}
