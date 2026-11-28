package testdb

import (
	"testing"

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
		{"a ?host= that overrides the authority", "postgres://postgres:pw@localhost/buzz?host=db.internal", false},
		{"a local ?host=", "postgres://postgres:pw@db.internal/buzz?host=127.0.0.1", true},
		{"a second host", "postgres://postgres:pw@localhost,db.internal/buzz", false},
		{"a unix socket", "postgres://postgres:pw@/buzz?host=/var/run/postgresql", false},
		{"a userinfo that hides the real host", "postgres://localhost?:pw@db.internal/buzz", false},
		{"an encoded Neon host", "postgres://postgres:pw@localhost/buzz?host=ep-x.us-east-2.aws.neon%2Etech", false},
		{"a ?dbname= that overrides the path", "postgres://postgres:pw@localhost/buzz?dbname=prod", false},
		{"a ?database= that overrides the path", "postgres://postgres:pw@localhost/buzz?database=prod", false},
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
