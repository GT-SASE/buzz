package db_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The pool a shadow call uses can read, and Postgres refuses every write on it,
// whatever the statement: an INSERT, an UPDATE or a transaction that does not
// say it is read only.
func TestConnectReadOnlyRefusesWrites(t *testing.T) {
	_, url := testdb.New(t)
	ro, err := db.ConnectReadOnly(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ro.Close)

	var one int
	if err := ro.QueryRow(t.Context(), "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("read: %d, %v", one, err)
	}
	for _, sql := range []string{
		"INSERT INTO buzz_rate_limit (key, \"windowStart\", count) VALUES ('k', now(), 1)",
		"CREATE TABLE shadow_probe (id int)",
	} {
		_, err := ro.Exec(t.Context(), sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
			t.Errorf("%s: got %v, want SQLSTATE 25006 (read-only transaction)", sql, err)
		}
	}
	tx, err := ro.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "UPDATE buzz_rate_limit SET count = 2"); err == nil {
		t.Error("a plain transaction on the read-only pool wrote")
	}
}

func TestConnectReadOnlyRefusesAPooler(t *testing.T) {
	t.Parallel()
	_, err := db.ConnectReadOnly(t.Context(), "postgresql://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb")
	if err == nil {
		t.Fatal("a -pooler host was accepted")
	}
}

// The read-only pool takes the URL as written: it does not move to the pooler.
func TestConnectReadOnlySettings(t *testing.T) {
	t.Parallel()
	ro, err := db.ConnectReadOnly(t.Context(), "postgres://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ro.Close)
	cfg := ro.Config()
	if cfg.ConnConfig.Host != "ep-cool-rain-123456.us-east-2.aws.neon.tech" || cfg.MaxConns != 2 {
		t.Errorf("host %q, max %d; want the direct host, 2", cfg.ConnConfig.Host, cfg.MaxConns)
	}
	if got := cfg.ConnConfig.RuntimeParams["default_transaction_read_only"]; got != "on" {
		t.Errorf("default_transaction_read_only = %q, want on", got)
	}
}
