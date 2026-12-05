// Package announcement is buzz.v1.AnnouncementService, a port of
// packages/api/src/routers/announcement.ts.
package announcement

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Slug is the buzz_page row that holds the banner. It is reserved:
// ANNOUNCEMENT_SLUG in sites/web/src/lib/page-slug.ts, which the public site's
// loader repeats, and so does rpc/public, which serves the banner to visitors.
const Slug = "site-banner"

// Service reads and writes the banner. Both methods are officer only.
type Service struct{ q *buzz.Queries }

// New serves from pool. A nil pool is for tests of the Mux, which refuse a call
// before a handler runs.
func New(pool *pgxpool.Pool) *Service { return &Service{q: buzz.New(pool)} }

// Get is the saved banner, or an empty one that is off.
func (s *Service) Get(ctx context.Context, _ *connect.Request[buzzv1.AnnouncementServiceGetRequest]) (*connect.Response[buzzv1.AnnouncementServiceGetResponse], error) {
	row, err := s.q.GetAnnouncement(ctx, Slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&buzzv1.AnnouncementServiceGetResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.AnnouncementServiceGetResponse{
		Enabled:   row.Published,
		Message:   row.Title,
		LinkLabel: row.Description,
		LinkHref:  row.Body,
		UpdatedAt: timestamppb.New(row.UpdatedAt),
	}), nil
}

// Set saves the banner. Every save, including switching it off and on, is a
// new version, so a visitor who dismissed an earlier one sees this one.
func (s *Service) Set(ctx context.Context, req *connect.Request[buzzv1.AnnouncementServiceSetRequest]) (*connect.Response[buzzv1.AnnouncementServiceSetResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in, err := parse(req.Msg)
	if err != nil {
		return nil, err
	}
	updatedAt, err := s.q.SaveAnnouncement(ctx, buzz.SaveAnnouncementParams{
		Slug:        Slug,
		Title:       in.message,
		Description: in.linkLabel,
		Body:        in.linkHref,
		Published:   req.Msg.Enabled,
		CreatedByID: c.ID,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.AnnouncementServiceSetResponse{UpdatedAt: timestamppb.New(updatedAt)}), nil
}
