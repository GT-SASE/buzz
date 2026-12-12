// ports: tests/web/announcement-banner.test.tsx "announcementFromRow", and the
// read of sites/web/src/data/announcement.ts
package public

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func row(title, description, body string, published bool) buzz.GetAnnouncementRow {
	return buzz.GetAnnouncementRow{
		Title: title, Description: description, Body: body, Published: published,
		UpdatedAt: time.Date(2026, 11, 20, 12, 0, 0, 123456789, time.UTC),
	}
}

func TestBannerMapsThePageRow(t *testing.T) {
	got := banner(row("  Spring kickoff is Thursday.  ", "See the calendar", "/events", true))
	if got.GetMessage() != "Spring kickoff is Thursday." || got.GetLinkLabel() != "See the calendar" || got.GetLinkHref() != "/events" {
		t.Errorf("banner = %v, want the trimmed message with its link", got)
	}
	// The version is the instant a JavaScript Date holds: whole milliseconds.
	if want := time.Date(2026, 11, 20, 12, 0, 0, 123000000, time.UTC); !got.GetUpdatedAt().AsTime().Equal(want) {
		t.Errorf("updatedAt = %v, want %v", got.GetUpdatedAt().AsTime(), want)
	}
}

func TestBannerIsOffWhenUnpublishedHoweverFullTheRowIs(t *testing.T) {
	if got := banner(row("Spring kickoff is Thursday.", "See the calendar", "/events", false)); got != nil {
		t.Errorf("banner = %v, want none", got)
	}
}

func TestBannerIsOffWhenTheMessageIsBlank(t *testing.T) {
	// JavaScript's trim drops a BOM and an ideographic space, and keeps a NEL.
	for message, off := range map[string]bool{"  ": true, "\ufeff\u3000\t\n": true, "\u0085": false} {
		if got := banner(row(message, "See the calendar", "/events", true)); (got == nil) != off {
			t.Errorf("banner of %q = %v, want off = %v", message, got, off)
		}
	}
}

func TestBannerDropsAHalfSetLink(t *testing.T) {
	for name, r := range map[string]buzz.GetAnnouncementRow{
		"no address":    row("Hi", "See the calendar", "  ", true),
		"no label":      row("Hi", "", "/events", true),
		"neither":       row("Hi", "", "", true),
		"a blank label": row("Hi", " \t", "/events", true),
	} {
		got := banner(r)
		if got == nil || got.LinkLabel != "" || got.LinkHref != "" {
			t.Errorf("%s: banner = %v, want the message and no link", name, got)
		}
	}
}

func announce(t *testing.T, pool *pgxpool.Pool) *buzzv1.PublicServiceAnnouncementResponse {
	t.Helper()
	res, err := New(pool, 0).Announcement(t.Context(), connect.NewRequest(&buzzv1.PublicServiceAnnouncementRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func TestAnnouncementReadsTheRowOfTheReservedSlug(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	if got := announce(t, pool); got.Banner != nil {
		t.Fatalf("with no row: %v, want no banner", got)
	}

	// The other pages are not the banner, whatever they say.
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_page (slug, title, published) VALUES ('about', 'About us', true)`); err != nil {
		t.Fatal(err)
	}
	if got := announce(t, pool); got.Banner != nil {
		t.Fatalf("with only another page: %v, want no banner", got)
	}

	if _, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_page (slug, title, description, body, published) VALUES ($1, ' Kickoff ', 'Calendar', '/events', true)`, announcement.Slug); err != nil {
		t.Fatal(err)
	}
	got := announce(t, pool).Banner
	if got.GetMessage() != "Kickoff" || got.GetLinkLabel() != "Calendar" || got.GetLinkHref() != "/events" || got.GetUpdatedAt() == nil {
		t.Fatalf("banner = %v, want Kickoff with its link and a version", got)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE buzz_page SET published = false WHERE slug = $1`, announcement.Slug); err != nil {
		t.Fatal(err)
	}
	if got := announce(t, pool); got.Banner != nil {
		t.Fatalf("after switching it off: %v, want no banner", got)
	}
}

// A database that fails is an error and never "no banner": the web does not
// cache a throw, and it would cache an empty answer for the hour.
func TestAnnouncementFailsWhenTheDatabaseDoes(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	pool.Close()
	if _, err := New(pool, 0).Announcement(t.Context(), connect.NewRequest(&buzzv1.PublicServiceAnnouncementRequest{})); err == nil {
		t.Fatal("a closed pool answered")
	}
}

// A service with a ttl keeps what it read, so the callers it serves see a write
// late, and one with none reads on every call and sees it at once.
func TestAnnouncementIsKeptForTheTTLAndReadAgainWithNone(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	call := func(s *Service) *buzzv1.Banner {
		t.Helper()
		res, err := s.Announcement(t.Context(), connect.NewRequest(&buzzv1.PublicServiceAnnouncementRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Banner
	}
	keeping, plain := New(pool, time.Hour), New(pool, 0)
	if call(keeping) != nil || call(plain) != nil {
		t.Fatal("with no row, a banner")
	}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_page (slug, title, published) VALUES ($1, 'Kickoff', true)`, announcement.Slug); err != nil {
		t.Fatal(err)
	}
	if got := call(keeping); got != nil {
		t.Errorf("after a write, a service with a ttl answered %v, want what it kept (none)", got)
	}
	if got := call(plain); got.GetMessage() != "Kickoff" {
		t.Errorf("after a write, a service with no ttl answered %v, want the new banner at once", got)
	}
}

// The caller sets its own deadline (Connect-Timeout-Ms) and may hang up. Neither
// reaches the query, which others may be waiting on: a caller that leaves while
// the query runs is answered with its own context's error, as Connect reports it,
// and the query goes on for the next caller.
func TestAnnouncementDoesNotFollowTheCallersContext(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_page (slug, title, published) VALUES ($1, 'Kickoff', true)`, announcement.Slug); err != nil {
		t.Fatal(err)
	}
	lock, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.WithoutCancel(t.Context())) }() // a no-op once rolled back below
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_page IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	svc := New(pool, time.Hour)
	call := func(ctx context.Context) (*connect.Response[buzzv1.PublicServiceAnnouncementResponse], error) {
		return svc.Announcement(ctx, connect.NewRequest(&buzzv1.PublicServiceAnnouncementRequest{}))
	}
	ctx, cancel := context.WithCancel(t.Context())
	left := make(chan error, 1)
	go func() {
		_, err := call(ctx)
		left <- err
	}()
	eventually(t, "the query to wait for the lock", func() bool {
		var n int
		err := pool.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity
			  WHERE datname = current_database() AND state = 'active' AND pid <> pg_backend_pid()
			    AND query ILIKE '%FROM buzz_page%'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n > 0
	})
	cancel()
	select {
	case err := <-left:
		if shown := rpc.Public(err); err == nil || shown.Code() != connect.CodeCanceled {
			t.Fatalf("the caller that hung up got %v, want Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the caller that hung up is still waiting for the query")
	}

	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	res, err := call(t.Context())
	if err != nil || res.Msg.GetBanner().GetMessage() != "Kickoff" {
		t.Fatalf("the next caller = %v, %v; want the banner the query read", res, err)
	}
}

// Callers that arrive while the query runs share it: with the table locked so the
// query waits, ten callers put one query on the database, however many they are.
// Not parallel: it waits a fixed 300 ms for the callers to join, which a loaded
// machine running other tests beside it could cut short.
func TestCallersShareOneQueryAtATime(t *testing.T) {
	pool, _ := testdb.New(t)
	lock, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.WithoutCancel(t.Context())) }() // a no-op once rolled back below
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_page IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	svc := New(pool, 0)
	const callers = 10
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			_, err := svc.Announcement(t.Context(), connect.NewRequest(&buzzv1.PublicServiceAnnouncementRequest{}))
			errs <- err
		})
	}

	// How many sessions are running the banner's query right now.
	waiting := func() int {
		var n int
		err := pool.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity
			  WHERE datname = current_database() AND state = 'active' AND pid <> pg_backend_pid()
			    AND query ILIKE '%FROM buzz_page%'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	deadline := time.Now().Add(10 * time.Second)
	for waiting() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the query never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // the rest of the callers have joined it by now
	if n := waiting(); n != 1 {
		t.Errorf("%d sessions run the query for %d callers, want 1", n, callers)
	}

	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a caller got %v, want the shared answer", err)
		}
	}
}

// Nothing an anonymous caller may read has a field that could hold what a member
// or an officer is trusted with, and a new method of the service is checked as
// it is added: this walks every message of every method.
func TestNoMessageOfPublicServiceHasAFieldForAPrivateValue(t *testing.T) {
	svc := buzzv1.File_buzz_v1_public_proto.Services().ByName("PublicService")
	if svc == nil || svc.Methods().Len() == 0 {
		t.Fatal("no PublicService in the contract")
	}
	forbidden := []string{"check_in", "key", "secret", "token", "password", "session", "email", "user_id", "member_id", "created_by", "role", "code"}
	seen := map[protoreflect.FullName]bool{}
	var walk func(method protoreflect.Name, md protoreflect.MessageDescriptor)
	walk = func(method protoreflect.Name, md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] {
			return
		}
		seen[md.FullName()] = true
		for i := range md.Fields().Len() {
			f := md.Fields().Get(i)
			for _, word := range forbidden {
				if strings.Contains(string(f.Name()), word) {
					t.Errorf("%s: %s.%s could hold a private value (%q)", method, md.FullName(), f.Name(), word)
				}
			}
			if f.Message() != nil {
				walk(method, f.Message())
			}
		}
	}
	for i := range svc.Methods().Len() {
		m := svc.Methods().Get(i)
		walk(m.Name(), m.Input())
		walk(m.Name(), m.Output())
	}
}

// With a member, a session, a draft page and an event with its check-in key all
// in the database, the answer holds none of them.
func TestAnnouncementReturnsNothingElseFromTheDatabase(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "zqxofficer", "SUPER_ADMIN")
	for _, q := range []string{
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('ZQXSESSION', 'zqxofficer', now() + interval '1 day')`,
		`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById") VALUES ('zqxevent', 'ZQXEVENT', now(), 'ZQXKEY27', 'zqxofficer')`,
		`INSERT INTO buzz_page (slug, title, body, published, "createdById") VALUES ('draft', 'ZQXDRAFT', 'ZQXBODY', false, 'zqxofficer')`,
		`INSERT INTO buzz_page (slug, title, description, body, published, "createdById") VALUES ('site-banner', 'Kickoff', 'Calendar', '/events', true, 'zqxofficer')`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	got := announce(t, pool)
	if got.Banner == nil {
		t.Fatal("the banner was not read, so this checks nothing")
	}
	text := strings.ToLower(protojson.Format(got))
	for _, secret := range []string{"zqx", "gatech.edu"} {
		if strings.Contains(text, secret) {
			t.Errorf("the answer holds %q: %s", secret, text)
		}
	}
}
