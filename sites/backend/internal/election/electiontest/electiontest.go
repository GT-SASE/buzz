// Package electiontest seeds elections for the tests of the flow and of
// ElectionService, straight into the tables: an officer's calls that create and
// approve them are not ported yet, and a test of the member side must not depend
// on them. It also holds the two fakes those tests give the flow: the announcer
// that would email members, which sends nothing, and the deferral that holds a
// task until the test says the response has gone out.
package electiontest

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Spec is an election to seed. The zero value is a nominating election called
// "Board" with one position, "President", and nobody running.
type Spec struct {
	Title string
	// Positions are the titles, in order. Empty is one position, "President".
	Positions []string
	// Candidates are user ids, approved for the first position.
	Candidates  []string
	MinCheckIns int
	OpensAt     *time.Time
	ClosesAt    *time.Time
	// Phase is where it starts. Empty is nominating. A phase past nominating is
	// set directly: no voter list is frozen, as when a test sets one itself.
	Phase string
}

// Election is what was seeded: the ids, in the order of the spec.
type Election struct {
	ID         string
	Title      string
	Positions  []string
	Candidates []string
}

// Elect seeds the election and returns its ids. It is a school-year election of
// today, which is what a member's call lists.
func Elect(t *testing.T, pool *pgxpool.Pool, s Spec) Election {
	t.Helper()
	if s.Title == "" {
		s.Title = "Board"
	}
	if len(s.Positions) == 0 {
		s.Positions = []string{"President"}
	}
	if s.MinCheckIns == 0 {
		s.MinCheckIns = 1
	}
	if s.Phase == "" {
		s.Phase = "nominating"
	}
	e := Election{Title: s.Title}
	one := func(dest *string, query string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), query, args...).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	one(&e.ID, `INSERT INTO buzz_election (year, title, phase, "opensAt", "closesAt", "minCheckIns")
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		terms.SchoolYear(time.Now()), s.Title, s.Phase, s.OpensAt, s.ClosesAt, s.MinCheckIns)
	for i, title := range s.Positions {
		var id string
		one(&id, `INSERT INTO buzz_election_position ("electionId", title, "sortOrder") VALUES ($1, $2, $3) RETURNING id`, e.ID, title, i)
		e.Positions = append(e.Positions, id)
	}
	for _, user := range s.Candidates {
		var id string
		one(&id, `INSERT INTO buzz_election_candidate ("positionId", "userId", statement, status)
			VALUES ($1, $2, $3, 'approved') RETURNING id`, e.Positions[0], user, "vote "+user)
		e.Candidates = append(e.Candidates, id)
	}
	return e
}

// seq numbers the check-in codes, which are unique.
var seq atomic.Int64

// organiser creates the events, so that deleting a member does not need the
// events they checked in to deleted first.
const organiser = "event-organiser"

// CheckIn gives the member n counted check-ins now, each at an event of its own.
func CheckIn(t *testing.T, pool *pgxpool.Pool, userID string, n int) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email, role) VALUES ($1, $2, 'ADMIN') ON CONFLICT DO NOTHING`, organiser, organiser+"@gatech.edu"); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		var event string
		err := pool.QueryRow(t.Context(), `INSERT INTO buzz_event (title, "startsAt", "checkInCode", "createdById")
			VALUES ($1, now(), $2, $3) RETURNING id`,
			fmt.Sprintf("GBM %s %d", userID, i), fmt.Sprintf("T%d", seq.Add(1)), organiser).Scan(&event)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned") VALUES ($1, $2, 10)`, event, userID); err != nil {
			t.Fatal(err)
		}
	}
}

// Announcement is one call of the fake announcer.
type Announcement struct {
	Title string
	Phase election.Phase
	// Stored is the election's phase in the database, read on another
	// connection as the announcement was made: the new phase when the flip had
	// committed, the old one when it had not.
	Stored string
	// Recipients are the ids the flow said the announcement is for.
	Recipients []string
}

// Announcer records what the flow would have announced. It sends nothing: no
// email and no channel post.
type Announcer struct {
	pool  *pgxpool.Pool
	mu    sync.Mutex
	Calls []Announcement
}

// NewAnnouncer reads the stored phases from pool.
func NewAnnouncer(pool *pgxpool.Pool) *Announcer { return &Announcer{pool: pool} }

// Phase records the announcement and answers a notice that counts its
// recipients as sent.
func (a *Announcer) Phase(ctx context.Context, title string, phase election.Phase, recipients func(context.Context) ([]election.Recipient, error)) election.Notice {
	call := Announcement{Title: title, Phase: phase}
	_ = a.pool.QueryRow(ctx, `SELECT phase FROM buzz_election WHERE title = $1`, title).Scan(&call.Stored)
	to, _ := recipients(ctx)
	for _, r := range to {
		call.Recipients = append(call.Recipients, r.ID)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Calls = append(a.Calls, call)
	return election.Notice{Sent: int32(len(to)), Channel: "posted"}
}

// Count is how many announcements have been made.
func (a *Announcer) Count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.Calls)
}

// Later holds what the flow defers until the response has gone out.
type Later struct {
	mu    sync.Mutex
	tasks []func()
}

// Defer is an election.Defer.
func (l *Later) Defer(task func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tasks = append(l.tasks, task)
}

// Pending is how many tasks are held.
func (l *Later) Pending() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.tasks)
}

// Run is the response going out: it runs the held tasks.
func (l *Later) Run() {
	l.mu.Lock()
	tasks := l.tasks
	l.tasks = nil
	l.mu.Unlock()
	for _, task := range tasks {
		task()
	}
}
