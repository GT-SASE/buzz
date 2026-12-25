// Package sitecontent is buzz.v1.SiteContentService: the text of the public
// pages that officers edit. Each save of a section is one document in
// buzz_site_content, stored as protojson writes its message; the newest is live,
// and the web app reads it itself. A section with no row has never been saved,
// and the public site shows the text in the web app's code.
package sitecontent

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service reads and writes the sections. Both methods are officer only.
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse every
// call before a handler runs.
func New(pool *pgxpool.Pool) *Service {
	return NewWithLimiter(pool, ratelimit.New(pool))
}

// NewWithLimiter is New counting hits with limit, for a test that moves the clock.
func NewWithLimiter(pool *pgxpool.Pool, limit *ratelimit.Limiter) *Service {
	return &Service{pool: pool, q: buzz.New(pool), limit: limit}
}

// ready turns a missing table, a database that has not been migrated yet (a
// preview, which shares production's), into a clear refusal instead of a 500.
func ready(err error) error {
	if db.IsUndefinedTable(err) {
		return rpc.Refuse(connect.CodeFailedPrecondition, "Site content is not ready yet. Try again after the next deploy.")
	}
	return err
}

// Get is the newest save of a section, or with before the newest one older than
// that: nothing, with version 0, when there is none.
func (s *Service) Get(ctx context.Context, req *connect.Request[buzzv1.SiteContentServiceGetRequest]) (*connect.Response[buzzv1.SiteContentServiceGetResponse], error) {
	row, err := s.q.SiteContentGet(ctx, buzz.SiteContentGetParams{Section: req.Msg.Section, Before: req.Msg.Before})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&buzzv1.SiteContentServiceGetResponse{}), nil
	}
	if err != nil {
		return nil, ready(err)
	}
	content, doc := empty(req.Msg.Section)
	// A field a later release added and this one does not know is dropped.
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(row.Content, doc); err != nil {
		// Another shape altogether. No content, as the public pages show the
		// code's text for it, and the officer can save over it.
		slog.WarnContext(ctx, "stored site content cannot be read", "section", req.Msg.Section, "version", row.Version, "error", err)
		content = nil
	}
	return connect.NewResponse(&buzzv1.SiteContentServiceGetResponse{Content: content, Version: row.Version}), nil
}

// Save adds a version of a whole section and its audit row in one transaction.
// It is refused when the section was saved again after the caller read it.
func (s *Service) Save(ctx context.Context, req *connect.Request[buzzv1.SiteContentServiceSaveRequest]) (*connect.Response[buzzv1.SiteContentServiceSaveResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	// Counted before it is read, so a refused save cannot be repeated without end.
	if err := s.limit.Assert(ctx, "site-content:"+c.ID, ratelimit.SiteContentSave); err != nil {
		return nil, err
	}
	in, err := check(req.Msg.Content)
	if err != nil {
		return nil, err
	}
	// EmitUnpopulated: an empty list is [] in the row, not a missing key.
	raw, err := protojson.MarshalOptions{EmitUnpopulated: true}.Marshal(in.doc)
	if err != nil {
		return nil, err
	}

	expected := req.Msg.ExpectedVersion
	var version int32
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := s.q.WithTx(tx)
		version, err = q.SiteContentInsert(ctx, buzz.SiteContentInsertParams{Section: in.section, Expected: expected, Content: raw, UpdatedByID: c.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.Refuse(connect.CodeAborted, "Someone else saved this section after you opened it. Load their version, then make your change again.")
		}
		if err != nil {
			return err
		}
		// Versions only: the text itself is in the rows of buzz_site_content.
		var before map[string]any
		if expected > 0 {
			before = map[string]any{"version": expected}
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "site_content.update",
			TargetType:  "site_content",
			TargetID:    in.section,
			TargetLabel: in.label,
			Before:      before,
			After:       map[string]any{"version": version},
		})
	})
	if err != nil {
		return nil, ready(err)
	}
	return connect.NewResponse(&buzzv1.SiteContentServiceSaveResponse{Version: version}), nil
}
