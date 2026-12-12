package testdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
)

// The roles of a Neon project that holds the bot, by the names the bot's
// migrations and docs/discord-bot/SETUP.md give them.
const (
	// BotApp is the role the bot logs in as.
	BotApp = "bot_app"
	// MigrationOwner owns the database, the discord_bot schema and everything in it.
	MigrationOwner = "migration_owner"
	// OtherRole has no grants at all, and stands in for any role that is not the
	// bot or the owner.
	OtherRole = "other_role"
)

// botRoles is what a server has before the first migration: an owner that is not a
// superuser but may create roles, and a role with no grants. The baseline migration
// makes bot_app itself, with its bounds on anything it starts, when the server has none,
// and sets those bounds on one it finds, which takes the owner's admin option on it. A
// server whose bot_app an older run of these tests made, as the superuser, gets that
// option here. Safe to run again.
const botRoles = `
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'migration_owner') THEN
    CREATE ROLE migration_owner NOLOGIN NOSUPERUSER CREATEROLE;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'other_role') THEN
    CREATE ROLE other_role NOLOGIN;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'bot_app')
     AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                     WHERE m.roleid = to_regrole('bot_app') AND m.member = to_regrole('migration_owner') AND m.admin_option) THEN
    GRANT bot_app TO migration_owner WITH ADMIN OPTION;
  END IF;
END;
$$;
`

// Bot is a database made as the bot's is on Neon: built from the bot's migrations by the
// migration owner, which owns it, with the bot's role logging in to it.
type Bot struct {
	// Admin is the superuser of TEST_DATABASE_URL, for setting up rows bot_app
	// cannot write and reading what it cannot read.
	Admin *pgxpool.Pool
	// Pool is logged in as bot_app, by the same constructor production uses.
	Pool *pgxpool.Pool
	// AdminURL and BotURL reach this database as the superuser and as bot_app.
	AdminURL, BotURL string
	// BotPassword is bot_app's, for a test that logs in with a wrong one.
	BotPassword string
}

// NewBot returns a fresh bot database, cloned from a template that the bot's
// goose migrations built, and drops it when the test ends. It skips under -short and
// without TEST_DATABASE_URL, as New does. The roles are cluster-wide: it makes
// migration_owner, bot_app and other_role if the server has none, and gives bot_app
// BOT_APP_PASSWORD, or a fixed one for a throwaway server.
func NewBot(t testing.TB) *Bot {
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

	// Guard knows the host only. This makes and changes roles of the whole server, so it
	// also wants a superuser, which a tunnel to a hosted database would not give.
	var super bool
	if err := admin.QueryRow(ctx, "SELECT rolsuper FROM pg_catalog.pg_roles WHERE rolname = current_user").Scan(&super); err != nil || !super {
		t.Fatalf("%s must log in as a superuser of a disposable server: %v", envKey, err)
	}

	password := os.Getenv("BOT_APP_PASSWORD")
	if password == "" {
		password = "bot-app-test" //nolint:gosec // G101: the login of a role on a disposable local server.
	}
	template, err := botTemplate(ctx, admin, base, password)
	if err != nil {
		t.Fatalf("build the bot template database: %v", err)
	}
	name, err := randomName()
	if err != nil {
		t.Fatal(err)
	}
	// The copy keeps the template's owner only when told to: the schema is closed to
	// PUBLIC, so what the owner made is reachable only while it owns the database.
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)+" TEMPLATE "+quote(template)+" OWNER "+MigrationOwner); err != nil {
		t.Fatalf("clone the template: %v", err)
	}
	t.Cleanup(func() { drop(base, name) })

	b := &Bot{AdminURL: withDatabase(base, name), BotPassword: password}
	u, err := url.Parse(b.AdminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(BotApp, password)
	b.BotURL = u.String()

	if b.Admin, err = db.Connect(ctx, b.AdminURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Admin.Close)
	if b.Pool, err = db.Connect(ctx, b.BotURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Pool.Close)
	return b
}

// LockBotRoles blocks until no other test, in this binary or in another one on the
// server, is changing the server's bot roles, and returns the release. The bot's
// baseline alters bot_app, a row every database of the server shares, so a run of it
// (the template build, a test that applies it by hand) holds this lock: two at once
// fail with "tuple concurrently updated", or wait out the migration's 3 s lock timeout
// behind the other's transaction. An advisory lock belongs to the database its session
// is in, and the tests of one server may use different databases, so it is taken in the
// server's postgres database, whichever one base names.
func LockBotRoles(ctx context.Context, base string) (release func(), err error) {
	conn, err := pgx.Connect(ctx, withDatabase(base, "postgres"))
	if err != nil {
		return nil, fmt.Errorf("connect to take the bot roles lock: %w", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", "bot_roles"); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	// Closing the session releases its advisory locks.
	return func() { _ = conn.Close(context.WithoutCancel(ctx)) }, nil
}

// ensureBotTemplate makes the roles and the template database for the current
// bot migrations, named by a hash of it, once per server: concurrent test binaries queue on
// an advisory lock. The roles and password are set once per process and server, so
// runs that share a server need the same BOT_APP_PASSWORD.
func ensureBotTemplate(ctx context.Context, admin *pgx.Conn, base, password string) (string, error) {
	sum := sha256.Sum256([]byte(migrations.BotSQL + botRoles))
	name := "bot_tpl_" + hex.EncodeToString(sum[:6])

	release, err := LockBotRoles(ctx, base)
	if err != nil {
		return "", err
	}
	defer release()

	if _, err := admin.Exec(ctx, botRoles); err != nil {
		return "", fmt.Errorf("make the roles: %w", err)
	}
	var built bool
	err = admin.QueryRow(ctx, "SELECT coalesce((SELECT datistemplate FROM pg_database WHERE datname = $1), false)", name).Scan(&built)
	if err != nil {
		return "", err
	}
	if !built {
		if err := buildBotTemplate(ctx, admin, base, name); err != nil {
			return "", err
		}
	}
	// ALTER ROLE takes no parameter, so the server quotes the literal. bot_app is there
	// by now: the baseline migration made it, or an earlier suite did.
	var alter string
	if err := admin.QueryRow(ctx, "SELECT format('ALTER ROLE "+BotApp+" PASSWORD %L', $1::text)", password).Scan(&alter); err != nil {
		return "", err
	}
	_, err = admin.Exec(ctx, alter)
	return name, err
}

// buildBotTemplate makes the database name, owned by the migration owner, and runs the
// bot's migrations in it as that owner, in a database it owns, which is as docs/discord-bot/SETUP.md
// has it run. The owner makes the schema first, because the migration ledger lives in it.
// A template counts as built when it is marked IS_TEMPLATE, the last step, so a build
// that died halfway is rebuilt.
func buildBotTemplate(ctx context.Context, admin *pgx.Conn, base, name string) error {
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)"); err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)+" OWNER "+MigrationOwner); err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, withDatabase(base, name))
	if err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE SCHEMA discord_bot AUTHORIZATION "+MigrationOwner)
	_ = conn.Close(context.WithoutCancel(ctx))
	if err != nil {
		return fmt.Errorf("make the schema: %w", err)
	}
	if err := migrateUp(ctx, withDatabase(base, name), MigrationOwner, migrate.Bot); err != nil {
		return fmt.Errorf("apply the bot migrations: %w", err)
	}
	_, err = admin.Exec(ctx, "ALTER DATABASE "+quote(name)+" IS_TEMPLATE true")
	return err
}

// botTemplates remembers the bot template this process has made ready, by server
// and password. The roles, the template and bot_app's password are the same for
// every test of a run, and ALTER ROLE on a shared catalog row is not free: each
// one forced the next login of every connection to rebuild its caches.
var botTemplates struct {
	sync.Mutex
	ready map[string]string
}

// botTemplate is ensureBotTemplate, once per server and password in this process.
func botTemplate(ctx context.Context, admin *pgx.Conn, base, password string) (string, error) {
	botTemplates.Lock()
	defer botTemplates.Unlock()
	key := base + "\x00" + password
	if name, ok := botTemplates.ready[key]; ok {
		return name, nil
	}
	name, err := ensureBotTemplate(ctx, admin, base, password)
	if err != nil {
		return "", err
	}
	if botTemplates.ready == nil {
		botTemplates.ready = map[string]string{}
	}
	botTemplates.ready[key] = name
	return name, nil
}
