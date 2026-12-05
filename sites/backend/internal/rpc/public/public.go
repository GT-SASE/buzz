// Package public is buzz.v1.PublicService: what the public site reads with no
// session. Its methods are ACCESS_PUBLIC and are mounted at rpc.PublicPrefix
// only, by a Mux that asks nobody who is calling, so a handler here has no
// caller and must not return anything a member or an officer is trusted with.
// Each method is the read of one of the web's cached loaders (sites/web/src/data),
// and keeps its rules.
//
// Anyone on the internet can call a method here as often as they like, so each
// reads through a memo: one query at a time, and its answer kept for the ttl New
// is given. A ttl of 0 is the plain read.
package public

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
)

// Service answers the public pages' reads.
type Service struct {
	q            *buzz.Queries
	announcement *memo[announced]
}

// announced is the banner's row, or none when the page has not been written.
type announced struct {
	row   buzz.GetAnnouncementRow
	found bool
}

// New serves from pool, keeping each answer for ttl. pool is not nil: a server
// with no database does not mount the service.
func New(pool *pgxpool.Pool, ttl time.Duration) *Service {
	return &Service{q: buzz.New(pool), announcement: newMemo[announced](ttl)}
}

// Announcement is the banner of every public page (data/announcement.ts): the
// row of the reserved slug through announcementFromRow, or no banner when there
// is no row. A database error is an error, never an empty banner, so the web
// does not cache a failure as "no banner".
func (s *Service) Announcement(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceAnnouncementRequest]) (*connect.Response[buzzv1.PublicServiceAnnouncementResponse], error) {
	a, err := s.announcement.get(ctx, func(ctx context.Context) (announced, error) {
		row, err := s.q.GetAnnouncement(ctx, announcement.Slug)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return announced{}, nil
		case err != nil:
			return announced{}, err
		}
		return announced{row: row, found: true}, nil
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServiceAnnouncementResponse{}
	if a.found {
		res.Banner = banner(a.row)
	}
	return connect.NewResponse(res), nil
}

// banner is announcementFromRow (lib/announcement.ts): nothing when the banner
// is off or its message is blank once trimmed, and a link only when it has both
// a label and an address. The text is trimmed as JavaScript does.
func banner(row buzz.GetAnnouncementRow) *buzzv1.Banner {
	message := jstext.Trim(row.Title)
	if !row.Published || message == "" {
		return nil
	}
	b := &buzzv1.Banner{Message: message, UpdatedAt: jstime.Timestamp(row.UpdatedAt)}
	if label, href := jstext.Trim(row.Description), jstext.Trim(row.Body); label != "" && href != "" {
		b.LinkLabel, b.LinkHref = label, href
	}
	return b
}
