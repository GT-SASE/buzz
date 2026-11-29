// Package notification is buzz.v1.NotificationService, a port of
// packages/api/src/routers/notification.ts.
package notification

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service reads and writes the caller's own row of buzz_notification_preference.
type Service struct {
	q     *buzz.Queries
	limit *ratelimit.Limiter
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse every
// call before a handler runs.
func New(pool *pgxpool.Pool) *Service {
	return &Service{q: buzz.New(pool), limit: ratelimit.New(pool)}
}

// Mine is what a member who never opened the settings page gets, everything on,
// whenever there is no row. A deployment whose table does not exist yet has
// nothing to honour either.
func (s *Service) Mine(ctx context.Context, _ *connect.Request[buzzv1.NotificationServiceMineRequest]) (*connect.Response[buzzv1.NotificationServiceMineResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.NotificationServiceMineResponse{EventEmails: true, ElectionEmails: true}
	row, err := s.q.NotificationPreferences(ctx, c.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows), db.IsUndefinedTable(err):
		return connect.NewResponse(res), nil
	case err != nil:
		return nil, err
	}
	res.EventEmails, res.ElectionEmails = row.EventEmails, row.ElectionEmails
	return connect.NewResponse(res), nil
}

// Save writes the caller's row, whatever else the body names: the user comes
// from the session.
func (s *Service) Save(ctx context.Context, req *connect.Request[buzzv1.NotificationServiceSaveRequest]) (*connect.Response[buzzv1.NotificationServiceSaveResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "notification-prefs:"+c.ID, ratelimit.NotificationPrefs); err != nil {
		return nil, err
	}
	// Both are set: protovalidate requires them before the handler runs.
	event, election := *req.Msg.EventEmails, *req.Msg.ElectionEmails
	err = s.q.SaveNotificationPreferences(ctx, buzz.SaveNotificationPreferencesParams{
		UserId:         c.ID,
		EventEmails:    event,
		ElectionEmails: election,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.NotificationServiceSaveResponse{EventEmails: event, ElectionEmails: election}), nil
}
