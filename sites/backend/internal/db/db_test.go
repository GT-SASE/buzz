// ports: tests/db/pooled-url.test.ts describe("pooledConnectionString")
package db

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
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
		"local":              {"postgres://u:p@localhost:1/buzz", "10s"},
		"a Neon direct host": {"postgres://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require", ""}, // Connect pools it
		"a Neon pooled host": {"postgres://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require", ""},
	} {
		pool, err := Connect(t.Context(), tc.url)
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

func TestDirectURL(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, in, want, wantErr string }{
		{
			name: "takes -pooler off a Neon pooled host",
			in:   "postgresql://u@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require",
		},
		{
			name: "keeps the port",
			in:   "postgresql://u@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech:5432/neondb",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech:5432/neondb",
		},
		{
			name: "leaves a Neon direct host alone",
			in:   "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb",
		},
		{
			name: "leaves local Postgres alone",
			in:   "postgresql://postgres@localhost:5432/buzz",
			want: "postgresql://postgres@localhost:5432/buzz",
		},
		{
			name:    "refuses a pooler it cannot map",
			in:      "postgresql://u@db-pooler.example.com/buzz",
			wantErr: "DATABASE_URL_UNPOOLED",
		},
		{
			name: "leaves a host that only has pooler in a label",
			in:   "postgresql://u@ep-cool-rain-123456.pooler-eu-1.neon.tech/neondb",
			want: "postgresql://u@ep-cool-rain-123456.pooler-eu-1.neon.tech/neondb",
		},
		{
			name:    "refuses -pooler in the domain of a Neon host",
			in:      "postgresql://u@ep-cool-rain-123456-pooler.x-pooler.neon.tech/neondb",
			wantErr: "DATABASE_URL_UNPOOLED",
		},
		{name: "returns what it cannot parse", in: "postgres://u@%zz/db", want: "postgres://u@%zz/db"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := DirectURL(c.in)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Errorf("DirectURL(%q) = %q, %v, want an error naming %s", c.in, got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("DirectURL(%q) = %q, %v, want %q", c.in, got, err, c.want)
			}
		})
	}
}

// Whatever PoolerURL makes, DirectURL undoes.
func TestDirectURLUndoesPoolerURL(t *testing.T) {
	t.Parallel()
	direct := "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech:5432/neondb?sslmode=require"
	got, err := DirectURL(PoolerURL(direct))
	if err != nil || got != direct {
		t.Errorf("DirectURL(PoolerURL(x)) = %q, %v, want %q", got, err, direct)
	}
}

func TestMigrationConfigRefusesAPooler(t *testing.T) {
	t.Parallel()
	_, err := MigrationConfig("postgres://u@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require")
	if err == nil || !strings.Contains(err.Error(), "-pooler") {
		t.Errorf("MigrationConfig on a pooler = %v, want a refusal naming -pooler", err)
	}
	cfg, err := MigrationConfig("postgres://u@localhost:5432/buzz")
	if err != nil || cfg.Host != "localhost" {
		t.Errorf("MigrationConfig on local Postgres = %v, %v, want it accepted", cfg, err)
	}
}

// blackholeProxy relays TCP to a Postgres server. blackholeOpen turns every
// connection it relays so far into a black hole: it keeps reading and drops the
// bytes, so the sockets stay open and a write succeeds but nothing ever comes
// back, as when a NAT entry or a pooler forgets a connection while the process
// is frozen. Connections made afterwards are relayed normally.
type blackholeProxy struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []*relayedConn
}

type relayedConn struct {
	client, server net.Conn
	dead           atomic.Bool
}

func startBlackholeProxy(t *testing.T, upstream string) *blackholeProxy {
	t.Helper()
	ctx := t.Context()
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &blackholeProxy{ln: ln}
	t.Cleanup(p.close)
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := new(net.Dialer).DialContext(ctx, "tcp", upstream)
			if err != nil {
				_ = client.Close()
				continue
			}
			c := &relayedConn{client: client, server: server}
			p.mu.Lock()
			p.conns = append(p.conns, c)
			p.mu.Unlock()
			go c.relay(server, client)
			go c.relay(client, server)
		}
	}()
	return p
}

func (p *blackholeProxy) close() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.close()
	}
}

func (p *blackholeProxy) blackholeOpen() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.dead.Store(true)
	}
}

func (c *relayedConn) relay(dst, src net.Conn) {
	defer c.close()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !c.dead.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *relayedConn) close() {
	_ = c.client.Close()
	_ = c.server.Close()
}

// Pooled connections that the network dropped while the process was idle must
// cost the next query about a ping timeout each, not the caller's whole
// deadline: the pool pings a connection idle for over a second before handing it
// out, and a dropped one never answers. With every connection of the pool
// dropped, the redial must not wait for the dead ones to finish closing.
func TestDroppedIdleConnectionsDoNotHoldUpTheNextQuery(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("database test: skipped by -short")
	}
	base := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	cfg, err := pgconn.ParseConfig(base)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL: %v", err)
	}
	if !IsLocalHost(cfg.Host) || strings.HasPrefix(cfg.Host, "/") {
		t.Fatalf("refusing to run: TEST_DATABASE_URL host %q is not a local TCP address", cfg.Host)
	}
	upstream := net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port)))

	for name, dropped := range map[string]int{"one idle connection": 1, "every connection of the pool": 5} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			proxy := startBlackholeProxy(t, upstream)
			u, err := url.Parse(base)
			if err != nil {
				t.Fatal(err)
			}
			u.Host = proxy.ln.Addr().String()
			pool, err := Connect(t.Context(), u.String())
			if err != nil {
				t.Fatal(err)
			}
			// Closing the pool waits for a dropped connection's goodbye, which a black hole never answers.
			t.Cleanup(func() { proxy.close(); pool.Close() })
			if int(pool.Config().MaxConns) < dropped {
				t.Fatalf("pool of %d cannot hold %d connections", pool.Config().MaxConns, dropped)
			}

			var held []*pgxpool.Conn
			for range dropped {
				c, err := pool.Acquire(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				held = append(held, c)
			}
			for _, c := range held {
				c.Release()
			}
			time.Sleep(1100 * time.Millisecond) // the pool pings a connection idle for over a second
			proxy.blackholeOpen()

			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second) // a request's deadline
			defer cancel()
			start := time.Now()
			var got int
			err = pool.QueryRow(ctx, "SELECT 1").Scan(&got)
			elapsed := time.Since(start)
			t.Logf("query after %d dropped connections took %v", dropped, elapsed.Round(time.Millisecond))
			if err != nil || got != 1 {
				t.Fatalf("query = %d, %v after %v, want 1, nil", got, err, elapsed)
			}
			// A ping timeout per dropped connection, then a redial.
			if limit := time.Duration(dropped+3) * time.Second; elapsed > limit {
				t.Errorf("query took %v, want under %v", elapsed, limit)
			}
		})
	}
}
