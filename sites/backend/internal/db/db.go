// Package db opens the request-path connection pool for the buzz database.
package db

import (
	"context"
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

// Connect opens the pool without dialling: the first query does, so a missing
// or wrong database costs nothing until something uses it. The limits are
// those of packages/db/src/client.ts.
func Connect(ctx context.Context, rawURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(PoolerURL(rawURL))
	if err != nil {
		// pgx masks the password in this error.
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	cfg.MaxConns = 5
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
