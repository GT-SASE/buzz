package migrate

import (
	neturl "net/url"
	"slices"
	"strings"
	"testing"
)

// Two dumps of databases with the same schema read the same once what says nothing
// about the schema is gone.
func TestCanonReadsOnlyTheSchema(t *testing.T) {
	t.Parallel()
	a := "--\n-- PostgreSQL database dump\n--\n\n\\restrict AAAA\n\n" +
		"SET statement_timeout = 0;\nSET transaction_timeout = 0;\nSELECT pg_catalog.set_config('search_path', '', false);\nSET default_table_access_method = heap;\n\n" +
		"CREATE SCHEMA discord_bot;\n\nCREATE TABLE discord_bot.t (\n    id integer NOT NULL\n);\n\n\\unrestrict AAAA\n"
	b := strings.ReplaceAll(strings.ReplaceAll(a, "AAAA", "BBBB"), "\n", "\r\n") + "   \r\n"
	want := []string{"CREATE SCHEMA discord_bot;", "CREATE TABLE discord_bot.t (", "    id integer NOT NULL", ");"}
	for name, got := range map[string][]string{"a": canon(a), "b": canon(b)} {
		if !slices.Equal(got, want) {
			t.Errorf("canon(%s) = %q, want %q", name, got, want)
		}
	}
}

// A Neon project has extensions installed that no table here uses, and a dump of
// the database lists them; a Drizzle-built dump from another server does not.
func TestCanonIgnoresInstalledExtensions(t *testing.T) {
	t.Parallel()
	dump := "CREATE EXTENSION IF NOT EXISTS pg_stat_statements WITH SCHEMA public;\n\nCOMMENT ON EXTENSION pg_stat_statements IS 'track statistics';\n\nCREATE TABLE public.t (\n    id integer NOT NULL\n);\n"
	want := []string{"CREATE TABLE public.t (", "    id integer NOT NULL", ");"}
	if got := canon(dump); !slices.Equal(got, want) {
		t.Errorf("canon = %q, want %q", got, want)
	}
}

// A column that is not in both is a difference, whatever else matches.
func TestCanonSeesAColumn(t *testing.T) {
	t.Parallel()
	a := canon("CREATE TABLE public.t (\n    id integer NOT NULL\n);\n")
	b := canon("CREATE TABLE public.t (\n    id integer NOT NULL,\n    extra text\n);\n")
	if slices.Equal(a, b) {
		t.Fatal("tables with different columns compare equal")
	}
}

func TestDiffListsWhatDiffers(t *testing.T) {
	t.Parallel()
	want := []string{"a", "b", "c", "d"}
	if got := diff(want, want, 10); got != "" {
		t.Errorf("diff of equal lines = %q, want none", got)
	}
	if got := diff(want, []string{"a", "c", "x", "d"}, 10); got != "- b\n+ x\n" {
		t.Errorf("diff = %q, want \"- b\\n+ x\\n\"", got)
	}
	if got := diff(nil, []string{"a", "b", "c"}, 2); got != "+ a\n+ b\n... and more\n" {
		t.Errorf("a long diff = %q, want it cut at 2 lines", got)
	}
}

// A password in an argument is readable by every local user for as long as
// pg_dump runs. It has to travel in the environment, also through docker exec,
// where -e PGPASSWORD forwards the client's variable into the container.
func TestDumpCommandKeepsThePasswordOutOfTheArguments(t *testing.T) {
	t.Parallel()
	// Not a postgres:// literal: the secret scan flags a password in one.
	const decoded = "p@ss:w/rd%"
	dsn := neturl.URL{
		Scheme: "postgres", User: neturl.UserPassword("migration_owner", decoded),
		Host: "localhost:5432", Path: "/drift", RawQuery: "sslmode=disable",
	}
	cmd, err := dumpCommand(t.Context(),
		[]string{"docker", "exec", "-e", "PGPASSWORD", "abc123", "pg_dump"},
		dsn.String(),
		[]string{"--schema=discord_bot"})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range cmd.Args {
		if strings.Contains(arg, "ss:w") || strings.Contains(arg, "p%40ss") || strings.Contains(arg, decoded) {
			t.Errorf("argument %q holds the password", arg)
		}
	}
	if !slices.Contains(cmd.Env, "PGPASSWORD="+decoded) {
		t.Errorf("PGPASSWORD is not in the environment: the password must be decoded exactly")
	}
	want := []string{"docker", "exec", "-e", "PGPASSWORD", "abc123", "pg_dump",
		"--schema-only", "--no-owner", "--no-tablespaces", "--schema=discord_bot",
		"--dbname=postgres://migration_owner@localhost:5432/drift?sslmode=disable"}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("args = %q, want %q", cmd.Args, want)
	}
}

func TestDumpCommandWithoutAPasswordSetsNoEnvironment(t *testing.T) {
	t.Parallel()
	cmd, err := dumpCommand(t.Context(), []string{"pg_dump"}, "postgres://postgres@localhost/buzz", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Env != nil {
		t.Errorf("Env = %v, want the parent's (nil)", cmd.Env)
	}
}
