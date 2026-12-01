package migrate_test

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The migration tests build databases of their own, empty, on the server in
// TEST_DATABASE_URL, and run the bot's too, as the superuser: what they check is
// the ledger, the refusals and the schema, not who owns it (the bot's suite does).

// sets are what every case runs on: a stand-in for a database Drizzle built is
// the baseline's own SQL run on a plain connection, with no ledger.
var sets = []struct {
	set migrate.Set
	sql string
}{
	{migrate.Buzz, migrations.BuzzSQL},
	{migrate.Bot, migrations.BotSQL},
}

// emptyDatabase is a new database on the test server, dropped when the test ends,
// and the server's URL for it. A bot set gets its schema, which its ledger needs.
func emptyDatabase(t *testing.T, set migrate.Set) string {
	t.Helper()
	if testing.Short() {
		t.Skip("database test: skipped by -short")
	}
	base := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	if err := testdb.Guard(base); err != nil {
		t.Fatalf("refusing to run: %v", err)
	}
	if set.Name == "bot" {
		// Makes the roles the bot's baseline would otherwise race to make, under the
		// lock testdb takes for them.
		testdb.NewBot(t)
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.WithoutCancel(ctx)) })
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "migrate_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.WithoutCancel(ctx), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	if set.Name == "bot" {
		execSQL(t, u.String(), "CREATE SCHEMA discord_bot")
	}
	return u.String()
}

func execSQL(t *testing.T, dbURL, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	// With no arguments Exec uses the simple protocol, which runs a whole script.
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatalf("run SQL: %v", err)
	}
}

// ledger is the versions the set's goose table records as applied, oldest first,
// or nil when it has no table.
func ledger(t *testing.T, dbURL string, set migrate.Set) []int64 {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	var exists bool
	if err := conn.QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", set.Ledger).Scan(&exists); err != nil || !exists {
		return nil
	}
	rows, err := conn.Query(t.Context(), "SELECT version_id FROM "+set.Ledger+" WHERE is_applied ORDER BY id") //nolint:gosec // G202: the ledger is a constant of the package.
	if err != nil {
		t.Fatal(err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

func open(t *testing.T, dbURL string) *sql.DB {
	t.Helper()
	conn, err := migrate.Open(dbURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// staticDumper answers with a fixed schema, as a database that matches it.
type staticDumper string

func (d staticDumper) Schema(context.Context, []string) ([]byte, error) { return []byte(d), nil }

// A dump carries noise that is no part of the schema; this one is the baseline as
// pg_dump would write it.
func asDumped(baseline string) string {
	return "--\n-- PostgreSQL database dump\n--\n\n\\restrict k3y\n\nSET statement_timeout = 0;\nSELECT pg_catalog.set_config('search_path', '', false);\n" +
		strings.ReplaceAll(baseline, "CREATE SCHEMA IF NOT EXISTS ", "CREATE SCHEMA ") + "\n\\unrestrict k3y\n"
}

func TestUpBuildsTheSchemaFromZero(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			conn := open(t, dbURL)
			results, err := migrate.Up(t.Context(), conn, tc.set)
			if err != nil {
				t.Fatal(err)
			}
			if len(results) != 1 || results[0].Source.Version != tc.set.Baseline {
				t.Fatalf("Up applied %v, want the baseline only", results)
			}
			if got := ledger(t, dbURL, tc.set); !slices.Equal(got, []int64{0, tc.set.Baseline}) {
				t.Errorf("ledger = %v, want [0 %d]", got, tc.set.Baseline)
			}
			if results, err := migrate.Up(t.Context(), conn, tc.set); err != nil || len(results) != 0 {
				t.Errorf("a second Up = %v, %v, want nothing to do", results, err)
			}
		})
	}
}

// The bot's ledger lives in its schema, so the schema has to be there first. The
// refusal says so, where the server's would say only that it does not exist.
func TestUpNeedsTheBotsSchema(t *testing.T) {
	dbURL := emptyDatabase(t, migrate.Buzz) // No schema made.
	_, err := migrate.Up(t.Context(), open(t, dbURL), migrate.Bot)
	if err == nil || !strings.Contains(err.Error(), "discord_bot schema does not exist") {
		t.Errorf("Up on a database with no discord_bot = %v, want that said", err)
	}
}

// Run on a database Drizzle built, the baseline would fail on its first CREATE.
// Up says what to do instead, and leaves no ledger behind.
func TestUpRefusesADatabaseDrizzleBuilt(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			execSQL(t, dbURL, tc.sql)
			_, err := migrate.Up(t.Context(), open(t, dbURL), tc.set)
			if !errors.Is(err, migrate.ErrUnadopted) || !strings.Contains(err.Error(), "migrate adopt "+tc.set.Name) {
				t.Errorf("Up = %v, want ErrUnadopted naming the adopt command", err)
			}
			if got := ledger(t, dbURL, tc.set); got != nil {
				t.Errorf("ledger = %v, want none", got)
			}
		})
	}
}

func TestAdoptRecordsTheBaselineOnce(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			execSQL(t, dbURL, tc.sql)
			conn := open(t, dbURL)
			dumper := staticDumper(asDumped(tc.sql))

			adopted, err := migrate.Adopt(t.Context(), conn, tc.set, dumper)
			if err != nil || !adopted {
				t.Fatalf("Adopt = %v, %v, want it recorded", adopted, err)
			}
			if got := ledger(t, dbURL, tc.set); !slices.Equal(got, []int64{0, tc.set.Baseline}) {
				t.Errorf("ledger = %v, want [0 %d]", got, tc.set.Baseline)
			}
			if adopted, err := migrate.Adopt(t.Context(), conn, tc.set, dumper); err != nil || adopted {
				t.Errorf("a second Adopt = %v, %v, want nothing changed", adopted, err)
			}
			if got := ledger(t, dbURL, tc.set); !slices.Equal(got, []int64{0, tc.set.Baseline}) {
				t.Errorf("ledger after a second Adopt = %v", got)
			}
			if results, err := migrate.Up(t.Context(), conn, tc.set); err != nil || len(results) != 0 {
				t.Errorf("Up after Adopt = %v, %v, want nothing to do", results, err)
			}
		})
	}
}

// A schema that is not the baseline's is refused with what differs, and nothing
// is recorded.
func TestAdoptRefusesADifferentSchema(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			execSQL(t, dbURL, tc.sql)
			drifted := strings.Replace(asDumped(tc.sql), "\nCREATE TABLE ", "\nCREATE TABLE stray_marker_for_the_test (id integer);\n\nCREATE TABLE ", 1)

			adopted, err := migrate.Adopt(t.Context(), open(t, dbURL), tc.set, staticDumper(drifted))
			var mismatch *migrate.MismatchError
			if !errors.As(err, &mismatch) || adopted {
				t.Fatalf("Adopt = %v, %v, want a MismatchError", adopted, err)
			}
			if !strings.Contains(mismatch.Diff, "+ CREATE TABLE stray_marker_for_the_test (id integer);") {
				t.Errorf("the diff does not show the extra table:\n%s", mismatch.Diff)
			}
			if got := ledger(t, dbURL, tc.set); got != nil {
				t.Errorf("ledger = %v, want none: nothing is recorded on a refusal", got)
			}
		})
	}
}

func TestAdoptNeedsASchemaToAdopt(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			_, err := migrate.Adopt(t.Context(), open(t, dbURL), tc.set, staticDumper(""))
			if err == nil || !strings.Contains(err.Error(), "nothing to adopt") {
				t.Errorf("Adopt on an empty database = %v, want it to say there is nothing to adopt", err)
			}
		})
	}
}

// pgDump is the pg_dump of the server's major version, from PG_DUMP or the PATH.
// CI runs it in the server's container.
func pgDump(t *testing.T, dbURL string) migrate.Dumper {
	t.Helper()
	cmdline := strings.Fields(cmp.Or(os.Getenv("PG_DUMP"), "pg_dump"))
	if _, err := exec.LookPath(cmdline[0]); err != nil {
		t.Skipf("%s not found: set PG_DUMP to a pg_dump of the server's major version", cmdline[0])
	}
	return migrate.NewPgDump(dbURL)
}

// roundTrips is whether the server dumps what it was given as it was written. PGX
// (pgrust) writes the expression of a CHECK differently from Postgres, so the
// baseline, which is a pg_dump from Postgres, never matches a dump it makes.
func roundTrips(t *testing.T, dbURL string) bool {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	var version string
	if err := conn.QueryRow(t.Context(), "SELECT version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return !strings.Contains(version, "pgrust")
}

func schemaOf(t *testing.T, d migrate.Dumper, set migrate.Set) []string {
	t.Helper()
	dump, err := d.Schema(t.Context(), set.DumpArgs)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(canonical(string(dump)), "\n")
}

// canonical is the dump as Adopt reads it, through the package's own reading.
func canonical(dump string) string { return strings.Join(migrate.Canon(dump), "\n") }

// The check of P33: a database built the way Drizzle builds one is adopted without
// the schema moving by a line, and a database built from zero by goose has the
// schema that database has. Where the server writes a dump as Postgres does (CI's
// Postgres 17), that schema is also the baseline's text, and Adopt reads a real
// pg_dump to say so; PGX does not, so there Adopt reads the baseline back.
func TestAdoptLeavesTheSchemaAsItWas(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			drizzleURL := emptyDatabase(t, tc.set)
			execSQL(t, drizzleURL, tc.sql)
			d := pgDump(t, drizzleURL)
			before := schemaOf(t, d, tc.set)

			adoptFrom := d
			if !roundTrips(t, drizzleURL) {
				t.Log("this server writes CHECK expressions differently from Postgres: Adopt reads the baseline back, not a dump")
				adoptFrom = staticDumper(asDumped(tc.sql))
			} else if want := migrate.Canon(tc.sql); !slices.Equal(before, want) {
				t.Fatalf("a database that has the baseline's SQL dumps as something else:\n%s", diffLines(want, before))
			}
			conn := open(t, drizzleURL)
			if adopted, err := migrate.Adopt(t.Context(), conn, tc.set, adoptFrom); err != nil || !adopted {
				t.Fatalf("Adopt = %v, %v", adopted, err)
			}
			if after := schemaOf(t, d, tc.set); !slices.Equal(before, after) {
				t.Errorf("Adopt changed the schema:\n%s", diffLines(before, after))
			}

			freshURL := emptyDatabase(t, tc.set)
			if _, err := migrate.Up(t.Context(), open(t, freshURL), tc.set); err != nil {
				t.Fatal(err)
			}
			if fresh := schemaOf(t, pgDump(t, freshURL), tc.set); !slices.Equal(before, fresh) {
				t.Errorf("a database built from zero differs from one that was adopted:\n%s", diffLines(before, fresh))
			}
		})
	}
}

func diffLines(a, b []string) string { return migrate.Diff(a, b, 40) }
