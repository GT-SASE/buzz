package member

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const defaultBoardSize = 10

// boardRow is a row the database ranked: rank is SQL rank() on points, so ties
// share a place and the next place skips (1, 1, 1, 4), and position is where the
// row sits in the stable order points desc, earlier first check-in, user id.
type boardRow struct {
	userID      string
	rank        int32
	position    int32
	name        *string
	hidden      bool
	totalPoints int32
	totalEvents int32
}

// shapeLeaderboard ports shapeLeaderboard in leaderboard-rank.ts. Which tied
// members fill the last of the limit rows is the position order. A member who
// hides their name arrives with no name and keeps their rank: dropping the row
// would shift everyone below up a place and make the viewer's own rank disagree
// with the board.
func shapeLeaderboard(rows []boardRow, viewerID string, limit int32) *buzzv1.MemberServiceLeaderboardResponse {
	res := &buzzv1.MemberServiceLeaderboardResponse{}
	for _, r := range rows {
		entry := &buzzv1.LeaderboardEntry{
			Rank:        r.rank,
			Anonymous:   r.hidden,
			TotalPoints: r.totalPoints,
			TotalEvents: r.totalEvents,
			IsYou:       r.userID == viewerID,
		}
		if !r.hidden {
			name := "Member"
			if r.name != nil {
				name = *r.name
			}
			entry.Name = &name
		}
		if entry.IsYou && res.You == nil {
			res.You = &buzzv1.LeaderboardStanding{Rank: r.rank, TotalPoints: r.totalPoints, TotalEvents: r.totalEvents}
		}
		if r.position <= limit {
			res.Top = append(res.Top, entry)
		}
	}
	return res
}

// Leaderboard is the standings of one period. Only the top limit rows, plus the
// viewer's own when they rank lower, leave the database. A member who hid their
// name stays at their true rank with no name in the payload.
func (s *Service) Leaderboard(ctx context.Context, req *connect.Request[buzzv1.MemberServiceLeaderboardRequest]) (*connect.Response[buzzv1.MemberServiceLeaderboardResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	limit := int32(defaultBoardSize)
	if req.Msg.Limit != nil {
		limit = *req.Msg.Limit
	}
	period := terms.LeaderboardAll
	switch req.Msg.Period {
	case buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_SEMESTER:
		period = terms.LeaderboardSemester
	case buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_YEAR:
		period = terms.LeaderboardYear
	}
	params := buzz.LeaderboardParams{TopN: limit, Viewer: c.ID, RowLimit: limit + 1}
	if w, bounded := terms.LeaderboardWindow(period, s.now()); bounded {
		params.FromAt = pgtype.Timestamptz{Time: w.From, Valid: true}
		params.ToAt = pgtype.Timestamptz{Time: w.To, Valid: true}
	}
	ranked, err := s.q.Leaderboard(ctx, params)
	if err != nil {
		return nil, err
	}

	ids := make([]string, len(ranked))
	for i, r := range ranked {
		ids[i] = r.UserID
	}
	hidden, err := s.q.HiddenNames(ctx, ids)
	// A preview built before the preference table: nobody can have opted out.
	if err != nil && !db.IsUndefinedTable(err) {
		return nil, err
	}

	rows := make([]boardRow, len(ranked))
	for i, r := range ranked {
		rows[i] = boardRow{
			userID: r.UserID, rank: r.Rank, position: r.Position, hidden: slices.Contains(hidden, r.UserID),
			totalPoints: r.TotalPoints, totalEvents: r.TotalEvents,
		}
		if r.Name.Valid {
			rows[i].name = &r.Name.String
		}
	}
	return connect.NewResponse(shapeLeaderboard(rows, c.ID, limit)), nil
}

// LeaderboardPreference is whether the caller's name is hidden. A member who
// never saved a choice is shown.
func (s *Service) LeaderboardPreference(ctx context.Context, _ *connect.Request[buzzv1.MemberServiceLeaderboardPreferenceRequest]) (*connect.Response[buzzv1.MemberServiceLeaderboardPreferenceResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	hide, err := s.q.HideName(ctx, c.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && !db.IsUndefinedTable(err) {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceLeaderboardPreferenceResponse{HideName: hide}), nil
}

// SetLeaderboardPreference writes the caller's own row, whatever else the body
// names.
func (s *Service) SetLeaderboardPreference(ctx context.Context, req *connect.Request[buzzv1.MemberServiceSetLeaderboardPreferenceRequest]) (*connect.Response[buzzv1.MemberServiceSetLeaderboardPreferenceResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "leaderboard-pref:"+c.ID, ratelimit.LeaderboardPref); err != nil {
		return nil, err
	}
	// Set: protovalidate requires it before the handler runs.
	hide := *req.Msg.HideName
	if err := s.q.SaveHideName(ctx, buzz.SaveHideNameParams{UserId: c.ID, HideName: hide}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceSetLeaderboardPreferenceResponse{HideName: hide}), nil
}
