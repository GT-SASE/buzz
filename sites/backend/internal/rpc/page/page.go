// Package page is buzz.v1.PageService, a port of packages/api/src/routers/page.ts
// and of what the page-image upload route writes. Next keeps the image work
// (sharp) and the cache drops (`revalidate`); the rules about what is stored
// live here.
//
// buzz_page is only what is live: the public site reads nothing else, so it
// works on a database that has not run the migration that added versions. Every
// save goes to buzz_page_version. One open draft per page is edited in place, a
// publish stamps it and copies it onto buzz_page, and a restore opens a new
// version from an old one. A slug change at publish leaves a buzz_page_redirect
// row from the old slug to the page, not to a slug, so chains are one hop.
//
// Every UPDATE of buzz_page sets "updatedAt" itself, as Drizzle's $onUpdate
// did, and takes the instant from the service's clock the way `new Date()` did.
package page

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service is the page builder over buzz_page, buzz_page_version,
// buzz_page_redirect and buzz_page_image.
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

// The refusals are built per call: a connect error allocates its headers on
// first use, so one shared value would race between requests.

func notFound(subject string) error { return rpc.Refuse(connect.CodeNotFound, subject+" not found.") }

func slugTaken() error {
	return rpc.Refuse(connect.CodeAlreadyExists, "Another page already uses that URL.")
}

func notReady() error {
	return rpc.Refuse(connect.CodeFailedPrecondition, "Page drafts are not ready yet. Try again after the next deploy.")
}

// needsVersions turns a missing table, a database that has not been migrated
// yet, into a clear refusal instead of a 500.
func needsVersions(err error) error {
	if db.IsUndefinedTable(err) {
		return notReady()
	}
	return err
}

// isUniqueViolation is SQLSTATE 23505, which buzz_page_slug_idx raises when
// two pages race for one slug.
func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// slugRace is what create, saveDraft and publish do with an error of their
// transaction: the version tables may be missing, and the slug index may fire.
func slugRace(err error) error {
	if err = needsVersions(err); isUniqueViolation(err) {
		return slugTaken()
	}
	return err
}

// inTx runs fn in one transaction on the service's pool.
func (s *Service) inTx(ctx context.Context, fn func(q *buzz.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
}

// now is `new Date()`: the instant to the millisecond, which is all a
// JavaScript Date holds.
func now() time.Time { return time.Now().Truncate(time.Millisecond) }

// ts is an instant as the TypeScript read it from the driver: whole
// milliseconds.
func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t.Truncate(time.Millisecond)) }

func tsOpt(t pgtype.Timestamptz) *timestamppb.Timestamp {
	if !t.Valid {
		return nil
	}
	return ts(t.Time)
}

func instant(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func pgText(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func optText(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func optInt(i pgtype.Int4) *int32 {
	if !i.Valid {
		return nil
	}
	return &i.Int32
}

// lockPage is the page, locked for the rest of the transaction. The site banner
// is not a page here.
func lockPage(ctx context.Context, q *buzz.Queries, id string) (buzz.BuzzPage, error) {
	p, err := q.PageLockByID(ctx, buzz.PageLockByIDParams{ID: id, BannerSlug: announcementSlug})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, notFound("Page")
	}
	return p, err
}

// openDraft is the page's draft, or nil.
func openDraft(ctx context.Context, q *buzz.Queries, pageID string) (*buzz.BuzzPageVersion, error) {
	d, err := q.PageOpenDraft(ctx, pageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func nextNumber(ctx context.Context, q *buzz.Queries, pageID string) (int32, error) {
	top, err := q.PageTopNumber(ctx, pageID)
	return top + 1, err
}

// everPublished is whether the page has ever been live.
func everPublished(ctx context.Context, q *buzz.Queries, p buzz.BuzzPage) (bool, error) {
	if p.Published {
		return true, nil
	}
	return q.PageEverPublished(ctx, p.ID)
}

// List is every page but the banner. A page with an open draft shows the
// title the officer is working on, which a published page's live title may
// lag, and the later of the two edit times.
func (s *Service) List(ctx context.Context, _ *connect.Request[buzzv1.PageServiceListRequest]) (*connect.Response[buzzv1.PageServiceListResponse], error) {
	rows, err := s.q.PageList(ctx, announcementSlug)
	if err != nil {
		return nil, err
	}
	drafts, err := s.q.PageOpenDrafts(ctx)
	if db.IsUndefinedTable(err) {
		// Before the migration there are no drafts: every page is what it was.
		drafts, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	draftOf := make(map[string]buzz.PageOpenDraftsRow, len(drafts))
	for _, d := range drafts {
		draftOf[d.PageId] = d
	}

	pages := make([]*buzzv1.PageSummary, len(rows))
	for i, row := range rows {
		p := &buzzv1.PageSummary{Id: row.ID, Slug: row.Slug, Title: row.Title, Published: row.Published, UpdatedAt: ts(row.UpdatedAt)}
		if d, ok := draftOf[row.ID]; ok {
			p.Title, p.HasDraft = d.Title, true
			if d.UpdatedAt.UnixMilli() > row.UpdatedAt.UnixMilli() {
				p.UpdatedAt = ts(d.UpdatedAt)
			}
		}
		pages[i] = p
	}
	// Newest first, and a tie keeps the order the database gave. The timestamps
	// are whole milliseconds already, as a JavaScript Date holds them.
	sort.SliceStable(pages, func(a, b int) bool { return pages[a].UpdatedAt.AsTime().After(pages[b].UpdatedAt.AsTime()) })
	return connect.NewResponse(&buzzv1.PageServiceListResponse{Pages: pages}), nil
}

// ById is the page as it is live, plus the draft the editor works on (the live
// text when there is none).
func (s *Service) ById(ctx context.Context, req *connect.Request[buzzv1.PageServiceByIdRequest]) (*connect.Response[buzzv1.PageServiceByIdResponse], error) {
	row, err := s.q.PageByID(ctx, buzz.PageByIDParams{ID: req.Msg.Id, BannerSlug: announcementSlug})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Page")
	}
	if err != nil {
		return nil, err
	}

	var draft *buzz.BuzzPageVersion
	var latest int32
	draft, err = openDraft(ctx, s.q, row.ID)
	if err == nil {
		latest, err = s.q.PageTopNumber(ctx, row.ID)
	}
	if db.IsUndefinedTable(err) {
		// Before the migration there is no draft and no version.
		draft, latest, err = nil, 0, nil
	}
	if err != nil {
		return nil, err
	}

	d := &buzzv1.PageDraft{
		Number:      latest,
		Slug:        row.Slug,
		Title:       row.Title,
		Description: row.Description,
		Body:        row.Body,
		UpdatedAt:   ts(row.UpdatedAt),
	}
	if draft != nil {
		d = &buzzv1.PageDraft{
			Number:      draft.Number,
			Slug:        draft.Slug,
			Title:       draft.Title,
			Description: draft.Description,
			Body:        draft.Body,
			UpdatedAt:   ts(draft.UpdatedAt),
		}
	}
	d.Revision = revision(draftText{slug: d.Slug, title: d.Title, description: d.Description, body: d.Body})
	return connect.NewResponse(&buzzv1.PageServiceByIdResponse{
		Id:            row.ID,
		Published:     row.Published,
		LiveSlug:      row.Slug,
		LiveTitle:     row.Title,
		CreatedAt:     ts(row.CreatedAt),
		UpdatedAt:     ts(row.UpdatedAt),
		HasDraft:      draft != nil,
		LatestVersion: latest,
		Draft:         d,
	}), nil
}

// Versions is the page's history, newest first. It does not check that the
// page exists, as the TypeScript did not.
func (s *Service) Versions(ctx context.Context, req *connect.Request[buzzv1.PageServiceVersionsRequest]) (*connect.Response[buzzv1.PageServiceVersionsResponse], error) {
	rows, err := s.q.PageVersions(ctx, req.Msg.Id)
	if err != nil {
		return nil, needsVersions(err)
	}
	published, err := s.q.PageIsPublished(ctx, req.Msg.Id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// The live version is the newest one that was published, while the page is
	// up. The rows are newest number first, so a tie in the millisecond goes to
	// the higher number.
	var live int32
	if published {
		var newest int64
		for _, r := range rows {
			if r.PublishedAt.Valid && (live == 0 || r.PublishedAt.Time.UnixMilli() > newest) {
				live, newest = r.Number, r.PublishedAt.Time.UnixMilli()
			}
		}
	}

	out := make([]*buzzv1.PageVersion, len(rows))
	for i, r := range rows {
		state := buzzv1.PageVersionState_PAGE_VERSION_STATE_DRAFT
		switch {
		case r.Number == live:
			state = buzzv1.PageVersionState_PAGE_VERSION_STATE_LIVE
		case r.PublishedAt.Valid:
			state = buzzv1.PageVersionState_PAGE_VERSION_STATE_PUBLISHED
		case r.SupersededAt.Valid:
			state = buzzv1.PageVersionState_PAGE_VERSION_STATE_REPLACED
		}
		out[i] = &buzzv1.PageVersion{
			Number:       r.Number,
			Slug:         r.Slug,
			Title:        r.Title,
			RestoredFrom: optInt(r.RestoredFrom),
			CreatedAt:    ts(r.CreatedAt),
			UpdatedAt:    ts(r.UpdatedAt),
			PublishedAt:  tsOpt(r.PublishedAt),
			SupersededAt: tsOpt(r.SupersededAt),
			AuthorName:   optText(r.AuthorName),
			AuthorEmail:  optText(r.AuthorEmail),
			State:        state,
		}
	}
	return connect.NewResponse(&buzzv1.PageServiceVersionsResponse{Versions: out}), nil
}

// Create starts a page as a draft, with its first version.
func (s *Service) Create(ctx context.Context, req *connect.Request[buzzv1.PageServiceCreateRequest]) (*connect.Response[buzzv1.PageServiceCreateResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in, err := parseText(req.Msg.Slug, req.Msg.Title, req.Msg.Description, req.Msg.Body)
	if err != nil {
		return nil, err
	}
	var page buzz.BuzzPage
	err = s.inTx(ctx, func(q *buzz.Queries) (err error) {
		page, err = q.PageInsert(ctx, buzz.PageInsertParams{
			Slug: in.slug, Title: in.title, Description: in.description, Body: in.body, CreatedById: pgText(c.ID),
		})
		if err != nil {
			return err
		}
		err = q.PageVersionInsert(ctx, buzz.PageVersionInsertParams{
			PageId: page.ID, Number: 1,
			Slug: in.slug, Title: in.title, Description: in.description, Body: in.body, CreatedById: pgText(c.ID),
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.create",
			TargetType:  "page",
			TargetID:    page.ID,
			TargetLabel: in.title,
			After:       map[string]any{"slug": in.slug},
		})
	})
	if err != nil {
		return nil, slugRace(err)
	}
	return connect.NewResponse(&buzzv1.PageServiceCreateResponse{
		Id:          page.ID,
		Slug:        page.Slug,
		Title:       page.Title,
		Description: page.Description,
		Body:        page.Body,
		Published:   page.Published,
		CreatedById: optText(page.CreatedById),
		CreatedAt:   ts(page.CreatedAt),
		UpdatedAt:   ts(page.UpdatedAt),
		Revision:    revision(draftText{slug: page.Slug, title: page.Title, description: page.Description, body: page.Body}),
	}), nil
}

// SaveDraft saves the text without publishing: it edits the open draft in
// place, or opens the next version when there is none (right after a publish or
// a restore). It writes no audit row, because nothing public changes until
// Publish. Text someone else saved since this one was read is not replaced: an
// overwritten draft is in no version, so it could not be brought back.
func (s *Service) SaveDraft(ctx context.Context, req *connect.Request[buzzv1.PageServiceSaveDraftRequest]) (*connect.Response[buzzv1.PageServiceSaveDraftResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in, err := parseText(req.Msg.Slug, req.Msg.Title, req.Msg.Description, req.Msg.Body)
	if err != nil {
		return nil, err
	}
	id := req.Msg.Id
	var number int32
	err = s.inTx(ctx, func(q *buzz.Queries) error {
		page, err := lockPage(ctx, q, id)
		if err != nil {
			return err
		}
		taken, err := q.PageSlugTaken(ctx, buzz.PageSlugTakenParams{Slug: in.slug, ID: id})
		if err != nil {
			return err
		}
		if taken {
			return slugTaken()
		}

		draft, err := openDraft(ctx, q, id)
		if err != nil {
			return err
		}
		held := draftText{slug: page.Slug, title: page.Title, description: page.Description, body: page.Body}
		if draft != nil {
			held = draftText{slug: draft.Slug, title: draft.Title, description: draft.Description, body: draft.Body}
		}
		// The same text again is a retry of a save whose answer was lost.
		if expected := req.Msg.ExpectedRevision; expected != "" && expected != revision(held) && in != held {
			return rpc.Refuse(connect.CodeAborted, "Someone else saved this page after you opened it. Copy your text, then load their version.")
		}
		at := now()
		if draft != nil {
			number = draft.Number
			err = q.PageDraftSave(ctx, buzz.PageDraftSaveParams{
				ID: draft.ID, Slug: in.slug, Title: in.title, Description: in.description, Body: in.body,
				UpdatedAt: at, CreatedById: pgText(c.ID),
			})
		} else {
			if number, err = nextNumber(ctx, q, id); err != nil {
				return err
			}
			err = q.PageVersionInsert(ctx, buzz.PageVersionInsertParams{
				PageId: id, Number: number,
				Slug: in.slug, Title: in.title, Description: in.description, Body: in.body, CreatedById: pgText(c.ID),
			})
		}
		if err != nil {
			return err
		}

		// A page that was never live is only its draft: keep its row in step so the
		// address it is working toward is the one it holds.
		ever, err := everPublished(ctx, q, page)
		if err != nil || ever {
			return err
		}
		return q.PageFollowDraft(ctx, buzz.PageFollowDraftParams{
			ID: id, Slug: in.slug, Title: in.title, Description: in.description, Body: in.body, UpdatedAt: at,
		})
	})
	if err != nil {
		return nil, slugRace(err)
	}
	return connect.NewResponse(&buzzv1.PageServiceSaveDraftResponse{Number: number, Revision: revision(in)}), nil
}

// Publish makes the draft the live page. If the page was live at another
// address, the old address now redirects here; a redirect from the new address
// is dropped, so a redirect never hides a live page.
func (s *Service) Publish(ctx context.Context, req *connect.Request[buzzv1.PageServicePublishRequest]) (*connect.Response[buzzv1.PageServicePublishResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var res buzzv1.PageServicePublishResponse
	err = s.inTx(ctx, func(q *buzz.Queries) error {
		page, err := lockPage(ctx, q, req.Msg.Id)
		if err != nil {
			return err
		}
		draft, err := openDraft(ctx, q, page.ID)
		if err != nil {
			return err
		}
		if draft == nil && page.Published {
			return rpc.Refuse(connect.CodeAlreadyExists, "There is nothing new to publish.")
		}

		content := draftText{slug: page.Slug, title: page.Title, description: page.Description, body: page.Body}
		if draft != nil {
			content = draftText{slug: draft.Slug, title: draft.Title, description: draft.Description, body: draft.Body}
		}
		if problem := slugProblem(content.slug); problem != "" {
			return rpc.Refuse(connect.CodeInvalidArgument, problem)
		}
		taken, err := q.PageSlugTaken(ctx, buzz.PageSlugTakenParams{Slug: content.slug, ID: page.ID})
		if err != nil {
			return err
		}
		if taken {
			return slugTaken()
		}

		wasLive, err := everPublished(ctx, q, page)
		if err != nil {
			return err
		}
		if page.Slug != content.slug && wasLive && slugProblem(page.Slug) == "" {
			if err := q.PageRedirectUpsert(ctx, buzz.PageRedirectUpsertParams{FromSlug: page.Slug, PageId: page.ID}); err != nil {
				return err
			}
		}
		// The address now belongs to a live page, so nothing may redirect away from it.
		if err := q.PageRedirectDelete(ctx, content.slug); err != nil {
			return err
		}

		at := now()
		err = q.PagePublish(ctx, buzz.PagePublishParams{
			ID: page.ID, Slug: content.slug, Title: content.title, Description: content.description, Body: content.body, UpdatedAt: at,
		})
		if err != nil {
			return err
		}

		var version int32
		if draft != nil {
			version = draft.Number
			if err := q.PageVersionPublish(ctx, buzz.PageVersionPublishParams{ID: draft.ID, PublishedAt: instant(at)}); err != nil {
				return err
			}
		} else {
			// Republishing a page taken down: its newest version goes live again.
			if version, err = q.PageTopNumber(ctx, page.ID); err != nil {
				return err
			}
		}

		err = audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.publish",
			TargetType:  "page",
			TargetID:    page.ID,
			TargetLabel: content.title,
			Before:      map[string]any{"slug": page.Slug, "published": page.Published},
			After:       map[string]any{"slug": content.slug, "version": version},
		})
		if err != nil {
			return err
		}
		old, err := q.PageRedirectSlugs(ctx, page.ID)
		if err != nil {
			return err
		}
		res = buzzv1.PageServicePublishResponse{
			Slug:       content.slug,
			Version:    version,
			Revalidate: append([]string{page.Slug, content.slug}, old...),
		}
		return nil
	})
	if err != nil {
		return nil, slugRace(err)
	}
	return connect.NewResponse(&res), nil
}

// Unpublish takes the page off the public site. The text and history stay.
func (s *Service) Unpublish(ctx context.Context, req *connect.Request[buzzv1.PageServiceUnpublishRequest]) (*connect.Response[buzzv1.PageServiceUnpublishResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var res buzzv1.PageServiceUnpublishResponse
	err = s.inTx(ctx, func(q *buzz.Queries) error {
		page, err := lockPage(ctx, q, req.Msg.Id)
		if err != nil {
			return err
		}
		if !page.Published {
			return rpc.Refuse(connect.CodeAlreadyExists, "This page is already a draft.")
		}
		if err := q.PageUnpublish(ctx, buzz.PageUnpublishParams{ID: page.ID, UpdatedAt: now()}); err != nil {
			return err
		}
		err = audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.unpublish",
			TargetType:  "page",
			TargetID:    page.ID,
			TargetLabel: page.Title,
			Before:      map[string]any{"slug": page.Slug, "published": true},
			After:       map[string]any{"published": false},
		})
		if err != nil {
			return err
		}
		old, err := q.PageRedirectSlugs(ctx, page.ID)
		if err != nil {
			return err
		}
		res = buzzv1.PageServiceUnpublishResponse{Slug: page.Slug, Revalidate: append([]string{page.Slug}, old...)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&res), nil
}

// Restore copies an old version's text into a new draft version. It does not
// touch the live page; publish when it reads right. An unpublished draft
// already open is kept in the history as replaced.
func (s *Service) Restore(ctx context.Context, req *connect.Request[buzzv1.PageServiceRestoreRequest]) (*connect.Response[buzzv1.PageServiceRestoreResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var number int32
	err = s.inTx(ctx, func(q *buzz.Queries) error {
		page, err := lockPage(ctx, q, req.Msg.Id)
		if err != nil {
			return err
		}
		source, err := q.PageVersionByNumber(ctx, buzz.PageVersionByNumberParams{PageId: page.ID, Number: req.Msg.Number})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Version")
		}
		if err != nil {
			return err
		}

		at := now()
		draft, err := openDraft(ctx, q, page.ID)
		if err != nil {
			return err
		}
		if draft != nil {
			if err := q.PageVersionSupersede(ctx, buzz.PageVersionSupersedeParams{ID: draft.ID, SupersededAt: instant(at)}); err != nil {
				return err
			}
		}
		if number, err = nextNumber(ctx, q, page.ID); err != nil {
			return err
		}
		err = q.PageVersionInsert(ctx, buzz.PageVersionInsertParams{
			PageId: page.ID, Number: number,
			Slug: source.Slug, Title: source.Title, Description: source.Description, Body: source.Body,
			RestoredFrom: pgtype.Int4{Int32: req.Msg.Number, Valid: true},
			CreatedById:  pgText(c.ID),
		})
		if err != nil {
			return err
		}
		ever, err := everPublished(ctx, q, page)
		if err != nil {
			return err
		}
		if !ever {
			err = q.PageFollowDraft(ctx, buzz.PageFollowDraftParams{
				ID: page.ID, Slug: source.Slug, Title: source.Title, Description: source.Description, Body: source.Body, UpdatedAt: at,
			})
			if err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.restore",
			TargetType:  "page",
			TargetID:    page.ID,
			TargetLabel: source.Title,
			After:       map[string]any{"restoredFrom": req.Msg.Number, "version": number},
		})
	})
	if err != nil {
		return nil, needsVersions(err)
	}
	return connect.NewResponse(&buzzv1.PageServiceRestoreResponse{Number: number}), nil
}

// Delete removes the page. Its versions and redirects go with it.
func (s *Service) Delete(ctx context.Context, req *connect.Request[buzzv1.PageServiceDeleteRequest]) (*connect.Response[buzzv1.PageServiceDeleteResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var res buzzv1.PageServiceDeleteResponse
	err = s.inTx(ctx, func(q *buzz.Queries) error {
		page, err := lockPage(ctx, q, req.Msg.Id)
		if err != nil {
			return err
		}
		old, err := q.PageRedirectSlugs(ctx, page.ID)
		if err != nil {
			return err
		}
		if err := q.PageDelete(ctx, page.ID); err != nil {
			return err
		}
		err = audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.delete",
			TargetType:  "page",
			TargetID:    page.ID,
			TargetLabel: page.Title,
			Before:      map[string]any{"slug": page.Slug, "published": page.Published},
		})
		if err != nil {
			return err
		}
		res = buzzv1.PageServiceDeleteResponse{
			Id: page.ID, Slug: page.Slug, Old: old, Revalidate: append([]string{page.Slug}, old...),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&res), nil
}

// draftText is the four fields of a page's text.
type draftText struct{ slug, title, description, body string }

// revision names a draft's exact text. Publishing does not change it, so an
// officer who publishes can go on editing.
func revision(t draftText) string {
	// Strings always marshal, and JSON keeps the four apart.
	raw, _ := json.Marshal([]string{t.slug, t.title, t.description, t.body})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// parseText checks the input as the zod `draftInput` did, and returns it as
// the procedure used it: the title and the description are trimmed. The
// messages are the slug's own, and plain sentences for the rest. The slug is
// measured as `slug.length`, in UTF-16 units; the title, description and body are
// zod limits, in code points.
func parseText(slug, title, description, body string) (draftText, error) {
	if problem := slugProblem(slug); problem != "" {
		return draftText{}, rpc.Refuse(connect.CodeInvalidArgument, problem)
	}
	title, description = jstext.Trim(title), jstext.Trim(description)
	switch {
	case title == "":
		return draftText{}, rpc.Refuse(connect.CodeInvalidArgument, "Enter a title.")
	case jstext.ZodLen(title) > 200:
		return draftText{}, rpc.Refuse(connect.CodeInvalidArgument, "Keep the title to 200 characters or fewer.")
	case jstext.ZodLen(description) > 300:
		return draftText{}, rpc.Refuse(connect.CodeInvalidArgument, "Keep the description to 300 characters or fewer.")
	case jstext.ZodLen(body) > 100_000:
		return draftText{}, rpc.Refuse(connect.CodeInvalidArgument, "Keep the page to 100,000 characters or fewer.")
	}
	return draftText{slug: slug, title: title, description: description, body: body}, nil
}
