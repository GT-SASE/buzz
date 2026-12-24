// Package migrate runs the goose migrations of the two schemas, and adopts a
// database that Drizzle built before goose took over (P33).
//
// goose keeps one ledger per schema: public.goose_db_version for buzz and
// discord_bot.goose_db_version for the bot. Drizzle's own ledgers
// (drizzle.__drizzle_migrations, discord_bot.drizzle_migrations) are left as
// they are, and no dump of either schema holds them; nor does it hold
// discord_bot.schema_migrations, the ledger of the bot's migrator before Drizzle,
// which production still has.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
)

// Set is the migrations of one schema.
type Set struct {
	// Name is what the command line calls the set.
	Name string
	// FS holds the migration files at its root.
	FS fs.FS
	// Ledger is goose's version table, schema-qualified. It is made in the schema
	// of the set, so for the bot that schema has to exist first (docs/discord-bot/SETUP.md).
	Ledger string
	// Baseline is the version of the migration that holds the whole schema as
	// Drizzle left it. Adopting a database records it as applied.
	Baseline int64
	// Drizzle is what pg_dump writes for a database that Drizzle built, which a
	// database is adopted only if it dumps as.
	Drizzle string
	// Marker is a table that every database Drizzle built has, and a database
	// goose built has once the baseline ran. A database with it and no baseline in
	// the ledger is one that `up` would fail on halfway.
	Marker string
	// DumpArgs narrow a pg_dump to the set's schema, and leave out both ledgers.
	DumpArgs []string
}

var (
	// Buzz is buzz's tables, in the public schema.
	Buzz = Set{
		Name:     "buzz",
		FS:       migrations.Buzz,
		Ledger:   "public.goose_db_version",
		Baseline: 1,
		Drizzle:  migrations.DrizzleBuzz,
		Marker:   "public.buzz_user",
		DumpArgs: []string{"--exclude-schema=drizzle", "--exclude-schema=discord_bot", "--no-privileges", "--exclude-table=public.goose_db_version*"},
	}
	// Bot is the bot's schema, with its grants and row policies. The role the
	// grants name is made by the baseline when it is missing.
	Bot = Set{
		Name:     "bot",
		FS:       migrations.Bot,
		Ledger:   "discord_bot.goose_db_version",
		Baseline: 1,
		Drizzle:  migrations.DrizzleBot,
		Marker:   "discord_bot.events",
		DumpArgs: []string{"--schema=discord_bot", "--exclude-table=discord_bot.drizzle_migrations*", "--exclude-table=discord_bot.schema_migrations*", "--exclude-table=discord_bot.goose_db_version*"},
	}
)

// Lookup is the set the command line names.
func Lookup(name string) (Set, bool) {
	for _, s := range []Set{Buzz, Bot} {
		if s.Name == name {
			return s, true
		}
	}
	return Set{}, false
}

// statementTimeout is the longest a statement of a migration may run. The owner's
// role carries the request path's 10 s (`ALTER ROLE ... SET statement_timeout`), which
// would cancel a slow index build or backfill halfway; a finite value, not none, so a
// statement stuck behind another session's lock fails the build rather than holds it.
const statementTimeout = "10min"

// lockTimeout is the longest a migration waits for a lock another session holds, so
// a change to a table the app is using gives up and says so (55P03) rather than
// queue behind its transactions and make every later one queue behind it; run it
// again at a quieter moment. docs/discord-bot/RUNBOOK.md promises the same.
const lockTimeout = "3s"

// Open is a handle on the database for migrating it. A migration holds a
// session-level lock, so rawURL is the direct endpoint, never a pooler. Every
// connection runs with statementTimeout instead of the role's, with lockTimeout, and
// with a non-empty role taken on, as the owner of a database does that has no login
// of its own.
func Open(rawURL, role string) (*sql.DB, error) {
	cfg, err := db.MigrationConfig(rawURL)
	if err != nil {
		return nil, err
	}
	return stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		if _, err := c.Exec(ctx, "SET statement_timeout = '"+statementTimeout+"'"); err != nil {
			return err
		}
		if _, err := c.Exec(ctx, "SET lock_timeout = '"+lockTimeout+"'"); err != nil {
			return err
		}
		if role == "" {
			return nil
		}
		_, err := c.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
		return err
	})), nil
}

// ErrUnadopted is Up's refusal of a database that Drizzle built.
var ErrUnadopted = errors.New("the database was built by Drizzle")

// Up applies every pending migration of the set, one at a time under a lock, so
// two runs at once take turns and the second finds nothing to do. It returns
// the migrations it applied.
func Up(ctx context.Context, conn *sql.DB, set Set) ([]*goose.MigrationResult, error) {
	if err := hasSchema(ctx, conn, set); err != nil {
		return nil, err
	}
	built, err := hasTable(ctx, conn, set.Marker)
	if err != nil {
		return nil, err
	}
	if built {
		adopted, err := baselineRecorded(ctx, conn, set)
		if err != nil {
			return nil, err
		}
		if !adopted {
			return nil, fmt.Errorf("%s: %w: run `buzzctl migrate adopt %s` on it first", set.Name, ErrUnadopted, set.Name)
		}
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	// Out of order is allowed: two branches can each take a number, and the lower
	// one may reach a database after the higher one has been applied there. goose
	// would otherwise refuse it, and with it the production build.
	p, err := goose.NewProvider(goose.DialectPostgres, conn, set.FS, goose.WithTableName(set.Ledger), goose.WithSessionLocker(locker),
		goose.WithAllowOutofOrder(true))
	if err != nil {
		return nil, err
	}
	return p.Up(ctx)
}

// MismatchError is Adopt's refusal: the database's schema is not the one Drizzle left.
type MismatchError struct {
	Set string
	// Diff lists the lines that differ: `-` is in what Drizzle left only, `+` in the
	// database only.
	Diff string
}

func (e *MismatchError) Error() string {
	return fmt.Sprintf("the %s schema of the database is not the one the Drizzle migrations left, so nothing was recorded:\n%s", e.Set, e.Diff)
}

// Adopt records the baseline of the set as applied on a database that Drizzle
// built, without running it, once it has checked that the database's schema is
// the one the Drizzle migrations left. The check compares a read-only pg_dump with
// Set.Drizzle, not Drizzle's ledger, whose hashes need not match any file. A test
// holds the baseline to that same dump, so a database that dumps as it is a
// database the baseline would have made. It returns false when the baseline was
// already recorded, which changes nothing. Whatever the set's later migrations
// are, they stay pending for Up.
func Adopt(ctx context.Context, conn *sql.DB, set Set, dumper Dumper) (adopted bool, err error) {
	// One run at a time, under the lock goose's own runs take, on a connection of
	// its own; the provider below has no locker, so it cannot wait on this one.
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return false, err
	}
	c, err := conn.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close() }()
	if err := locker.SessionLock(ctx, c); err != nil {
		return false, err
	}
	defer func() {
		if uerr := locker.SessionUnlock(context.WithoutCancel(ctx), c); uerr != nil {
			err = errors.Join(err, uerr)
		}
	}()

	recorded, err := baselineRecorded(ctx, conn, set)
	if err != nil || recorded {
		return false, err
	}
	built, err := hasTable(ctx, conn, set.Marker)
	if err != nil {
		return false, err
	}
	if !built {
		return false, fmt.Errorf("%s: the database has no %s, so there is nothing to adopt: run `buzzctl migrate up %s`", set.Name, set.Marker, set.Name)
	}
	dump, err := dumper.Schema(ctx, set.DumpArgs)
	if err != nil {
		return false, err
	}
	if d := diff(canon(set.Drizzle), canon(string(dump)), 200); d != "" {
		return false, &MismatchError{Set: set.Name, Diff: d}
	}

	// The provider makes the ledger, with its version 0 row, when it is missing.
	p, err := goose.NewProvider(goose.DialectPostgres, conn, set.FS, goose.WithTableName(set.Ledger))
	if err != nil {
		return false, err
	}
	if _, err := p.GetDBVersion(ctx); err != nil {
		return false, err
	}
	store, err := database.NewStore(database.DialectPostgres, set.Ledger)
	if err != nil {
		return false, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := store.Insert(ctx, tx, database.InsertRequest{Version: set.Baseline}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// hasSchema is an error unless the schema of the set's ledger exists. The owner makes
// the bot's before its first migration, because the ledger lives in it (docs/discord-bot/SETUP.md).
func hasSchema(ctx context.Context, conn *sql.DB, set Set) error {
	schema, _, _ := strings.Cut(set.Ledger, ".")
	var exists bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regnamespace($1) IS NOT NULL", schema).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s: the %s schema does not exist: the owner makes it before the first migration (docs/discord-bot/SETUP.md)", set.Name, schema)
	}
	return nil
}

// hasTable reports whether the schema-qualified table exists.
func hasTable(ctx context.Context, conn *sql.DB, name string) (bool, error) {
	var exists bool
	err := conn.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists)
	return exists, err
}

// baselineRecorded reports whether the set's ledger exists and has the baseline
// applied.
func baselineRecorded(ctx context.Context, conn *sql.DB, set Set) (bool, error) {
	ledger, err := hasTable(ctx, conn, set.Ledger)
	if err != nil || !ledger {
		return false, err
	}
	var recorded bool
	// The ledger's name is a constant of this package.
	q := "SELECT EXISTS (SELECT 1 FROM " + set.Ledger + " WHERE version_id = $1 AND is_applied)"
	err = conn.QueryRowContext(ctx, q, set.Baseline).Scan(&recorded) //nolint:gosec // G202: see above.
	return recorded, err
}

// Applied is the lines Up prints for what it did.
func Applied(results []*goose.MigrationResult) string {
	var b strings.Builder
	for _, r := range results {
		b.WriteString(r.String() + "\n")
	}
	return b.String()
}
