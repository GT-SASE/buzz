// Package db opens the request-path connection pool for the buzz database.
package db

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PoolerURL ports packages/db/src/pooled-url.ts. Neon pooled endpoints are
// ep-...-pooler.....neon.tech. A direct endpoint pays a TCP and TLS setup on
// every cold function, which is the p99. Any other host, local Postgres
// included, is returned as given. Migrations keep using the URL as written.
func PoolerURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := u.Hostname()
	if !strings.HasSuffix(host, ".neon.tech") || strings.Contains(host, "-pooler") {
		return raw
	}
	endpoint, domain, _ := strings.Cut(host, ".")
	port := u.Port()
	u.Host = endpoint + "-pooler." + domain
	if port != "" {
		u.Host += ":" + port
	}
	return u.String()
}

// IsLocalHost reports whether host is this machine: localhost, a loopback
// address or a unix socket directory.
func IsLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return strings.HasPrefix(host, "/")
}

// verifiedTLS is c made fit for host. pgx reads sslmode=require as encrypt
// without checking the certificate, the libpq meaning, where node-postgres
// reads the same URL as verify-full. A remote host gets the stricter reading,
// against the system roots, so the two backends cannot differ on one URL. A
// remote host with no TLS at all, including a plaintext fallback, is refused.
func verifiedTLS(host string, c *tls.Config) (*tls.Config, error) {
	if IsLocalHost(host) {
		return c, nil
	}
	if c == nil {
		return nil, fmt.Errorf("db: %s needs TLS: use sslmode=require or stronger", host)
	}
	if c.InsecureSkipVerify {
		c = c.Clone()
		c.InsecureSkipVerify = false
		c.ServerName = host
	}
	return c, nil
}

// statementTimeout is the longest a statement may run on a direct connection.
const statementTimeout = "10s"

// Connect opens the pool without dialling: the first query does, so a missing
// or wrong database costs nothing until something uses it. The limits are
// those of packages/db/src/client.ts.
func Connect(ctx context.Context, rawURL string) (*pgxpool.Pool, error) {
	return open(ctx, PoolerURL(rawURL), 5, nil)
}

// ConnectReadOnly opens the pool a shadow call uses (packages/api/src/backend).
// Every connection starts with default_transaction_read_only on, so Postgres
// itself refuses a write, whatever the handler does: it can only lift that by
// naming READ WRITE. A pooler cannot carry the setting (PgBouncer in
// transaction mode refuses the startup parameter, or shares the session), so
// this takes the direct endpoint as written and refuses a -pooler host.
func ConnectReadOnly(ctx context.Context, rawURL string) (*pgxpool.Pool, error) {
	if u, err := url.Parse(rawURL); err == nil && strings.Contains(u.Hostname(), "-pooler") {
		return nil, errors.New("db: the read-only pool needs the direct endpoint, not -pooler")
	}
	return open(ctx, rawURL, 2, map[string]string{"default_transaction_read_only": "on"})
}

func open(ctx context.Context, rawURL string, maxConns int32, runtime map[string]string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(rawURL)
	if err != nil {
		// pgx masks the password in this error.
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	conn := cfg.ConnConfig
	if conn.TLSConfig, err = verifiedTLS(conn.Host, conn.TLSConfig); err != nil {
		return nil, err
	}
	for _, fb := range conn.Fallbacks {
		if fb.TLSConfig, err = verifiedTLS(fb.Host, fb.TLSConfig); err != nil {
			return nil, err
		}
	}
	for name, value := range runtime {
		conn.RuntimeParams[name] = value
	}
	// No statement runs longer than this, so a few heavy calls cannot hold all
	// five connections while session lookups queue behind them. A pooler cannot
	// carry a startup parameter (the reason ConnectReadOnly takes the direct
	// endpoint), so on one the role carries it instead:
	// ALTER ROLE <role> SET statement_timeout = '10s'.
	if !strings.Contains(conn.Host, "-pooler") {
		conn.RuntimeParams["statement_timeout"] = statementTimeout
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = 10 * time.Second
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	// Neon's -pooler endpoint is PgBouncer in transaction mode, which hands each
	// transaction a different server connection, so a named prepared statement
	// made by the default exec mode can be missing on the next one. This mode
	// keeps only the statement's type description, in one round trip per query,
	// and sends the query itself on the unnamed statement. A9 (named statements
	// through the pooler) is unproven, and this mode does not need it.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: open pool: %w", err)
	}
	return pool, nil
}

// Check is the readiness probe: SELECT 1, bounded by timeout.
func Check(ctx context.Context, pool *pgxpool.Pool, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := pool.Exec(ctx, "SELECT 1")
	return err
}

// MigrationConfig is the connection a migration runs on: the URL as written,
// with the same TLS rules as Connect, and nothing else added. A migration takes
// a session-level advisory lock, so it needs the direct endpoint: a -pooler host
// (PgBouncer in transaction mode) would hand the lock to another session.
func MigrationConfig(rawURL string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		// pgx masks the password in this error.
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	if strings.Contains(cfg.Host, "-pooler") {
		return nil, errors.New("db: a migration needs the direct endpoint, not -pooler")
	}
	if cfg.TLSConfig, err = verifiedTLS(cfg.Host, cfg.TLSConfig); err != nil {
		return nil, err
	}
	for _, fb := range cfg.Fallbacks {
		if fb.TLSConfig, err = verifiedTLS(fb.Host, fb.TLSConfig); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

// DirectURL is rawURL pointed at the direct endpoint, which a migration needs: it
// takes a session-level advisory lock, and a pooler (PgBouncer in transaction
// mode) would hand the lock to another session. It is the inverse of PoolerURL: a
// Neon pooled host, `ep-…-pooler.….neon.tech`, loses the `-pooler` of its first
// label. Any other host is returned as given, local Postgres included, except a
// non-Neon host that names a pooler, which cannot be mapped and is refused.
func DirectURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		// pgx reports the unreadable URL later, with the password masked.
		return rawURL, nil //nolint:nilerr // See above.
	}
	host := u.Hostname()
	if !strings.Contains(host, "-pooler") {
		return rawURL, nil
	}
	endpoint, domain, _ := strings.Cut(host, ".")
	direct, isPooled := strings.CutSuffix(endpoint, "-pooler")
	if !strings.HasSuffix(host, ".neon.tech") || !isPooled || strings.Contains(domain, "-pooler") {
		return "", fmt.Errorf("db: %q is a pooler host this cannot map to a direct one: set DATABASE_URL_UNPOOLED to the direct connection string", host)
	}
	port := u.Port()
	u.Host = direct + "." + domain
	if port != "" {
		u.Host += ":" + port
	}
	return u.String(), nil
}
