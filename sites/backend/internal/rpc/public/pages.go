package public

import (
	"context"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/page"
)

// Page is getPublishedPage (data/pages.ts): a published page's content, and
// nothing for a draft, a missing slug, or one no page can have (reserved or
// malformed: the banner's among them), which never reaches the database.
func (s *Service) Page(ctx context.Context, req *connect.Request[buzzv1.PublicServicePageRequest]) (*connect.Response[buzzv1.PublicServicePageResponse], error) {
	res := &buzzv1.PublicServicePageResponse{}
	slug := req.Msg.GetSlug()
	if !page.IsValidSlug(slug) {
		return connect.NewResponse(res), nil
	}
	p, err := s.page.get(ctx, slug, func(ctx context.Context) (found[buzz.PublicPageRow], error) {
		return one(s.q.PublicPage(ctx, slug))
	})
	if err != nil {
		return nil, err
	}
	if p.ok {
		res.Page = &buzzv1.PublicServicePageResponse_Page{Title: p.row.Title, Description: p.row.Description, Body: p.row.Body}
	}
	return connect.NewResponse(res), nil
}

// PageList is getPublishedPageList: every published page's slug and last edit,
// by slug, without the banner's row. A database error is an error and not an
// empty sitemap.
func (s *Service) PageList(ctx context.Context, _ *connect.Request[buzzv1.PublicServicePageListRequest]) (*connect.Response[buzzv1.PublicServicePageListResponse], error) {
	rows, err := s.pageList.get(ctx, func(ctx context.Context) ([]buzz.PublicPageListRow, error) {
		return s.q.PublicPageList(ctx, announcement.Slug)
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServicePageListResponse{Pages: make([]*buzzv1.PublicServicePageListResponse_Page, len(rows))}
	for i, r := range rows {
		res.Pages[i] = &buzzv1.PublicServicePageListResponse_Page{Slug: r.Slug, UpdatedAt: jstime.Timestamp(r.UpdatedAt)}
	}
	return connect.NewResponse(res), nil
}

// PageRedirect is pageRedirectTarget (data/pages.ts): where an old page address
// goes. A redirect row names the page, not a target slug, so the answer is the
// page's current slug and a page renamed twice is still one hop. Nothing when
// the slug cannot be a page's, when a live page owns it, when the page is a
// draft again, or when the redirect table is not there.
func (s *Service) PageRedirect(ctx context.Context, req *connect.Request[buzzv1.PublicServicePageRedirectRequest]) (*connect.Response[buzzv1.PublicServicePageRedirectResponse], error) {
	slug := req.Msg.GetSlug()
	if !page.IsValidSlug(slug) {
		return connect.NewResponse(&buzzv1.PublicServicePageRedirectResponse{}), nil
	}
	target, err := s.redirect.get(ctx, slug, func(ctx context.Context) (string, error) {
		live, err := s.q.PublicPageIsLive(ctx, slug)
		if err != nil || live {
			return "", err
		}
		target, err := one(s.q.PublicPageRedirect(ctx, slug))
		if db.IsUndefinedTable(err) {
			return "", nil
		}
		if err != nil || !target.ok || !page.IsValidSlug(target.row) {
			return "", err
		}
		return target.row, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.PublicServicePageRedirectResponse{TargetSlug: target}), nil
}
