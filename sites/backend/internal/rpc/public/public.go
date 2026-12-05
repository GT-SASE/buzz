// Package public is buzz.v1.PublicService: what the public site reads with no
// session. Its methods are ACCESS_PUBLIC and are mounted at rpc.PublicPrefix
// only, by a Mux that asks nobody who is calling, so a handler here has no
// caller and must not return anything a member or an officer is trusted with.
// Each method is the read of one of the web's cached loaders (sites/web/src/data),
// and keeps its rules.
//
// Anyone on the internet can call a method here as often as they like, and the
// pool has five connections that /rpc shares, so a method reads through a
// singleflight.Group: callers that arrive while its query runs share the answer,
// and one query at a time is the most the anonymous mount asks of the pool.
// There is no cache beyond that: an answer is as old as its query, and the web
// keeps the page for as long as its own tags allow.
package public

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
)

// queryTimeout bounds a query that callers share. It does not follow any one
// caller's context: the caller who starts it may hang up, or send a deadline of
// a millisecond in Connect-Timeout-Ms, and the others would fail with it.
const queryTimeout = 5 * time.Second

// Service answers the public pages' reads. A nil pool answers Unavailable, so a
// server that has no database does not panic on a call that needs no sign-in.
type Service struct {
	pool   *pgxpool.Pool
	q      *buzz.Queries
	flight singleflight.Group
}

// New serves from pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: buzz.New(pool)} }

// Announcement is the banner of every public page (data/announcement.ts): the
// row of the reserved slug through announcementFromRow, or no banner when there
// is no row. A database error is an error, never an empty banner, so the web
// does not cache a failure as "no banner".
func (s *Service) Announcement(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceAnnouncementRequest]) (*connect.Response[buzzv1.PublicServiceAnnouncementResponse], error) {
	if s.pool == nil {
		return nil, rpc.Refuse(connect.CodeUnavailable, "Service unavailable.")
	}
	v, err, _ := s.flight.Do("announcement", func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		return s.q.GetAnnouncement(ctx, announcement.Slug)
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	res := &buzzv1.PublicServiceAnnouncementResponse{}
	if err == nil {
		res.Banner = banner(v.(buzz.GetAnnouncementRow))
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
