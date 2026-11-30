package election_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// announceDeadline is the time the flow gives an announcement (10 s, in flow.go).
const announceDeadline = 10 * time.Second

// delayed is a mail transport that holds each send open and records the deadline
// its context had.
type delayed struct {
	mu        sync.Mutex
	deadlines []time.Time
}

func (d *delayed) Send(ctx context.Context, _ mail.Message) error {
	deadline, _ := ctx.Deadline()
	d.mu.Lock()
	d.deadlines = append(d.deadlines, deadline)
	d.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	return nil
}

func TestTheAnnouncementKeepsItsDeadlineFromTheFirstSendToTheLast(t *testing.T) {
	// The flow gives an announcement announceDeadline, and the sends outlive the
	// request but not that. Six members are two batches, 300 ms apart: every send
	// has the one deadline of the announcement. A send that began its own clock
	// would end later than the one before it, and the whole could run on past it.
	pool, _ := testdb.New(t)
	for i := range 6 {
		id := "m" + strconv.Itoa(i)
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, id, id+"@example.com"); err != nil {
			t.Fatal(err)
		}
		electiontest.CheckIn(t, pool, id, 1)
	}
	out := &delayed{}
	f := election.New(pool, election.NewAnnouncer(&notify.Notifier{Mail: &mail.Mailer{User: "chapter" + "@example.com", Transport: out}}, pool))
	start := time.Now()

	got := f.Announce(t.Context(), buzz.ElectionLockRow{ID: "e", Title: "Board", MinCheckIns: 1}, election.Voting, start)

	if got.Sent != 6 || len(out.deadlines) != 6 {
		t.Fatalf("notice %+v, %d sends, want 6", got, len(out.deadlines))
	}
	earliest, latest := slices.MinFunc(out.deadlines, time.Time.Compare), slices.MaxFunc(out.deadlines, time.Time.Compare)
	if latest.Sub(earliest) > 100*time.Millisecond {
		t.Errorf("the sends' deadlines are %v apart, want the one deadline of the announcement", latest.Sub(earliest))
	}
	if over := earliest.Sub(start); over > announceDeadline+time.Second || over < announceDeadline-time.Second {
		t.Errorf("the deadline is %v after the start, want about %v", over, announceDeadline)
	}
}
