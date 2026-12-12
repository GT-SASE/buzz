// ports: tests/web/image-routes-golden.test.ts, and the two routes' cases of
// tests/web/public-loaders.integration.test.ts (serves a stored page image by id
// and answers a revalidation with a 304; serves a board photo only for someone
// who holds a seat)
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// goldenImages is testdata/image-routes.golden.json: what the Next routes
// board/photo/[id] and page-image/[id] answered for each case, frozen from them
// by tests/web/image-routes-golden.test.ts before they were deleted.
type goldenImages struct {
	ID    string
	Cases []struct {
		Name        string
		Route       string // "page-image" or "board-photo"
		DB          string // "ok", or "error": every query fails
		Row         *struct{ Bytes, Etag, ContentType string }
		Seat        string // "held", "not-held", "no-election", or "error"
		IfNoneMatch *string
		Answer      struct {
			Status  int
			Headers map[string]string
			Body    string // base64
		}
	}
}

func loadGolden(t *testing.T) goldenImages {
	t.Helper()
	raw, err := os.ReadFile("testdata/image-routes.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g goldenImages
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatal("the golden has no cases")
	}
	return g
}

// imagePath is the public address of a case's route.
func imagePath(route, id string) string {
	if route == "board-photo" {
		return "/board/photo/" + id
	}
	return "/page-image/" + id
}

// seedImages makes a database for one case: the member id, the board its seat
// says, the stored row, and then the failure the case names.
func seedImages(t *testing.T, id string, row *struct{ Bytes, Etag, ContentType string }, route, seat, db string) *pgxpool.Pool {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The CHECK on contentType allows image/webp only, until a migration widens it;
	// the routes serve whatever type is stored.
	exec(`ALTER TABLE buzz_page_image DROP CONSTRAINT buzz_page_image_type_check`)
	exec(`ALTER TABLE buzz_board_photo DROP CONSTRAINT buzz_board_photo_type_check`)

	rpctest.User(t, pool, id, "MEMBER")
	rpctest.User(t, pool, "someone-else", "MEMBER")
	if seat != "no-election" {
		holder := id
		if seat == "not-held" {
			holder = "someone-else"
		}
		exec(`INSERT INTO buzz_election (id, year, title, phase) VALUES ('e1', '2999-3000', 'board', 'published')`)
		exec(`INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ('chair', 'e1', 'Chair', 0)`)
		exec(`INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ('c1', 'chair', $1, 'me', 'approved')`, holder)
		exec(`INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ('chair', 'c1')`)
	}
	if row != nil {
		data, err := base64.StdEncoding.DecodeString(row.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if route == "board-photo" {
			exec(`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ($1, $2, $3, $4, $5)`,
				id, row.ContentType, len(data), row.Bytes, row.Etag)
		} else {
			exec(`INSERT INTO buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag) VALUES ($1, $2, $3, 10, 10, $4, $5)`,
				id, row.ContentType, len(data), row.Bytes, row.Etag)
		}
	}
	if seat == "error" {
		exec(`DROP TABLE buzz_election CASCADE`)
	}
	if db == "error" {
		pool.Close()
	}
	return pool
}

// fetch is what a client sees on the wire: Go's server drops some headers of a 304
// (Content-Type, Content-Length) that the engine alone would still carry.
func fetch(t *testing.T, srv *httptest.Server, method, path string, ifNoneMatch *string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if ifNoneMatch != nil {
		req.Header.Set("If-None-Match", *ifNoneMatch)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{res.StatusCode, res.Header, body}
}

// reply is a response read to its end.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// mountImagesOn mounts the routes over pool as main does, with the public service
// that knows who holds a seat.
func mountImagesOn(engine *gin.Engine, pool *pgxpool.Pool) {
	mountImagesWithTTL(engine, pool, publicTTL)
}

// mountImagesWithTTL is mountImagesOn with the service keeping the board for ttl.
// A test that counts the seat reads passes a ttl no run reaches, so that it does
// not depend on how long the machine takes.
func mountImagesWithTTL(engine *gin.Engine, pool *pgxpool.Pool, ttl time.Duration) {
	mountImages(engine, pool, public.New(pool, ttl))
}

// headersOf is a response's headers as the golden has them (lower-case names),
// without the two the transport sets: Date, and Content-Length, which the golden
// cannot hold because a Response in Node has none until it is sent.
func headersOf(res reply) map[string]string {
	got := map[string]string{}
	for name, values := range res.header {
		got[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	delete(got, "date")
	delete(got, "content-length")
	return got
}

// The routes answer every case of the golden as the Next routes did: the same
// status, the same headers and the same bytes, from a real database.
func TestImageRoutesAnswerAsTheNextRoutesDid(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			pool := seedImages(t, g.ID, c.Row, c.Route, c.Seat, c.DB)
			engine := newEngine(build{}, nil)
			mountImagesOn(engine, pool)
			srv := httptest.NewServer(engine)
			t.Cleanup(srv.Close)
			path := imagePath(c.Route, g.ID)

			want := maps.Clone(c.Answer.Headers)
			if c.Answer.Status == http.StatusNotModified {
				// net/http never sends Content-Type with a 304 (RFC 9110 lets a server
				// leave it out), so this one header differs from the Next route's.
				delete(want, "content-type")
			}
			wantBody, err := base64.StdEncoding.DecodeString(c.Answer.Body)
			if err != nil {
				t.Fatal(err)
			}

			res := fetch(t, srv, http.MethodGet, path, c.IfNoneMatch)
			if res.status != c.Answer.Status {
				t.Errorf("GET status = %d, want %d", res.status, c.Answer.Status)
			}
			if got := headersOf(res); !maps.Equal(got, want) {
				t.Errorf("GET headers = %v\nwant %v", got, want)
			}
			if string(res.body) != string(wantBody) {
				t.Errorf("GET body = %q, want %q", res.body, wantBody)
			}
			if c.Answer.Status == http.StatusOK && res.header.Get("Content-Length") != strconv.Itoa(len(wantBody)) {
				t.Errorf("GET Content-Length = %q, want %d", res.header.Get("Content-Length"), len(wantBody))
			}

			// HEAD is GET without the body, as Next answers it from the GET handler.
			head := fetch(t, srv, http.MethodHead, path, c.IfNoneMatch)
			if head.status != c.Answer.Status || !maps.Equal(headersOf(head), want) || len(head.body) != 0 {
				t.Errorf("HEAD = %d %v %q, want %d %v and no body", head.status, headersOf(head), head.body, c.Answer.Status, want)
			}
			if c.Answer.Status == http.StatusOK && head.header.Get("Content-Length") != strconv.Itoa(len(wantBody)) {
				t.Errorf("HEAD Content-Length = %q, want %d", head.header.Get("Content-Length"), len(wantBody))
			}
		})
	}
}

// A board photo's lookup and its seat check are judged together, as the Next route
// did with Promise.all, so no caller can tell which one failed: a missing photo, an
// owner without a seat and no published election all answer the same 404, and a
// board that cannot be read answers the same no-store 404 whether a photo is stored
// or not.
func TestBoardPhotoAnswersAreAlikeWhateverFailed(t *testing.T) {
	const id = "img-1"
	photo := &struct{ Bytes, Etag, ContentType string }{"AAEC", "e1", "image/webp"}
	answer := func(row *struct{ Bytes, Etag, ContentType string }, seat string) reply {
		pool := seedImages(t, id, row, "board-photo", seat, "ok")
		engine := newEngine(build{}, nil)
		mountImagesOn(engine, pool)
		srv := httptest.NewServer(engine)
		t.Cleanup(srv.Close)
		return fetch(t, srv, http.MethodGet, imagePath("board-photo", id), nil)
	}

	var misses []reply
	for name, tc := range map[string]struct {
		row  *struct{ Bytes, Etag, ContentType string }
		seat string
	}{
		"no photo, seated":              {nil, "held"},
		"no photo, not seated":          {nil, "not-held"},
		"no photo, no election":         {nil, "no-election"},
		"a photo, not seated":           {photo, "not-held"},
		"a photo, no election":          {photo, "no-election"},
		"no photo, board unreadable":    {nil, "error"},
		"a photo, board unreadable":     {photo, "error"},
		"a photo, seated (the 200 one)": {photo, "held"},
	} {
		got := answer(tc.row, tc.seat)
		switch name {
		case "a photo, seated (the 200 one)":
			if got.status != http.StatusOK {
				t.Errorf("%s: %d, want 200", name, got.status)
			}
		case "no photo, board unreadable", "a photo, board unreadable":
			if got.status != http.StatusNotFound || got.header.Get("Cache-Control") != noStore || len(got.body) != 0 {
				t.Errorf("%s: %d %v, want an empty 404 with no-store", name, got.status, got.header)
			}
		default:
			misses = append(misses, got)
			if got.status != http.StatusNotFound || got.header.Get("Cache-Control") != missingCache || len(got.body) != 0 {
				t.Errorf("%s: %d %v, want an empty 404 kept for a minute", name, got.status, got.header)
			}
		}
	}
	for _, m := range misses[1:] {
		if m.status != misses[0].status || !maps.Equal(headersOf(m), headersOf(misses[0])) {
			t.Errorf("a miss answered %d %v, another %d %v", m.status, headersOf(m), misses[0].status, headersOf(misses[0]))
		}
	}
}

// An id arrives percent-decoded, as Next gave it to the route, and an address that
// cannot name an image is a 404 the answer to which is cached like any other miss.
func TestImageRoutesReadTheIDAsSent(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	for _, id := range []string{"a b", "ü/€"} {
		if _, err := pool.Exec(t.Context(),
			`INSERT INTO buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag) VALUES ($1, 'image/webp', 3, 10, 10, 'AAEC', 'abc')`, id); err != nil {
			t.Fatal(err)
		}
	}
	engine := newEngine(build{}, nil)
	mountImagesOn(engine, pool)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	for path, want := range map[string]int{
		"/page-image/a%20b":                           http.StatusOK,
		"/page-image/%C3%BC%2F%E2%82%AC":              http.StatusNotFound, // an encoded slash is not a separator
		"/page-image/a+b":                             http.StatusNotFound, // + is a plus, not a space
		"/page-image/A%20b":                           http.StatusNotFound, // ids are case sensitive
		"/page-image/%00":                             http.StatusNotFound,
		"/page-image/%ff":                             http.StatusNotFound,
		"/page-image/" + strings.Repeat("a", idMax+1): http.StatusNotFound,
		"/page-image/" + strings.Repeat("a", idMax):   http.StatusNotFound,
		"/page-image/%27%20or%201=1--":                http.StatusNotFound,
		"/board/photo/%00":                            http.StatusNotFound,
		"/board/photo/x/y":                            http.StatusNotFound,
		"/page-image/":                                http.StatusNotFound,
		"/page-image":                                 http.StatusNotFound,
		"/page-image/%2e%2e":                          http.StatusNotFound,
		"/page-image/..":                              http.StatusNotFound,
		"/page-image/%2e%2e%2fabc":                    http.StatusNotFound,
		"/page-image/a%2Fb":                           http.StatusNotFound,
	} {
		if res := fetch(t, srv, http.MethodGet, path, nil); res.status != want {
			t.Errorf("GET %s = %d, want %d", path, res.status, want)
		}
	}

	// A miss of the handler says how long it may be kept; one the engine refuses
	// (a path that needs cleaning) never reached it.
	for path, want := range map[string]string{
		"/page-image/%00":    missingCache,
		"/page-image/%ff":    missingCache,
		"/page-image/nope":   missingCache,
		"/page-image/%2e%2e": "",
		"/page-image/a%2Fb":  "",
	} {
		if got := fetch(t, srv, http.MethodGet, path, nil).header.Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control %q, want %q", path, got, want)
		}
	}
}

// Anything but GET and HEAD is refused, and tells the caller which are allowed.
func TestImageRoutesAnswerGetAndHeadOnly(t *testing.T) {
	engine := newEngine(build{}, nil)
	mountImages(engine, nil, nil)
	for _, path := range []string{"/board/photo/x", "/page-image/x"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody))
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s = %d (Allow %q), want 405 (Allow GET, HEAD)", method, path, rec.Code, rec.Header().Get("Allow"))
			}
		}
	}
}

// With no database a lookup fails, and a failure is a 404 nothing keeps.
func TestImageRoutesWithoutADatabase(t *testing.T) {
	engine := newEngine(build{}, nil)
	mountImages(engine, nil, nil)
	for _, path := range []string{"/board/photo/x", "/page-image/x"} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != noStore || rec.Body.Len() != 0 {
			t.Errorf("GET %s = %d (Cache-Control %q, %d bytes), want an empty 404 with no-store", path, rec.Code, rec.Header().Get("Cache-Control"), rec.Body.Len())
		}
	}
}

// What the routes tell a cache is pinned in words, besides the golden.
func TestImageCacheLifetimes(t *testing.T) {
	if storedCache != "public, max-age=31536000, immutable" {
		t.Errorf("storedCache = %q", storedCache)
	}
	if missingCache != "public, max-age=60" {
		t.Errorf("missingCache = %q", missingCache)
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"":                                 false,
		"x":                                true,
		"a b":                              true,
		"ü€😀":                              true,
		strings.Repeat("a", idMax):         true,
		strings.Repeat("a", idMax+1):       false,
		strings.Repeat("😀", idMax):         true,
		strings.Repeat("😀", idMax+1):       false,
		"a\x00b":                           false,
		"\xff":                             false,
		"ok\xc3":                           false,
		"3f2b1c1e-0b5e-4a8e-9f7a-2d4b6c8e": true,
	} {
		if got := validID(id); got != want {
			t.Errorf("validID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestHeldEtags(t *testing.T) {
	const etag = `"e1"`
	for name, tc := range map[string]struct {
		values []string
		want   bool
	}{
		"none":              {nil, false},
		"the etag":          {[]string{`"e1"`}, true},
		"padded":            {[]string{`  "e1" `}, true},
		"in a list":         {[]string{`"a", "e1", "b"`}, true},
		"on a second line":  {[]string{`"a"`, `"e1"`}, true},
		"another":           {[]string{`"e2"`}, false},
		"weak":              {[]string{`W/"e1"`}, false},
		"star":              {[]string{`*`}, false},
		"without the quote": {[]string{`e1`}, false},
		"a prefix":          {[]string{`"e1`}, false},
	} {
		held := heldEtags(tc.values)
		if got := slices.Contains(held, etag); got != tc.want {
			t.Errorf("%s: heldEtags(%q) = %q, holds %s: %v, want %v", name, tc.values, held, etag, got, tc.want)
		}
	}
}

// Only an entry that can be the etag of a stored image is kept, and only the
// first heldMax of those: the list becomes a database parameter.
func TestHeldEtagsKeepOnlyWhatCanBeAnEtag(t *testing.T) {
	hex32 := strings.Repeat("ab12", 8)
	for name, tc := range map[string]struct {
		values []string
		want   []string
	}{
		"the etag the writers make": {[]string{`"` + hex32 + `"`}, []string{`"` + hex32 + `"`}},
		"invalid UTF-8":             {[]string{"\"\xff\xfe\", \"e1\""}, []string{`"e1"`}},
		"a NUL":                     {[]string{"\"a\x00b\", \"e1\""}, []string{`"e1"`}},
		"a space or a control":      {[]string{"\"a b\", \"a\tb\", \"e1\""}, []string{`"e1"`}},
		"a character beyond ASCII":  {[]string{`"é", "e1"`}, []string{`"e1"`}},
		"longer than the column":    {[]string{`"` + hex32 + `0", "e1"`}, []string{`"e1"`}},
		"empty":                     {[]string{`"", "e1"`}, []string{`"e1"`}},
		"a lone quote":              {[]string{`", "e1"`}, []string{`"e1"`}},
		"weak and star":             {[]string{`W/"e1", *, "e2"`}, []string{`"e2"`}},
		"none":                      {nil, []string{}},
	} {
		if got := heldEtags(tc.values); !slices.Equal(got, tc.want) || got == nil {
			t.Errorf("%s: heldEtags(%q) = %q, want %q", name, tc.values, got, tc.want)
		}
	}

	// A header of any length keeps the first heldMax, across its lines.
	var lines []string
	for line := range 5 {
		var entries []string
		for i := range 2000 {
			entries = append(entries, fmt.Sprintf(`"%032x"`, line*2000+i))
		}
		lines = append(lines, strings.Join(entries, ", "))
	}
	got := heldEtags(lines)
	if len(got) != heldMax || got[0] != fmt.Sprintf(`"%032x"`, 0) || got[heldMax-1] != fmt.Sprintf(`"%032x"`, heldMax-1) {
		t.Errorf("heldEtags of 10000 entries = %q, want the first %d", got, heldMax)
	}
}
