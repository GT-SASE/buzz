package notify_test

import (
	"context"
	"errors"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// ports: tests/api/notify.test.ts "optedOutOf"
func TestOptedOutOf(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	for _, id := range []string{"a", "b", "c"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, id, id+"@gatech.edu"); err != nil {
			t.Fatal(err)
		}
	}
	// a: events off. b: elections off. c: everything on, which is no reason to keep a row.
	for _, row := range []struct {
		id              string
		event, election bool
	}{{"a", false, true}, {"b", true, false}, {"c", true, true}} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_notification_preference ("userId", "eventEmails", "electionEmails") VALUES ($1, $2, $3)`, row.id, row.event, row.election); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("returns the ids that turned the category off", func(t *testing.T) {
		for category, want := range map[notify.Category]string{notify.CategoryEvent: "a", notify.CategoryElection: "b"} {
			got, err := notify.OptedOutOf(t.Context(), q, category)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[want] {
				t.Errorf("%s: got %v, want only %s", category, got, want)
			}
		}
	})

	t.Run("treats a deployment without the preferences table as nobody opted out", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `DROP TABLE buzz_notification_preference`); err != nil {
			t.Fatal(err)
		}
		got, err := notify.OptedOutOf(t.Context(), q, notify.CategoryEvent)
		if err != nil || len(got) != 0 {
			t.Errorf("got %v, %v, want an empty set", got, err)
		}
	})

	t.Run("lets any other database error through", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := notify.OptedOutOf(ctx, q, notify.CategoryEvent); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the cancellation", err)
		}
	})
}
