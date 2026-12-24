package migrate_test

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The migration tests build databases of their own, empty, on the server in
// TEST_DATABASE_URL, and run the bot's too, as the superuser: what they check is
// the ledger, the refusals and the schema, not who owns it (the bot's suite does).

// sets are what every case runs on: a stand-in for a database Drizzle built is
// the baseline's own SQL, and no later file's, run on a plain connection, with no
// ledger.
var sets = []struct {
	set migrate.Set
	sql string
}{
	{migrate.Buzz, migrations.BuzzBaselineSQL},
	{migrate.Bot, migrations.BotBaselineSQL},
}

// versions are the versions of the set's files, oldest first.
func versions(t *testing.T, set migrate.Set) []int64 {
	t.Helper()
	files, err := fs.Glob(set.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, file := range files {
		prefix, _, _ := strings.Cut(file, "_")
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			t.Fatalf("%s does not start with a version: %v", file, err)
		}
		out = append(out, version)
	}
	if len(out) == 0 || out[0] != set.Baseline {
		t.Fatalf("%s's files are %v, want the baseline %d first", set.Name, out, set.Baseline)
	}
	return out
}

// laterVersions are the versions of the set's files after the baseline: what Up
// applies to a database that was adopted.
func laterVersions(t *testing.T, set migrate.Set) []int64 { return versions(t, set)[1:] }

// applied are the versions of the migrations an Up ran.
func applied(results []*goose.MigrationResult) []int64 {
	var out []int64
	for _, r := range results {
		out = append(out, r.Source.Version)
	}
	return out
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
		holdBotRoles(t, base)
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

// botRolesHeld are the tests that hold the bot roles lock.
var botRolesHeld sync.Map

// holdBotRoles keeps the other tests of the server from changing bot_app until t ends:
// the bot's baseline, which the test applies, alters it, and two at once fail with
// "tuple concurrently updated". A test that makes several databases takes it once.
func holdBotRoles(t *testing.T, base string) {
	t.Helper()
	if _, held := botRolesHeld.LoadOrStore(t, true); held {
		return
	}
	release, err := testdb.LockBotRoles(t.Context(), base)
	if err != nil {
		botRolesHeld.Delete(t)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		release()
		botRolesHeld.Delete(t)
	})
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

// staticDumper answers with a fixed schema, as a database that has it.
type staticDumper string

func (d staticDumper) Schema(context.Context, []string) ([]byte, error) { return []byte(d), nil }

func TestUpBuildsTheSchemaFromZero(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			dbURL := emptyDatabase(t, tc.set)
			conn := open(t, dbURL)
			results, err := migrate.Up(t.Context(), conn, tc.set)
			if err != nil {
				t.Fatal(err)
			}
			want := versions(t, tc.set)
			if got := applied(results); !slices.Equal(got, want) {
				t.Fatalf("Up applied %v, want every migration of the set, %v", got, want)
			}
			if got := ledger(t, dbURL, tc.set); !slices.Equal(got, append([]int64{0}, want...)) {
				t.Errorf("ledger = %v, want [0 %v]", got, want)
			}
			if results, err := migrate.Up(t.Context(), conn, tc.set); err != nil || len(results) != 0 {
				t.Errorf("a second Up = %v, %v, want nothing to do", results, err)
			}
		})
	}
}

// Two branches can each take a number, so a file can reach a database after a
// higher one was applied there. Up applies it rather than refusing.
func TestUpAppliesAFileNumberedBelowTheLatestApplied(t *testing.T) {
	file := func(table string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE " + table + " (id int);\n")}
	}
	files := fstest.MapFS{"00001_first.sql": file("first"), "00006_sixth.sql": file("sixth")}
	set := migrate.Set{Name: "buzz", FS: files, Ledger: migrate.Buzz.Ledger, Baseline: 1, Marker: migrate.Buzz.Marker}
	conn := open(t, emptyDatabase(t, set))
	if _, err := migrate.Up(t.Context(), conn, set); err != nil {
		t.Fatal(err)
	}
	files["00005_fifth.sql"] = file("fifth")
	applied, err := migrate.Up(t.Context(), conn, set)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Source.Version != 5 {
		t.Errorf("applied %v, want version 5 alone", applied)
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
			dumper := staticDumper(tc.set.Drizzle)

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
			// Adopt records the baseline alone: the later migrations are for Up.
			later := laterVersions(t, tc.set)
			results, err := migrate.Up(t.Context(), conn, tc.set)
			if err != nil || !slices.Equal(applied(results), later) {
				t.Errorf("Up after Adopt applied %v, %v, want the later migrations, %v", applied(results), err, later)
			}
			if got := ledger(t, dbURL, tc.set); !slices.Equal(got, append([]int64{0}, versions(t, tc.set)...)) {
				t.Errorf("ledger after Up = %v", got)
			}
			if results, err := migrate.Up(t.Context(), conn, tc.set); err != nil || len(results) != 0 {
				t.Errorf("a second Up = %v, %v, want nothing to do", results, err)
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
			drifted := strings.Replace(tc.set.Drizzle, "\nCREATE TABLE ", "\nCREATE TABLE stray_marker_for_the_test (id integer);\n\nCREATE TABLE ", 1)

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

func schemaOf(t *testing.T, d migrate.Dumper, set migrate.Set) []string {
	t.Helper()
	dump, err := d.Schema(t.Context(), set.DumpArgs)
	if err != nil {
		t.Fatal(err)
	}
	return migrate.Canon(string(dump))
}

// The check of P33, on a real server and a real pg_dump. A database that has the
// baseline's SQL stands in for one Drizzle built, and dumps as one: that is what
// holds the baseline to the schema production has. Adopt then records it without the
// schema moving by a line, and once Up has applied the later migrations a database
// built from zero by goose has the same schema as the one that was adopted.
func TestAdoptLeavesTheSchemaAsItWas(t *testing.T) {
	for _, tc := range sets {
		t.Run(tc.set.Name, func(t *testing.T) {
			drizzleURL := emptyDatabase(t, tc.set)
			execSQL(t, drizzleURL, tc.sql)
			d := pgDump(t, drizzleURL)
			before := schemaOf(t, d, tc.set)
			if want := migrate.Canon(tc.set.Drizzle); !slices.Equal(before, want) {
				t.Fatalf("a database with the baseline's SQL does not dump as one Drizzle built:\n%s", migrate.Diff(want, before, 40))
			}

			conn := open(t, drizzleURL)
			if adopted, err := migrate.Adopt(t.Context(), conn, tc.set, d); err != nil || !adopted {
				t.Fatalf("Adopt = %v, %v", adopted, err)
			}
			if after := schemaOf(t, d, tc.set); !slices.Equal(before, after) {
				t.Errorf("Adopt changed the schema:\n%s", migrate.Diff(before, after, 40))
			}

			if _, err := migrate.Up(t.Context(), conn, tc.set); err != nil {
				t.Fatal(err)
			}
			migrated := schemaOf(t, d, tc.set)
			if len(laterVersions(t, tc.set)) == 0 && !slices.Equal(before, migrated) {
				t.Errorf("Up with nothing to apply changed the schema:\n%s", migrate.Diff(before, migrated, 40))
			}

			freshURL := emptyDatabase(t, tc.set)
			if _, err := migrate.Up(t.Context(), open(t, freshURL), tc.set); err != nil {
				t.Fatal(err)
			}
			if fresh := schemaOf(t, pgDump(t, freshURL), tc.set); !slices.Equal(migrated, fresh) {
				t.Errorf("a database built from zero differs from one that was adopted and migrated:\n%s", migrate.Diff(migrated, fresh, 40))
			}
		})
	}
}

// A database Drizzle built has buzz_parity_diff, and the baseline makes it; migration
// 00002 drops it. So a database built from zero has none, and neither has one that was
// adopted and then migrated, which has it until Up runs.
func TestTheParityTableIsDroppedFromZeroAndAfterAdopt(t *testing.T) {
	hasTable := func(dbURL string) bool {
		t.Helper()
		var has bool
		conn, err := pgx.Connect(t.Context(), dbURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
		if err := conn.QueryRow(t.Context(), "SELECT to_regclass('public.buzz_parity_diff') IS NOT NULL").Scan(&has); err != nil {
			t.Fatal(err)
		}
		return has
	}

	t.Run("from zero", func(t *testing.T) {
		dbURL := emptyDatabase(t, migrate.Buzz)
		if _, err := migrate.Up(t.Context(), open(t, dbURL), migrate.Buzz); err != nil {
			t.Fatal(err)
		}
		if hasTable(dbURL) {
			t.Error("a database built from zero has buzz_parity_diff")
		}
	})

	t.Run("adopted, then migrated", func(t *testing.T) {
		dbURL := emptyDatabase(t, migrate.Buzz)
		execSQL(t, dbURL, migrations.BuzzBaselineSQL)
		if !hasTable(dbURL) {
			t.Fatal("the stand-in for a Drizzle database has no buzz_parity_diff, which the baseline makes")
		}
		conn := open(t, dbURL)
		if adopted, err := migrate.Adopt(t.Context(), conn, migrate.Buzz, staticDumper(migrate.Buzz.Drizzle)); err != nil || !adopted {
			t.Fatalf("Adopt = %v, %v", adopted, err)
		}
		if !hasTable(dbURL) {
			t.Error("Adopt dropped buzz_parity_diff: it records the baseline and changes no schema")
		}
		if _, err := migrate.Up(t.Context(), conn, migrate.Buzz); err != nil {
			t.Fatal(err)
		}
		if hasTable(dbURL) {
			t.Error("an adopted database still has buzz_parity_diff after Up")
		}
	})
}

// Migration 00004 lets the two image tables hold a JPEG or a PNG as well as the WebP they
// were made for, and nothing else. Its Down puts the WebP-only rule back, and refuses
// while a row of another type is stored rather than delete an upload.
func TestImageTypesMigrationWidensTheChecksAndDownRestoresThem(t *testing.T) {
	dbURL := emptyDatabase(t, migrate.Buzz)
	conn := open(t, dbURL)
	if _, err := migrate.Up(t.Context(), conn, migrate.Buzz); err != nil {
		t.Fatal(err)
	}
	execSQL(t, dbURL, `INSERT INTO buzz_user (id, email) VALUES ('u1', 'u1@gatech.edu'), ('u2', 'u2@gatech.edu'), ('u3', 'u3@gatech.edu'), ('u4', 'u4@gatech.edu')`)

	store := func(contentType string, n int) error {
		t.Helper()
		pg, err := pgx.Connect(t.Context(), dbURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = pg.Close(context.WithoutCancel(t.Context())) }()
		etag := strings.Repeat("a", 32)
		if _, err := pg.Exec(t.Context(), `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ($1, $2, 3, 'YWJj', $3)`, "u"+strconv.Itoa(n), contentType, etag); err != nil {
			return err
		}
		_, err = pg.Exec(t.Context(), `INSERT INTO buzz_page_image ("contentType", "byteSize", width, height, bytes, etag) VALUES ($1, 3, 1, 1, 'YWJj', $2)`, contentType, etag)
		return err
	}
	refused := func(err error) bool {
		var pgErr *pgconn.PgError
		return errors.As(err, &pgErr) && pgErr.Code == "23514"
	}

	for i, contentType := range []string{"image/webp", "image/jpeg", "image/png"} {
		if err := store(contentType, i+1); err != nil {
			t.Errorf("%s after Up: %v", contentType, err)
		}
	}
	if err := store("image/gif", 4); !refused(err) {
		t.Errorf("image/gif after Up: %v, want the CHECK to refuse it", err)
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrate.Buzz.FS, goose.WithTableName(migrate.Buzz.Ledger))
	if err != nil {
		t.Fatal(err)
	}
	const image = 4 // 00004_image_types.sql
	if _, err := provider.DownTo(t.Context(), image-1); err == nil {
		t.Error("Down with a JPEG and a PNG stored succeeded, want it refused")
	}
	execSQL(t, dbURL, `DELETE FROM buzz_board_photo WHERE "contentType" <> 'image/webp'; DELETE FROM buzz_page_image WHERE "contentType" <> 'image/webp'`)
	if _, err := provider.DownTo(t.Context(), image-1); err != nil {
		t.Fatalf("Down once only WebP is stored: %v", err)
	}
	if err := store("image/jpeg", 4); !refused(err) {
		t.Errorf("image/jpeg after Down: %v, want the CHECK to refuse it", err)
	}
	if _, err := provider.UpTo(t.Context(), image); err != nil {
		t.Fatalf("Up again: %v", err)
	}
	if err := store("image/jpeg", 4); err != nil {
		t.Errorf("image/jpeg after Up again: %v", err)
	}
}

// The owner's role carries the request path's 10 s statement_timeout on Neon, which
// would cancel a slow migration halfway, and waits on a lock without end. Open's
// connections run with their own: a long statement, a short wait for a lock.
func TestOpenOverridesTheDatabasesTimeouts(t *testing.T) {
	dbURL := emptyDatabase(t, migrate.Buzz)
	execSQL(t, dbURL, `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET statement_timeout = ''10s''', current_database()); END $$`)
	execSQL(t, dbURL, `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET lock_timeout = ''1min''', current_database()); END $$`)
	show := func(row interface{ Scan(...any) error }) string {
		var got string
		if err := row.Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	plain, err := pgx.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Close(context.WithoutCancel(t.Context())) }()
	if got := show(plain.QueryRow(t.Context(), "SHOW statement_timeout")); got != "10s" {
		t.Fatalf("a plain connection has statement_timeout %q, want the database's 10s: the setup did not take", got)
	}
	if got := show(plain.QueryRow(t.Context(), "SHOW lock_timeout")); got != "1min" {
		t.Fatalf("a plain connection has lock_timeout %q, want the database's 1min: the setup did not take", got)
	}

	conn := open(t, dbURL)
	if got := show(conn.QueryRowContext(t.Context(), "SHOW statement_timeout")); got != "10min" {
		t.Errorf("a migration connection has statement_timeout %q, want 10min", got)
	}
	if got := show(conn.QueryRowContext(t.Context(), "SHOW lock_timeout")); got != "3s" {
		t.Errorf("a migration connection has lock_timeout %q, want 3s", got)
	}
}

// roleBlock is the bot baseline's statement block that makes the role, with the
// role's name swapped for one of the test's own: bot_app is shared by every test of
// the server, so a test may not drop or change it.
func roleBlock(t *testing.T, role string) string {
	t.Helper()
	_, rest, ok := strings.Cut(migrations.BotSQL, "-- +goose StatementBegin\n")
	if !ok {
		t.Fatal("the bot baseline has no statement block")
	}
	block, _, ok := strings.Cut(rest, "\n-- +goose StatementEnd")
	if !ok {
		t.Fatal("the bot baseline's statement block does not end")
	}
	if !strings.Contains(block, "bot_app") {
		t.Fatal("the statement block does not name bot_app")
	}
	return strings.ReplaceAll(block, "bot_app", role)
}

// The role the bot logs in as, however it came to be: made by the baseline, or made
// first by the owner as docs/discord-bot/SETUP.md has it. Either way it ends with the bot's
// bounds on what it starts, and a role with more power than the bot may is refused
// rather than trusted. Run as the owner, a role that may create roles and is no
// superuser, which is who runs it on Neon.
func TestBotRoleBlock(t *testing.T) {
	dbURL := emptyDatabase(t, migrate.Bot) // Makes migration_owner too.
	const asSetupDoc = "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS"
	for _, tc := range []struct {
		name string
		// make runs as the owner (own) or as the superuser (super), before the block.
		own, super string
		wantErr    bool
	}{
		{name: "the role is missing"},
		{name: "the owner made it as SETUP.md says", own: asSetupDoc},
		{name: "it can create roles", super: "LOGIN NOINHERIT CREATEROLE", wantErr: true},
		{name: "it inherits", super: "LOGIN INHERIT", wantErr: true},
		{name: "it bypasses row security", super: "LOGIN NOINHERIT BYPASSRLS", wantErr: true},
		{name: "it is a superuser", super: "LOGIN NOINHERIT SUPERUSER", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := make([]byte, 5)
			if _, err := rand.Read(suffix); err != nil {
				t.Fatal(err)
			}
			role := "bot_app_t_" + hex.EncodeToString(suffix)
			ctx := t.Context()
			conn, err := pgx.Connect(ctx, dbURL)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = conn.Exec(context.WithoutCancel(ctx), "RESET ROLE")
				_, _ = conn.Exec(context.WithoutCancel(ctx), "DROP ROLE IF EXISTS "+role)
				_ = conn.Close(context.WithoutCancel(ctx))
			})
			run := func(sql string) error { _, err := conn.Exec(ctx, sql); return err }

			if tc.super != "" {
				if err := run("CREATE ROLE " + role + " " + tc.super); err != nil {
					t.Fatal(err)
				}
			}
			if err := run("SET ROLE migration_owner"); err != nil {
				t.Fatal(err)
			}
			if tc.own != "" {
				if err := run("CREATE ROLE " + role + " " + tc.own); err != nil {
					t.Fatal(err)
				}
			}
			err = run(roleBlock(t, role))

			if tc.wantErr {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "42501" || !strings.Contains(pgErr.Message, "more power than the bot may") {
					t.Fatalf("the block = %v, want the refusal 42501 that says the role has more power than the bot may", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := run("RESET ROLE"); err != nil {
				t.Fatal(err)
			}
			var settings []string
			err = conn.QueryRow(ctx, "SELECT coalesce((SELECT setconfig FROM pg_db_role_setting WHERE setrole = $1::regrole AND setdatabase = 0), '{}')", role).Scan(&settings)
			if err != nil {
				t.Fatal(err)
			}
			// The server stores a setting under its canonical name (TimeZone).
			for i := range settings {
				settings[i] = strings.ToLower(settings[i])
			}
			slices.Sort(settings)
			want := []string{"idle_in_transaction_session_timeout=15s", "statement_timeout=10s", "timezone=utc"}
			if !slices.Equal(settings, want) {
				t.Errorf("the role's settings = %v, want %v", settings, want)
			}
			var super, inherit, createRole, bypass, login bool
			err = conn.QueryRow(ctx, "SELECT rolsuper, rolinherit, rolcreaterole, rolbypassrls, rolcanlogin FROM pg_roles WHERE rolname = $1", role).Scan(&super, &inherit, &createRole, &bypass, &login)
			if err != nil {
				t.Fatal(err)
			}
			if super || inherit || createRole || bypass || !login {
				t.Errorf("the role is super %v, inherit %v, createrole %v, bypassrls %v, login %v; want only login", super, inherit, createRole, bypass, login)
			}
		})
	}
}
