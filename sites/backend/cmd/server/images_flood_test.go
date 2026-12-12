package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The two image routes are anonymous, so a caller who asks for what only costs the
// database, and is never served, must not be able to take the connections /rpc
// shares. A board photo holds two at most: its row lookup, and the shared read of
// the board that runs before it on the fixed slot. A page image holds one.
const boardPhotoBudget = 2

// floodSize is how many requests a flood makes at once.
const floodSize = 40

// seatQueries are the three queries of one read of the board.
var seatQueries = []string{"LatestPublishedElection", "BoardPositions", "BoardCandidates"}

// floodAll fetches every path at once and returns what came back, in order.
func floodAll(t *testing.T, srv *httptest.Server, paths []string) []reply {
	t.Helper()
	replies := make([]reply, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() { replies[i] = fetch(t, srv, http.MethodGet, path, nil) })
	}
	wg.Wait()
	return replies
}

// floodPaths is floodSize addresses of one route that differ by a query string,
// which the handler ignores and a CDN does not: each one is a miss there.
func floodPaths(route string) []string {
	paths := make([]string, floodSize)
	for i := range paths {
		paths[i] = fmt.Sprintf("%s?n=%d", route, i)
	}
	return paths
}

// floodHeld sends n requests at once, each one get(i) answers, while lock holds up
// every read of the table it locks (a locked table stands for a slow database). It
// rolls lock back when the first request has been refused, which is when the
// lookups are taken and the line for them full, and not after a time chosen for a
// quick machine; and after ten seconds if none is, which is a failure for the
// caller to report. It returns the replies in order.
func floodHeld(t *testing.T, lock pgx.Tx, n int, get func(i int) reply) []reply {
	t.Helper()
	replies := make([]reply, n)
	var refused atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			replies[i] = get(i)
			if replies[i].status == http.StatusServiceUnavailable {
				refused.Add(1)
			}
		})
	}
	for end := time.Now().Add(10 * time.Second); refused.Load() == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	return replies
}

// tally counts the statuses of replies.
func tally(replies []reply) map[int]int {
	counts := map[int]int{}
	for _, r := range replies {
		counts[r.status]++
	}
	return counts
}

// withFormerOfficer publishes a board whose chair is "chair", after one whose
// chair was "former": the photo of "former" is stored and public (the board page
// listed it) and is no longer a seat. The photo is the biggest the upload accepts,
// 200 KiB, as base64 text.
func withFormerOfficer(t *testing.T, setup *pgxpool.Pool) (photoText string) {
	t.Helper()
	publishBoard(t, setup, "2000-2001", "former")
	publishBoard(t, setup, "2999-3000", "chair")
	text, size := randomBase64(t, 200<<10)
	if _, err := setup.Exec(t.Context(), `UPDATE buzz_board_photo SET bytes = $1, "byteSize" = $2 WHERE "userId" = 'former'`, text, size); err != nil {
		t.Fatal(err)
	}
	return text
}

// A former officer's photo id is public, and the handler ignores the query
// string, so a caller who varies it gets past every cache on every request. Each
// request used to read the stored photo (the base64 body, about 273 KB) and then,
// because the owner holds no seat, the whole board again, to end in a 404: four
// queries and a body on every one, over every connection of the pool. Now the
// body is not read for a photo that is not served, and the board is read once for
// the id, not once for each request.
func TestAFloodOfAFormerOfficersPhotoReadsNoBodyAndOneBoard(t *testing.T) {
	setup, dbURL := testdb.New(t)
	photoText := withFormerOfficer(t, setup)
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImagesWithTTL(engine, pool, time.Hour) // no seat answer expires inside the test
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	// The current chair is served: this reads the shared board once and warms the
	// connections, so the flood is measured on its own.
	if res := fetch(t, srv, http.MethodGet, boardPhotoDir+"chair", nil); res.status != http.StatusOK {
		t.Fatalf("GET of the chair = %d, want 200", res.status)
	}
	seatsBefore, wireBefore := m.count(seatQueries...), m.wire.Load()

	replies := floodAll(t, srv, floodPaths(boardPhotoDir+"former"))

	seatRuns, wire := m.count(seatQueries...)-seatsBefore, m.wire.Load()-wireBefore
	t.Logf("%d requests for a former officer's photo: statuses %v, %d seat queries, %d bytes from the database, peak %d queries at once",
		floodSize, tally(replies), seatRuns, wire, m.peakInFlight())
	for status, n := range tally(replies) {
		if status != http.StatusNotFound && status != http.StatusServiceUnavailable {
			t.Errorf("%d requests answered %d, want 404 (or 503 when the line for a slot is full)", n, status)
		}
	}
	if seatRuns > len(seatQueries) {
		t.Errorf("the flood ran %d seat queries, want at most %d (one read of the board for the id)", seatRuns, len(seatQueries))
	}
	if wire >= int64(len(photoText))/2 {
		t.Errorf("the flood made the database send %d bytes, want less than half of one photo (%d): no body for a 404", wire, len(photoText))
	}
	if peak := m.peakInFlight(); peak > boardPhotoBudget {
		t.Errorf("%d queries at once, want at most %d", peak, boardPhotoBudget)
	}
}

// The shared read of the seats can fail where the request has time to ask again
// (it has a deadline of its own), and the photo of a seated member is then served
// from a read made for the request. That read must not be the price of every id a
// caller makes up: an id with no stored photo is a 404 either way, and one that is
// stored is read once.
func TestAFloodOfPhotoIdsCostsNoBoardReadWhenTheSharedSeatReadFails(t *testing.T) {
	setup, dbURL := testdb.New(t)
	photoText := withFormerOfficer(t, setup)
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImages(engine, pool, failingSeats{public.New(pool, time.Hour)})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	t.Run("made-up ids", func(t *testing.T) {
		paths := make([]string, floodSize)
		for i := range paths {
			paths[i] = fmt.Sprintf("%snobody-%d", boardPhotoDir, i)
		}
		seatsBefore := m.count(seatQueries...)
		replies := floodAll(t, srv, paths)
		seatRuns := m.count(seatQueries...) - seatsBefore
		t.Logf("%d made-up ids: statuses %v, %d seat queries, peak %d queries at once", floodSize, tally(replies), seatRuns, m.peakInFlight())
		for _, r := range replies {
			if r.status != http.StatusNotFound && r.status != http.StatusServiceUnavailable {
				t.Errorf("GET of a made-up id = %d, want 404 (or 503 when the line for a slot is full)", r.status)
			}
		}
		if seatRuns != 0 {
			t.Errorf("%d made-up ids ran %d seat queries, want none: there is no photo to serve", floodSize, seatRuns)
		}
		if peak := m.peakInFlight(); peak > boardPhotoBudget {
			t.Errorf("%d queries at once, want at most %d", peak, boardPhotoBudget)
		}
	})

	t.Run("a stored photo of a member with no seat", func(t *testing.T) {
		seatsBefore, wireBefore := m.count(seatQueries...), m.wire.Load()
		replies := floodAll(t, srv, floodPaths(boardPhotoDir+"former"))
		seatRuns, wire := m.count(seatQueries...)-seatsBefore, m.wire.Load()-wireBefore
		t.Logf("%d requests for a stored photo: statuses %v, %d seat queries, %d bytes from the database, peak %d queries at once",
			floodSize, tally(replies), seatRuns, wire, m.peakInFlight())
		for _, r := range replies {
			if r.status != http.StatusNotFound && r.status != http.StatusServiceUnavailable {
				t.Errorf("GET = %d, want 404 (or 503 when the line for a slot is full)", r.status)
			}
		}
		if seatRuns > len(seatQueries) {
			t.Errorf("the flood ran %d seat queries, want at most %d (one read of the board for the id)", seatRuns, len(seatQueries))
		}
		if wire >= int64(len(photoText))/2 {
			t.Errorf("the flood made the database send %d bytes, want less than half of one photo (%d)", wire, len(photoText))
		}
		if peak := m.peakInFlight(); peak > boardPhotoBudget {
			t.Errorf("%d queries at once, want at most %d", peak, boardPhotoBudget)
		}
	})
}

// A page image is read from its row with nothing in front of it, and the biggest
// is 1 MiB. Anyone can ask for as many as they like, so with every read held up
// (a locked table stands for a slow database) the lookups hold one connection, the
// line for the lookups is short, and a request that finds it full is refused at
// once with a 503 the caller can retry, instead of waiting for one of the pool's
// connections.
func TestAFloodOfPageImagesHoldsAFewConnectionsAndRefusesTheRest(t *testing.T) {
	setup, dbURL := testdb.New(t)
	pageText, pageSize := randomBase64(t, 1<<20)
	if _, err := setup.Exec(t.Context(),
		`INSERT INTO buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag) VALUES ('pg1', 'image/webp', $1, 10, 10, $2, 'page-etag')`,
		pageSize, pageText); err != nil {
		t.Fatal(err)
	}
	pool, m := meteredPool(t, dbURL)
	engine := newEngine(build{}, nil)
	mountImagesWithTTL(engine, pool, time.Hour)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	if res := fetch(t, srv, http.MethodGet, pageImageDir+"pg1", nil); res.status != http.StatusOK { // a warm connection
		t.Fatalf("GET = %d, want 200", res.status)
	}

	lock, err := setup.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(t.Context()) }()
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_page_image IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	paths := floodPaths(pageImageDir + "pg1")
	replies := floodHeld(t, lock, len(paths), func(i int) reply { return fetch(t, srv, http.MethodGet, paths[i], nil) })

	counts := tally(replies)
	t.Logf("%d requests for a page image with every read held up: statuses %v, peak %d queries at once", floodSize, counts, m.peakInFlight())
	// The lookups hold one of the two keyed slots, so a cold page or event always has
	// the other (TestColdKeyedReadsAreAnsweredWhileTheLookupLineIsFull).
	if peak := m.peakInFlight(); peak > 1 {
		t.Errorf("%d queries at once, want at most 1: the lookups hold one keyed slot", peak)
	}
	if counts[http.StatusServiceUnavailable] == 0 {
		t.Errorf("no request was refused out of %d: statuses %v", floodSize, counts)
	}
	if counts[http.StatusOK]+counts[http.StatusServiceUnavailable] != floodSize {
		t.Errorf("statuses %v, want only 200 and 503", counts)
	}
	for _, r := range replies {
		if r.status != http.StatusServiceUnavailable {
			continue
		}
		if got := r.header.Get("Retry-After"); got == "" {
			t.Error("a refused request has no Retry-After")
		}
		if got := r.header.Get("Cache-Control"); got != noStore {
			t.Errorf("a refused request has Cache-Control %q, want %q: nothing may keep a refusal", got, noStore)
		}
	}
}

// The public package's tests hold the reads to the time a request has, ten seconds
// (routeBudget in internal/rpc/public/keyedslots_test.go). A route given more or
// less has to change that test with it.
func TestTheImageAndCalendarRoutesHaveTheBudgetThePublicReadsAreHeldTo(t *testing.T) {
	for name, got := range map[string]time.Duration{"imageTimeout": imageTimeout, "eventICSTimeout": eventICSTimeout} {
		if got != 10*time.Second {
			t.Errorf("%s = %v, want 10s: routeBudget in internal/rpc/public/keyedslots_test.go is the same", name, got)
		}
	}
}
