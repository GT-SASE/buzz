package bot

import (
	"context"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The bot shares a database with buzz, whose tables live in public. These tests put a
// stand-in for buzz's tables in public, apply the bot's schema as its owner does, then
// check that public is as it was, that every bot object is in discord_bot, that bot_app
// can reach nothing in public, and that PUBLIC reaches nothing in discord_bot. Ports of
// test/db/schema-isolation.test.ts. The apply here is the plain SQL of the migrations,
// which makes no ledger, so the ledger assertion of the third case is not ported.

// publicSnapshot is what applying the bot's schema must not change: everything in
// public, and the owner's default privileges.
const publicSnapshot = `
	SELECT 'relation' AS kind, c.relname::text AS name, c.relkind::text AS detail,
	       coalesce(c.relacl::text, '') AS acl
	  FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace
	UNION ALL
	SELECT 'column', a.attrelid::regclass::text || '.' || a.attname, format_type(a.atttypid, a.atttypmod), ''
	  FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
	 WHERE c.relnamespace = 'public'::regnamespace AND a.attnum > 0 AND NOT a.attisdropped
	UNION ALL
	SELECT 'function', p.proname::text, pg_get_function_identity_arguments(p.oid), coalesce(p.proacl::text, '')
	  FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace
	UNION ALL
	SELECT 'type', t.typname::text, t.typtype::text, coalesce(t.typacl::text, '')
	  FROM pg_type t WHERE t.typnamespace = 'public'::regnamespace
	UNION ALL
	SELECT 'schema', nspname::text, nspowner::regrole::text, coalesce(nspacl::text, '')
	  FROM pg_namespace WHERE nspname = 'public'
	UNION ALL
	SELECT 'default_acl', defaclrole::regrole::text, defaclobjtype::text, defaclacl::text
	  FROM pg_default_acl
	ORDER BY 1, 2, 3`

// otherSchemas are the schemas the bot may put nothing in. discord_bot is the only one it makes.
const otherSchemas = "('pg_catalog', 'information_schema', 'public', 'discord_bot')"

// buzzTables stand in for buzz's: tables with a foreign key, a sequence and an enum.
// buzz's one function, the ballot trigger's, has EXECUTE revoked from PUBLIC (00006),
// which Postgres grants on a new function by default.
const buzzTables = `
	CREATE TYPE public.buzz_role AS ENUM ('member', 'officer');
	CREATE TABLE public.buzz_member (id serial PRIMARY KEY, secret text NOT NULL, role public.buzz_role);
	CREATE TABLE public.buzz_dues (member_id int REFERENCES public.buzz_member (id), cents int);
	INSERT INTO public.buzz_member (secret) VALUES ('buzz data');
`

// querier is a connection or a pool.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// snapshotPublic is publicSnapshot's rows.
func snapshotPublic(t testing.TB, q querier) []map[string]any {
	t.Helper()
	rows, err := q.Query(t.Context(), publicSnapshot)
	noError(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	noError(t, err)
	return out
}

// buzzBeside makes a database from nothing next to the template testdb clones: buzz's
// stand-in tables go into public, then the bot's schema is applied as its owner, which
// is what the baseline migration does. It returns the database, reached as the
// superuser and as bot_app, and public as it was before the schema went in. The
// database is dropped when the test ends.
func buzzBeside(t *testing.T, b *testdb.Bot) (*testdb.Bot, []map[string]any) {
	t.Helper()
	ctx := t.Context()
	name := "bot_iso_" + fakeID()
	if _, err := b.Admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" OWNER "+testdb.MigrationOwner); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		_, err := b.Admin.Exec(context.WithoutCancel(ctx), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		noError(t, err)
	})

	inDatabase := func(rawURL string) string {
		u, err := url.Parse(rawURL)
		noError(t, err)
		u.Path = "/" + name
		return u.String()
	}
	iso := &testdb.Bot{AdminURL: inDatabase(b.AdminURL), BotURL: inDatabase(b.BotURL), BotPassword: b.BotPassword}

	conn, err := pgx.Connect(ctx, iso.AdminURL)
	noError(t, err)
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	for _, sql := range []string{"SET ROLE " + testdb.MigrationOwner, buzzTables} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("set up buzz's tables: %v", err)
		}
	}
	publicBefore := snapshotPublic(t, conn)
	// The baseline alters bot_app, which every test of the server shares.
	release, err := testdb.LockBotRoles(ctx, b.AdminURL)
	noError(t, err)
	_, err = conn.Exec(ctx, migrations.BotSQL)
	release()
	if err != nil {
		t.Fatalf("apply the bot migrations: %v", err)
	}

	if iso.Admin, err = db.Connect(ctx, iso.AdminURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iso.Admin.Close)
	if iso.Pool, err = db.Connect(ctx, iso.BotURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iso.Pool.Close)
	return iso, publicBefore
}

// ports: test/db/schema-isolation.test.ts
func TestSchemaIsolation(t *testing.T) {
	t.Parallel()
	iso, publicBefore := buzzBeside(t, testdb.NewBot(t))
	ctx := t.Context()

	// ports: test/db/schema-isolation.test.ts the bot's migrations next to buzz's tables leave public, its grants and the owner's default privileges exactly as they were
	t.Run("leave public, its grants and the owner's default privileges exactly as they were", func(t *testing.T) {
		t.Parallel()
		if len(publicBefore) == 0 {
			t.Fatal("public held nothing before the schema went in")
		}
		if after := snapshotPublic(t, iso.Admin); !reflect.DeepEqual(after, publicBefore) {
			t.Errorf("public changed:\nbefore %v\nafter  %v", publicBefore, after)
		}
	})

	// ports: test/db/schema-isolation.test.ts the bot's migrations next to buzz's tables leave buzz's rows alone
	t.Run("leave buzz's rows alone", func(t *testing.T) {
		t.Parallel()
		if got := textColumn(t, iso, "SELECT secret FROM public.buzz_member"); !slices.Equal(got, []string{"buzz data"}) {
			t.Errorf("buzz_member holds %v", got)
		}
	})

	// ports: test/db/schema-isolation.test.ts the bot's migrations next to buzz's tables put every table, function and type, and the migration ledger, in discord_bot
	t.Run("put every table, function and type, and the migration ledger, in discord_bot", func(t *testing.T) {
		t.Parallel()
		strays := query(t, iso, `SELECT 'relation' AS kind, c.relnamespace::regnamespace::text || '.' || c.relname AS name
				FROM pg_class c
			 WHERE c.relnamespace::regnamespace::text NOT IN `+otherSchemas+`
			   AND c.relnamespace::regnamespace::text NOT LIKE 'pg_toast%'
			   AND c.relnamespace::regnamespace::text NOT LIKE 'pg_temp%'
			UNION ALL
			SELECT 'function', p.pronamespace::regnamespace::text || '.' || p.proname
				FROM pg_proc p WHERE p.pronamespace::regnamespace::text NOT IN `+otherSchemas+`
			UNION ALL
			SELECT 'type', t.typnamespace::regnamespace::text || '.' || t.typname
				FROM pg_type t
			 WHERE t.typnamespace::regnamespace::text NOT IN `+otherSchemas+`
			   AND t.typnamespace::regnamespace::text NOT LIKE 'pg_toast%'
			   AND t.typnamespace::regnamespace::text NOT LIKE 'pg_temp%'`)
		if len(strays) != 0 {
			t.Errorf("objects outside discord_bot and public: %v", strays)
		}

		inPublic := textColumn(t, iso, `SELECT relname::text FROM pg_class
			WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p', 'S', 'v', 'm', 'f')`)
		slices.Sort(inPublic)
		if want := []string{"buzz_dues", "buzz_member", "buzz_member_id_seq"}; !slices.Equal(inPublic, want) {
			t.Errorf("relations in public = %v, want %v", inPublic, want)
		}
	})

	// ports: test/db/schema-isolation.test.ts bot_app and buzz's tables holds no privilege on any relation in public
	t.Run("holds no privilege on any relation in public", func(t *testing.T) {
		t.Parallel()
		held := textColumn(t, iso, `SELECT c.relname::text FROM pg_class c
			WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
			  AND (has_table_privilege($1::text, c.oid, 'SELECT') OR has_table_privilege($1::text, c.oid, 'INSERT')
			    OR has_table_privilege($1::text, c.oid, 'UPDATE') OR has_table_privilege($1::text, c.oid, 'DELETE')
			    OR has_table_privilege($1::text, c.oid, 'TRUNCATE') OR has_table_privilege($1::text, c.oid, 'REFERENCES')
			    OR has_table_privilege($1::text, c.oid, 'TRIGGER'))
			UNION ALL
			SELECT c.relname::text FROM pg_class c
			WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'S'
			  AND (has_sequence_privilege($1::text, c.oid, 'USAGE') OR has_sequence_privilege($1::text, c.oid, 'SELECT'))`,
			testdb.BotApp)
		if len(held) != 0 {
			t.Errorf("bot_app holds a privilege on %v", held)
		}
	})

	// ports: test/db/schema-isolation.test.ts bot_app and buzz's tables refuses bot_app %s
	eachOf(t, "refuses bot_app %s", []string{
		"SELECT * FROM public.buzz_member",
		"INSERT INTO public.buzz_member (secret) VALUES ('x')",
		"UPDATE public.buzz_member SET secret = 'x'",
		"DELETE FROM public.buzz_member",
		"TRUNCATE public.buzz_member",
		"SELECT * FROM public.buzz_dues",
		"SELECT nextval('public.buzz_member_id_seq')",
		"ALTER TABLE public.buzz_member ADD COLUMN forged text",
		"DROP TABLE public.buzz_member",
		"CREATE TABLE public.forged (id int)",
	}, func(t *testing.T, sql string) {
		refused(t, iso, testdb.BotApp, sql)
		if got := textColumn(t, iso, "SELECT count(*)::text FROM public.buzz_member"); !slices.Equal(got, []string{"1"}) {
			t.Errorf("buzz_member has %v rows after it, want 1", got)
		}
	})

	// A bare name reaches public, which bot_app cannot read, so the bot's statements
	// must name discord_bot, as the store does. The login is bot_app's own, which is
	// the only way to see the settings its role carries.
	// ports: test/db/schema-isolation.test.ts bot_app and buzz's tables sees no buzz table by bare name, since nothing sets bot_app's search_path
	t.Run("sees no buzz table by bare name, since nothing sets bot_app's search_path", func(t *testing.T) {
		t.Parallel()
		_, err := iso.Pool.Exec(ctx, "SELECT * FROM buzz_member")
		if got := sqlstate(err); got != insufficientPrivilege {
			t.Errorf("SELECT * FROM buzz_member as bot_app: %v, want SQLSTATE %s", err, insufficientPrivilege)
		}
		settings := textColumn(t, iso, "SELECT unnest(setconfig) FROM pg_db_role_setting WHERE setrole = $1::regrole", testdb.BotApp)
		for _, setting := range settings {
			if strings.HasPrefix(setting, "search_path") {
				t.Errorf("bot_app carries %s", setting)
			}
		}
	})

	// ports: test/db/schema-isolation.test.ts PUBLIC and discord_bot has no grant on the schema or on any table, sequence, function or type in it
	t.Run("has no grant on the schema or on any table, sequence, function or type in it", func(t *testing.T) {
		t.Parallel()
		// Grantee 0 in an ACL is PUBLIC.
		granted := query(t, iso, `SELECT 'relation' AS kind, c.relname::text AS name
				FROM pg_class c, aclexplode(c.relacl) AS a
			 WHERE c.relnamespace = 'discord_bot'::regnamespace AND a.grantee = 0
			UNION ALL
			SELECT 'function', p.proname::text
				FROM pg_proc p, aclexplode(p.proacl) AS a
			 WHERE p.pronamespace = 'discord_bot'::regnamespace AND a.grantee = 0
			UNION ALL
			SELECT 'type', t.typname::text
				FROM pg_type t, aclexplode(t.typacl) AS a
			 WHERE t.typnamespace = 'discord_bot'::regnamespace AND a.grantee = 0
			UNION ALL
			SELECT 'schema', n.nspname::text
				FROM pg_namespace n, aclexplode(n.nspacl) AS a
			 WHERE n.nspname = 'discord_bot' AND a.grantee = 0`)
		if len(granted) != 0 {
			t.Errorf("PUBLIC holds a grant on %v", granted)
		}
	})

	// ports: test/db/schema-isolation.test.ts PUBLIC and discord_bot leaves bot_app with usage on the schema and no way to create anything in it
	t.Run("leaves bot_app with usage on the schema and no way to create anything in it", func(t *testing.T) {
		t.Parallel()
		var usage, create bool
		err := iso.Admin.QueryRow(ctx, `SELECT has_schema_privilege($1::text, 'discord_bot', 'USAGE'),
			has_schema_privilege($1::text, 'discord_bot', 'CREATE')`, testdb.BotApp).Scan(&usage, &create)
		noError(t, err)
		if !usage || create {
			t.Errorf("bot_app has usage %v and create %v on discord_bot, want true and false", usage, create)
		}
	})

	// ports: test/db/schema-isolation.test.ts PUBLIC and discord_bot keeps the migration owner as the owner of the schema
	t.Run("keeps the migration owner as the owner of the schema", func(t *testing.T) {
		t.Parallel()
		got := textColumn(t, iso, "SELECT nspowner::regrole::text FROM pg_namespace WHERE nspname = 'discord_bot'")
		if !slices.Equal(got, []string{testdb.MigrationOwner}) {
			t.Errorf("discord_bot is owned by %v, want %s", got, testdb.MigrationOwner)
		}
	})
}

// The bot's migrations keep their ledger in discord_bot, as goose's table, which the
// owner made with the schema. The bot has no use for it, and a role that could write
// it could make the owner skip or repeat a migration.
// ports: test/db/db-rules.test.ts the grants cases over LEDGER_TABLES
func TestBotAppHasNoPrivilegeOnTheMigrationLedger(t *testing.T) {
	t.Parallel()
	b := testdb.NewBot(t)
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES"} {
		var held bool
		err := b.Admin.QueryRow(t.Context(), `SELECT has_table_privilege($1::text, 'discord_bot.goose_db_version', $2)`, testdb.BotApp, privilege).Scan(&held)
		noError(t, err)
		if held {
			t.Errorf("bot_app holds %s on discord_bot.goose_db_version", privilege)
		}
	}
	var usage bool
	err := b.Admin.QueryRow(t.Context(), `SELECT has_sequence_privilege($1::text, 'discord_bot.goose_db_version_id_seq', 'USAGE')`, testdb.BotApp).Scan(&usage)
	noError(t, err)
	if usage {
		t.Error("bot_app holds USAGE on the ledger's sequence")
	}
	refused(t, b, testdb.BotApp, "SELECT * FROM discord_bot.goose_db_version")
	refused(t, b, testdb.BotApp, "DELETE FROM discord_bot.goose_db_version")
}
