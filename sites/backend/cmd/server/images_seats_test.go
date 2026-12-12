package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

// The shared read runs under a deadline of its own (five seconds, waiting for its
// slot included), where the request has ten. When it fails, the photo of a member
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
