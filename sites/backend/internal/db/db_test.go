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

func TestConnectRejectsGarbage(t *testing.T) {
	t.Parallel()
	if _, err := Connect(t.Context(), "postgres://u:secret@host:notaport/db"); err == nil {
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
