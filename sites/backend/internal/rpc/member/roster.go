package member

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/aggregates"
	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const (
	defaultPageSize = 25
	// exportMax is the most rows one export returns.
	exportMax = 5000
	// day is a thirty-day window's unit.
	day = 24 * time.Hour
)

// sortKey is the sort the Roster query takes, as its CASE terms spell it.
func sortKey(s buzzv1.RosterSort) string {
	switch s {
	case buzzv1.RosterSort_ROSTER_SORT_NAME:
		return "name"
	case buzzv1.RosterSort_ROSTER_SORT_RECENT:
		return "recent"
	default:
		return "points"
	}
}

// rosterMember is one row of the roster. A member with no check-ins has 0
// events and points and no last check-in.
func rosterMember(r buzz.RosterRow) *buzzv1.RosterMember {
	m := &buzzv1.RosterMember{
		Id:          r.ID,
		Email:       r.Email,
		Role:        roleOf(r.Role),
		TotalPoints: r.TotalPoints,
		TotalEvents: r.TotalEvents,
	}
	if r.Name.Valid {
		m.Name = &r.Name.String
	}
	if last, ok := aggregates.AsDate(r.LastCheckInAt); ok {
		m.LastCheckInAt = timestamppb.New(last)
	}
	return m
}

// List is the roster, one page of it, with the number of members the search
// matches.
func (s *Service) List(ctx context.Context, req *connect.Request[buzzv1.MemberServiceListRequest]) (*connect.Response[buzzv1.MemberServiceListResponse], error) {
	m := req.Msg
	like, _, err := pattern(m.Search)
	if err != nil {
		return nil, err
	}
	size, offset := int32(defaultPageSize), int32(0)
	if m.Limit != nil {
		size = *m.Limit
	}
	if m.Offset != nil {
		offset = *m.Offset
	}
	rows, err := s.q.Roster(ctx, buzz.RosterParams{Pattern: like, Sort: sortKey(m.Sort), RowLimit: size, RowOffset: offset})
	if err != nil {
		return nil, err
	}
	total, err := s.q.RosterCount(ctx, like)
	if err != nil {
		return nil, err
	}
	members := make([]*buzzv1.RosterMember, len(rows))
	for i, r := range rows {
		members[i] = rosterMember(r)
	}
	return connect.NewResponse(&buzzv1.MemberServiceListResponse{Members: members, Total: total}), nil
}

// Metrics is the roster-wide figures. One clock reading serves every window, so
// "active" and "new" cannot land either side of a tick and disagree.
func (s *Service) Metrics(ctx context.Context, req *connect.Request[buzzv1.MemberServiceMetricsRequest]) (*connect.Response[buzzv1.MemberServiceMetricsResponse], error) {
	now := s.now()
	since30 := now.Add(-30 * day)
	yearStart := terms.SchoolYearStart(now)

	total, err := s.q.RosterCount(ctx, pgtype.Text{})
	if err != nil {
		return nil, err
	}
	officers, err := s.q.OfficerCount(ctx)
	if err != nil {
		return nil, err
	}
	attended, err := s.q.AttendedMembers(ctx)
	if err != nil {
		return nil, err
	}

	floors := slices.Clone(req.Msg.Tiers)
	if len(floors) == 0 {
		floors = []int32{0}
	}
	slices.Sort(floors)
	bands := make([]int64, len(floors))

	var totalPoints, activeLast30, activeThisYear, newLast30 int64
	for _, row := range attended {
		totalPoints += row.Points
		if last, ok := aggregates.AsDate(row.LastCheckInAt); ok {
			if !last.Before(since30) {
				activeLast30++
			}
			if !last.Before(yearStart) {
				activeThisYear++
			}
		}
		if first, ok := aggregates.AsDate(row.FirstCheckInAt); ok && !first.Before(since30) {
			newLast30++
		}
		// The highest floor the total clears; a total under the lowest floor
		// sits in the bottom band rather than nowhere.
		band := 0
		for i, floor := range floors {
			if row.Points >= int64(floor) {
				band = i
			}
		}
		bands[band]++
	}
	withCheckIns := int64(len(attended))
	// Everyone who has never checked in has zero points, so they all sit in the
	// bottom band without a row of their own.
	never := max(0, int64(total)-withCheckIns)
	bands[0] += never

	res := &buzzv1.MemberServiceMetricsResponse{
		Since: &buzzv1.MetricsSince{Last30: timestamppb.New(since30), SchoolYear: timestamppb.New(yearStart)},
	}
	if total > 0 {
		res.AveragePoints = math.Round(float64(totalPoints)/float64(total)*10) / 10
	}
	res.Total, res.Officers = total, officers
	for _, f := range []struct {
		to *int32
		n  int64
	}{
		{&res.WithCheckIns, withCheckIns},
		{&res.NeverCheckedIn, never}, {&res.ActiveLast30, activeLast30},
		{&res.ActiveThisYear, activeThisYear}, {&res.NewLast30, newLast30},
		{&res.TotalPoints, totalPoints},
	} {
		if *f.to, err = int32Of(f.n); err != nil {
			return nil, err
		}
	}
	for i, floor := range floors {
		members, err := int32Of(bands[i])
		if err != nil {
			return nil, err
		}
		res.Tiers = append(res.Tiers, &buzzv1.MetricsTier{Min: floor, Members: members})
	}
	return connect.NewResponse(res), nil
}

// ExportRoster is the whole roster for one search, in the order of the "points"
// sort, so a cap of 5000 cuts the tail and never the leaders. It takes a rate
// limit token first, and the audit row is written after the read and before the
// data is returned: an export that cannot be logged is not handed over.
func (s *Service) ExportRoster(ctx context.Context, req *connect.Request[buzzv1.MemberServiceExportRosterRequest]) (*connect.Response[buzzv1.MemberServiceExportRosterResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	like, search, err := pattern(req.Msg.Search)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "export-roster:"+c.ID, ratelimit.ExportRoster); err != nil {
		return nil, err
	}
	rows, err := s.q.Roster(ctx, buzz.RosterParams{Pattern: like, Sort: "points", RowLimit: exportMax})
	if err != nil {
		return nil, err
	}
	truncated := len(rows) >= exportMax
	// search is nil, which the log keeps as null, when none was sent.
	var logged any
	if search != nil {
		logged = *search
	}
	err = audit.Record(ctx, s.q, audit.Entry{
		ActorID:    c.ID,
		Action:     "export.roster",
		TargetType: "roster",
		After:      map[string]any{"rows": len(rows), "truncated": truncated, "search": logged},
	})
	if err != nil {
		return nil, err
	}
	members := make([]*buzzv1.ExportedMember, len(rows))
	for i, r := range rows {
		m := rosterMember(r)
		members[i] = &buzzv1.ExportedMember{
			Name: m.Name, Email: m.Email, Role: m.Role,
			TotalPoints: m.TotalPoints, TotalEvents: m.TotalEvents, LastCheckInAt: m.LastCheckInAt,
		}
	}
	return connect.NewResponse(&buzzv1.MemberServiceExportRosterResponse{Members: members, Truncated: truncated}), nil
}

// ById is one member's card. The first check-in dates "member since": the user
// has no creation time.
func (s *Service) ById(ctx context.Context, req *connect.Request[buzzv1.MemberServiceByIdRequest]) (*connect.Response[buzzv1.MemberServiceByIdResponse], error) {
	card, err := s.q.MemberCard(ctx, req.Msg.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	totals, err := s.q.MemberTotals(ctx, card.ID)
	if err != nil {
		return nil, err
	}
	history, err := s.q.MemberHistory(ctx, card.ID)
	if err != nil {
		return nil, err
	}
	// A deployment whose resume migration has not run has no resumes.
	resume, err := s.q.ResumeInfo(ctx, card.ID)
	hasResume := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && !db.IsUndefinedTable(err) {
		return nil, err
	}

	res := &buzzv1.MemberServiceByIdResponse{
		Member: &buzzv1.MemberCard{Id: card.ID, Email: card.Email, Role: roleOf(card.Role)},
	}
	if card.Name.Valid {
		res.Member.Name = &card.Name.String
	}
	if card.Image.Valid {
		res.Member.Image = &card.Image.String
	}
	res.TotalPoints, res.TotalEvents = totals.TotalPoints, totals.TotalEvents
	if since, ok := aggregates.AsDate(totals.MemberSince); ok {
		res.MemberSince = timestamppb.New(since)
	}
	if hasResume {
		res.Resume = &buzzv1.MemberResume{
			FileName:   resume.FileName,
			ByteSize:   resume.ByteSize,
			UploadedAt: timestamppb.New(resume.UploadedAt),
		}
	}
	for _, h := range history {
		entry := &buzzv1.MemberCheckIn{
			EventId:      h.EventID,
			Title:        h.Title,
			StartsAt:     timestamppb.New(h.StartsAt),
			PointsEarned: h.PointsEarned,
			Method:       h.Method,
			CheckedInAt:  timestamppb.New(h.CheckedInAt),
		}
		if h.Location.Valid {
			entry.Location = &h.Location.String
		}
		res.History = append(res.History, entry)
	}
	return connect.NewResponse(res), nil
}
