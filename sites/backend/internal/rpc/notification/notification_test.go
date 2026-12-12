// ports: tests/api/notification-router.test.ts
// ports: tests/integration/notifications.integration.test.ts (describe "preferences";
// "read back per category as the members who turned it off" tests optedOutOf
// in notify.ts and moves with internal/notify)
package notification

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	svc := New(pool)
	svc.limit = rpctest.Limiter(pool)
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewNotificationServiceHandler(svc, opts...)
	})
	return rig{pool, srv}
}

// as is a client for the member id, who exists.
func (r rig) as(t *testing.T, id string) buzzv1connect.NotificationServiceClient {
	t.Helper()
	rpctest.User(t, r.pool, id, "MEMBER")
	return buzzv1connect.NewNotificationServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, "MEMBER"))
}

func (r rig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func bools(on, off bool) *buzzv1.NotificationServiceSaveRequest {
	return &buzzv1.NotificationServiceSaveRequest{EventEmails: &on, ElectionEmails: &off}
}

func TestNotificationRouter(t *testing.T) {
	t.Run("refuses a signed-out caller before reading or writing", func(t *testing.T) {
		r := newRig(t)
		anonymous := buzzv1connect.NewNotificationServiceClient(http.DefaultClient, r.srv.URL)

		_, err := anonymous.Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
		rpctest.Refused(t, "mine", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		_, err = anonymous.Save(t.Context(), connect.NewRequest(bools(false, true)))
		rpctest.Refused(t, "save", err, connect.CodeUnauthenticated, "UNAUTHORIZED")

		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused call left %d rows", n)
		}
	})

	t.Run("reports every switch on for a member who never saved a choice", func(t *testing.T) {
		r := newRig(t)
		res, err := r.as(t, "ada").Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Msg.EventEmails || !res.Msg.ElectionEmails {
			t.Errorf("got %v, want both on", res.Msg)
		}
	})

	t.Run("reports every switch on while the table does not exist yet", func(t *testing.T) {
		r := newRig(t)
		client := r.as(t, "ada")
		if _, err := r.pool.Exec(t.Context(), `DROP TABLE buzz_notification_preference`); err != nil {
			t.Fatal(err)
		}
		res, err := client.Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Msg.EventEmails || !res.Msg.ElectionEmails {
			t.Errorf("got %v, want both on", res.Msg)
		}
	})

	t.Run("lets any other read failure through", func(t *testing.T) {
		r := newRig(t)
		client := r.as(t, "ada")
		r.pool.Close()
		_, err := client.Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
		rpctest.Refused(t, "mine", err, connect.CodeInternal, "Internal server error.")
	})

	t.Run("saves the caller's own row, whatever else the body names", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "ada")
		rpctest.User(t, r.pool, "someone-else", "MEMBER")

		got := r.srv.Post(t, buzzv1connect.NotificationServiceSaveProcedure, "ada", "MEMBER",
			`{"eventEmails": false, "electionEmails": true, "userId": "someone-else"}`)
		if got.Status != http.StatusOK || got.Body["electionEmails"] != true {
			t.Errorf("got %d %v, want 200 and electionEmails on", got.Status, got.Body)
		}
		var event, election bool
		err := r.pool.QueryRow(t.Context(),
			`SELECT "eventEmails", "electionEmails" FROM buzz_notification_preference WHERE "userId" = 'ada'`).Scan(&event, &election)
		if err != nil || event || !election {
			t.Errorf("ada's row = %v, %v, err %v, want false, true", event, election, err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference WHERE "userId" = 'someone-else'`); n != 0 {
			t.Errorf("the body's userId got a row")
		}
	})

	t.Run("rejects a body that is not two booleans", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "ada")
		for name, body := range map[string]string{
			"a string":         `{"eventEmails": "no", "electionEmails": true}`,
			"a missing switch": `{"eventEmails": true}`,
			"no body fields":   `{}`,
			"a null":           `{"eventEmails": null, "electionEmails": true}`,
		} {
			got := r.srv.Post(t, buzzv1connect.NotificationServiceSaveProcedure, "ada", "MEMBER", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", name, got.Status, got.Body)
			}
		}
		// Refused before the handler, so no token was spent and nothing written.
		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused body left %d rows", n)
		}
	})
}

func TestPreferences(t *testing.T) {
	t.Run("start with everything on and need no row", func(t *testing.T) {
		r := newRig(t)
		res, err := r.as(t, "fresh").Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
		if err != nil || !res.Msg.EventEmails || !res.Msg.ElectionEmails {
			t.Fatalf("got %v, %v, want both on", res, err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference WHERE "userId" = 'fresh'`); n != 0 {
			t.Errorf("reading wrote %d rows", n)
		}
	})

	t.Run("save a choice, change it, and keep one row per member", func(t *testing.T) {
		r := newRig(t)
		saver, bystander := r.as(t, "saver"), r.as(t, "bystander")
		mine := func(c buzzv1connect.NotificationServiceClient) (bool, bool) {
			res, err := c.Mine(t.Context(), connect.NewRequest(&buzzv1.NotificationServiceMineRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg.EventEmails, res.Msg.ElectionEmails
		}
		save := func(on, off bool) {
			res, err := saver.Save(t.Context(), connect.NewRequest(bools(on, off)))
			if err != nil || res.Msg.EventEmails != on || res.Msg.ElectionEmails != off {
				t.Fatalf("save(%v, %v) = %v, %v, want the input back", on, off, res, err)
			}
		}

		save(false, true)
		if e, l := mine(saver); e || !l {
			t.Errorf("after the first save: %v, %v, want false, true", e, l)
		}
		save(true, false)
		if e, l := mine(saver); !e || l {
			t.Errorf("after the second save: %v, %v, want true, false", e, l)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference WHERE "userId" = 'saver'`); n != 1 {
			t.Errorf("saver has %d rows, want 1", n)
		}
		if e, l := mine(bystander); !e || !l {
			t.Errorf("another member's switches moved: %v, %v", e, l)
		}
	})

	t.Run("go with the member when the account is deleted", func(t *testing.T) {
		r := newRig(t)
		if _, err := r.as(t, "leaver").Save(t.Context(), connect.NewRequest(bools(false, false))); err != nil {
			t.Fatal(err)
		}
		if _, err := r.pool.Exec(t.Context(), `DELETE FROM buzz_user WHERE id = 'leaver'`); err != nil {
			t.Fatal(err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_notification_preference WHERE "userId" = 'leaver'`); n != 0 {
			t.Errorf("%d rows outlived the member", n)
		}
	})
}

// Go only: what the router does around the row.
func TestSaveSpendsTheTypeScriptKeyAndRefusesTheTwentyFirst(t *testing.T) {
	r := newRig(t)
	ada, grace := r.as(t, "ada"), r.as(t, "grace")

	if _, err := ada.Save(t.Context(), connect.NewRequest(bools(true, true))); err != nil {
		t.Fatal(err)
	}
	var count int
	err := r.pool.QueryRow(t.Context(), `SELECT count FROM buzz_rate_limit WHERE key = 'notification-prefs:ada'`).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("notification-prefs:ada = %d, %v, want 1", count, err)
	}

	// The limit is 20 a minute: put the window at it instead of spending 19 calls.
	if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_rate_limit SET count = 20 WHERE key = 'notification-prefs:ada'`); err != nil {
		t.Fatal(err)
	}
	_, err = ada.Save(t.Context(), connect.NewRequest(bools(false, false)))
	rpctest.Refused(t, "the 21st save", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	var event bool
	if err := r.pool.QueryRow(t.Context(), `SELECT "eventEmails" FROM buzz_notification_preference WHERE "userId" = 'ada'`).Scan(&event); err != nil || !event {
		t.Errorf("a refused save changed the row: %v, %v", event, err)
	}
	if _, err := grace.Save(t.Context(), connect.NewRequest(bools(true, true))); err != nil {
		t.Errorf("another member's save was refused: %v", err)
	}
}
