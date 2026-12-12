package testdb

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestGuard(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		url  string
		ok   bool
	}{
		{"localhost", "postgres://postgres:pw@localhost:5432/buzz", true},
		{"loopback address", "postgres://postgres:pw@127.0.0.1:5544/buzz", true},
		{"IPv6 loopback", "postgres://postgres:pw@[::1]:5432/buzz", true},
		{"upper case host", "postgres://postgres:pw@LOCALHOST/buzz", true},
		{"a ?host= that overrides the authority", "postgres://u:p@localhost/postgres?host=db.example.com", false},
		{"a ?host= that names a local host", "postgres://u:p@db.internal/buzz?host=127.0.0.1", false},
		{"an encoded Neon ?host=", "postgres://u:p@localhost/postgres?host=x.neon%2Etech", false},
		{"a ?hostaddr=", "postgres://u:p@localhost/postgres?hostaddr=203.0.113.9", false},
		{"a ?service=", "postgres://u:p@localhost/postgres?service=prod", false},
		{"a second host", "postgres://postgres:pw@localhost,db.internal/buzz", false},
		{"a userinfo that hides the real host", "postgres://localhost?:pw@evil/db", false},
		{"a ?dbname= that overrides the path", "postgres://u:p@localhost/postgres?dbname=other", false},
		{"a ?database= that overrides the path", "postgres://u:p@localhost/postgres?database=other", false},
		{"a key=value string", "host=localhost dbname=buzz", false},
		{"unset", "", false},
		{"blank", "  ", false},
		{"Neon", "postgres://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb", false},
		{"Neon behind a local-looking host", "postgres://u:p@localhost/neondb?options=neon.tech", false},
		{"another host", "postgres://u:p@db.internal:5432/buzz", false},
		{"not a URL", "%zz", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if err := Guard(c.url); (err == nil) != c.ok {
				t.Errorf("Guard(%q) = %v, want ok = %v", c.url, err, c.ok)
			}
		})
	}
}

// A URL with no host dials what pgx defaults to: PGHOST, else localhost or a
// unix socket. Both are judged like any other host.
func TestGuardJudgesTheHostPGHOSTSupplies(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com")
	if err := Guard("postgres:///buzz"); err == nil {
		t.Error("Guard accepted a hostless URL while PGHOST names a remote host")
	}
	t.Setenv("PGHOST", "127.0.0.1")
	if err := Guard("postgres:///buzz"); err != nil {
		t.Errorf("Guard refused a hostless URL while PGHOST is 127.0.0.1: %v", err)
	}
}

func TestWithDatabase(t *testing.T) {
	t.Parallel()
	got := withDatabase("postgres://localhost:5432/buzz?sslmode=disable", "other")
	if want := "postgres://localhost:5432/other?sslmode=disable"; got != want {
		t.Errorf("withDatabase = %q, want %q", got, want)
	}
}

func TestNewClonesTheSchemaAndDropsItAfter(t *testing.T) {
	var dbURL string
	t.Run("test", func(t *testing.T) {
		pool, u := New(t)
		dbURL = u
		var n int
		err := pool.QueryRow(t.Context(),
			"SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = 'buzz_rate_limit'").Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("buzz_rate_limit in the clone: %d, %v; want 1", n, err)
		}
		// Rows written here must not reach the next test's copy.
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_rate_limit (key, "windowStart", count) VALUES ('k', now(), 1)`); err != nil {
			t.Fatal(err)
		}
		_, other := New(t)
		if other == u {
			t.Fatal("two tests got the same database")
		}
	})
	if dbURL == "" {
		return // skipped
	}
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err == nil {
		_ = conn.Close(t.Context())
		t.Fatal("the test database is still there after its test")
	}
}

// An advisory lock belongs to one database, and the tests of a server may sit in
// different ones, so the bot roles lock has to be taken in a database all of them
// share, or two baselines would alter bot_app at once.
func TestLockBotRolesIsOneLockForTheServer(t *testing.T) {
	_, first := New(t)
	_, second := New(t)
	release, err := LockBotRoles(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	type taken struct {
		release func()
		err     error
	}
	got := make(chan taken, 1)
	go func() {
		r, err := LockBotRoles(t.Context(), second)
		got <- taken{r, err}
	}()
	select {
	case g := <-got:
		if g.err == nil {
			g.release()
		}
		t.Fatalf("a session in another database took the lock while the first held it: %v", g.err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	// Under go test ./... another package may be queued for the same lock ahead
	// of this session and hold it for a whole migrate test, so the wait is long:
	// it only has to prove the release lets the lock go at all.
	select {
	case g := <-got:
		if g.err != nil {
			t.Fatal(g.err)
		}
		g.release()
	case <-time.After(2 * time.Minute):
		t.Fatal("the lock was not given up after its release")
	}
}
