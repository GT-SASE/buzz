package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// meter counts what a pool asks of the database and what the database sends back:
// the queries by their sqlc name, how many ran at once, the bytes the server
// wrote to the pool's connections, and how long each list of text a query was
// given (the etags a caller holds) was.
type meter struct {
	mu       sync.Mutex
	queries  map[string]int
	lists    []int
	inflight int
	peak     int
	wire     atomic.Int64
}

type queryKey struct{}

func (m *meter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	// "-- name: BoardPhotoByUser :one": a query that is not one of ours has no name.
	f := strings.Fields(data.SQL)
	if len(f) < 3 || f[0] != "--" || f[1] != "name:" {
		return ctx
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries[f[2]]++
	for _, a := range data.Args {
		if list, ok := a.([]string); ok {
			m.lists = append(m.lists, len(list))
		}
	}
	m.inflight++
	m.peak = max(m.peak, m.inflight)
	return context.WithValue(ctx, queryKey{}, true)
}

func (m *meter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(queryKey{}) == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inflight--
}

func (m *meter) count(names ...string) (n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range names {
		n += m.queries[name]
	}
	return n
}

func (m *meter) total() (n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.queries {
		n += c
	}
	return n
}

// listsSince is the lengths of the text lists queries were given after the first
// n recorded.
func (m *meter) listsSince(n int) []int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.lists[n:])
}

func (m *meter) listCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.lists)
}

func (m *meter) peakInFlight() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peak
}

type countingConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// meteredPool is a pool on dbURL set up as db.Connect sets one up (five
// connections, the same exec mode), with m counting what goes through it.
func meteredPool(t *testing.T, dbURL string) (*pgxpool.Pool, *meter) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	m := &meter{queries: map[string]int{}}
	cfg.MaxConns = 5
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	cfg.ConnConfig.Tracer = m
	dial := cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return countingConn{conn, &m.wire}, nil
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, m
}

// randomBase64 is the base64 text of n random bytes: what both image tables hold in
// bytes, and about as hard to compress as a WebP.
func randomBase64(t *testing.T, n int) (text string, decoded int) {
	t.Helper()
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw), n
}

const (
	seatCount = 12
	photoSize = 100 << 10
)

// seatBoard seats seatCount members on a published board, each with a photo of
// photoSize bytes, and returns the photo address of each.
func seatBoard(t *testing.T, pool *pgxpool.Pool) (paths []string, photoText string) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	photoText, size := randomBase64(t, photoSize)
	exec(`INSERT INTO buzz_election (id, year, title, phase) VALUES ('e1', '2999-3000', 'board', 'published')`)
	for i := range seatCount {
		id := fmt.Sprintf("m%02d", i)
		rpctest.User(t, pool, id, "MEMBER")
		exec(`INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ($1, 'e1', $2, $3)`, "p"+id, "Seat "+id, i)
		exec(`INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ($1, $2, $3, 'me', 'approved')`, "c"+id, "p"+id, id)
		exec(`INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, "p"+id, "c"+id)
		exec(`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ($1, 'image/webp', $2, $3, $4)`,
			id, size, photoText, "etag-"+id)
		paths = append(paths, boardPhotoDir+id)
	}
	return paths, photoText
}

// getAll fetches every path at once and returns the statuses.
func getAll(t *testing.T, srv *httptest.Server, paths []string) []int {
	t.Helper()
	statuses := make([]int, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() {
			statuses[i] = fetch(t, srv, http.MethodGet, path, nil).status
		})
	}
	wg.Wait()
	return statuses
}

// The public board lists a dozen photos and the browser asks for all of them at
// once. Each is one read of its row; who holds a seat is read once and shared,
// not once per photo (four queries and two connections each before), so the five
// connections the members' portal shares are not taken by the page's pictures.
func TestBoardPhotosShareOneSeatRead(t *testing.T) {
	setup, dbURL := testdb.New(t)
	paths, _ := seatBoard(t, setup)
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	// The board is kept for an hour, so that the second wave is inside the memo
	// however long the first takes.
	mountImagesWithTTL(engine, pool, time.Hour)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	seatReads := []string{"LatestPublishedElection", "BoardPositions", "BoardCandidates"}
	start := time.Now()
	for i, status := range getAll(t, srv, paths) {
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", paths[i], status)
		}
	}
	first := time.Since(start)
	t.Logf("first %d photos: %d queries (%d photo, %d seat), peak %d at once, %v",
		seatCount, m.total(), m.count("BoardPhotoByUser"), m.count(seatReads...), m.peakInFlight(), first)
	if got := m.count("BoardPhotoByUser"); got != seatCount {
		t.Errorf("photo reads = %d, want %d (one each)", got, seatCount)
	}
	for _, name := range seatReads {
		if got := m.count(name); got != 1 {
			t.Errorf("%s ran %d times for %d photos, want 1", name, got, seatCount)
		}
	}

	// A second page view within the memo's time reads the photos and nothing else.
	before := m.total()
	start = time.Now()
	getAll(t, srv, paths)
	t.Logf("next %d photos: %d queries, %v", seatCount, m.total()-before, time.Since(start))
	if got := m.total() - before; got != seatCount {
		t.Errorf("the second wave ran %d queries, want %d (the photo rows alone)", got, seatCount)
	}
}

// A caller that holds the image gets a 304, and a HEAD gets the headers, and
// neither makes the database send the base64 body: Postgres keeps it out of line,
// and reading it costs a fetch of every chunk even when the answer discards it.
func TestRevalidationAndHeadDoNotReadTheBody(t *testing.T) {
	setup, dbURL := testdb.New(t)
	paths, photoText := seatBoard(t, setup)
	pageText, pageSize := randomBase64(t, photoSize)
	if _, err := setup.Exec(t.Context(),
		`INSERT INTO buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag) VALUES ('pg1', 'image/webp', $1, 10, 10, $2, 'page-etag')`,
		pageSize, pageText); err != nil {
		t.Fatal(err)
	}
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImagesWithTTL(engine, pool, time.Hour) // no seat read inside a measure
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	const small = 8 << 10 // everything but the body is a few hundred bytes
	for _, tc := range []struct{ name, path, etag, body string }{
		{"board photo", paths[0], `"etag-m00"`, photoText},
		{"page image", pageImageDir + "pg1", `"page-etag"`, pageText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// What a request costs the database, in bytes it wrote. The first request
			// warms the connections and, for a photo, the seat read.
			wire := func(method string, inm string) (reply, int64) {
				t.Helper()
				var h *string
				if inm != "" {
					h = &inm
				}
				before := m.wire.Load()
				res := fetch(t, srv, method, tc.path, h)
				return res, m.wire.Load() - before
			}
			if res, _ := wire(http.MethodGet, ""); res.status != http.StatusOK {
				t.Fatalf("GET = %d, want 200", res.status)
			}

			res, n := wire(http.MethodGet, "")
			if res.status != http.StatusOK || n < int64(len(tc.body)) {
				t.Errorf("GET = %d after %d database bytes, want 200 after at least %d", res.status, n, len(tc.body))
			}
			res, n = wire(http.MethodGet, `"another"`)
			if res.status != http.StatusOK || n < int64(len(tc.body)) {
				t.Errorf("GET with another etag = %d after %d database bytes, want 200 after at least %d", res.status, n, len(tc.body))
			}

			res, n = wire(http.MethodGet, tc.etag)
			t.Logf("GET with the etag: %d, %d database bytes", res.status, n)
			if res.status != http.StatusNotModified || len(res.body) != 0 || n > small {
				t.Errorf("GET with the etag = %d (%d body bytes) after %d database bytes, want an empty 304 after at most %d", res.status, len(res.body), n, small)
			}
			res, n = wire(http.MethodHead, tc.etag)
			if res.status != http.StatusNotModified || n > small {
				t.Errorf("HEAD with the etag = %d after %d database bytes, want 304 after at most %d", res.status, n, small)
			}

			res, n = wire(http.MethodHead, "")
			t.Logf("HEAD: %d, %d database bytes", res.status, n)
			if res.status != http.StatusOK || len(res.body) != 0 || res.header.Get("Content-Length") != strconv.Itoa(photoSize) || n > small {
				t.Errorf("HEAD = %d (Content-Length %q, %d body bytes) after %d database bytes, want 200 with Content-Length %d after at most %d",
					res.status, res.header.Get("Content-Length"), len(res.body), n, photoSize, small)
			}
		})
	}
}

// The If-None-Match list is the caller's and reaches the database as one
// parameter, so a header of ten thousand entries asks the database about at most
// heldMax of them, and an entry that is not text is dropped alone: it must not
// turn a 200 into the 404 of a failed lookup (Postgres refuses invalid UTF-8).
func TestIfNoneMatchReachesTheDatabaseBounded(t *testing.T) {
	setup, dbURL := testdb.New(t)
	paths, _ := seatBoard(t, setup)
	pageEtag := strings.Repeat("c0de", 8) // 32 hex digits, as both writers make it
	const pageSize = 1 << 10
	pageText, _ := randomBase64(t, pageSize)
	if _, err := setup.Exec(t.Context(),
		`INSERT INTO buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag) VALUES ('pg1', 'image/webp', $1, 10, 10, $2, $3)`,
		pageSize, pageText, pageEtag); err != nil {
		t.Fatal(err)
	}
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImagesWithTTL(engine, pool, time.Hour)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	const entries = 10_000
	// filler is n entries shaped like etags that no image holds.
	filler := func(n int) []string {
		list := make([]string, n)
		for i := range list {
			list[i] = fmt.Sprintf(`"%032x"`, i+1)
		}
		return list
	}
	for _, tc := range []struct {
		name, path, etag string
		size             int
	}{
		{"board photo", paths[0], `"etag-m00"`, photoSize},
		{"page image", pageImageDir + "pg1", `"` + pageEtag + `"`, pageSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if res := fetch(t, srv, http.MethodGet, tc.path, nil); res.status != http.StatusOK { // warms the seat read
				t.Fatalf("GET = %d, want 200", res.status)
			}
			// ask sends one If-None-Match and returns the answer with the lengths of the
			// lists the database was given.
			ask := func(header string) (reply, []int) {
				t.Helper()
				before := m.listCount()
				res := fetch(t, srv, http.MethodGet, tc.path, &header)
				return res, m.listsSince(before)
			}
			many := func(before, after int) string { // the etag among entries entries
				list := slices.Concat(filler(before), []string{tc.etag}, filler(after))
				if len(list) != entries {
					t.Fatalf("built %d entries, want %d", len(list), entries)
				}
				return strings.Join(list, ", ")
			}
			invalid := strings.Repeat("\"\xff\xfe\", ", 1000)

			for _, c := range []struct {
				name   string
				header string
				status int
				lists  []int
			}{
				{"the etag first of 10000", many(0, entries-1), http.StatusNotModified, []int{heldMax}},
				{"the etag last of those kept", many(heldMax-1, entries-heldMax), http.StatusNotModified, []int{heldMax}},
				{"the etag past those kept", many(heldMax, entries-heldMax-1), http.StatusOK, []int{heldMax}},
				{"the etag last of 10000", many(entries-1, 0), http.StatusOK, []int{heldMax}},
				{"invalid entries do not use up the kept ones", invalid + tc.etag, http.StatusNotModified, []int{1}},
				{"only an invalid UTF-8 entry", "\"\xff\xfe\"", http.StatusOK, []int{0}},
				{"an invalid UTF-8 entry and the etag", "\"\xff\xfe\", " + tc.etag, http.StatusNotModified, []int{1}},
			} {
				res, lists := ask(c.header)
				if res.status != c.status || !slices.Equal(lists, c.lists) {
					t.Errorf("%s: %d after lists of %v, want %d after %v", c.name, res.status, lists, c.status, c.lists)
				}
				switch {
				case c.status == http.StatusOK && len(res.body) != tc.size:
					t.Errorf("%s: %d body bytes, want %d", c.name, len(res.body), tc.size)
				case c.status == http.StatusNotModified && len(res.body) != 0:
					t.Errorf("%s: a 304 with %d body bytes", c.name, len(res.body))
				}
			}
		})
	}
}
