package event

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A member who is removed can hold seats at many full events, and the web waits
// 15 s for the answer: every promotion goes out under one budget, and each one
// that does not is logged, because the member holds a seat they do not know of.
func TestReleaseTellsThePromotedUnderOneBudgetAndLogsTheRest(t *testing.T) {
	f := setup(t)
	var logs bytes.Buffer
	f.svc.notify.Log = slog.New(slog.NewTextHandler(&logs, nil))
	f.svc.notify.Budget = 500 * time.Millisecond
	f.mail.hang = true
	events := []string{"one", "two", "three"}
	for _, id := range events {
		f.exec(`INSERT INTO buzz_event (id, title, "startsAt", "pointsValue", "checkInCode", "maxCheckIns", "createdById")
		        VALUES ($1::varchar, $1, $2, 1, 'K' || $1, 1, 'officer')`, id, clock.Add(2*day))
		f.exec(`INSERT INTO buzz_event_rsvp ("eventId", "userId") VALUES ($1, 'ada')`, id)
		f.exec(`INSERT INTO buzz_event_waitlist ("eventId", "userId") VALUES ($1, 'bob')`, id)
	}

	var after func(context.Context)
	err := pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) (err error) {
		after, err = f.svc.Release(t.Context(), tx, "ada")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	after(t.Context())
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("telling the promoted took %v, want about the budget", took)
	}
	if n := f.count(`SELECT count(*) FROM buzz_event_rsvp WHERE "userId" = 'bob'`); n != len(events) {
		t.Errorf("bob holds %d seats, want %d", n, len(events))
	}
	for _, id := range events {
		if !strings.Contains(logs.String(), "member=bob event="+id) {
			t.Errorf("nothing says bob was not told of the seat at %q", id)
		}
	}
}
