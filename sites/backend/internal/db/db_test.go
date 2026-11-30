// ports: tests/db/pooled-url.test.ts describe("pooledConnectionString")
package db

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPoolerURL(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, in, want string }{
		{
			"inserts -pooler on a Neon direct hostname",
			"postgresql://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require",
			"postgresql://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require",
		},
		{
			"leaves an already-pooled Neon host alone",
			"postgresql://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb",
			"postgresql://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb",
		},
		{
			"does not rewrite local Postgres",
			"postgresql://postgres:password@localhost:5432/buzz",
			"postgresql://postgres:password@localhost:5432/buzz",
		},
		{
			"keeps the port",
			"postgresql://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech:5432/neondb",
			"postgresql://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech:5432/neondb",
		},
		{"returns what it cannot parse", "postgres://u:p@%zz/db", "postgres://u:p@%zz/db"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := PoolerURL(c.in); got != c.want {
				t.Errorf("PoolerURL(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// Connect does not dial, so the pool's settings can be read without a server.
func TestConnectSettings(t *testing.T) {
	t.Parallel()
	pool, err := Connect(t.Context(), "postgres://u:p@localhost:1/buzz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := pool.Config()
	if cfg.MaxConns != 5 || cfg.MaxConnIdleTime != 10*time.Second || cfg.ConnConfig.ConnectTimeout != 5*time.Second {
		t.Errorf("pool = max %d, idle %v, connect %v; want 5, 10s, 5s",
			cfg.MaxConns, cfg.MaxConnIdleTime, cfg.ConnConfig.ConnectTimeout)
	}
	// The pooler cannot be trusted with named prepared statements.
	if got := cfg.ConnConfig.DefaultQueryExecMode; got != pgx.QueryExecModeCacheDescribe {
		t.Errorf("exec mode = %v, want QueryExecModeCacheDescribe", got)
	}
}

// A connection that can carry a startup parameter starts with a statement
// timeout. Neon's pooler cannot (it would refuse the connection), so a pooled
// pool must not send one.
func TestConnectStatementTimeout(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ url, want string }{
		"local":                 {"postgres://u:p@localhost:1/buzz", "10s"},
		"a Neon direct host":    {"postgres://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require", ""}, // Connect pools it
		"a Neon pooled host":    {"postgres://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require", ""},
		"the read-only, direct": {"postgres://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require", "10s"},
	} {
		connect := Connect
		if name == "the read-only, direct" {
			connect = ConnectReadOnly
		}
		pool, err := connect(t.Context(), tc.url)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Cleanup(pool.Close)
		if got := pool.Config().ConnConfig.RuntimeParams["statement_timeout"]; got != tc.want {
			t.Errorf("%s: statement_timeout = %q, want %q", name, got, tc.want)
		}
	}
}

func TestConnectRejectsGarbage(t *testing.T) {
	t.Parallel()
	if _, err := Connect(t.Context(), "postgres://host:notaport/db"); err == nil {
		t.Fatal("Connect accepted a bad port")
	}
}

// An expired deadline fails before any dial, so no server is needed.
func TestCheckStopsAtItsTimeout(t *testing.T) {
	t.Parallel()
	pool, err := Connect(t.Context(), "postgres://u:p@localhost:1/buzz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Check(t.Context(), pool, time.Nanosecond); err == nil {
		t.Fatal("Check returned nil past its timeout")
	}
}

func TestIsLocalHost(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST": true, "127.0.0.1": true, "::1": true,
		"/var/run/postgresql": true,
		"db.example.com":      false, "ep-x.us-east-2.aws.neon.tech": false, "": false, "10.0.0.5": false,
	} {
		if got := IsLocalHost(host); got != want {
			t.Errorf("IsLocalHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// A remote database is reached over TLS that checks the certificate, whatever
// sslmode says, and never over plaintext. Connect does not dial, so the pool's
// TLS settings can be read without a server.
func TestConnectVerifiesRemoteTLS(t *testing.T) {
	t.Parallel()
	const remote = "postgres://ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb"
	for _, mode := range []string{"require", "verify-full"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			pool, err := Connect(t.Context(), remote+"?sslmode="+mode)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			conn := pool.Config().ConnConfig
			if conn.TLSConfig == nil || conn.TLSConfig.InsecureSkipVerify {
				t.Fatalf("sslmode=%s left the certificate unchecked: %+v", mode, conn.TLSConfig)
			}
			if want := "ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech"; conn.TLSConfig.ServerName != want {
				t.Errorf("ServerName = %q, want %q", conn.TLSConfig.ServerName, want)
			}
		})
	}

	for name, query := range map[string]string{
		"plaintext":             "?sslmode=disable",
		"a plaintext fall back": "?sslmode=prefer",
		"allow":                 "?sslmode=allow",
		"no sslmode":            "",
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			t.Parallel()
			pool, err := Connect(t.Context(), remote+query)
			if err == nil {
				pool.Close()
				t.Fatal("Connect accepted a remote host without TLS")
			}
		})
	}

	t.Run("leaves a local host as written", func(t *testing.T) {
		t.Parallel()
		pool, err := Connect(t.Context(), "postgres://u:p@127.0.0.1:5432/buzz?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		if pool.Config().ConnConfig.TLSConfig != nil {
			t.Error("a local sslmode=disable connection got TLS")
		}
	})
}
