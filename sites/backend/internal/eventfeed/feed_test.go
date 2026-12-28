package eventfeed

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// ports: tests/web/event-calendar.test.ts "events feed"

const origin = "https://site.example"

var now = time.Date(2026, 11, 22, 17, 0, 0, 0, time.UTC)

var base = Event{
	ID:          "11111111-1111-4111-8111-000000000004",
	Title:       "GBM 4",
	Description: "Bring a dish, or just yourself.",
	Location:    "Student Center, Room 117",
	StartsAt:    time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC),
	ModifiedAt:  time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
}

func TestEachEventHasOneUIDBuiltFromItsIDAndTheCanonicalHost(t *testing.T) {
	body := Calendar([]Event{base}, now, origin)
	if want := "UID:" + base.ID + "@site.example\r\n"; !strings.Contains(body, want) {
		t.Errorf("no %q in\n%s", want, body)
	}
	// Editing the event changes what the entry says, not which entry it is.
	edited := base
	edited.Title, edited.StartsAt = "GBM 4 (moved)", base.StartsAt.Add(24*time.Hour)
	uid := regexp.MustCompile(`UID:[^\r]*`)
	if got, want := uid.FindString(Calendar([]Event{edited}, now, origin)), uid.FindString(body); got != want {
		t.Errorf("an edit moved the UID: %q, was %q", got, want)
	}
}

// The TypeScript made the UID from new URL(site.url).hostname, which lowercases
// and punycodes: an origin that differs only in case or spelling must not give
// every subscriber's calendar a second copy of each event. Each want is what
// new URL(origin).hostname answers in Bun.
func TestTheUIDHostIsWhatNewURLCallsTheHostname(t *testing.T) {
	for origin, want := range map[string]string{
		"https://BUZZSASE.vercel.app": "buzzsase.vercel.app",
		"https://site.example":        "site.example",
		"https://Buzz.Example:8443":   "buzz.example",
		"http://LOCALHOST:3000":       "localhost",
		"https://BÜCHER.Example/x":    "xn--bcher-kva.example",
		"https://café.example":        "xn--caf-dma.example",
		"https://Straße.de":           "xn--strae-oqa.de",
		"https://ドメイン.テスト":            "xn--eckwd4c7c.xn--zckzah",
		"https://Ｂuzz.example":        "buzz.example",
	} {
		if err := CheckOrigin(origin); err != nil {
			t.Errorf("CheckOrigin(%q) = %v", origin, err)
			continue
		}
		// Unfolded: a long line is folded at 75 octets.
		body := strings.ReplaceAll(Calendar([]Event{base}, now, origin), "\r\n ", "")
		if wantUID := "UID:" + base.ID + "@" + want + "\r\n"; !strings.Contains(body, wantUID) {
			t.Errorf("%q: no %q in\n%s", origin, wantUID, body)
		}
		// Only the UID is the canonical host. The links are the origin as it was given.
		if wantLink := "URL:" + origin + "/events/" + base.ID + "\r\n"; !strings.Contains(body, wantLink) {
			t.Errorf("%q: no %q in\n%s", origin, wantLink, body)
		}
	}
}

func TestTheSameEventsGiveTheSameBytes(t *testing.T) {
	first := Calendar([]Event{base}, now, origin)
	if second := Calendar([]Event{base}, now, origin); first != second {
		t.Error("two calls differ")
	}
}

func TestAnEntryIsNinetyMinutesAndLinksToTheEventPage(t *testing.T) {
	body := Calendar([]Event{base}, now, origin)
	for _, want := range []string{
		"DTSTART:20261124T230000Z\r\n",
		"DTEND:20261125T003000Z\r\n",
		"URL:" + origin + "/events/" + base.ID + "\r\n",
		"DTSTAMP:20261101T120000Z\r\n",
		"LOCATION:Student Center\\, Room 117\r\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	// The description ends in the link, on a line that is folded.
	if want := `DESCRIPTION:Bring a dish\, or just yourself.\n\n` + origin + "/events/" + base.ID + "\r\n"; !strings.Contains(strings.ReplaceAll(body, "\r\n ", ""), want) {
		t.Errorf("no description ending in the link in\n%s", body)
	}
}

func TestADateOnlyListingIsAWholeDayInTheChaptersZone(t *testing.T) {
	// 10 pm EST Dec 4 is already Dec 5 in UTC.
	reminder := base
	reminder.Reminder, reminder.StartsAt = true, time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	body := Calendar([]Event{reminder}, now, origin)
	for _, want := range []string{"DTSTART;VALUE=DATE:20261204\r\n", "DTEND;VALUE=DATE:20261205\r\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q", want)
		}
	}
	// The last day of a month rolls into the next.
	reminder.StartsAt = time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	if body := Calendar([]Event{reminder}, now, origin); !strings.Contains(body, "DTEND;VALUE=DATE:20270101\r\n") {
		t.Errorf("a reminder on Dec 31 does not end on Jan 1:\n%s", body)
	}
}

func TestTheFeedKeepsTheRecentPastAndUpcomingAndDropsTheOldArchive(t *testing.T) {
	day := 24 * time.Hour
	old, recent := base, base
	old.ID, old.StartsAt = "old", now.Add(-(PastDays+1)*day)
	recent.ID, recent.StartsAt = "recent", now.Add(-(PastDays-1)*day)
	edge, justOut := base, base
	edge.ID, edge.StartsAt = "edge", now.Add(-PastDays*day)
	justOut.ID, justOut.StartsAt = "just-out", edge.StartsAt.Add(-time.Millisecond)

	body := Calendar([]Event{old, base, justOut, recent, edge}, now, origin)
	for _, id := range []string{"old@", "just-out@"} {
		if strings.Contains(body, "UID:"+id) {
			t.Errorf("%s is older than %d days and is in the feed", id, PastDays)
		}
	}
	var order []string
	for line := range strings.SplitSeq(body, "\r\n") {
		if id, ok := strings.CutPrefix(line, "UID:"); ok {
			order = append(order, strings.Split(id, "@")[0])
		}
	}
	if want := []string{"edge", "recent", base.ID}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestEventsAtOneInstantAreOrderedByID(t *testing.T) {
	a, b := base, base
	a.ID, b.ID = "a", "b"
	body := Calendar([]Event{b, a}, now, origin)
	if strings.Index(body, "UID:a@") > strings.Index(body, "UID:b@") {
		t.Error("b comes before a")
	}
}

func TestACalendarWithNothingOnIsStillValid(t *testing.T) {
	body := Calendar(nil, now, origin)
	if !strings.HasPrefix(body, "BEGIN:VCALENDAR\r\n") || strings.Contains(body, "BEGIN:VEVENT") || !strings.HasSuffix(body, "END:VCALENDAR\r\n") {
		t.Errorf("not an empty calendar:\n%s", body)
	}
}

func TestCalendarDoesNotReorderOrDropTheCallersSlice(t *testing.T) {
	old := base
	old.ID, old.StartsAt = "old", now.Add(-200*24*time.Hour)
	in := []Event{base, old}
	Calendar(in, now, origin)
	if in[0].ID != base.ID || in[1].ID != "old" {
		t.Errorf("the input was changed: %v", in)
	}
}

// The download of one event is the feed's entry, byte for byte, in a calendar
// that names nothing and asks for no refresh.
func TestSingleIsTheFeedsEntryInACalendarOfItsOwn(t *testing.T) {
	reminder := base
	reminder.ID, reminder.Reminder = "reminder", true
	for _, e := range []Event{base, reminder} {
		entry := func(body string) string {
			start := strings.Index(body, "BEGIN:VEVENT\r\n")
			end := strings.Index(body, "END:VEVENT\r\n") + len("END:VEVENT\r\n")
			return body[start:end]
		}
		file, feed := Single(e, origin), Calendar([]Event{e}, now, origin)
		if entry(file) != entry(feed) {
			t.Errorf("%s: the entry differs.\nfile:\n%s\nfeed:\n%s", e.ID, entry(file), entry(feed))
		}
		for _, want := range []string{"BEGIN:VCALENDAR\r\n", "VERSION:2.0\r\n", "METHOD:PUBLISH\r\n", "UID:" + e.ID + "@site.example\r\n", "END:VCALENDAR\r\n"} {
			if !strings.Contains(file, want) {
				t.Errorf("%s: no %q in\n%s", e.ID, want, file)
			}
		}
		for _, absent := range []string{"X-WR-CALNAME", "X-WR-CALDESC", "REFRESH-INTERVAL", "X-PUBLISHED-TTL", "ATTENDEE", "ORGANIZER", "SEQUENCE"} {
			if strings.Contains(file, absent) {
				t.Errorf("%s: a download has %s:\n%s", e.ID, absent, file)
			}
		}
	}
}

func TestListedIsWhatCalendarKeeps(t *testing.T) {
	day := 24 * time.Hour
	edge := base
	edge.StartsAt = now.Add(-PastDays * day)
	justOut := edge
	justOut.StartsAt = edge.StartsAt.Add(-time.Millisecond)
	future := base
	future.StartsAt = now.Add(400 * day)
	for name, c := range map[string]struct {
		e    Event
		want bool
	}{"soon": {base, true}, "the edge": {edge, true}, "a moment past it": {justOut, false}, "far ahead": {future, true}} {
		if got := Listed(c.e, now); got != c.want {
			t.Errorf("%s: Listed = %t, want %t", name, got, c.want)
		}
		if kept := strings.Contains(Calendar([]Event{c.e}, now, origin), "BEGIN:VEVENT"); kept != c.want {
			t.Errorf("%s: Calendar keeps it = %t, want %t", name, kept, c.want)
		}
	}
}

func TestAnEventIDIsPercentEncodedLikeEncodeURIComponent(t *testing.T) {
	for in, want := range map[string]string{
		"abc-_.!~*'()XYZ019": "abc-_.!~*'()XYZ019",
		"a/b c":              "a%2Fb%20c",
		"é,;?#&=+$@:":        "%C3%A9%2C%3B%3F%23%26%3D%2B%24%40%3A",
		"😀":                  "%F0%9F%98%80",
	} {
		if got := encodeURIComponent(in); got != want {
			t.Errorf("encodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckOrigin(t *testing.T) {
	for _, ok := range []string{"https://buzz.example", "http://localhost:3000", "https://a.example/base"} {
		if err := CheckOrigin(ok); err != nil {
			t.Errorf("CheckOrigin(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "buzz.example", "ftp://buzz.example", "https://", "https://%zz", "//buzz.example", "javascript:alert(1)", "https://xn--9999999999.example"} {
		if CheckOrigin(bad) == nil {
			t.Errorf("CheckOrigin(%q) passed", bad)
		}
	}
}

// The feed is what the TypeScript wrote for the same events, byte for byte.
// events-feed.golden.ics is what eventsCalendar returned for
// events-feed.fixture.json at 798666d, the last commit that had it: a script
// read the fixture, revived its dates and wrote the result with Bun.
func TestTheFeedIsByteIdenticalToTheTypeScripts(t *testing.T) {
	raw, err := os.ReadFile("testdata/events-feed.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Now    time.Time
		Origin string
		Events []struct {
			ID, Title             string
			Description, Location *string
			StartsAt, ModifiedAt  time.Time
			Reminder              bool
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var events []Event
	for _, e := range fixture.Events {
		events = append(events, Event{
			ID: e.ID, Title: e.Title, Description: deref(e.Description), Location: deref(e.Location),
			StartsAt: e.StartsAt, ModifiedAt: e.ModifiedAt, Reminder: e.Reminder,
		})
	}
	golden, err := os.ReadFile("testdata/events-feed.golden.ics")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 12 || strings.Count(string(golden), "BEGIN:VEVENT") < 10 {
		t.Fatalf("the fixture has %d events and the golden %d: it checks nothing", len(events), strings.Count(string(golden), "BEGIN:VEVENT"))
	}
	if got := Calendar(events, fixture.Now, fixture.Origin); got != string(golden) {
		t.Errorf("the feed differs from events-feed.golden.ics.\ngot:\n%s", got)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func insertUser(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ('officer', 'officer@example.com')`); err != nil {
		t.Fatal(err)
	}
}

// insertEvent writes one event, archived at its start when archived is set.
func insertEvent(t *testing.T, pool *pgxpool.Pool, id string, startsAt time.Time, archived bool, points int, checkIn bool) {
	t.Helper()
	var archivedAt *time.Time
	if archived {
		archivedAt = &startsAt
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInEnabled", "checkInCode", "archivedAt", "createdById")
		VALUES ($1::varchar, 'title ' || $1::varchar, $2, $3, $4, substr(md5($1::varchar), 1, 8), $5, 'officer')`,
		id, startsAt, points, checkIn, archivedAt); err != nil {
		t.Fatal(err)
	}
}

func ids(events []Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	slices.Sort(out)
	return out
}

func TestLoadReadsTheEventsTheSiteCalendarShowsAndNoArchivedOne(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	day := 24 * time.Hour
	insertEvent(t, pool, "next", now.Add(2*day), false, 10, true)
	insertEvent(t, pool, "today", now.Add(-23*time.Hour), false, 10, true)
	insertEvent(t, pool, "yesterday", now.Add(-25*time.Hour), false, 10, true)
	insertEvent(t, pool, "month", now.Add(-30*day), false, 10, true)
	insertEvent(t, pool, "old", now.Add(-200*day), false, 10, true)
	insertEvent(t, pool, "archived-next", now.Add(2*day), true, 10, true)
	insertEvent(t, pool, "archived-past", now.Add(-30*day), true, 10, true)

	got, err := Load(t.Context(), buzz.New(pool), now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"month", "next", "old", "today", "yesterday"}; !slices.Equal(ids(got), want) {
		t.Errorf("ids = %v, want %v", ids(got), want)
	}
	// The feed itself drops what is more than PastDays old.
	feed := Calendar(got, now, origin)
	if strings.Contains(feed, "UID:old@") || !strings.Contains(feed, "UID:month@") {
		t.Errorf("the feed has the wrong events:\n%s", feed)
	}
}

func TestLoadNeverReadsACheckInCode(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	insertEvent(t, pool, "next", now.Add(24*time.Hour), false, 10, true)

	var code string
	if err := pool.QueryRow(t.Context(), `SELECT "checkInCode" FROM buzz_event WHERE id = 'next'`).Scan(&code); err != nil || len(code) != 8 {
		t.Fatalf("check-in code = %q (%v)", code, err)
	}
	got, err := Load(t.Context(), buzz.New(pool), now)
	if err != nil || len(got) != 1 {
		t.Fatalf("Load = %v, %v", got, err)
	}
	// The code is in no field of an Event, and so in no feed.
	if shown := fmt.Sprintf("%+v", got) + Calendar(got, now, origin); strings.Contains(shown, code) {
		t.Errorf("the check-in code %s reached the feed:\n%s", code, shown)
	}
}

func TestLoadMarksADateOnlyListingAsAReminderAndKeepsTheLastWrite(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	insertEvent(t, pool, "campus", now.Add(24*time.Hour), false, 0, false)
	insertEvent(t, pool, "hosted", now.Add(24*time.Hour), false, 0, true)
	insertEvent(t, pool, "points", now.Add(24*time.Hour), false, 5, false)
	// Somebody came, so it was SASE's own, closed since.
	insertEvent(t, pool, "came", now.Add(-time.Hour), false, 0, false)
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned") VALUES ('came', 'officer', 'manual', 0)`); err != nil {
		t.Fatal(err)
	}
	edited := time.Date(2026, 11, 20, 8, 30, 15, 999_999_000, time.UTC)
	if _, err := pool.Exec(t.Context(), `UPDATE buzz_event SET "updatedAt" = $1 WHERE id = 'campus'`, edited); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE buzz_event SET "createdAt" = $1, "updatedAt" = NULL WHERE id = 'hosted'`, edited.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	got, err := Load(t.Context(), buzz.New(pool), now)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Event{}
	for _, e := range got {
		byID[e.ID] = e
	}
	if !byID["campus"].Reminder || byID["hosted"].Reminder || byID["points"].Reminder || byID["came"].Reminder {
		t.Errorf("reminders = campus %v, hosted %v, points %v, came %v; want true, false, false, false",
			byID["campus"].Reminder, byID["hosted"].Reminder, byID["points"].Reminder, byID["came"].Reminder)
	}
	// An instant is whole milliseconds, as a JavaScript Date has it.
	if want := time.Date(2026, 11, 20, 8, 30, 15, 999_000_000, time.UTC); !byID["campus"].ModifiedAt.Equal(want) {
		t.Errorf("campus modified at %v, want updatedAt %v", byID["campus"].ModifiedAt, want)
	}
	if want := edited.Add(-time.Hour).Truncate(time.Millisecond); !byID["hosted"].ModifiedAt.Equal(want) {
		t.Errorf("hosted modified at %v, want createdAt %v", byID["hosted"].ModifiedAt, want)
	}
}

func TestLoadTakesTheNext80UpcomingAndTheLast200Past(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'up' || lpad(n::text, 3, '0'), 'up', $1::timestamptz + n * interval '1 hour', 'U' || n, 'officer' FROM generate_series(1, 85) n`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'past' || lpad(n::text, 3, '0'), 'past', $1::timestamptz - interval '2 days' - n * interval '1 hour', 'P' || n, 'officer' FROM generate_series(1, 205) n`, now); err != nil {
		t.Fatal(err)
	}
	got, err := Load(t.Context(), buzz.New(pool), now)
	if err != nil {
		t.Fatal(err)
	}
	var up, past []string
	for _, e := range ids(got) {
		if strings.HasPrefix(e, "up") {
			up = append(up, e)
		} else {
			past = append(past, e)
		}
	}
	// The soonest 80 of the upcoming, and the latest 200 of the past.
	if len(up) != 80 || up[0] != "up001" || up[79] != "up080" {
		t.Errorf("upcoming = %d events from %s to %s, want up001 to up080", len(up), first(up), last(up))
	}
	if len(past) != 200 || past[0] != "past001" || past[199] != "past200" {
		t.Errorf("past = %d events from %s to %s, want past001 to past200", len(past), first(past), last(past))
	}
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func last(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

func TestLoadReturnsTheDatabaseErrorAndNoEvents(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	insertEvent(t, pool, "next", now.Add(24*time.Hour), false, 10, true)
	pool.Close()

	got, err := Load(t.Context(), buzz.New(pool), now)
	if err == nil || got != nil {
		t.Errorf("Load on a closed pool = %v, %v, want the error", got, err)
	}
}

func TestLoadOneReadsAnEventTheSiteShowsAndNoArchivedOneAndNoCode(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	insertUser(t, pool)
	day := 24 * time.Hour
	insertEvent(t, pool, "next", now.Add(2*day), false, 10, true)
	insertEvent(t, pool, "reminder", now.Add(3*day), false, 0, false)
	insertEvent(t, pool, "gone", now.Add(2*day), true, 10, true)
	q := buzz.New(pool)

	got, ok, err := LoadOne(t.Context(), q, "next")
	if err != nil || !ok {
		t.Fatalf("LoadOne(next) = %v, %t, %v", got, ok, err)
	}
	// It is the event Load reads for the feed, as one value.
	all, err := Load(t.Context(), q, now)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(all, func(e Event) bool { return e.ID == "next" }); i < 0 || all[i] != got {
		t.Errorf("LoadOne = %+v, the feed has %+v", got, all)
	}
	if r, ok, err := LoadOne(t.Context(), q, "reminder"); err != nil || !ok || !r.Reminder {
		t.Errorf("LoadOne(reminder) = %+v, %t, %v", r, ok, err)
	}
	for _, id := range []string{"gone", "nothing", ""} {
		if e, ok, err := LoadOne(t.Context(), q, id); ok || err != nil {
			t.Errorf("LoadOne(%q) = %+v, %t, %v, want none and no error", id, e, ok, err)
		}
	}
}

func TestLoadOneReturnsADatabaseErrorNotAnAbsence(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	pool.Close()
	if _, ok, err := LoadOne(t.Context(), buzz.New(pool), "next"); err == nil || ok {
		t.Errorf("LoadOne on a closed pool = %t, %v, want an error", ok, err)
	}
}
