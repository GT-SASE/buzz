package member

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Profile is the caller's own profile. Nothing saved means unset, and so does a
// deployment whose profile table does not exist yet.
func (s *Service) Profile(ctx context.Context, _ *connect.Request[buzzv1.MemberServiceProfileRequest]) (*connect.Response[buzzv1.MemberServiceProfileResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	y, err := s.q.ProfileYear(ctx, c.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && !db.IsUndefinedTable(err) {
		return nil, err
	}
	res := &buzzv1.MemberServiceProfileResponse{}
	if err == nil && y.Valid {
		v := int32(y.Int16)
		res.GraduationYear = &v
	}
	if res.OfficerHistory, err = s.q.RemovalActorHistory(ctx, c.ID); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// SetProfile writes the caller's own row, whatever else the body names. An
// unset year clears it. A member's own edit is theirs to make, so it is not an
// officer action and is not logged.
func (s *Service) SetProfile(ctx context.Context, req *connect.Request[buzzv1.MemberServiceSetProfileRequest]) (*connect.Response[buzzv1.MemberServiceSetProfileResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "member-profile:"+c.ID, ratelimit.MemberProfile); err != nil {
		return nil, err
	}
	err = s.q.SaveGraduationYear(ctx, buzz.SaveGraduationYearParams{UserId: c.ID, GraduationYear: year(req.Msg.GraduationYear)})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceSetProfileResponse{GraduationYear: req.Msg.GraduationYear}), nil
}
