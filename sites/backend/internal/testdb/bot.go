package testdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/db/schema"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
)

// The roles of a Neon project that holds the bot, by the names the bot's
// migrations and docs/SETUP.md give them.
const (
	// BotApp is the role the bot logs in as.
	BotApp = "bot_app"
	// MigrationOwner owns the database, the discord_bot schema and everything in it.
	MigrationOwner = "migration_owner"
	// OtherRole has no grants at all, and stands in for any role that is not the
	// bot or the owner.
	OtherRole = "other_role"
)

// botRoles is what a server has before the first migration, and what the
// baseline migration (0001) makes of bot_app: an owner that is not a superuser
// but may create roles, and the bot's login with its bounds on anything it starts. Safe to
// run again.
const botRoles = `
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'migration_owner') THEN
    CREATE ROLE migration_owner NOLOGIN NOSUPERUSER CREATEROLE;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'other_role') THEN
    CREATE ROLE other_role NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'bot_app') THEN
    CREATE ROLE bot_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
  END IF;
END;
$$;
ALTER ROLE bot_app SET statement_timeout = '10s';
ALTER ROLE bot_app SET idle_in_transaction_session_timeout = '15s';
ALTER ROLE bot_app SET timezone = 'UTC';
`

// Bot is a database made as the bot's is on Neon: built from db/schema/bot.sql by the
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

// NewBot returns a fresh bot database, cloned from a template that holds
// db/schema/bot.sql, and drops it when the test ends. It skips under -short and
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
	template, err := ensureBotTemplate(ctx, admin, base, password)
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

// ensureBotTemplate makes the roles and the template database for the current
// bot.sql, named by a hash of it, once per server: concurrent test binaries queue on
// an advisory lock. The password is set every time, because another suite on a shared
// server may have changed it.
func ensureBotTemplate(ctx context.Context, admin *pgx.Conn, base, password string) (string, error) {
	sum := sha256.Sum256([]byte(schema.Bot + botRoles))
	name := "bot_tpl_" + hex.EncodeToString(sum[:6])

	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", "bot_roles"); err != nil {
		return "", err
	}
	defer func() {
		_, _ = admin.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtextextended($1, 0))", "bot_roles")
	}()

	if _, err := admin.Exec(ctx, botRoles); err != nil {
		return "", fmt.Errorf("make the roles: %w", err)
	}
	// ALTER ROLE takes no parameter, so the server quotes the literal.
	var alter string
	if err := admin.QueryRow(ctx, "SELECT format('ALTER ROLE "+BotApp+" PASSWORD %L', $1::text)", password).Scan(&alter); err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, alter); err != nil {
		return "", err
	}

	var built bool
	err := admin.QueryRow(ctx, "SELECT coalesce((SELECT datistemplate FROM pg_database WHERE datname = $1), false)", name).Scan(&built)
	if err != nil || built {
		return name, err
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)"); err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)+" OWNER "+MigrationOwner); err != nil {
		return "", err
	}
	conn, err := pgx.Connect(ctx, withDatabase(base, name))
	if err != nil {
		return "", err
	}
	// The dump makes the schema itself, so the owner makes it here too: as the owner, in
	// a database it owns, which is as docs/SETUP.md has it run.
	_, err = conn.Exec(ctx, "SET ROLE "+MigrationOwner)
	if err == nil {
		_, err = conn.Exec(ctx, schema.Bot)
	}
	_ = conn.Close(context.WithoutCancel(ctx))
	if err != nil {
		return "", fmt.Errorf("apply db/schema/bot.sql: %w", err)
	}
	_, err = admin.Exec(ctx, "ALTER DATABASE "+quote(name)+" IS_TEMPLATE true")
	return name, err
}
