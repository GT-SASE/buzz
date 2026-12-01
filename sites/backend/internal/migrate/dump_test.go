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

// Neon gives each column a pg_attver option, which a dump lists; another option on
// a column is still the schema's.
func TestCanonIgnoresNeonsAttver(t *testing.T) {
	t.Parallel()
	dump := "CREATE TABLE public.t (\n    id integer NOT NULL\n);\n\n" +
		"ALTER TABLE ONLY public.t ALTER COLUMN id SET (pg_attver=273992952);\n" +
		"ALTER TABLE ONLY public.t ALTER COLUMN \"actorId\" SET (pg_attver=1);\n" +
		"ALTER TABLE ONLY public.t ALTER COLUMN id SET (n_distinct=-1);\n"
	want := []string{"CREATE TABLE public.t (", "    id integer NOT NULL", ");", "ALTER TABLE ONLY public.t ALTER COLUMN id SET (n_distinct=-1);"}
	if got := canon(dump); !slices.Equal(got, want) {
		t.Errorf("canon = %q, want %q", got, want)
	}
}

// A table whose columns sit in another order, as one a column was added to again
// does, has the same schema; a column of another type does not.
func TestCanonReadsATablesColumnsAsASet(t *testing.T) {
	t.Parallel()
	a := canon("CREATE TABLE public.t (\n    id integer NOT NULL,\n    at timestamp with time zone,\n    note text,\n    CONSTRAINT c CHECK ((id > 0))\n);\n")
	b := canon("CREATE TABLE public.t (\n    id integer NOT NULL,\n    note text,\n    at timestamp with time zone,\n    CONSTRAINT c CHECK ((id > 0))\n);\n")
	if !slices.Equal(a, b) {
		t.Errorf("the same columns in another order differ:\n%s", diff(a, b, 10))
	}
	c := canon("CREATE TABLE public.t (\n    id integer NOT NULL,\n    note varchar,\n    at timestamp with time zone,\n    CONSTRAINT c CHECK ((id > 0))\n);\n")
	if slices.Equal(a, c) {
		t.Error("a column of another type compares equal")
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

// libpq reads sslmode=require as encrypt without checking the certificate, where the
// pgx connection to the same host checks it. pg_dump must not be the weaker of the two.
func TestDumpCommandChecksTheCertificateOfARemoteHost(t *testing.T) {
	dbname := func(rawURL string) string {
		t.Helper()
		cmd, err := dumpCommand(t.Context(), []string{"pg_dump"}, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, arg := range cmd.Args {
			if rest, ok := strings.CutPrefix(arg, "--dbname="); ok {
				return rest
			}
		}
		t.Fatalf("no --dbname in %q", cmd.Args)
		return ""
	}
	t.Setenv("PGSSLROOTCERT", "")
	const host = "ep-quiet-sun-123456.us-east-2.aws.neon.tech"
	for _, c := range []struct{ name, in, want string }{
		{
			"require becomes verify-full against the system roots",
			"postgresql://owner@" + host + "/buzz?sslmode=require&channel_binding=require",
			"postgresql://owner@" + host + "/buzz?channel_binding=require&sslmode=verify-full&sslrootcert=system",
		},
		{
			"keeps verify-full",
			"postgresql://owner@" + host + "/buzz?sslmode=verify-full",
			"postgresql://owner@" + host + "/buzz?sslmode=verify-full&sslrootcert=system",
		},
		{
			"keeps verify-ca and a root certificate it was given",
			"postgresql://owner@" + host + "/buzz?sslmode=verify-ca&sslrootcert=%2Fetc%2Fca.pem",
			"postgresql://owner@" + host + "/buzz?sslmode=verify-ca&sslrootcert=%2Fetc%2Fca.pem",
		},
		{
			"asks for verification when the URL says nothing",
			"postgresql://owner@" + host + "/buzz",
			"postgresql://owner@" + host + "/buzz?sslmode=verify-full&sslrootcert=system",
		},
		{
			"leaves local Postgres alone",
			"postgresql://postgres@localhost:5432/buzz?sslmode=disable",
			"postgresql://postgres@localhost:5432/buzz?sslmode=disable",
		},
	} {
		if got := dbname(c.in); got != c.want {
			t.Errorf("%s: --dbname=%s, want %s", c.name, got, c.want)
		}
	}

	t.Setenv("PGSSLROOTCERT", "/etc/ca.pem")
	if got, want := dbname("postgresql://owner@"+host+"/buzz?sslmode=require"), "postgresql://owner@"+host+"/buzz?sslmode=verify-full"; got != want {
		t.Errorf("with PGSSLROOTCERT set: --dbname=%s, want %s (libpq reads the variable)", got, want)
	}
}
