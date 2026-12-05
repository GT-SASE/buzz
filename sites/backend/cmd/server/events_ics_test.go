package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const feedOrigin = "https://site.example"

var feedNow = time.Date(2026, 11, 22, 17, 0, 0, 0, time.UTC)

func feedClock() time.Time { return feedNow }

func feedCall(t *testing.T, pool *pgxpool.Pool, origin, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	engine := newEngine(build{}, nil)
	mountEventsICS(engine, pool, origin, feedClock)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody))
	return rec
}

// feedRig is a database with an officer and the events the feed is read from.
func feedRig(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO buzz_user (id, email) VALUES ('officer', 'officer@example.com')`,
		`INSERT INTO buzz_event (id, title, description, location, "startsAt", "checkInCode", "createdById", "updatedAt")
		 VALUES ('next', 'GBM 4, with food; bring a dish', 'Line one
Line two', 'Student Center', '2026-11-24T23:00:00Z', 'SECRETCODE', 'officer', '2026-11-01T12:00:00Z')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "archivedAt", "createdById")
		 VALUES ('gone', 'Archived', '2026-11-25T23:00:00Z', 'ARCHIVEDKEY', now(), 'officer')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		 VALUES ('ancient', 'Long ago', '2025-01-01T23:00:00Z', 'ANCIENTKEY', 'officer')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func TestEventsICSServesTheCalendarWithTheHeadersOfTheNextRoute(t *testing.T) {
	rec := feedCall(t, feedRig(t), feedOrigin, http.MethodGet, eventsICSPath)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	for name, want := range map[string]string{
		"Content-Type":           "text/calendar; charset=utf-8",
		"Content-Disposition":    `inline; filename="gt-sase-events.ics"`,
		"Cache-Control":          "public, s-maxage=3600",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	body := rec.Body.String()
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n",
		"UID:next@site.example\r\n",
		"DTSTART:20261124T230000Z\r\n",
		"DTSTAMP:20261101T120000Z\r\n",
		`SUMMARY:GBM 4\, with food\; bring a dish` + "\r\n",
		"END:VCALENDAR\r\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	// What the site does not show is not in the feed: the archived, what is past
	// the 90 days, and the check-in codes, which are bearer credentials.
	for _, secret := range []string{"UID:gone@", "UID:ancient@", "SECRETCODE", "ARCHIVEDKEY", "ANCIENTKEY"} {
		if strings.Contains(body, secret) {
			t.Errorf("the feed has %q", secret)
		}
	}
}

func TestEventsICSAnswersGETAndHEADOnly(t *testing.T) {
	pool := feedRig(t)
	head := feedCall(t, pool, feedOrigin, http.MethodHead, eventsICSPath)
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != "text/calendar; charset=utf-8" || head.Header().Get("Cache-Control") != "public, s-maxage=3600" {
		t.Errorf("HEAD answered %d %v", head.Code, head.Header())
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if rec := feedCall(t, pool, feedOrigin, method, eventsICSPath); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d, want 405", method, rec.Code)
		}
	}
}

func TestEventsICSNeverAnswersAnEmptyCalendarForAFailure(t *testing.T) {
	pool, closed := feedRig(t), feedRig(t)
	closed.Close()

	for name, c := range map[string]struct {
		pool   *pgxpool.Pool
		origin string
	}{
		"a database that fails":     {closed, feedOrigin},
		"no database":               {nil, feedOrigin},
		"an origin that is not one": {pool, "buzz.example"},
		"no origin at all":          {pool, ""},
	} {
		rec := feedCall(t, c.pool, c.origin, http.MethodGet, eventsICSPath)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503", name, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", name, got)
		}
		// Nothing a subscriber's calendar could read as the calendar, and no cause.
		if body := rec.Body.String(); body != "unavailable\n" || strings.Contains(rec.Header().Get("Content-Type"), "calendar") {
			t.Errorf("%s: answered %q (%s)", name, body, rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s: Content-Disposition = %q", name, rec.Header().Get("Content-Disposition"))
		}
	}
}

// A caller who changes the query string on every request gets past the CDN each
// time, so the service itself must read the database once a minute, not once a
// request.
func TestEventsICSReadsTheDatabaseOnceForDifferentQueryStrings(t *testing.T) {
	pool := feedRig(t)
	engine := newEngine(build{}, nil)
	mountEventsICS(engine, pool, feedOrigin, feedClock)
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
		return rec
	}

	first := get(eventsICSPath + "?a=1")
	if first.Code != http.StatusOK || strings.Contains(first.Body.String(), "UID:later@") {
		t.Fatalf("first read: %d\n%s", first.Code, first.Body)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		VALUES ('later', 'Added after the first read', '2026-11-26T23:00:00Z', 'LATERCODE', 'officer')`); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{eventsICSPath + "?b=2", eventsICSPath + "?b=3", eventsICSPath} {
		if rec := get(target); rec.Code != http.StatusOK || rec.Body.String() != first.Body.String() {
			t.Errorf("%s did not answer the kept feed: %d\n%s", target, rec.Code, rec.Body)
		}
	}
}

func TestFeedMemoReadsOnceForCallersThatArriveTogether(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	m := newFeedMemo(func(context.Context, time.Time) ([]byte, error) {
		reads.Add(1)
		<-release
		return []byte("feed"), nil
	}, time.Minute, feedClock)

	const callers = 24
	var wg sync.WaitGroup
	bodies := make([]string, callers)
	for i := range callers {
		wg.Go(func() {
			body, err := m.get(t.Context())
			if err != nil {
				t.Error(err)
			}
			bodies[i] = string(body)
		})
	}
	// Let every caller reach the flight, then let the one read finish.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	if n := reads.Load(); n != 1 {
		t.Errorf("%d reads for %d callers, want 1", n, callers)
	}
	for i, body := range bodies {
		if body != "feed" {
			t.Errorf("caller %d got %q", i, body)
		}
	}
}

func TestFeedMemoReadsAgainWhenTheMinuteIsUp(t *testing.T) {
	clock := feedNow
	var reads int
	m := newFeedMemo(func(context.Context, time.Time) ([]byte, error) {
		reads++
		return []byte("feed"), nil
	}, time.Minute, func() time.Time { return clock })

	for _, step := range []struct {
		advance time.Duration
		reads   int
	}{{0, 1}, {59 * time.Second, 1}, {time.Second, 2}, {30 * time.Second, 2}} {
		clock = clock.Add(step.advance)
		if _, err := m.get(t.Context()); err != nil {
			t.Fatal(err)
		}
		if reads != step.reads {
			t.Errorf("after %v: %d reads, want %d", step.advance, reads, step.reads)
		}
	}
}

// A failed read is not kept: the next caller reads again, and nothing but a
// feed that was read is ever answered as the feed.
func TestFeedMemoKeepsNoFailure(t *testing.T) {
	var reads int
	m := newFeedMemo(func(context.Context, time.Time) ([]byte, error) {
		reads++
		if reads == 1 {
			return nil, errors.New("connection refused")
		}
		return []byte("feed"), nil
	}, time.Minute, feedClock)

	if body, err := m.get(t.Context()); err == nil || body != nil {
		t.Fatalf("a failed read answered %q, %v", body, err)
	}
	body, err := m.get(t.Context())
	if err != nil || string(body) != "feed" || reads != 2 {
		t.Errorf("after the failure: %q, %v, %d reads", body, err, reads)
	}
}

func TestEventsICSIgnoresTheQueryAndWantsTheExactPath(t *testing.T) {
	pool := feedRig(t)
	if rec := feedCall(t, pool, feedOrigin, http.MethodGet, eventsICSPath+"?x=1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "UID:next@") {
		t.Errorf("with a query: %d", rec.Code)
	}
	for _, path := range []string{"/events.ics/", "/events.ics/x", "/events", "/Events.ics"} {
		if rec := feedCall(t, pool, feedOrigin, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 404", path, rec.Code)
		}
	}
}
