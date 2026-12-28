// ports: tests/web/public-loaders.integration.test.ts, the cases of data/pages.ts,
// data/chapter-events.ts, data/committee-recruiting.ts and data/board.ts
package public

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The instant every test here reads at, in the chapter's fall semester.
var noon = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

// served is a Service over a fresh database that reads at noon and keeps nothing.
func served(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	s := New(pool, 0)
	s.now = func() time.Time { return noon }
	return s, pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// call is one method of the service, answered or failed the test.
func call[Req, Res any](t *testing.T, method func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), req *Req) *Res {
	t.Helper()
	res, err := method(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func pageOf(t *testing.T, s *Service, slug string) *buzzv1.PublicServicePageResponse_Page {
	t.Helper()
	return call(t, s.Page, &buzzv1.PublicServicePageRequest{Slug: slug}).Page
}

func redirectOf(t *testing.T, s *Service, slug string) string {
	t.Helper()
	return call(t, s.PageRedirect, &buzzv1.PublicServicePageRedirectRequest{Slug: slug}).TargetSlug
}

func seedPages(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_page (id, slug, title, description, body, published) VALUES
		('p-live', 'live-page', 'Live page', 'About it', 'Body text', true),
		('p-draft', 'draft-page', 'Draft page', '', '', false),
		('p-renamed', 'renamed-page', 'Renamed page', '', '', true),
		('p-banner', 'site-banner', 'Banner text', 'Read more', '/events', true)`)
	exec(t, pool, `INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ('old-address', 'p-renamed')`)
}

func TestPageServesAPublishedPageAndNoDraft(t *testing.T) {
	s, pool := served(t)
	seedPages(t, pool)
	// A row at a reserved slug, and one at the banner's: neither is a page.
	exec(t, pool, `INSERT INTO buzz_page (slug, title, published) VALUES ('about', 'Shadow', true)`)

	got := pageOf(t, s, "live-page")
	if got.GetTitle() != "Live page" || got.GetDescription() != "About it" || got.GetBody() != "Body text" {
		t.Errorf("page = %v, want the row as stored", got)
	}
	for _, slug := range []string{"draft-page", "never-was", "about", "site-banner", "Not A Slug", "", "a--b", strings.Repeat("a", 61)} {
		if p := pageOf(t, s, slug); p != nil {
			t.Errorf("Page(%q) = %v, want none", slug, p)
		}
	}
}

// A slug that cannot be a page's is answered without a query, so it costs the
// database nothing however many a caller sends.
func TestPageAndRedirectOfAnImpossibleSlugNeverReachTheDatabase(t *testing.T) {
	s, pool := served(t)
	pool.Close()
	for _, slug := range []string{"Not A Slug", "about", "site-banner", ""} {
		if p := pageOf(t, s, slug); p != nil {
			t.Errorf("Page(%q) = %v, want none", slug, p)
		}
		if to := redirectOf(t, s, slug); to != "" {
			t.Errorf("PageRedirect(%q) = %q, want none", slug, to)
		}
	}
	if got := call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: "not/an id"}).Event; got != nil {
		t.Errorf("Event of an id that cannot be one = %v, want none", got)
	}
}

func TestPageListIsThePublishedPagesBySlugAndNotTheBanner(t *testing.T) {
	s, pool := served(t)
	seedPages(t, pool)
	var slugs []string
	for _, p := range call(t, s.PageList, &buzzv1.PublicServicePageListRequest{}).Pages {
		slugs = append(slugs, p.Slug)
		if p.UpdatedAt == nil {
			t.Errorf("%s has no last edit", p.Slug)
		}
	}
	if want := []string{"live-page", "renamed-page"}; !slices.Equal(slugs, want) {
		t.Errorf("slugs = %v, want %v: the draft and the banner are not pages", slugs, want)
	}
}

func TestPageRedirectSendsAnOldAddressToThePagesCurrentOne(t *testing.T) {
	s, pool := served(t)
	seedPages(t, pool)
	if got := redirectOf(t, s, "old-address"); got != "renamed-page" {
		t.Errorf("old-address -> %q, want renamed-page", got)
	}
	// A slug no page owns and no redirect names, and one that is reserved.
	for _, slug := range []string{"never-was", "about"} {
		if got := redirectOf(t, s, slug); got != "" {
			t.Errorf("%s -> %q, want none", slug, got)
		}
	}
	// A live page owns its own slug, so nothing redirects away from it.
	exec(t, pool, `INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ('live-page', 'p-renamed')`)
	if got := redirectOf(t, s, "live-page"); got != "" {
		t.Errorf("live-page -> %q, want none: a live page owns it", got)
	}
	// A page that is a draft again is nowhere to go, and a row that names its own
	// page's slug is not a redirect.
	exec(t, pool, `UPDATE buzz_page SET published = false WHERE id = 'p-renamed'`)
	if got := redirectOf(t, s, "old-address"); got != "" {
		t.Errorf("old-address of a draft -> %q, want none", got)
	}
	exec(t, pool, `UPDATE buzz_page SET published = true WHERE id = 'p-renamed'`)
	exec(t, pool, `INSERT INTO buzz_page_redirect ("fromSlug", "pageId") VALUES ('renamed-page', 'p-renamed')`)
	if got := redirectOf(t, s, "renamed-page"); got != "" {
		t.Errorf("renamed-page -> %q, want none", got)
	}
}

// Before the migration that made it, nothing redirects: as the web read it, not
// an error. Any other failure is one.
func TestPageRedirectWithoutItsTableIsNoneAndAFailedDatabaseIsAnError(t *testing.T) {
	s, pool := served(t)
	exec(t, pool, `DROP TABLE buzz_page_redirect`)
	if got := redirectOf(t, s, "old-address"); got != "" {
		t.Errorf("with no table -> %q, want none", got)
	}
	pool.Close()
	if _, err := s.PageRedirect(t.Context(), connect.NewRequest(&buzzv1.PublicServicePageRedirectRequest{Slug: "old-address"})); err == nil {
		t.Error("a closed pool answered")
	}
}

func eventsOf(es []*buzzv1.PublicEvent) []string {
	ids := make([]string, len(es))
	for i, e := range es {
		ids[i] = e.Id
	}
	return ids
}

func TestCalendarSettlesAfterADayAndSkipsArchivedEvents(t *testing.T) {
	s, pool := served(t)
	seedOfficer(t, pool)
	hour := time.Hour
	exec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt", "pointsValue", "checkInEnabled", "createdAt", "updatedAt") VALUES
		('later',    'Later',          $1, 'ZQXKEY01', 'officer', null,  10, true,  $1, null),
		('soon',     'Soon',           $2, 'ZQXKEY02', 'officer', null,  10, true,  $2, $5),
		('settling', 'Day-old minus',  $3, 'ZQXKEY03', 'officer', null,  10, true,  $3, null),
		('settled',  'Day-old plus',   $4, 'ZQXKEY04', 'officer', null,  10, true,  $4, null),
		('archived', 'Archived',       $2, 'ZQXKEY05', 'officer', now(), 10, true,  $2, null),
		('old',      'Old reminder',   $6, 'ZQXKEY06', 'officer', null,  0,  false, $6, null),
		('free',     'Free but check-in', $7, 'ZQXKEY07', 'officer', null, 0, true, $7, null),
		('came',     'Closed since',   $8, 'ZQXKEY08', 'officer', null,  0,  false, $8, null)`,
		noon.Add(72*hour), noon.Add(3*hour), noon.Add(-23*hour), noon.Add(-25*hour), noon.Add(-time.Minute), noon.Add(-30*24*hour), noon.Add(-31*24*hour), noon.Add(-32*24*hour))
	exec(t, pool, `INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned") VALUES ('came', 'officer', 'manual', 0)`)

	got := call(t, s.Calendar, &buzzv1.PublicServiceCalendarRequest{})
	if want := []string{"settling", "soon", "later"}; !slices.Equal(eventsOf(got.Upcoming), want) {
		t.Errorf("upcoming = %v, want %v, soonest first, an event a day old and less still here", eventsOf(got.Upcoming), want)
	}
	if want := []string{"settled", "old", "free", "came"}; !slices.Equal(eventsOf(got.Past), want) {
		t.Errorf("past = %v, want %v, latest first and no archived event", eventsOf(got.Past), want)
	}

	byID := map[string]*buzzv1.PublicEvent{}
	for _, e := range append(slices.Clone(got.Upcoming), got.Past...) {
		byID[e.Id] = e
	}
	if e := byID["later"]; e.GetTitle() != "Later" || e.Reminder || e.Description != nil || e.Location != nil {
		t.Errorf("later = %v, want a plain event with no description or location", e)
	}
	if !byID["old"].GetReminder() {
		t.Error("an event with no points and no check-in is a reminder")
	}
	if byID["free"].GetReminder() {
		t.Error("an event with no points but a check-in is not a reminder")
	}
	if byID["came"].GetReminder() {
		t.Error("an event somebody checked in to is not a reminder")
	}
	// The row's last write, or its creation when nobody has edited it.
	if want := noon.Add(-time.Minute); !byID["soon"].ModifiedAt.AsTime().Equal(want) {
		t.Errorf("soon.modifiedAt = %v, want its updatedAt %v", byID["soon"].ModifiedAt.AsTime(), want)
	}
	if want := noon.Add(72 * hour); !byID["later"].ModifiedAt.AsTime().Equal(want) {
		t.Errorf("later.modifiedAt = %v, want its createdAt %v", byID["later"].ModifiedAt.AsTime(), want)
	}
	if text := protojson.Format(got); strings.Contains(text, "ZQXKEY") {
		t.Errorf("the calendar holds a check-in code: %s", text)
	}
}

func TestCalendarKeepsTheNewestRowsUpToItsCaps(t *testing.T) {
	s, pool := served(t)
	seedOfficer(t, pool)
	exec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'u' || n, 'Upcoming', $1::timestamptz + n * interval '1 hour', 'ZQX' || n, 'officer' FROM generate_series(1, $2) n`,
		noon, upcomingLimit+5)
	exec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
		SELECT 'p' || n, 'Past', $1::timestamptz - interval '2 days' - n * interval '1 hour', 'ZQY' || n, 'officer' FROM generate_series(1, $2) n`,
		noon, pastLimit+5)
	got := call(t, s.Calendar, &buzzv1.PublicServiceCalendarRequest{})
	if len(got.Upcoming) != upcomingLimit || got.Upcoming[0].Id != "u1" {
		t.Errorf("upcoming = %d rows from %s, want %d from the soonest", len(got.Upcoming), got.Upcoming[0].Id, upcomingLimit)
	}
	if len(got.Past) != pastLimit || got.Past[0].Id != "p1" {
		t.Errorf("past = %d rows from %s, want %d from the latest", len(got.Past), got.Past[0].Id, pastLimit)
	}
}

func TestEventIsAnyEventOfTheCalendarEvenAPastOneAndNothingArchived(t *testing.T) {
	s, pool := served(t)
	seedOfficer(t, pool)
	exec(t, pool, `INSERT INTO buzz_event (id, title, description, location, "startsAt", "checkInCode", "createdById", "archivedAt") VALUES
		('live', 'Live event', 'Come', 'CULC', $1, 'ZQXKEY01', 'officer', null),
		('gone', 'Archived event', null, null, $1, 'ZQXKEY02', 'officer', now()),
		('old_1-x', 'Years ago', null, null, $2, 'ZQXKEY03', 'officer', null)`, noon.Add(72*time.Hour), noon.AddDate(-3, 0, 0))
	event := func(id string) *buzzv1.PublicEvent {
		return call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: id}).Event
	}
	if e := event("live"); e.GetTitle() != "Live event" || e.GetDescription() != "Come" || e.GetLocation() != "CULC" {
		t.Errorf("live = %v", e)
	}
	if e := event("old_1-x"); e.GetTitle() != "Years ago" {
		t.Errorf("a past event = %v, want it: the archive links to it", e)
	}
	for _, id := range []string{"gone", "missing", "not/an id", "", strings.Repeat("a", 256)} {
		if e := event(id); e != nil {
			t.Errorf("Event(%q) = %v, want none", id, e)
		}
	}
}

func seedCycle(t *testing.T, pool *pgxpool.Pool, id, created, closes string, committees ...string) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_committee_cycle (id, "createdAt", "closesAt", committees) VALUES ($1, $2, $3, $4)`, id, created, closes, committees)
}

func recruiting(t *testing.T, s *Service) *buzzv1.PublicServiceRecruitingResponse_Cycle {
	t.Helper()
	return call(t, s.Recruiting, &buzzv1.PublicServiceRecruitingRequest{}).Cycle
}

func TestRecruitingFindsTheOpenCycleWithItsCommittees(t *testing.T) {
	s, pool := served(t)
	if got := recruiting(t, s); got != nil {
		t.Fatalf("with no cycle: %v, want none", got)
	}
	// Listed out of order, with one the site has no committee for: the site's
	// order, and only its committees.
	seedCycle(t, pool, "fall-2026", "2026-08-15T16:00:00Z", "2026-09-10T04:00:00Z", "website", "bogus", "events")

	got := recruiting(t, s)
	if got.GetId() != "fall-2026" || got.GetLabel() != "Fall 2026" || !got.ClosesAt.AsTime().Equal(time.Date(2026, 9, 10, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("cycle = %v, want fall-2026 closing September 10", got)
	}
	if want := []buzzv1.CommitteeId{buzzv1.CommitteeId_COMMITTEE_ID_EVENTS, buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE}; !slices.Equal(got.Committees, want) {
		t.Errorf("committees = %v, want %v", got.Committees, want)
	}

	// Closed, it is still the semester's cycle: the page shows its result, and the
	// close instant is how the caller knows.
	s.now = func() time.Time { return time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC) }
	if got := recruiting(t, s); got.GetId() != "fall-2026" || !got.ClosesAt.AsTime().Before(s.now()) {
		t.Errorf("after it closed: %v, want fall-2026 with a close instant in the past", got)
	}
	// The next semester has no cycle of its own.
	s.now = func() time.Time { return time.Date(2027, 2, 1, 12, 0, 0, 0, time.UTC) }
	if got := recruiting(t, s); got != nil {
		t.Errorf("in spring: %v, want none", got)
	}
}

// A spring cycle opened in December is current on both sides of January 1, and
// the newest open one wins.
func TestRecruitingPrefersTheNewestOpenCycle(t *testing.T) {
	s, pool := served(t)
	seedCycle(t, pool, "fall-2026", "2026-08-15T16:00:00Z", "2027-01-15T05:00:00Z", "events")
	seedCycle(t, pool, "spring-2027", "2026-12-20T17:00:00Z", "2027-01-31T05:00:00Z", "treasury")
	for _, now := range []string{"2026-12-21T17:00:00Z", "2027-01-02T17:00:00Z"} {
		at, err := time.Parse(time.RFC3339, now)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return at }
		if got := recruiting(t, s); got.GetId() != "spring-2027" || got.GetLabel() != "Spring 2027" {
			t.Errorf("at %s: %v, want spring-2027", now, got)
		}
	}
}

// Only the newest few cycles are read: an older one is never current, whatever
// it is named.
func TestRecruitingReadsTheNewestFourCycles(t *testing.T) {
	s, pool := served(t)
	seedCycle(t, pool, "fall-2026", "2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z", "events")
	for i := range recentCycles {
		seedCycle(t, pool, fmt.Sprintf("spring-%d", 2030+i), fmt.Sprintf("2026-0%d-01T00:00:00Z", i+2), fmt.Sprintf("2026-0%d-02T00:00:00Z", i+2), "events")
	}
	if got := recruiting(t, s); got != nil {
		t.Errorf("= %v, want none: the one named for this semester is the fifth newest", got)
	}
}

// seedElection makes a published election with a President and a Treasurer
// seat, in the position order the page lists them.
func seedElection(t *testing.T, pool *pgxpool.Pool, phase string) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_user (id, email, name) VALUES ('winner', 'zqxwinner@example.test', 'Winner'), ('runner-up', 'zqxrunner@example.test', 'Runner Up'), ('nobody', 'zqxnobody@example.test', null)`)
	exec(t, pool, `INSERT INTO buzz_election (id, year, title, phase) VALUES ('e', '9999-9999', 'Board', $1)`, phase)
	exec(t, pool, `INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ('president', 'e', 'President', 0), ('treasurer', 'e', 'Treasurer', 1)`)
	exec(t, pool, `INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES
		('c-winner', 'president', 'winner', 's', 'approved'),
		('c-runner', 'president', 'runner-up', 's', 'approved'),
		('c-pending', 'treasurer', 'nobody', 'ZQXSTATEMENT', 'pending')`)
	exec(t, pool, `INSERT INTO buzz_election_ballot (id, "positionId", "candidateId") VALUES
		('b1', 'president', 'c-winner'), ('b2', 'president', 'c-winner'), ('b3', 'president', 'c-runner')`)
	exec(t, pool, `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('winner', 'image/webp', 3, 'AAEC', 'photo-etag')`)
}

func boardOf(t *testing.T, s *Service) *buzzv1.PublicServiceBoardResponse {
	t.Helper()
	return call(t, s.Board, &buzzv1.PublicServiceBoardRequest{})
}

func TestBoardIsTheLatestPublishedElectionsWinnersTopVoteGetterHoldsTheSeat(t *testing.T) {
	s, pool := served(t)
	seedElection(t, pool, "published")
	got := boardOf(t, s)
	want := &buzzv1.PublicServiceBoardResponse{Published: true, Seats: []*buzzv1.PublicServiceBoardResponse_Seat{
		{Position: "President", Name: "Winner", PhotoUrl: "/board/photo/winner?v=photo-etag"},
		// Nobody voted, and the only candidate is not approved: an open seat.
		{Position: "Treasurer"},
	}}
	if !proto.Equal(got, want) {
		t.Errorf("board = %v, want %v", got, want)
	}

	// Everyone tied at the top shares the seat; one with no photo has no address,
	// and one with no name is an officer.
	exec(t, pool, `INSERT INTO buzz_election_ballot (id, "positionId", "candidateId") VALUES ('b4', 'president', 'c-runner')`)
	exec(t, pool, `UPDATE buzz_user SET name = null WHERE id = 'runner-up'`)
	var shared []string
	for _, seat := range boardOf(t, s).Seats {
		if seat.Position == "President" {
			shared = append(shared, seat.Name+"|"+seat.PhotoUrl)
		}
	}
	if want := []string{"Winner|/board/photo/winner?v=photo-etag", "Officer|"}; !slices.Equal(shared, want) {
		t.Errorf("President seats = %q, want %q", shared, want)
	}
}

// Seated is the board's holders and nobody else: the winner, and everyone tied at
// the top, hold a seat; a runner-up, a candidate who was not approved, a member
// who stood for nothing, an empty id and a board that is not published do not.
// A board that cannot be read is an error, not an empty board.
func TestSeatedIsWhoHoldsASeatOnTheBoard(t *testing.T) {
	s, pool := served(t)
	seated := func(id string) bool {
		t.Helper()
		got, err := s.Seated(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	seedElection(t, pool, "voting")
	if seated("winner") {
		t.Error("winner is seated while the election is still voting")
	}
	exec(t, pool, `UPDATE buzz_election SET phase = 'published'`)
	for id, want := range map[string]bool{"winner": true, "runner-up": false, "nobody": false, "stranger": false, "": false} {
		if got := seated(id); got != want {
			t.Errorf("seated(%q) = %v, want %v", id, got, want)
		}
	}
	exec(t, pool, `INSERT INTO buzz_election_ballot (id, "positionId", "candidateId") VALUES ('b4', 'president', 'c-runner')`)
	if !seated("runner-up") || !seated("winner") {
		t.Error("everyone tied at the top holds the seat")
	}

	exec(t, pool, `DROP TABLE buzz_election CASCADE`)
	if _, err := s.Seated(t.Context(), "winner"); err == nil {
		t.Error("an unreadable board answered, want an error")
	}
}

// Board and Seated read the board once between them, however many ask: a page of
// photos asks Seated for each, and the page itself asks Board.
func TestSeatedAndBoardShareOneReadOfTheBoard(t *testing.T) {
	pool, _ := testdb.New(t)
	s := New(pool, time.Minute)
	seedElection(t, pool, "published")
	if _, err := s.Board(t.Context(), connect.NewRequest(&buzzv1.PublicServiceBoardRequest{})); err != nil {
		t.Fatal(err)
	}
	// Nothing the database holds can change the answers now: they come from the memo.
	exec(t, pool, `DROP TABLE buzz_election CASCADE`)
	if got, err := s.Seated(t.Context(), "winner"); err != nil || !got {
		t.Errorf("Seated after Board = %v, %v, want true from the read Board made", got, err)
	}
	if got, err := s.Seated(t.Context(), "runner-up"); err != nil || got {
		t.Errorf("Seated(runner-up) = %v, %v, want false", got, err)
	}
}

// SeatedNow answers from the database as it is (but for a no, which it keeps a
// moment for the id), where Seated answers from the read the memo kept: a seat
// given since that read is held for the one and not for the other, and asking does
// not change what the other says.
func TestSeatedNowReadsTheBoardAsItIsAndLeavesTheKeptAnswerAlone(t *testing.T) {
	pool, _ := testdb.New(t)
	s := New(pool, time.Hour)
	seedElection(t, pool, "published")
	if got, err := s.Seated(t.Context(), "winner"); err != nil || !got {
		t.Fatalf("Seated(winner) = %v, %v, want true", got, err)
	}
	// The memo holds the board as it was; "nobody" takes the President's seat
	// after it, in an election of that one seat.
	exec(t, pool, `INSERT INTO buzz_election (id, year, title, phase) VALUES ('later', '9999-9999', 'Board', 'published')`)
	exec(t, pool, `INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ('chair', 'later', 'President', 0)`)
	exec(t, pool, `INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ('c-later', 'chair', 'nobody', 's', 'approved')`)
	exec(t, pool, `INSERT INTO buzz_election_ballot (id, "positionId", "candidateId") VALUES ('b-later', 'chair', 'c-later')`)

	for id, want := range map[string]bool{"nobody": true, "winner": false, "runner-up": false, "": false} {
		if got, err := s.SeatedNow(t.Context(), id); err != nil || got != want {
			t.Errorf("SeatedNow(%q) = %v, %v, want %v", id, got, err, want)
		}
	}
	for id, want := range map[string]bool{"nobody": false, "winner": true} {
		if got, err := s.Seated(t.Context(), id); err != nil || got != want {
			t.Errorf("Seated(%q) after SeatedNow = %v, %v, want %v (the kept board)", id, got, err, want)
		}
	}

	exec(t, pool, `DROP TABLE buzz_election CASCADE`)
	// A no is kept for a moment per id, and a yes is not: the id that was asked and
	// refused is answered from what was kept, and the others read the board.
	if got, err := s.SeatedNow(t.Context(), "winner"); err != nil || got {
		t.Errorf("SeatedNow(winner) = %v, %v with the board gone, want the kept no", got, err)
	}
	for _, id := range []string{"nobody", "stranger"} {
		if _, err := s.SeatedNow(t.Context(), id); err == nil {
			t.Errorf("an unreadable board answered SeatedNow(%q), want an error: nothing kept for it", id)
		}
	}
}

func TestBoardSaysWhenNoElectionIsPublishedAndKeepsAnEmptyOneApart(t *testing.T) {
	s, pool := served(t)
	if got := boardOf(t, s); got.Published || len(got.Seats) != 0 {
		t.Errorf("with no election: %v, want unpublished and no seats", got)
	}
	seedElection(t, pool, "voting")
	if got := boardOf(t, s); got.Published || len(got.Seats) != 0 {
		t.Errorf("with an election still voting: %v, want unpublished and no seats", got)
	}
	exec(t, pool, `UPDATE buzz_election SET phase = 'published'`)
	exec(t, pool, `DELETE FROM buzz_election_ballot`)
	exec(t, pool, `DELETE FROM buzz_election_candidate`)
	exec(t, pool, `DELETE FROM buzz_election_position`)
	if got := boardOf(t, s); !got.Published || len(got.Seats) != 0 {
		t.Errorf("with a published election of no positions: %v, want published and no seats", got)
	}
}

// Each method fails when the database does, and none answers as if there were
// nothing: the web caches an answer, and never a throw.
func TestEveryReadFailsWhenTheDatabaseDoes(t *testing.T) {
	s, pool := served(t)
	pool.Close()
	ctx := t.Context()
	for name, err := range map[string]error{
		"Page":       second(s.Page(ctx, connect.NewRequest(&buzzv1.PublicServicePageRequest{Slug: "live-page"}))),
		"PageList":   second(s.PageList(ctx, connect.NewRequest(&buzzv1.PublicServicePageListRequest{}))),
		"PageRedir":  second(s.PageRedirect(ctx, connect.NewRequest(&buzzv1.PublicServicePageRedirectRequest{Slug: "old-address"}))),
		"Calendar":   second(s.Calendar(ctx, connect.NewRequest(&buzzv1.PublicServiceCalendarRequest{}))),
		"Event":      second(s.Event(ctx, connect.NewRequest(&buzzv1.PublicServiceEventRequest{Id: "live"}))),
		"Recruiting": second(s.Recruiting(ctx, connect.NewRequest(&buzzv1.PublicServiceRecruitingRequest{}))),
		"Board":      second(s.Board(ctx, connect.NewRequest(&buzzv1.PublicServiceBoardRequest{}))),
	} {
		if err == nil {
			t.Errorf("%s answered from a closed pool", name)
		}
	}
}

func second[T any](_ T, err error) error { return err }

// seedOfficer is the author the events and pages below name.
func seedOfficer(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_user (id, email, role) VALUES ('officer', 'zqxofficer@example.test', 'SUPER_ADMIN')`)
}

// What is private sits in the database under names no title could be mistaken
// for: a check-in key, a session, an email, a draft, an archived event, a pending
// candidate, an applicant's notes. Every method is asked about all of it, and
// not one answer holds any.
func TestNoAnswerHoldsAnythingPrivate(t *testing.T) {
	s, pool := served(t)
	seedOfficer(t, pool)
	seedElection(t, pool, "published")
	exec(t, pool, `INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('ZQXSESSION', 'officer', now() + interval '1 day')`)
	exec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt") VALUES
		('openevent', 'Open', $1, 'ZQXKEY27', 'officer', null), ('goneevent', 'ZQXARCHIVED', $1, 'ZQXKEY28', 'officer', now())`, noon.Add(time.Hour))
	exec(t, pool, `INSERT INTO buzz_page (slug, title, description, body, published, "createdById") VALUES
		('open-page', 'Open page', '', 'Open body', true, 'officer'), ('draft-page', 'ZQXDRAFT', 'ZQXDRAFT', 'ZQXDRAFT', false, 'officer')`)
	exec(t, pool, `INSERT INTO buzz_committee_cycle (id, "closesAt", "createdById") VALUES ('fall-2026', $1, 'officer')`, noon.Add(time.Hour))

	var answers []proto.Message
	answers = append(answers,
		call(t, s.Announcement, &buzzv1.PublicServiceAnnouncementRequest{}),
		call(t, s.Page, &buzzv1.PublicServicePageRequest{Slug: "open-page"}),
		call(t, s.Page, &buzzv1.PublicServicePageRequest{Slug: "draft-page"}),
		call(t, s.PageList, &buzzv1.PublicServicePageListRequest{}),
		call(t, s.PageRedirect, &buzzv1.PublicServicePageRedirectRequest{Slug: "draft-page"}),
		call(t, s.Calendar, &buzzv1.PublicServiceCalendarRequest{}),
		call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: "openevent"}),
		call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: "goneevent"}),
		call(t, s.Recruiting, &buzzv1.PublicServiceRecruitingRequest{}),
		call(t, s.Board, &buzzv1.PublicServiceBoardRequest{}),
	)
	// The reads that must have found something, so this is not checking empty answers.
	if a := answers[1].(*buzzv1.PublicServicePageResponse); a.Page == nil {
		t.Fatal("the open page was not read")
	}
	if a := answers[6].(*buzzv1.PublicServiceEventResponse); a.Event == nil {
		t.Fatal("the open event was not read")
	}
	if a := answers[9].(*buzzv1.PublicServiceBoardResponse); len(a.Seats) == 0 {
		t.Fatal("the board was not read")
	}
	for _, a := range answers {
		text := strings.ToLower(protojson.Format(a))
		for _, private := range []string{"zqx", "gatech.edu", "example.test"} {
			if strings.Contains(text, private) {
				t.Errorf("%T holds %q: %s", a, private, text)
			}
		}
	}
}

// The check-in key is a bearer credential: no query of this service names the
// column, and none selects "every column" and so would come to.
func TestNoPublicQueryNamesTheCheckInKeyOrSelectsEveryColumn(t *testing.T) {
	src, err := os.ReadFile("../../../db/queries/buzz/public.sql") //nolint:gosec // G304: the one file this service's queries are in.
	if err != nil {
		t.Fatal(err)
	}
	sql := regexp.MustCompile(`(?m)--.*$`).ReplaceAllString(string(src), "")
	if len(regexp.MustCompile(`(?m)^SELECT\b`).FindAllString(sql, -1)) < 5 {
		t.Fatalf("found too few queries in public.sql: the check reads nothing")
	}
	for _, word := range []string{"checkInCode", "check_in_code"} {
		if strings.Contains(sql, word) {
			t.Errorf("public.sql names %s", word)
		}
	}
	if star := regexp.MustCompile(`(?i)(\bSELECT|,)\s*(\w+\.)?\*|\w\.\*`).FindString(sql); star != "" {
		t.Errorf("public.sql selects every column (%q): name them", star)
	}
}

// A slug or an id nobody has is a key a caller made up: asked about, it is read
// and answered, and not kept, so the memo of a real page stays where it is.
func TestMissesAreNotKeptAndARealPageStays(t *testing.T) {
	_, pool := served(t)
	seedPages(t, pool)
	seedOfficer(t, pool)
	exec(t, pool, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById") VALUES ('real-event', 'Real', now(), 'ZQXKEY01', 'officer')`)
	s := New(pool, time.Hour)
	if pageOf(t, s, "live-page") == nil || call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: "real-event"}).Event == nil {
		t.Fatal("the real page and event were not read")
	}
	for i := range 30 {
		if p := pageOf(t, s, fmt.Sprintf("nobody-%d", i)); p != nil {
			t.Fatalf("a made-up slug found %v", p)
		}
		if to := redirectOf(t, s, fmt.Sprintf("nobody-%d", i)); to != "" {
			t.Fatalf("a made-up slug redirects to %q", to)
		}
		if e := call(t, s.Event, &buzzv1.PublicServiceEventRequest{Id: fmt.Sprintf("nobody-%d", i)}).Event; e != nil {
			t.Fatalf("a made-up id found %v", e)
		}
	}
	if n := len(s.page.memos); n != 1 {
		t.Errorf("%d page memos after 30 misses, want only the real page's", n)
	}
	if n := len(s.redirect.memos) + len(s.event.memos); n != 1 {
		t.Errorf("%d redirect and event memos after 30 misses, want only the real event's", n)
	}
}

// Two visitors who open two different pages that nobody has read lately, at the
// same moment, both get theirs. Nothing is kept, so each round reads both again,
// and a read refused for a slot the other holds fails the round.
func TestTwoColdPagesAskedAtOnceAreBothServed(t *testing.T) {
	s, pool := served(t)
	seedPages(t, pool)
	for round := range 50 {
		start := make(chan struct{})
		slugs := []string{"live-page", "renamed-page"}
		answers := make([]*buzzv1.PublicServicePageResponse_Page, len(slugs))
		errs := make([]error, len(slugs))
		var wg sync.WaitGroup
		for i, slug := range slugs {
			wg.Go(func() {
				<-start
				res, err := s.Page(t.Context(), connect.NewRequest(&buzzv1.PublicServicePageRequest{Slug: slug}))
				if err == nil {
					answers[i] = res.Msg.GetPage()
				}
				errs[i] = err
			})
		}
		close(start)
		wg.Wait()
		for i, slug := range slugs {
			if errs[i] != nil || answers[i] == nil {
				t.Fatalf("round %d: Page(%q) = %v, %v; want the page, as both were asked for at once", round, slug, answers[i], errs[i])
			}
		}
	}
}
