// Package testdb gives each Go test its own Postgres database, cloned from a
// template that the buzz goose migrations built. Tests use TEST_DATABASE_URL only,
// which must point at a disposable local server: the guard is the one in
// cmd/buzz-mcp/checks.go (guardTestDatabase), minus its comparison with the
// repo .env, which Go never reads.
package testdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
)

const envKey = "TEST_DATABASE_URL"

// Guard reports why rawURL is not a safe place to run tests, or nil. It judges
// the hosts pgx will dial, the primary and every fallback, after pgx has read
// the URL: a host the URL leaves out is whatever pgx defaults to (PGHOST, a
// unix socket or localhost). Query keys that override what the URL says about
// where it points are refused outright.
func Guard(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New(envKey + " is not set")
	}
	if strings.Contains(strings.ToLower(rawURL), "neon.tech") {
		return errors.New(envKey + " points at neon.tech")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return errors.New(envKey + " is not a postgres:// URL")
	}
	for _, key := range []string{"host", "hostaddr", "dbname", "database", "service"} {
		if u.Query().Has(key) {
			return fmt.Errorf("%s sets %s in the query, which overrides the URL", envKey, key)
		}
	}
	cfg, err := pgconn.ParseConfig(rawURL)
	if err != nil {
		return errors.New(envKey + " is not a valid connection string")
	}
	hosts := []string{cfg.Host}
	for _, fb := range cfg.Fallbacks {
		hosts = append(hosts, fb.Host)
	}
	for _, host := range hosts {
		if !db.IsLocalHost(host) {
			return fmt.Errorf("%s host %q is not local", envKey, host)
		}
	}
	return nil
}

// New returns a pool on a fresh database and that database's URL, for a child
// process that needs to reach the same rows. The database is dropped when the
// test ends. The test is skipped under -short and when TEST_DATABASE_URL is
// unset, so `go test` works without Postgres.
func New(t testing.TB) (pool *pgxpool.Pool, dbURL string) {
	t.Helper()
	if testing.Short() {
		t.Skip("database test: skipped by -short")
	}
	base := strings.TrimSpace(os.Getenv(envKey))
	if base == "" {
		t.Skip(envKey + " is not set")
	}
	if err := Guard(base); err != nil {
		t.Fatalf("refusing to run: %v", err)
	}

	ctx := t.Context()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to %s: %v", envKey, err)
	}
	defer func() { _ = admin.Close(context.WithoutCancel(ctx)) }()

	template, err := ensureTemplate(ctx, admin, base)
	if err != nil {
		t.Fatalf("build the template database: %v", err)
	}
	name, err := randomName()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)+" TEMPLATE "+quote(template)); err != nil {
		t.Fatalf("clone the template: %v", err)
	}
	t.Cleanup(func() { drop(base, name) })

	dbURL = withDatabase(base, name)
	pool, err = db.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, dbURL
}

// ensureTemplate builds the template database for the current migrations, named
// by a hash of it, once per server: concurrent test binaries queue on an
// advisory lock. A template counts as built when it is marked IS_TEMPLATE,
// which is the last step, so a build that died halfway is rebuilt.
func ensureTemplate(ctx context.Context, admin *pgx.Conn, base string) (string, error) {
	sum := sha256.Sum256([]byte(migrations.BuzzSQL))
	name := "buzz_tpl_" + hex.EncodeToString(sum[:6])

	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", name); err != nil {
		return "", err
	}
	defer func() {
		_, _ = admin.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtextextended($1, 0))", name)
	}()

	var built bool
	err := admin.QueryRow(ctx, "SELECT coalesce((SELECT datistemplate FROM pg_database WHERE datname = $1), false)", name).Scan(&built)
	if err != nil || built {
		return name, err
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)"); err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)); err != nil {
		return "", err
	}
	if err := migrateUp(ctx, withDatabase(base, name), "", migrate.Buzz); err != nil {
		return "", fmt.Errorf("apply the buzz migrations: %w", err)
	}
	_, err = admin.Exec(ctx, "ALTER DATABASE "+quote(name)+" IS_TEMPLATE true")
	return name, err
}

// drop removes a test database. It runs after the test's context is gone, so it
// dials its own connection.
func drop(base, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return
	}
	defer func() { _ = admin.Close(ctx) }()
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)")
}

func randomName() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "buzz_test_" + hex.EncodeToString(b), nil
}

func quote(identifier string) string { return pgx.Identifier{identifier}.Sanitize() }

// withDatabase is rawURL pointed at another database on the same server.
func withDatabase(rawURL, name string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic(err) // Guard parsed it first.
	}
	u.Path = "/" + name
	return u.String()
}

// migrateUp runs the set's migrations on the database at rawURL, as role when
// that is not empty.
func migrateUp(ctx context.Context, rawURL, role string, set migrate.Set) error {
	conn, err := migrate.Open(rawURL, role)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = migrate.Up(ctx, conn, set)
	return err
}

// Parallel is t.Parallel for a test that gets its database from this package: the
// database belongs to the test alone, so the tests of a package can run side by
// side. It is safe for a test that already called t.Parallel, or that makes more
// than one database. A test that calls t.Setenv, or changes a package variable
// another test reads, must not use it.
func Parallel(t *testing.T) {
	t.Helper()
	defer func() {
		// t.Parallel panics before it changes anything when it is called twice.
		if r := recover(); r != nil && r != "testing: t.Parallel called multiple times" {
			panic(r)
		}
	}()
	t.Parallel()
}
