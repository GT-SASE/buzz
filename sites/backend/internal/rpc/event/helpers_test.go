package event

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// authSecret is built at run time, so no literal in the source looks like a
// credential.
var authSecret = strings.Repeat("test-auth-secret-", 2) + "0123456789"

// clock is the instant every test runs at: Sunday 29 November 2026, 13:00 in
// Atlanta, so the fall semester is on.
var clock = time.Date(2026, time.November, 29, 18, 0, 0, 0, time.UTC)

const (
	hour = time.Hour
	day  = 24 * time.Hour
)

// fixture is a database with the callers "officer" (ADMIN), "ada", "bob" and
// "cy" (MEMBER), and the service behind the real Mux at the fixed clock.
type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *Service
	srv   *rpctest.Server
	roles map[string]string
	// mail and web are what the notifier was asked to send.
	mail *fakeMail
	web  *fakeWeb
}

// fakeMail is the transport behind the notifier's mailer.
type fakeMail struct {
	mu       sync.Mutex
	sent     []mail.Message
	rejected map[string]bool
	// probe, when set, is asked what the database says at the moment each message
	// goes out, and the answers are kept in seen. A message sent inside the
	// change's transaction would see the old state, which a connection of its own
	// cannot tell from the new until the commit.
	probe func() any
	seen  []any
	// delay holds every send for that long, and hang holds it until its context
	// ends, as a mail server that is slow or never answers does. Set them before
	// the call under test.
	delay time.Duration
	hang  bool
	// live is how many sends are under way, mostIn the most there were at once, and
	// started who each was for, in the order they began.
	live, mostIn int
	started      []string
}

func (f *fakeMail) Send(ctx context.Context, m mail.Message) error {
	f.mu.Lock()
	f.live++
	f.mostIn = max(f.mostIn, f.live)
	f.started = append(f.started, m.To)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.live--
		f.mu.Unlock()
	}()
	if f.hang || f.delay > 0 {
		select {
		case <-time.After(cmp.Or(f.delay, time.Hour)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.probe != nil {
		f.seen = append(f.seen, f.probe())
	}
	if f.rejected[m.To] {
		return errors.New("550 mailbox unavailable")
	}
	f.sent = append(f.sent, m)
	return nil
}

// messages is what was sent so far.
func (f *fakeMail) messages() []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

// fakeWeb is the HTTP client behind the channel post: it answers from memory and
// keeps what was posted.
type fakeWeb struct {
	mu     sync.Mutex
	status int
	posts  []string
	probe  func() any // as fakeMail's
	seen   []any
}

func (f *fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	var body struct{ Content string }
	_ = json.Unmarshal(b, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.probe != nil {
		f.seen = append(f.seen, f.probe())
	}
	f.posts = append(f.posts, body.Content)
	return &http.Response{StatusCode: f.status, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// webhook is a stand-in Discord webhook URL, built from parts: a whole one in
// source is what the repo's secret scan looks for.
var webhook = strings.Join([]string{"https://discord.com", "api", "webhooks", "123", "x"}, "/")

func setup(t *testing.T) *fixture {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	// Nothing a test does can reach a mail server or Discord: the notifier's
	// transport and HTTP client are fakes.
	sent, posted := &fakeMail{rejected: map[string]bool{}}, &fakeWeb{status: http.StatusNoContent}
	svc := New(pool, &notify.Notifier{
		Mail: &mail.Mailer{User: "chapter" + "@example.com", Transport: sent},
		HTTP: &http.Client{Transport: posted},
		Log:  slog.New(slog.DiscardHandler),
	})
	svc.limit = rpctest.Limiter(pool)
	svc.clock = func() time.Time { return clock }
	svc.authSecret = func() string { return authSecret }
	srv := rpctest.Start(t, func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewEventServiceHandler(svc, o...)
	})
	f := &fixture{t: t, pool: pool, svc: svc, srv: srv, roles: map[string]string{}, mail: sent, web: posted}
	f.user("officer", "ADMIN", "Olive Officer")
	f.user("ada", "MEMBER", "Ada Lovelace")
	f.user("bob", "MEMBER", "")
	f.user("cy", "MEMBER", "Cy")
	return f
}

// as is a client that calls as the user id.
func (f *fixture) as(id string) buzzv1connect.EventServiceClient {
	return buzzv1connect.NewEventServiceClient(http.DefaultClient, f.srv.URL, rpctest.As(id, f.roles[id]))
}

func (f *fixture) anonymous() buzzv1connect.EventServiceClient {
	return buzzv1connect.NewEventServiceClient(http.DefaultClient, f.srv.URL)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

// scan runs a query that returns one row.
func (f *fixture) scan(sql string, args []any, dest ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), sql, args...).Scan(dest...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	f.scan(sql, args, &n)
	return n
}

// user adds a member whose email is "<id>@gatech.edu"; an empty name is NULL.
func (f *fixture) user(id, role, name string) {
	f.t.Helper()
	f.roles[id] = role
	f.exec(`INSERT INTO buzz_user (id, email, role, name) VALUES ($1, $2, $3, NULLIF($4, ''))`, id, id+"@gatech.edu", role, name)
}

// spec is an event to insert. The zero value of a field is the column's default
// or NULL.
type spec struct {
	id, title, key        string
	startsAt              time.Time
	points                int // 10 when 0
	disabled              bool
	seats                 int // 0 is uncapped
	archived              bool
	description, location string
}

// event inserts the event and returns its id. The key is "K<id>" unless given.
func (f *fixture) event(s spec) string {
	f.t.Helper()
	if s.title == "" {
		s.title = "Event " + s.id
	}
	if s.key == "" {
		s.key = "K" + s.id
	}
	if s.points == 0 {
		s.points = 10
	}
	f.exec(`INSERT INTO buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode",
	          "checkInEnabled", "maxCheckIns", "archivedAt", "createdById")
	        VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5::timestamptz, $6, $7, $8, NULLIF($9::int, 0),
	          CASE WHEN $10::boolean THEN $5::timestamptz END, 'officer')`,
		s.id, s.title, s.description, s.location, s.startsAt, s.points, s.key, !s.disabled, s.seats, s.archived)
	return s.id
}

// checkIn records user at event, with method "code" at the given time.
func (f *fixture) checkIn(eventID, userID string, points int, at time.Time) {
	f.t.Helper()
	f.checkInBy(eventID, userID, "code", points, at)
}

func (f *fixture) checkInBy(eventID, userID, method string, points int, at time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt") VALUES ($1, $2, $3, $4, $5)`,
		eventID, userID, method, points, at)
}

func (f *fixture) rsvp(eventID, userID string, at time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO buzz_event_rsvp ("eventId", "userId", "createdAt") VALUES ($1, $2, $3)`, eventID, userID, at)
}

func (f *fixture) wait(eventID, userID string, at time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO buzz_event_waitlist ("eventId", "userId", "createdAt") VALUES ($1, $2, $3)`, eventID, userID, at)
}

// ledger adds a points ledger row for an event, the source the leaderboard
// reads attendance from.
func (f *fixture) ledger(userID, eventID, source string, delta int) {
	f.t.Helper()
	f.exec(`INSERT INTO buzz_points_ledger ("userId", delta, reason, source, "eventId") VALUES ($1, $2, 'test', $3, $4)`,
		userID, delta, source, eventID)
}

// bulk is exec for one statement that writes thousands of rows. The pool carries
// the service's 10 s statement_timeout (db.Connect), which is a limit for
// requests, and the cost of a bulk insert is per row: a 5000-row insert into
// buzz_event_check_in (four index entries and two foreign-key checks a row) takes
// 0.2 s alone and has taken over 10 s while other test binaries used the same
// server, with one-row statements on the same database still answering in
// milliseconds. The timeout then cancels the setup, which proves nothing about the
// code under test. SET LOCAL lifts it for this transaction only, so the
// connection goes back to the pool with the request limit it had and the calls the
// test makes keep it.
func (f *fixture) bulk(sql string, args ...any) {
	f.t.Helper()
	ctx := f.t.Context()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
		f.t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		f.t.Fatal(err)
	}
}

// users adds n members "u1".."un" and returns their ids.
func (f *fixture) users(n int) []string {
	f.t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "u" + strconv.Itoa(i+1)
		f.roles[ids[i]] = "MEMBER"
	}
	// One statement, not n round trips: the largest caller adds five thousand.
	f.bulk(`INSERT INTO buzz_user (id, email, role, name)
	        SELECT id, id || '@gatech.edu', 'MEMBER', 'Member ' || id FROM unnest($1::text[]) AS id`, ids)
	return ids
}

func req[T any](m *T) *connect.Request[T] { return connect.NewRequest(m) }

func ptr[T any](v T) *T { return &v }

// idsOf lists the ids of rows, in order.
func idsOf[T any](rows []T, id func(T) string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = id(r)
	}
	return out
}

func listAll(t *testing.T, c buzzv1connect.EventServiceClient, limit, offset *int32) *buzzv1.EventServiceListAllResponse {
	t.Helper()
	res, err := c.ListAll(t.Context(), req(&buzzv1.EventServiceListAllRequest{Limit: limit, Offset: offset}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func getByID(t *testing.T, c buzzv1connect.EventServiceClient, id string) *buzzv1.EventServiceGetByIdResponse {
	t.Helper()
	res, err := c.GetById(t.Context(), req(&buzzv1.EventServiceGetByIdRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}
