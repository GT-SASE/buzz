package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// publishBoard publishes an election of the given school year with one seat, held
// by member, who gets an account and a photo if they have none yet. The latest
// year is the board.
func publishBoard(t *testing.T, pool *pgxpool.Pool, year, member string) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var known bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM buzz_user WHERE id = $1)`, member).Scan(&known); err != nil {
		t.Fatal(err)
	}
	if !known {
		rpctest.User(t, pool, member, "MEMBER")
		exec(`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ($1, 'image/webp', 3, 'AAEC', $2)`, member, "etag-"+member)
	}
	exec(`INSERT INTO buzz_election (id, year, title, phase) VALUES ($1, $2, 'board', 'published')`, "e-"+year, year)
	exec(`INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ($1, $2, 'Chair', 0)`, "p-"+year, "e-"+year)
	exec(`INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ($1, $2, $3, 'me', 'approved')`, "c-"+year, "p-"+year, member)
	exec(`INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, "p-"+year, "c-"+year)
}

// The seats are read once for every photo of a page and kept for a few seconds, so
// a photo whose owner took a seat after that read is one the kept answer does not
// know yet. The page of the new board asks for it at once, and a 404 is what any
// cache keeps for a minute: it is served, and only the owner who holds no seat now,
// by a read made for the request, is told no.
func TestAPhotoOfANewSeatIsServedWhileTheKeptSeatsAreOld(t *testing.T) {
	setup, dbURL := testdb.New(t)
	publishBoard(t, setup, "2999-3000", "old-chair")
	rpctest.User(t, setup, "stranger", "MEMBER")
	if _, err := setup.Exec(t.Context(),
		`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('stranger', 'image/webp', 3, 'AAEC', 'etag-stranger')`); err != nil {
		t.Fatal(err)
	}
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImagesWithTTL(engine, pool, time.Hour) // the memo does not expire inside the test
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	get := func(member string) reply {
		t.Helper()
		return fetch(t, srv, http.MethodGet, boardPhotoDir+member, nil)
	}

	if res := get("old-chair"); res.status != http.StatusOK {
		t.Fatalf("GET of the chair = %d, want 200", res.status)
	}
	seatReads := []string{"LatestPublishedElection", "BoardPositions", "BoardCandidates"}
	if got := m.count(seatReads...); got != 3 {
		t.Fatalf("the first photo ran %d seat queries, want 3 (the one read of the board)", got)
	}

	// An election is published, and the memo still lists the old board.
	publishBoard(t, setup, "3000-3001", "new-chair")
	before := m.count(seatReads...)
	res := get("new-chair")
	if res.status != http.StatusOK || res.header.Get("Cache-Control") != storedCache {
		t.Errorf("GET of the new chair = %d (Cache-Control %q), want 200 kept as a stored photo is", res.status, res.header.Get("Cache-Control"))
	}
	if got := m.count(seatReads...) - before; got != 3 {
		t.Errorf("the photo of the new seat ran %d seat queries, want 3 (one read made for the request)", got)
	}

	// Someone who holds no seat on either board is still told no, and the answer
	// may be kept for a minute as any other.
	res = get("stranger")
	if res.status != http.StatusNotFound || res.header.Get("Cache-Control") != missingCache {
		t.Errorf("GET of a member with no seat = %d (Cache-Control %q), want 404 kept for a minute", res.status, res.header.Get("Cache-Control"))
	}

	// An id with no stored photo is a 404 whatever the seats, and costs no seat
	// read: nothing a caller sends can make it ask for one.
	before = m.count(seatReads...)
	for _, id := range []string{"nobody", "no-one", "nothing-here"} {
		if res := get(id); res.status != http.StatusNotFound || res.header.Get("Cache-Control") != missingCache {
			t.Errorf("GET of %s = %d (Cache-Control %q), want 404 kept for a minute", id, res.status, res.header.Get("Cache-Control"))
		}
	}
	if got := m.count(seatReads...) - before; got != 0 {
		t.Errorf("three ids with no photo ran %d seat queries, want none", got)
	}
}

// failingSeats is a public service whose shared read of the board fails, as it does
// when it waits past its own deadline for the one slot the public reads share, or
// when its query does. Whoever holds a seat is still on the database.
type failingSeats struct{ *public.Service }

func (failingSeats) Seated(context.Context, string) (bool, error) {
	return false, errors.New("Too many requests. Try again shortly.")
}

// The shared read runs under limits of its own (two seconds for its slot, then five
// for its query), where the request has ten. When it fails, the photo of a member
// who holds a seat is still served, from a read made for the request, and the
// others get the answers they got: the 404 of a lookup that failed when the board
// cannot be read at all, and the 404 of a member with no seat otherwise.
func TestAPhotoIsServedWhenTheSharedSeatReadFails(t *testing.T) {
	setup, dbURL := testdb.New(t)
	publishBoard(t, setup, "2999-3000", "chair")
	rpctest.User(t, setup, "stranger", "MEMBER")
	if _, err := setup.Exec(t.Context(),
		`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('stranger', 'image/webp', 3, 'AAEC', 'etag-stranger')`); err != nil {
		t.Fatal(err)
	}
	pool, _ := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImages(engine, pool, failingSeats{public.New(pool, time.Hour)})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	get := func(member string) reply {
		t.Helper()
		return fetch(t, srv, http.MethodGet, boardPhotoDir+member, nil)
	}

	if res := get("chair"); res.status != http.StatusOK || res.header.Get("Cache-Control") != storedCache {
		t.Errorf("GET of the chair = %d (Cache-Control %q), want 200", res.status, res.header.Get("Cache-Control"))
	}
	if res := get("stranger"); res.status != http.StatusNotFound || res.header.Get("Cache-Control") != missingCache {
		t.Errorf("GET of a member with no seat = %d (Cache-Control %q), want 404 kept for a minute", res.status, res.header.Get("Cache-Control"))
	}
	for _, id := range []string{"chair", "nobody"} {
		if _, err := setup.Exec(t.Context(), `DROP TABLE IF EXISTS buzz_election CASCADE`); err != nil {
			t.Fatal(err)
		}
		if res := get(id); res.status != http.StatusNotFound || res.header.Get("Cache-Control") != noStore {
			t.Errorf("GET of %s with the board unreadable = %d (Cache-Control %q), want 404 that nothing keeps", id, res.status, res.header.Get("Cache-Control"))
		}
	}
}

// A visitor who leaves while the shared read of the seats runs is not waited for:
// the handler ends when the request's context does, where it used to hold the
// request, and the connection under it, until that read ended (seven seconds at
// most). Nothing failed, so nothing is logged as a failed lookup.
func TestAPhotoRequestThatIsGivenUpDoesNotWaitForTheSharedSeatRead(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	setup, dbURL := testdb.New(t)
	publishBoard(t, setup, "2999-3000", "chair")
	lock, err := setup.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_election IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	pool, _ := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	ended := make(chan struct{}, 1)
	engine.Use(func(c *gin.Context) {
		c.Next()
		ended <- struct{}{}
	})
	mountImages(engine, pool, public.New(pool, time.Hour))
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+boardPhotoDir+"chair", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if res, err := srv.Client().Do(req); err == nil {
			_ = res.Body.Close()
		}
	}()
	var waiting bool
	for end := time.Now().Add(5 * time.Second); !waiting && time.Now().Before(end); time.Sleep(time.Millisecond) {
		err := setup.QueryRow(t.Context(),
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !waiting {
		t.Fatal("the shared read of the seats never waited for the lock")
	}

	cancel() // the visitor leaves
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the handler still waits for the shared read of the seats, two seconds after its visitor left")
	}
	if strings.Contains(logs.String(), "image lookup failed") {
		t.Errorf("a visitor who left was logged as a failed lookup: %s", logs.String())
	}
}

// deadlineSeats is a public service whose shared read of the board ends on the
// caller's deadline, as the read of a call with less time than it needs does.
type deadlineSeats struct{ *public.Service }

func (deadlineSeats) Seated(context.Context, string) (bool, error) {
	return false, context.DeadlineExceeded
}

// A shared read that gave up on a deadline is a failed read like any other: the
// photo of a member who holds a seat is served from a read made for the request,
// which has the request's own time.
func TestAPhotoIsServedWhenTheSharedSeatReadEndsOnADeadline(t *testing.T) {
	setup, dbURL := testdb.New(t)
	publishBoard(t, setup, "2999-3000", "chair")
	pool, _ := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImages(engine, pool, deadlineSeats{public.New(pool, time.Hour)})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	if res := fetch(t, srv, http.MethodGet, boardPhotoDir+"chair", nil); res.status != http.StatusOK || res.header.Get("Cache-Control") != storedCache {
		t.Errorf("GET of the chair = %d (Cache-Control %q), want 200", res.status, res.header.Get("Cache-Control"))
	}
}
