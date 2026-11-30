// Package electiontest seeds elections for the tests of the flow and of
// ElectionService, straight into the tables: an officer's calls that create and
// approve them are not ported yet, and a test of the member side must not depend
// on them. It also holds the fake those tests give the flow: the sender that would
// email members, which sends nothing and records what it was asked to.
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
	// Phase is where it starts. Empty is nominating. A phase past nominating is
	// set directly: no voter list is frozen, as when a test sets one itself.
	Phase string
}

// Election is what was seeded: the ids, in the order of the spec.
type Election struct {
	ID         string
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
	var e Election
	one := func(dest *string, query string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), query, args...).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	one(&e.ID, `INSERT INTO buzz_election (year, title, phase, "opensAt", "minCheckIns")
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		terms.SchoolYear(time.Now()), s.Title, s.Phase, s.OpensAt, s.MinCheckIns)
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

// Announcement is what the fake sender was asked to send for one phase of one
// election, as the messages of the batches add up.
type Announcement struct {
	Title string
	Phase election.Phase
	// Stored is the election's phase in the database, read on another
	// connection as the first message was sent: the new phase when the flip had
	// committed, the old one when it had not.
	Stored string
	// Recipients are the ids mailed, in the order they were sent.
	Recipients []string
	// Posted is how many times the channel post was made.
	Posted int
}

// Sender records what a drain would have sent. It sends nothing: no email and no
// channel post. Its Out, Channel, Each and Slow are set before the first drain.
type Sender struct {
	pool *pgxpool.Pool
	mu   sync.Mutex
	// Calls is one entry for each phase of each title, in order of first message.
	Calls []Announcement
	// Out is the ids who switched election emails off.
	Out map[string]bool
	// Channel is what a post answers: "posted" when empty.
	Channel string
	// Failed makes every email count as failed rather than sent.
	Failed bool
	// Each runs before every batch of emails, with the ids in it, outside the lock.
	Each func(ctx context.Context, to []string)
	// Batches is the ids in each batch of emails, in order.
	Batches [][]string
	// Deadlines holds the time left on the context of each batch when it began.
	Deadlines []time.Duration
	// Ended is set when a batch began on a context that had already ended.
	Ended error
}

// NewSender reads the stored phases from pool.
func NewSender(pool *pgxpool.Pool) *Sender { return &Sender{pool: pool} }

func (s *Sender) entry(ctx context.Context, title string, phase election.Phase) *Announcement {
	for i := range s.Calls {
		if s.Calls[i].Title == title && s.Calls[i].Phase == phase {
			return &s.Calls[i]
		}
	}
	call := Announcement{Title: title, Phase: phase}
	_ = s.pool.QueryRow(ctx, `SELECT phase FROM buzz_election WHERE title = $1`, title).Scan(&call.Stored)
	s.Calls = append(s.Calls, call)
	return &s.Calls[len(s.Calls)-1]
}

// OptedOut is Out.
func (s *Sender) OptedOut(context.Context) (map[string]bool, error) { return s.Out, nil }

// Email records the batch, and counts all of it as sent unless Failed.
func (s *Sender) Email(ctx context.Context, title string, phase election.Phase, to []election.Recipient) (sent, failed int32) {
	ids := make([]string, len(to))
	for i, r := range to {
		ids[i] = r.ID
	}
	if s.Each != nil {
		s.Each(ctx, ids)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		s.Deadlines = append(s.Deadlines, time.Until(deadline))
	}
	if err := ctx.Err(); err != nil {
		s.Ended = err
	}
	s.Batches = append(s.Batches, ids)
	call := s.entry(ctx, title, phase)
	call.Recipients = append(call.Recipients, ids...)
	if s.Failed {
		return 0, int32(len(to)) //nolint:gosec // G115: a batch is five.
	}
	return int32(len(to)), 0 //nolint:gosec // G115: a batch is five.
}

// Post records the post and answers Channel.
func (s *Sender) Post(ctx context.Context, title string, phase election.Phase) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entry(ctx, title, phase).Posted++
	if s.Channel == "" {
		return "posted"
	}
	return s.Channel
}

// Count is how many announcements have been started.
func (s *Sender) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Calls)
}

// Mailed is how many times id was mailed, over every announcement.
func (s *Sender) Mailed(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	for _, c := range s.Calls {
		for _, r := range c.Recipients {
			if r == id {
				n++
			}
		}
	}
	return n
}
