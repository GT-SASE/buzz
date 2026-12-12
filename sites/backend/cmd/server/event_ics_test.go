package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const (
	calOrigin = "https://site.example"

	// The ids are what the database makes of one: a lower-case UUID.
	calPublic   = "11111111-1111-4111-8111-000000000001"
	calReminder = "11111111-1111-4111-8111-000000000002"
	calArchived = "11111111-1111-4111-8111-000000000003"
	calOld      = "11111111-1111-4111-8111-000000000004"
	calUnknown  = "11111111-1111-4111-8111-0000000000ff"
	calPlain    = "11111111-1111-4111-8111-000000000005"
)

// calRig is a database with the events a download is asked of: one the feed
// carries, a date-only listing, one archived, and one older than the feed reaches.
func calRig(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	pool, dbURL := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO buzz_user (id, email) VALUES ('officer', 'officer@example.com')`,
		`INSERT INTO buzz_event (id, title, description, location, "startsAt", "checkInCode", "createdById", "updatedAt")
		 VALUES ('` + calPublic + `', 'GBM 4, with food; bring a dish', 'Line one
Line two', 'Student Center', '2026-11-24T23:00:00Z', 'SECRETCODE', 'officer', '2026-11-01T12:00:00Z')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInEnabled", "checkInCode", "createdById", "updatedAt")
		 VALUES ('` + calReminder + `', 'Career Fair', '2026-12-04T15:00:00Z', 0, false, 'REMINDERKEY', 'officer', '2026-11-02T12:00:00Z')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "archivedAt", "createdById")
		 VALUES ('` + calArchived + `', 'Archived', '2026-11-25T23:00:00Z', 'ARCHIVEDKEY', now(), 'officer')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		 VALUES ('` + calOld + `', 'Long ago', '2025-01-01T23:00:00Z', 'ANCIENTKEY', 'officer')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "updatedAt")
		 VALUES ('` + calPlain + `', 'Café ☕ Night', '2026-11-30T23:00:00Z', 'PLAINKEY', 'officer', '2026-11-03T12:00:00Z')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	return pool, dbURL
}

// calEngine serves the feed and the per-event file as the server does, both at
// the clock of the feed's tests.
func calEngine(pool *pgxpool.Pool, origin string) *gin.Engine {
	engine := newEngine(build{}, nil)
	mountEventsICS(engine, pool, origin, feedClock)
	mountEventICS(engine, pool, lookupsOn(pool), origin, feedClock)
	return engine
}

// lookupsOn is the public service over pool, which main mounts the routes with, and
// nothing when there is no pool.
func lookupsOn(pool *pgxpool.Pool) lookups {
	if pool == nil {
		return nil
	}
	return public.New(pool, 0)
}

func calGet(t *testing.T, engine *gin.Engine, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody))
	return rec
}

func calPath(id string) string { return "/events/" + id + "/calendar.ics" }

// icsProps is the properties of one VEVENT or VCALENDAR block of text, name to
// value, parameters kept in the name (DTSTART;VALUE=DATE). It unfolds lines and
// fails the test on text that is not a well-formed run of CRLF-ended content
// lines with its BEGIN and END paired.
func icsProps(t *testing.T, text string) (calendar, event map[string]string) {
	t.Helper()
	if !strings.HasSuffix(text, "\r\n") {
		t.Fatalf("no CRLF after the last line: %q", text)
	}
	calendar, event = map[string]string{}, map[string]string{}
	var stack []string
	for line := range strings.SplitSeq(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n ", ""), "\r\n"), "\r\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok || name == "" {
			t.Fatalf("not a content line: %q", line)
		}
		switch name {
		case "BEGIN":
			stack = append(stack, value)
			continue
		case "END":
			if len(stack) == 0 || stack[len(stack)-1] != value {
				t.Fatalf("END:%s closes %v", value, stack)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		switch len(stack) {
		case 1:
			calendar[name] = value
		case 2:
			event[name] = value
		default:
			t.Fatalf("%q at depth %d", line, len(stack))
		}
	}
	if len(stack) != 0 {
		t.Fatalf("unclosed %v", stack)
	}
	return calendar, event
}

// vevent is the VEVENT of text whose UID is uid, with its BEGIN and END lines.
func vevent(t *testing.T, text, uid string) string {
	t.Helper()
	start := strings.Index(text, "BEGIN:VEVENT\r\nUID:"+uid+"\r\n")
	if start < 0 {
		t.Fatalf("no VEVENT with UID %s in\n%s", uid, text)
	}
	end := strings.Index(text[start:], "END:VEVENT\r\n")
	return text[start : start+end+len("END:VEVENT\r\n")]
}

func TestEventICSServesOneEventAsADownload(t *testing.T) {
	pool, _ := calRig(t)
	rec := calGet(t, calEngine(pool, calOrigin), http.MethodGet, calPath(calPublic))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	for name, want := range map[string]string{
		"Content-Type":           "text/calendar; charset=utf-8",
		"Content-Disposition":    `inline; filename="gbm-4-with-food-bring-a-dish.ics"`,
		"Cache-Control":          "public, s-maxage=300",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	body := rec.Body.String()
	calendar, event := icsProps(t, body)
	// A download to open, not an invitation and not a subscription.
	if calendar["METHOD"] != "PUBLISH" || calendar["VERSION"] != "2.0" {
		t.Errorf("calendar = %v", calendar)
	}
	for _, name := range []string{"X-WR-CALNAME", "X-WR-CALDESC", "REFRESH-INTERVAL;VALUE=DURATION", "X-PUBLISHED-TTL"} {
		if _, ok := calendar[name]; ok {
			t.Errorf("a download carries %s", name)
		}
	}
	for name, want := range map[string]string{
		// The feed's UID: the id and the site's host.
		"UID":      calPublic + "@site.example",
		"DTSTART":  "20261124T230000Z",
		"DTEND":    "20261125T003000Z",
		"DTSTAMP":  "20261101T120000Z",
		"SUMMARY":  `GBM 4\, with food\; bring a dish`,
		"LOCATION": "Student Center",
		"URL":      calOrigin + "/events/" + calPublic,
		"STATUS":   "CONFIRMED",
	} {
		if got := event[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// The member's address and the invite's sequence belong to the emailed REQUEST.
	for _, name := range []string{"ATTENDEE;PARTSTAT=ACCEPTED;RSVP=FALSE", "ORGANIZER;CN=GT SASE", "SEQUENCE"} {
		if _, ok := event[name]; ok {
			t.Errorf("a download carries %s", name)
		}
	}
	if strings.Contains(body, "SECRETCODE") {
		t.Error("the file holds the check-in code")
	}
}

// The entry is the feed's own, whatever kind of event it is, so a calendar that
// has both keeps one.
func TestEventICSEntryIsByteForByteTheFeedsEntry(t *testing.T) {
	pool, _ := calRig(t)
	engine := calEngine(pool, calOrigin)
	feed := calGet(t, engine, http.MethodGet, eventsICSPath)
	if feed.Code != http.StatusOK {
		t.Fatalf("feed: %d", feed.Code)
	}
	for id, wantAllDay := range map[string]bool{calPublic: false, calReminder: true, calPlain: false} {
		uid := id + "@site.example"
		file := calGet(t, engine, http.MethodGet, calPath(id))
		if file.Code != http.StatusOK {
			t.Fatalf("%s: %d", id, file.Code)
		}
		if got, want := vevent(t, file.Body.String(), uid), vevent(t, feed.Body.String(), uid); got != want {
			t.Errorf("%s: the download's entry differs from the feed's.\ndownload:\n%s\nfeed:\n%s", id, got, want)
		}
		_, event := icsProps(t, file.Body.String())
		_, allDay := event["DTSTART;VALUE=DATE"]
		if allDay != wantAllDay {
			t.Errorf("%s: all-day = %t, want %t", id, allDay, wantAllDay)
		}
	}
}

func TestEventICSAnswersOnlyForTheEventsTheFeedCarries(t *testing.T) {
	pool, _ := calRig(t)
	engine := calEngine(pool, calOrigin)
	feed := calGet(t, engine, http.MethodGet, eventsICSPath).Body.String()

	for name, id := range map[string]string{
		"an archived event":                    calArchived,
		"an event older than the feed reaches": calOld,
		"an id no event has":                   calUnknown,
		"a short id no event has":              "nope",
		"an id that cannot be one":             "a.b",
	} {
		rec := calGet(t, engine, http.MethodGet, calPath(id))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", name, rec.Code)
		}
		if strings.Contains(feed, id+"@") {
			t.Errorf("%s: the feed has it, so the file may not refuse it", name)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, s-maxage=60" {
			t.Errorf("%s: Cache-Control = %q, want a short public one", name, got)
		}
		if rec.Header().Get("Content-Disposition") != "" || strings.Contains(rec.Header().Get("Content-Type"), "calendar") {
			t.Errorf("%s: answered as a file: %v", name, rec.Header())
		}
		if rec.Body.String() != "not found" {
			t.Errorf("%s: body = %q", name, rec.Body)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", name, got)
		}
	}
	// And the ones the feed has are not among them.
	for _, id := range []string{calPublic, calReminder, calPlain} {
		if !strings.Contains(feed, id+"@") {
			t.Errorf("the feed lacks %s", id)
		}
	}
}

func TestEventICSAsksTheDatabaseOnlyForAnIdThatCanBeOne(t *testing.T) {
	_, dbURL := calRig(t)
	pool, m := meteredPool(t, dbURL)
	engine := calEngine(pool, calOrigin)

	// As they are sent: the path of a request is already escaped.
	for _, id := range []string{
		"", "%20", "a%2Fb", "a.b", "a%20b", "a;b", "a%00b", "%41", "--%20name:%20x", strings.Repeat("a", 256),
		"..", "%C3%A9", "a'b",
	} {
		if rec := calGet(t, engine, http.MethodGet, calPath(id)); rec.Code != http.StatusNotFound {
			t.Errorf("id %q: status = %d, want 404", id, rec.Code)
		}
	}
	if n := m.total(); n != 0 {
		t.Errorf("a malformed id cost %d queries, want 0", n)
	}

	if rec := calGet(t, engine, http.MethodGet, calPath(calUnknown)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", rec.Code)
	}
	if rec := calGet(t, engine, http.MethodGet, calPath(calPublic)); rec.Code != http.StatusOK {
		t.Fatalf("public id: %d", rec.Code)
	}
	if n := m.count("EventFeedByID"); n != 2 || m.total() != 2 {
		t.Errorf("EventFeedByID ran %d times in %d queries, want one each for the two addresses", n, m.total())
	}
}

// The portal shows the download for every event of a member's upcoming list, and
// decides nothing of its own: an event is private to no one, so what that list
// holds is what the file is served for. If a kind of event were ever left off the
// public calendar but kept on that list, this fails and the portal needs a way to
// tell.
func TestEveryEventAMemberIsOfferedHasAFile(t *testing.T) {
	pool, _ := calRig(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ('member', 'member@example.com')`); err != nil {
		t.Fatal(err)
	}
	q := buzz.New(pool)
	offered, err := q.EventUpcomingFor(t.Context(), buzz.EventUpcomingForParams{
		UserId: "member", Cutoff: pgtype.Timestamptz{Time: feedNow.Add(-24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offered) < 3 {
		t.Fatalf("the member is offered %d events, want the rig's three upcoming ones", len(offered))
	}
	engine := calEngine(pool, calOrigin)
	for _, e := range offered {
		if rec := calGet(t, engine, http.MethodGet, calPath(e.ID)); rec.Code != http.StatusOK {
			t.Errorf("%s (%s) is offered to a member and its file is a %d", e.ID, e.Title, rec.Code)
		}
	}
}

func TestEventICSAnswersGETAndHEADOnly(t *testing.T) {
	pool, _ := calRig(t)
	engine := calEngine(pool, calOrigin)
	head := calGet(t, engine, http.MethodHead, calPath(calPublic))
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != "text/calendar; charset=utf-8" || head.Header().Get("Cache-Control") != "public, s-maxage=300" {
		t.Errorf("HEAD answered %d %v", head.Code, head.Header())
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if rec := calGet(t, engine, method, calPath(calPublic)); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d, want 405", method, rec.Code)
		}
	}
}

func TestEventICSNeverAnswersAFileForAFailure(t *testing.T) {
	pool, closed := func() (*pgxpool.Pool, *pgxpool.Pool) {
		a, _ := calRig(t)
		b, _ := calRig(t)
		return a, b
	}()
	closed.Close()

	for name, c := range map[string]struct {
		pool   *pgxpool.Pool
		origin string
	}{
		"a database that fails":     {closed, calOrigin},
		"no database":               {nil, calOrigin},
		"an origin that is not one": {pool, "buzz.example"},
		"no origin at all":          {pool, ""},
	} {
		rec := calGet(t, calEngine(c.pool, c.origin), http.MethodGet, calPath(calPublic))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503", name, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", name, got)
		}
		// No file and no cause: a connection error names the host and the user.
		if body := rec.Body.String(); body != "unavailable\n" || strings.Contains(rec.Header().Get("Content-Type"), "calendar") {
			t.Errorf("%s: answered %q (%s)", name, body, rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s: Content-Disposition = %q", name, rec.Header().Get("Content-Disposition"))
		}
	}
}

// A caller that hangs up takes its read with it: the lookup runs on its context,
// so nothing is left holding a connection for a reader that is gone.
func TestEventICSStopsReadingForACallerThatHungUp(t *testing.T) {
	_, dbURL := calRig(t)
	metered, m := meteredPool(t, dbURL)
	engine := calEngine(metered, calOrigin)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, calPath(calPublic), http.NoBody))

	if rec.Code != 499 {
		t.Errorf("status = %d, want 499 for a caller that is gone", rec.Code)
	}
	if rec.Body.Len() != 0 || rec.Header().Get("Content-Disposition") != "" {
		t.Errorf("answered a caller that is gone: %v %q", rec.Header(), rec.Body)
	}
	if n := metered.Stat().AcquiredConns(); n != 0 {
		t.Errorf("%d connections still held", n)
	}
	if n := m.count("EventFeedByID"); n > 1 {
		t.Errorf("the read ran %d times", n)
	}
}

// One event's file is a lookup of a primary key for any id a caller makes up, and a
// query string gets past the CDN, so it takes the same place the image lookups do:
// with every read held up, one connection is used, the line for a place is short,
// and a caller that finds it full is refused at once with a 503 and Retry-After
// (before, every request held a connection of the pool of its own).
func TestAFloodOfCalendarFilesHoldsOneConnectionAndRefusesTheRest(t *testing.T) {
	setup, dbURL := calRig(t)
	metered, m := meteredPool(t, dbURL)
	engine := calEngine(metered, calOrigin)
	if rec := calGet(t, engine, http.MethodGet, calPath(calPublic)); rec.Code != http.StatusOK { // a warm connection
		t.Fatalf("GET = %d, want 200", rec.Code)
	}

	lock, err := setup.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(t.Context()) }()
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_event IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	paths := floodPaths(calPath(calPublic))
	replies := floodHeld(t, lock, len(paths), func(i int) reply {
		rec := calGet(t, engine, http.MethodGet, paths[i])
		return reply{rec.Code, rec.Header(), rec.Body.Bytes()}
	})

	counts := tally(replies)
	t.Logf("%d requests for a calendar file with every read held up: statuses %v, peak %d queries at once", floodSize, counts, m.peakInFlight())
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
		if r.header.Get("Retry-After") == "" || r.header.Get("Cache-Control") != "no-store" {
			t.Errorf("a refused request has Retry-After %q and Cache-Control %q, want a retry time and no-store", r.header.Get("Retry-After"), r.header.Get("Cache-Control"))
		}
	}
}

func TestICSFileNameKeepsOnlyASCIILettersDigitsAndSingleHyphens(t *testing.T) {
	for title, want := range map[string]string{
		"GBM 4":                             "gbm-4.ics",
		"GBM 4, with food; bring a dish":    "gbm-4-with-food-bring-a-dish.ics",
		"  --Resume   Workshop!!  ":         "resume-workshop.ics",
		"Café ☕ Night":                      "caf-night.ics",
		"日本語":                               "event.ics",
		"":                                  "event.ics",
		"GBM 4\r\nX-Injected: yes":          "gbm-4-x-injected-yes.ics",
		"../../etc/hosts":                   "etc-hosts.ics",
		strings.Repeat("ab ", 40):           strings.TrimSuffix(strings.Repeat("ab-", 20), "-") + ".ics",
		strings.Repeat("x", 200):            strings.Repeat("x", 60) + ".ics",
		strings.Repeat("a", 59) + " bcdefg": strings.Repeat("a", 59) + ".ics",
	} {
		got := icsFileName(title)
		if got != want {
			t.Errorf("icsFileName(%q) = %q, want %q", title, got, want)
		}
		if len(got) > fileNameMax+len(".ics") || strings.ContainsAny(got, `"\/;:`+"\r\n ") {
			t.Errorf("icsFileName(%q) = %q is not a safe name", title, got)
		}
	}
}
