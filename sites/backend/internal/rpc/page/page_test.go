// ports: tests/api/page-router.test.ts
// ports: tests/integration/page.integration.test.ts (describe "page builder", except the
// Next routes: the image processing and GET /page-image/{id} stay TypeScript)
package page

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func serve(t *testing.T, pool *pgxpool.Pool) *rpctest.Server {
	t.Helper()
	svc := New(pool)
	svc.limit = rpctest.Limiter(pool)
	return rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewPageServiceHandler(svc, opts...)
	})
}

// do calls a procedure and fails the test when it answers an error.
func do[Req, Res any](t *testing.T, f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) *Res {
	t.Helper()
	res, err := f(t.Context(), connect.NewRequest(msg))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// fail calls a procedure and returns the error it answers, which the test
// expects.
func fail[Req, Res any](t *testing.T, f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) error {
	t.Helper()
	res, err := f(t.Context(), connect.NewRequest(msg))
	if err == nil {
		t.Fatalf("expected an error, got %v", res.Msg)
	}
	return err
}

func code(err error) connect.Code { return connect.CodeOf(err) }

func newPage(slug, body string) *buzzv1.PageServiceCreateRequest {
	return &buzzv1.PageServiceCreateRequest{Slug: slug, Title: "Builder page", Description: "A page", Body: body}
}

func draft(id, slug, body string) *buzzv1.PageServiceSaveDraftRequest {
	return &buzzv1.PageServiceSaveDraftRequest{Id: id, Slug: slug, Title: "Builder page", Description: "A page", Body: body}
}

// rig is the service on a fresh database, with an officer and a member.
type rig struct {
	pool    *pgxpool.Pool
	srv     *rpctest.Server
	officer buzzv1connect.PageServiceClient
	member  buzzv1connect.PageServiceClient
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	srv := serve(t, pool)
	rpctest.User(t, pool, "officer", "ADMIN")
	rpctest.User(t, pool, "member", "MEMBER")
	return rig{
		pool:    pool,
		srv:     srv,
		officer: buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL, rpctest.As("officer", "ADMIN")),
		member:  buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL, rpctest.As("member", "MEMBER")),
	}
}

func (r rig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// liveBody is what the public site serves at slug: only a published page.
func (r rig) liveBody(t *testing.T, slug string) (string, bool) {
	t.Helper()
	var body string
	err := r.pool.QueryRow(t.Context(), `SELECT body FROM buzz_page WHERE slug = $1 AND published`, slug).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return body, true
}

// redirectTarget is where the public site sends an old address, as
// pageRedirectTarget in packages/api/src/page-redirect.ts answers: nothing when
// the slug is unusable, when a live page owns it, or when the page is a draft
// again, and always the page's current slug, so a page renamed twice is one hop.
// The Go service writes the rows and never reads them back, so this lives in
// the test, which pins what the rows must say.
func (r rig) redirectTarget(t *testing.T, slug string) string {
	t.Helper()
	if slugProblem(slug) != "" {
		return ""
	}
	if _, live := r.liveBody(t, slug); live {
		return ""
	}
	var target string
	err := r.pool.QueryRow(t.Context(), `
		SELECT p.slug FROM buzz_page_redirect r JOIN buzz_page p ON p.id = r."pageId"
		WHERE r."fromSlug" = $1 AND p.published AND p.slug <> $1`, slug).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && slugProblem(target) != "") {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// livePage is a page created and published at slug.
func (r rig) livePage(t *testing.T, slug, body string) *buzzv1.PageServiceCreateResponse {
	t.Helper()
	p := do(t, r.officer.Create, newPage(slug, body))
	do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: p.Id})
	return p
}

type auditRow struct {
	Action, ActorID, TargetType, Label string
	Before, After                      any
}

func (r rig) audit(t *testing.T, targetID string) []auditRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `
		SELECT action, "actorId", "targetType", coalesce("targetLabel", ''), before, after
		FROM buzz_audit_log WHERE "targetId" = $1 ORDER BY action`, targetID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(&a.Action, &a.ActorID, &a.TargetType, &a.Label, &a.Before, &a.After); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// sameJSON is whether got, a jsonb value as pgx decodes it, holds the JSON text want.
func sameJSON(t *testing.T, got any, want string) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(got, w)
}

func versionStates(vs []*buzzv1.PageVersion) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strings.ToLower(strings.TrimPrefix(v.State.String(), "PAGE_VERSION_STATE_"))
	}
	return out
}

func versionNumbers(vs []*buzzv1.PageVersion) []int32 {
	out := make([]int32, len(vs))
	for i, v := range vs {
		out[i] = v.Number
	}
	return out
}

func TestPageRouterAuthz(t *testing.T) {
	// The service has no database: every call is refused before a handler runs,
	// and a call that reached one would panic on the nil pool.
	srv := serve(t, nil)
	member := buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL, rpctest.As("member", "MEMBER"))
	anonymous := buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL)
	officer := buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL, rpctest.As("officer", "ADMIN"))

	calls := map[string]func(c buzzv1connect.PageServiceClient) error{
		"list": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.List(t.Context(), connect.NewRequest(&buzzv1.PageServiceListRequest{}))
			return err
		},
		"byId": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.ById(t.Context(), connect.NewRequest(&buzzv1.PageServiceByIdRequest{Id: "p1"}))
			return err
		},
		"create": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Create(t.Context(), connect.NewRequest(newPage("spring-kickoff", "Hello")))
			return err
		},
		"saveDraft": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.SaveDraft(t.Context(), connect.NewRequest(draft("p1", "spring-kickoff", "Hello")))
			return err
		},
		"publish": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Publish(t.Context(), connect.NewRequest(&buzzv1.PageServicePublishRequest{Id: "p1"}))
			return err
		},
		"unpublish": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Unpublish(t.Context(), connect.NewRequest(&buzzv1.PageServiceUnpublishRequest{Id: "p1"}))
			return err
		},
		"restore": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Restore(t.Context(), connect.NewRequest(&buzzv1.PageServiceRestoreRequest{Id: "p1", Number: 1}))
			return err
		},
		"versions": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Versions(t.Context(), connect.NewRequest(&buzzv1.PageServiceVersionsRequest{Id: "p1"}))
			return err
		},
		"delete": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.Delete(t.Context(), connect.NewRequest(&buzzv1.PageServiceDeleteRequest{Id: "p1"}))
			return err
		},
		"reserveImageUpload": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.ReserveImageUpload(t.Context(), connect.NewRequest(&buzzv1.PageServiceReserveImageUploadRequest{}))
			return err
		},
		"uploadImage": func(c buzzv1connect.PageServiceClient) error {
			_, err := c.UploadImage(t.Context(), connect.NewRequest(&buzzv1.PageServiceUploadImageRequest{Data: webp(100), Width: 1, Height: 1}))
			return err
		},
	}
	for name, call := range calls {
		t.Run("refuses a MEMBER on "+name+" before reading", func(t *testing.T) {
			rpctest.Refused(t, name, call(member), connect.CodePermissionDenied, "Officer access required.")
		})
		t.Run("refuses a caller who is not signed in on "+name, func(t *testing.T) {
			rpctest.Refused(t, name, call(anonymous), connect.CodeUnauthenticated, "UNAUTHORIZED")
		})
	}

	t.Run("refuses a reserved slug before writing", func(t *testing.T) {
		err := fail(t, officer.Create, newPage("about", "Hello"))
		rpctest.Refused(t, "create", err, connect.CodeInvalidArgument, `"about" is already a page.`)
	})
}

func TestPageInputIsChecked(t *testing.T) {
	srv := serve(t, nil)
	officer := buzzv1connect.NewPageServiceClient(http.DefaultClient, srv.URL, rpctest.As("officer", "ADMIN"))
	long := func(n int) string { return strings.Repeat("a", n) }

	for name, tc := range map[string]struct {
		req     *buzzv1.PageServiceCreateRequest
		message string
	}{
		"a title of spaces": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: " \t\u00a0\ufeff\n"},
			"Enter a title.",
		},
		"a title over 200": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: long(201)},
			"Keep the title to 200 characters or fewer.",
		},
		"a title of 201 emoji, which zod counts as 201 code points": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: strings.Repeat("😀", 201)},
			"Keep the title to 200 characters or fewer.",
		},
		"a description of 301 emoji": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: "t", Description: strings.Repeat("😀", 301)},
			"Keep the description to 300 characters or fewer.",
		},
		"a description over 300": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: "t", Description: long(301)},
			"Keep the description to 300 characters or fewer.",
		},
		"a body over 100000": {
			&buzzv1.PageServiceCreateRequest{Slug: "ok", Title: "t", Body: long(100_001)},
			"Keep the page to 100,000 characters or fewer.",
		},
		"an empty slug": {
			&buzzv1.PageServiceCreateRequest{Title: "t"},
			"Enter a URL.",
		},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			rpctest.Refused(t, name, fail(t, officer.Create, tc.req), connect.CodeInvalidArgument, tc.message)
		})
	}

	t.Run("refuses an empty id and version 0 as protovalidate", func(t *testing.T) {
		for name, err := range map[string]error{
			"byId":      fail(t, officer.ById, &buzzv1.PageServiceByIdRequest{}),
			"saveDraft": fail(t, officer.SaveDraft, draft("", "ok", "")),
			"restore":   fail(t, officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: "p1"}),
		} {
			if code(err) != connect.CodeInvalidArgument {
				t.Errorf("%s: got %v, want invalid_argument", name, err)
			}
		}
	})
}

// The title, description and body are zod limits, which count code points: an
// emoji is one, though JavaScript's `.length` says two.
func TestParseTextCountsCodePoints(t *testing.T) {
	emoji := func(n int) string { return strings.Repeat("😀", n) }
	for name, tc := range map[string]struct {
		title, description, body string
		ok                       bool
	}{
		"200 emoji in a title":       {emoji(200), "", "", true},
		"201 emoji in a title":       {emoji(201), "", "", false},
		"200 emoji between spaces":   {" " + emoji(200) + " ", "", "", true},
		"300 emoji in a description": {"t", emoji(300), "", true},
		"301 emoji in a description": {"t", emoji(301), "", false},
		"100000 emoji in a body":     {"t", "", emoji(100_000), true},
		"100001 emoji in a body":     {"t", "", emoji(100_001), false},
	} {
		_, err := parseText("ok", tc.title, tc.description, tc.body)
		if tc.ok != (err == nil) {
			t.Errorf("%s: got %v, want ok = %v", name, err, tc.ok)
		}
	}
}

func TestPageBuilder(t *testing.T) {
	t.Run("keeps a draft off the public site until it is published", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-draft"
		page := do(t, r.officer.Create, newPage(slug, "first"))
		if page.Published {
			t.Error("a new page is published")
		}
		if _, live := r.liveBody(t, slug); live {
			t.Error("a draft is on the public site")
		}

		do(t, r.officer.SaveDraft, draft(page.Id, slug, "second"))
		if _, live := r.liveBody(t, slug); live {
			t.Error("a saved draft is on the public site")
		}

		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if body, _ := r.liveBody(t, slug); body != "second" {
			t.Errorf("live body is %q, want second", body)
		}

		// Editing a live page changes only the draft.
		do(t, r.officer.SaveDraft, draft(page.Id, slug, "third"))
		if body, _ := r.liveBody(t, slug); body != "second" {
			t.Errorf("live body is %q after an edit, want second", body)
		}
		read := do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id})
		if !read.HasDraft || read.Draft.Body != "third" || !read.Published {
			t.Errorf("byId: %v", read)
		}

		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if body, _ := r.liveBody(t, slug); body != "third" {
			t.Errorf("live body is %q, want third", body)
		}
		// Nothing left to publish.
		rpctest.Refused(t, "publish", fail(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id}),
			connect.CodeAlreadyExists, "There is nothing new to publish.")

		// Taking it down hides it again; the text stays.
		do(t, r.officer.Unpublish, &buzzv1.PageServiceUnpublishRequest{Id: page.Id})
		if _, live := r.liveBody(t, slug); live {
			t.Error("an unpublished page is on the public site")
		}
		if got := do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id}).Draft.Body; got != "third" {
			t.Errorf("draft body is %q after unpublish, want third", got)
		}
		rpctest.Refused(t, "unpublish", fail(t, r.officer.Unpublish, &buzzv1.PageServiceUnpublishRequest{Id: page.Id}),
			connect.CodeAlreadyExists, "This page is already a draft.")
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if body, _ := r.liveBody(t, slug); body != "third" {
			t.Errorf("live body is %q after republishing, want third", body)
		}
	})

	t.Run("restore opens a new version and leaves the live page alone", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-restore"
		page := r.livePage(t, slug, "v1 text")
		do(t, r.officer.SaveDraft, draft(page.Id, slug, "v2 text"))
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		do(t, r.officer.SaveDraft, draft(page.Id, slug, "v3 draft"))

		restored := do(t, r.officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: page.Id, Number: 1})
		if restored.Number != 4 {
			t.Errorf("restore opened version %d, want 4", restored.Number)
		}
		if body, _ := r.liveBody(t, slug); body != "v2 text" {
			t.Errorf("live body is %q, want v2 text", body)
		}

		versions := do(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: page.Id}).Versions
		if got := versionNumbers(versions); !slices.Equal(got, []int32{4, 3, 2, 1}) {
			t.Errorf("version numbers %v", got)
		}
		if got := versionStates(versions); !slices.Equal(got, []string{"draft", "replaced", "live", "published"}) {
			t.Errorf("version states %v", got)
		}
		if versions[0].RestoredFrom == nil || *versions[0].RestoredFrom != 1 {
			t.Errorf("restoredFrom is %v, want 1", versions[0].RestoredFrom)
		}
		if got := do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id}).Draft.Body; got != "v1 text" {
			t.Errorf("draft body is %q, want v1 text", got)
		}

		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if body, _ := r.liveBody(t, slug); body != "v1 text" {
			t.Errorf("live body is %q, want v1 text", body)
		}
		rpctest.Refused(t, "restore", fail(t, r.officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: page.Id, Number: 99}),
			connect.CodeNotFound, "Version not found.")
	})

	t.Run("redirects an old slug to the new one and collapses chains", func(t *testing.T) {
		r := newRig(t)
		a, b, c := "pb-a", "pb-b", "pb-c"
		page := r.livePage(t, a, "# Hello")
		if got := r.redirectTarget(t, a); got != "" {
			t.Errorf("a live page redirects to %q", got)
		}

		do(t, r.officer.SaveDraft, draft(page.Id, b, "# Hello"))
		// Not live yet: the old address still serves the page.
		if body, _ := r.liveBody(t, a); body != "# Hello" {
			t.Errorf("old address serves %q", body)
		}
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if _, live := r.liveBody(t, a); live {
			t.Error("the old address is still live")
		}
		if got := r.redirectTarget(t, a); got != b {
			t.Errorf("a redirects to %q, want %s", got, b)
		}

		do(t, r.officer.SaveDraft, draft(page.Id, c, "# Hello"))
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		// Both old addresses go straight to the newest one.
		for slug, want := range map[string]string{a: c, b: c, c: ""} {
			if got := r.redirectTarget(t, slug); got != want {
				t.Errorf("%s redirects to %q, want %q", slug, got, want)
			}
		}

		// Moving back onto an old address drops the redirect that was there.
		do(t, r.officer.SaveDraft, draft(page.Id, a, "# Hello"))
		published := do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		for slug, want := range map[string]string{a: "", b: a, c: a} {
			if got := r.redirectTarget(t, slug); got != want {
				t.Errorf("%s redirects to %q, want %q", slug, got, want)
			}
		}
		if body, _ := r.liveBody(t, a); body != "# Hello" {
			t.Errorf("a serves %q", body)
		}

		// The mutation names every address the cache must drop.
		got := slices.Clone(published.Revalidate)
		slices.Sort(got)
		if !slices.Equal(slices.Compact(got), []string{a, b, c}) {
			t.Errorf("revalidate %v, want %s, %s and %s", published.Revalidate, a, b, c)
		}

		// A draft again, a page redirects nowhere.
		do(t, r.officer.Unpublish, &buzzv1.PageServiceUnpublishRequest{Id: page.Id})
		if got := r.redirectTarget(t, b); got != "" {
			t.Errorf("an unpublished page redirects to %q", got)
		}
	})

	t.Run("never lets a redirect shadow a live page or a reserved slug", func(t *testing.T) {
		r := newRig(t)
		old := "pb-old"
		page := r.livePage(t, old, "# Hello")
		do(t, r.officer.SaveDraft, draft(page.Id, "pb-new", "# Hello"))
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if got := r.redirectTarget(t, old); got != "pb-new" {
			t.Errorf("old redirects to %q, want pb-new", got)
		}

		// Another page takes the vacated address: it is live, the redirect goes.
		other := r.livePage(t, old, "other page")
		if body, _ := r.liveBody(t, old); body != "other page" {
			t.Errorf("old serves %q", body)
		}
		if got := r.redirectTarget(t, old); got != "" {
			t.Errorf("old redirects to %q though a live page owns it", got)
		}
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_page_redirect WHERE "fromSlug" = $1`, old).Scan(&n); err != nil || n != 0 {
			t.Errorf("%d redirects left from %s (%v)", n, old, err)
		}

		// A stale row aimed at a live slug, or at a reserved one, is ignored.
		r.exec(t, `INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ($1, $2) ON CONFLICT DO NOTHING`, old, page.Id)
		if got := r.redirectTarget(t, old); got != "" {
			t.Errorf("a stale redirect sends old to %q", got)
		}
		r.exec(t, `DELETE FROM buzz_page_redirect WHERE "fromSlug" = $1`, old)
		r.exec(t, `INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ('about', $1)`, page.Id)
		if got := r.redirectTarget(t, "about"); got != "" {
			t.Errorf("a redirect from a reserved slug sends about to %q", got)
		}
		r.exec(t, `DELETE FROM buzz_page_redirect WHERE "fromSlug" = 'about'`)

		// A slug that became reserved after it was saved cannot be published.
		sneaky := do(t, r.officer.Create, newPage("pb-sneaky", "# Hello"))
		r.exec(t, `UPDATE buzz_page_version SET slug = 'about' WHERE "pageId" = $1`, sneaky.Id)
		rpctest.Refused(t, "publish", fail(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: sneaky.Id}),
			connect.CodeInvalidArgument, `"about" is already a page.`)
		rpctest.Refused(t, "saveDraft", fail(t, r.officer.SaveDraft, draft(sneaky.Id, "about", "")),
			connect.CodeInvalidArgument, `"about" is already a page.`)
		rpctest.Refused(t, "saveDraft", fail(t, r.officer.SaveDraft, draft(sneaky.Id, other.Slug, "")),
			connect.CodeAlreadyExists, "Another page already uses that URL.")
	})

	t.Run("answers a duplicate slug with CONFLICT", func(t *testing.T) {
		r := newRig(t)
		first := do(t, r.officer.Create, newPage("pb-dup1", "x"))
		second := do(t, r.officer.Create, newPage("pb-dup2", "x"))
		const taken = "Another page already uses that URL."
		rpctest.Refused(t, "create", fail(t, r.officer.Create, newPage(first.Slug, "x")), connect.CodeAlreadyExists, taken)
		rpctest.Refused(t, "saveDraft", fail(t, r.officer.SaveDraft, draft(second.Id, first.Slug, "x")), connect.CodeAlreadyExists, taken)
		// The refused create left nothing behind: no page and no first version.
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_page_version`).Scan(&n); err != nil || n != 2 {
			t.Errorf("%d versions, want 2 (%v)", n, err)
		}
	})

	t.Run("writes an audit row for each officer action, and none for a draft save", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-audit"
		page := do(t, r.officer.Create, newPage(slug, "x"))
		do(t, r.officer.SaveDraft, draft(page.Id, slug, "edit"))
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		do(t, r.officer.SaveDraft, draft(page.Id, slug, "edit 2"))
		do(t, r.officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: page.Id, Number: 1})
		do(t, r.officer.Unpublish, &buzzv1.PageServiceUnpublishRequest{Id: page.Id})

		rows := r.audit(t, page.Id)
		var actions []string
		for _, a := range rows {
			actions = append(actions, a.Action)
		}
		if want := []string{"page.create", "page.publish", "page.restore", "page.unpublish"}; !slices.Equal(actions, want) {
			t.Fatalf("audit actions %v, want %v", actions, want)
		}
		// ORDER BY action: create, publish, restore, unpublish.
		create, publish, restore, unpublish := rows[0], rows[1], rows[2], rows[3]
		if create.Label != "Builder page" || !sameJSON(t, create.After, `{"slug":"pb-audit"}`) || create.Before != nil {
			t.Errorf("create: %+v", create)
		}
		if publish.ActorID != "officer" || publish.TargetType != "page" || !sameJSON(t, publish.After, `{"slug":"pb-audit","version":1}`) ||
			!sameJSON(t, publish.Before, `{"slug":"pb-audit","published":false}`) {
			t.Errorf("publish: %+v", publish)
		}
		if !sameJSON(t, restore.After, `{"restoredFrom":1,"version":3}`) {
			t.Errorf("restore: %+v", restore)
		}
		if !sameJSON(t, unpublish.Before, `{"slug":"pb-audit","published":true}`) || !sameJSON(t, unpublish.After, `{"published":false}`) {
			t.Errorf("unpublish: %+v", unpublish)
		}

		do(t, r.officer.Delete, &buzzv1.PageServiceDeleteRequest{Id: page.Id})
		var deleted []auditRow
		for _, a := range r.audit(t, page.Id) {
			if a.Action == "page.delete" {
				deleted = append(deleted, a)
			}
		}
		if len(deleted) != 1 || !sameJSON(t, deleted[0].Before, `{"slug":"pb-audit","published":false}`) || deleted[0].After != nil {
			t.Errorf("delete: %+v", deleted)
		}
	})

	t.Run("names the addresses to drop from the cache after publish, unpublish and delete", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-cache"
		page := do(t, r.officer.Create, newPage(slug, "# Hello"))
		if got := do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id}).Revalidate; !slices.Contains(got, slug) {
			t.Errorf("publish revalidate %v", got)
		}
		unpublished := do(t, r.officer.Unpublish, &buzzv1.PageServiceUnpublishRequest{Id: page.Id})
		if !slices.Contains(unpublished.Revalidate, slug) || unpublished.Slug != slug {
			t.Errorf("unpublish: %v", unpublished)
		}
		deleted := do(t, r.officer.Delete, &buzzv1.PageServiceDeleteRequest{Id: page.Id})
		if !slices.Contains(deleted.Revalidate, slug) || deleted.Id != page.Id || deleted.Slug != slug {
			t.Errorf("delete: %v", deleted)
		}
	})

	// Go only: the order and the repeats the TypeScript answered with, which the
	// cache drop is indifferent to.
	t.Run("lists the old slug, the new one, then each redirect", func(t *testing.T) {
		r := newRig(t)
		page := r.livePage(t, "pb-x", "x")
		do(t, r.officer.SaveDraft, draft(page.Id, "pb-x", "y"))
		got := do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if want := []string{"pb-x", "pb-x"}; !slices.Equal(got.Revalidate, want) {
			t.Errorf("a page that did not move: %v, want %v", got.Revalidate, want)
		}
		do(t, r.officer.SaveDraft, draft(page.Id, "pb-y", "y"))
		got = do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		if want := []string{"pb-x", "pb-y", "pb-x"}; !slices.Equal(got.Revalidate, want) || got.Slug != "pb-y" || got.Version != 3 {
			t.Errorf("a page that moved: %v, want %v", got, want)
		}
		deleted := do(t, r.officer.Delete, &buzzv1.PageServiceDeleteRequest{Id: page.Id})
		if !slices.Equal(deleted.Old, []string{"pb-x"}) || !slices.Equal(deleted.Revalidate, []string{"pb-y", "pb-x"}) {
			t.Errorf("delete: %v", deleted)
		}
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM buzz_page_version) + (SELECT count(*) FROM buzz_page_redirect)`).Scan(&n); err != nil || n != 0 {
			t.Errorf("%d rows of the page's survive its deletion (%v)", n, err)
		}
	})

	t.Run("keeps members out", func(t *testing.T) {
		r := newRig(t)
		page := do(t, r.officer.Create, newPage("pb-guard", "x"))
		const need = "Officer access required."
		rpctest.Refused(t, "list", fail(t, r.member.List, &buzzv1.PageServiceListRequest{}), connect.CodePermissionDenied, need)
		rpctest.Refused(t, "publish", fail(t, r.member.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id}), connect.CodePermissionDenied, need)
		rpctest.Refused(t, "restore", fail(t, r.member.Restore, &buzzv1.PageServiceRestoreRequest{Id: page.Id, Number: 1}), connect.CodePermissionDenied, need)
		var published bool
		if err := r.pool.QueryRow(t.Context(), `SELECT published FROM buzz_page WHERE id = $1`, page.Id).Scan(&published); err != nil || published {
			t.Errorf("the member's publish went through (%v)", err)
		}
	})

	t.Run("lists a draft's working title and flags unpublished changes", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-list"
		page := r.livePage(t, slug, "x")
		req := draft(page.Id, slug, "x")
		req.Title = "Working title"
		do(t, r.officer.SaveDraft, req)

		var row *buzzv1.PageSummary
		for _, p := range do(t, r.officer.List, &buzzv1.PageServiceListRequest{}).Pages {
			if p.Id == page.Id {
				row = p
			}
		}
		if row == nil || !row.HasDraft || row.Title != "Working title" || !row.Published {
			t.Errorf("list row %v", row)
		}
	})

	t.Run("lists the newest edit first, a draft's edit time counting", func(t *testing.T) {
		r := newRig(t)
		older := r.livePage(t, "pb-older", "x")
		newer := r.livePage(t, "pb-newer", "x")
		r.exec(t, `UPDATE buzz_page SET "updatedAt" = '2026-01-01T00:00:00Z' WHERE id = $1`, older.Id)
		r.exec(t, `UPDATE buzz_page SET "updatedAt" = '2026-02-01T00:00:00Z' WHERE id = $1`, newer.Id)
		order := func() []string {
			var ids []string
			for _, p := range do(t, r.officer.List, &buzzv1.PageServiceListRequest{}).Pages {
				ids = append(ids, p.Slug)
			}
			return ids
		}
		if got := order(); !slices.Equal(got, []string{"pb-newer", "pb-older"}) {
			t.Fatalf("order %v", got)
		}
		// An edit to the older page's draft after the newer page's last edit puts it first.
		do(t, r.officer.SaveDraft, draft(older.Id, "pb-older", "edited"))
		r.exec(t, `UPDATE buzz_page_version SET "updatedAt" = '2026-03-01T00:00:00Z' WHERE "pageId" = $1 AND "publishedAt" IS NULL`, older.Id)
		if got := order(); !slices.Equal(got, []string{"pb-older", "pb-newer"}) {
			t.Errorf("order after the edit %v", got)
		}
	})

	t.Run("keeps the site banner out of the editor", func(t *testing.T) {
		r := newRig(t)
		var id string
		err := r.pool.QueryRow(t.Context(), `INSERT INTO buzz_page (slug, title, published) VALUES ('site-banner', 'Banner', true) RETURNING id`).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		rpctest.Refused(t, "byId", fail(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: id}), connect.CodeNotFound, "Page not found.")
		rpctest.Refused(t, "publish", fail(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: id}), connect.CodeNotFound, "Page not found.")
		rpctest.Refused(t, "delete", fail(t, r.officer.Delete, &buzzv1.PageServiceDeleteRequest{Id: id}), connect.CodeNotFound, "Page not found.")
		for _, p := range do(t, r.officer.List, &buzzv1.PageServiceListRequest{}).Pages {
			if p.Slug == "site-banner" {
				t.Error("the banner is in the list")
			}
		}
	})

	t.Run("still reads and lists pages on a database without the new tables", func(t *testing.T) {
		r := newRig(t)
		slug := "pb-old-db"
		page := r.livePage(t, slug, "still here")
		// Hide the tables the way a database that has not migrated yet lacks them.
		r.exec(t, `ALTER TABLE buzz_page_version RENAME TO buzz_page_version_hold`)
		r.exec(t, `ALTER TABLE buzz_page_redirect RENAME TO buzz_page_redirect_hold`)
		restored := false
		restore := func() {
			if !restored {
				restored = true
				r.exec(t, `ALTER TABLE buzz_page_version_hold RENAME TO buzz_page_version`)
				r.exec(t, `ALTER TABLE buzz_page_redirect_hold RENAME TO buzz_page_redirect`)
			}
		}
		defer restore()

		if body, _ := r.liveBody(t, slug); body != "still here" {
			t.Errorf("live body %q", body)
		}
		for _, p := range do(t, r.officer.List, &buzzv1.PageServiceListRequest{}).Pages {
			if p.Id == page.Id && p.HasDraft {
				t.Error("a page has a draft before the migration")
			}
		}
		read := do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id})
		if read.Draft.Body != "still here" || read.LatestVersion != 0 || read.HasDraft {
			t.Errorf("byId: %v", read)
		}
		// Writes say so plainly instead of failing with a 500.
		const notReady = "Page drafts are not ready yet. Try again after the next deploy."
		rpctest.Refused(t, "saveDraft", fail(t, r.officer.SaveDraft, draft(page.Id, slug, "x")), connect.CodeFailedPrecondition, notReady)
		rpctest.Refused(t, "versions", fail(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: page.Id}), connect.CodeFailedPrecondition, notReady)
		rpctest.Refused(t, "create", fail(t, r.officer.Create, newPage("pb-after", "x")), connect.CodeFailedPrecondition, notReady)
		rpctest.Refused(t, "restore", fail(t, r.officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: page.Id, Number: 1}), connect.CodeFailedPrecondition, notReady)
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_page WHERE slug = 'pb-after'`).Scan(&n); err != nil || n != 0 {
			t.Errorf("a refused create left %d pages (%v)", n, err)
		}

		restore()
		if got := do(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: page.Id}).Versions; len(got) != 1 {
			t.Errorf("%d versions after the tables came back, want 1", len(got))
		}
	})

	// Go only: the editing rules the TypeScript router has and no test names.
	t.Run("a page that was never live follows its draft", func(t *testing.T) {
		r := newRig(t)
		page := do(t, r.officer.Create, newPage("pb-first", "x"))
		saved := do(t, r.officer.SaveDraft, draft(page.Id, "pb-second", "new text"))
		if saved.Number != 1 {
			t.Errorf("an open draft is edited in place: saved as %d, want 1", saved.Number)
		}
		var slug, body string
		if err := r.pool.QueryRow(t.Context(), `SELECT slug, body FROM buzz_page WHERE id = $1`, page.Id).Scan(&slug, &body); err != nil {
			t.Fatal(err)
		}
		if slug != "pb-second" || body != "new text" {
			t.Errorf("the row is %s %q, want the draft's", slug, body)
		}
		// Once it has been live, the row stays as it was until the next publish.
		do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
		next := do(t, r.officer.SaveDraft, draft(page.Id, "pb-second", "later"))
		if next.Number != 2 {
			t.Errorf("the first save after a publish opened version %d, want 2", next.Number)
		}
		if got, _ := r.liveBody(t, "pb-second"); got != "new text" {
			t.Errorf("live body %q", got)
		}
	})

	t.Run("saves title and description trimmed, and the body as written", func(t *testing.T) {
		r := newRig(t)
		page := do(t, r.officer.Create, &buzzv1.PageServiceCreateRequest{
			Slug: "pb-trim", Title: "\u00a0 Spaced title \ufeff", Description: "\n A page \t", Body: "  body \n",
		})
		if page.Title != "Spaced title" || page.Description != "A page" || page.Body != "  body \n" {
			t.Errorf("stored %q %q %q", page.Title, page.Description, page.Body)
		}
		if page.CreatedById == nil || *page.CreatedById != "officer" || page.Published {
			t.Errorf("created %v", page)
		}
	})

	t.Run("reports who saved each version", func(t *testing.T) {
		r := newRig(t)
		r.exec(t, `UPDATE buzz_user SET name = 'Ada Officer' WHERE id = 'officer'`)
		page := do(t, r.officer.Create, newPage("pb-author", "x"))
		got := do(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: page.Id}).Versions
		if len(got) != 1 || got[0].AuthorName == nil || *got[0].AuthorName != "Ada Officer" || *got[0].AuthorEmail != "officer@gatech.edu" {
			t.Fatalf("versions %v", got)
		}
		r.exec(t, `DELETE FROM buzz_user WHERE id = 'officer'`)
		got = do(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: page.Id}).Versions
		if got[0].AuthorName != nil || got[0].AuthorEmail != nil {
			t.Errorf("the author of a deleted member is %v %v, want unset", got[0].AuthorName, got[0].AuthorEmail)
		}
	})

	t.Run("answers a missing page with not found", func(t *testing.T) {
		r := newRig(t)
		rpctest.Refused(t, "byId", fail(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: "nope"}), connect.CodeNotFound, "Page not found.")
		rpctest.Refused(t, "saveDraft", fail(t, r.officer.SaveDraft, draft("nope", "ok", "")), connect.CodeNotFound, "Page not found.")
		rpctest.Refused(t, "restore", fail(t, r.officer.Restore, &buzzv1.PageServiceRestoreRequest{Id: "nope", Number: 1}), connect.CodeNotFound, "Page not found.")
		// versions does not look for the page, as the TypeScript did not.
		if got := do(t, r.officer.Versions, &buzzv1.PageServiceVersionsRequest{Id: "nope"}).Versions; len(got) != 0 {
			t.Errorf("versions of no page: %v", got)
		}
	})
}

func TestSaveDraftKeepsTextSavedByAnotherOfficer(t *testing.T) {
	r := newRig(t)
	page := do(t, r.officer.Create, newPage("two-officers", "first"))
	opened := do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id}).Draft.Revision
	if page.Revision == "" || page.Revision != opened {
		t.Errorf("create answered revision %q, want the draft's %q", page.Revision, opened)
	}
	save := func(body, from string) *buzzv1.PageServiceSaveDraftRequest {
		m := draft(page.Id, "two-officers", body)
		m.ExpectedRevision = from
		return m
	}
	body := func() string {
		return do(t, r.officer.ById, &buzzv1.PageServiceByIdRequest{Id: page.Id}).Draft.Body
	}

	theirs := do(t, r.officer.SaveDraft, save("theirs", opened)).Revision
	if err := fail(t, r.officer.SaveDraft, save("mine", opened)); code(err) != connect.CodeAborted {
		t.Errorf("a save from the older text: %v, want aborted", err)
	}
	if got := body(); got != "theirs" {
		t.Errorf("draft is %q, want theirs", got)
	}

	// The same save again, as after a lost answer.
	do(t, r.officer.SaveDraft, save("theirs", opened))
	// One officer saving again and again, with a publish between.
	next := do(t, r.officer.SaveDraft, save("more", theirs)).Revision
	do(t, r.officer.Publish, &buzzv1.PageServicePublishRequest{Id: page.Id})
	do(t, r.officer.SaveDraft, save("even more", next))
	if got := body(); got != "even more" {
		t.Errorf("draft is %q, want even more", got)
	}
}
