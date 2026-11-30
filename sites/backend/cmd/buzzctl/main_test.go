package main

import (
	neturl "net/url"
	"slices"
	"strings"
	"testing"
)

// pg_dump 17.6 and later put a random key in \restrict and \unrestrict, and
// every dump names the versions of the server and of pg_dump. None of that is
// the schema, and none of it may reach the file the drift check compares.
func TestNormalizeDropsWhatChangesBetweenRuns(t *testing.T) {
	t.Parallel()
	dump := func(key, version string, restrict bool) string {
		var b strings.Builder
		b.WriteString("--\n-- PostgreSQL database dump\n--\n\n")
		if restrict {
			b.WriteString("\\restrict " + key + "\n\n")
		}
		b.WriteString("-- Dumped from database version " + version + "\n-- Dumped by pg_dump version " + version + "\n\n")
		b.WriteString("SET row_security = off;\n\nCREATE TABLE public.t (id integer);\n")
		if restrict {
			b.WriteString("\n\\unrestrict " + key + "\n")
		}
		b.WriteString("\n--\n-- PostgreSQL database dump complete\n--\n")
		return b.String()
	}

	a := normalize([]byte(dump("AAAA", "17.5", false)))
	b := normalize([]byte(dump("BBBB", "17.12 (Debian 17.12-1.pgdg120+1)", true)))
	if string(a) != string(b) {
		t.Fatalf("dumps of one schema differ after normalize:\n%s\n---\n%s", a, b)
	}
	for _, gone := range []string{"restrict", "Dumped from", "Dumped by"} {
		if strings.Contains(string(a), gone) {
			t.Errorf("normalized dump still has %q", gone)
		}
	}
	if !strings.HasPrefix(string(a), header+"--\n-- PostgreSQL database dump\n--\n\nSET row_security = off;") {
		t.Errorf("unexpected start:\n%s", a)
	}
	if !strings.HasSuffix(string(a), "dump complete\n--\n") {
		t.Errorf("unexpected end:\n%s", a)
	}
}

func TestNormalizeKeepsTheSchema(t *testing.T) {
	t.Parallel()
	in := "CREATE TABLE public.t (\r\n    id integer NOT NULL\r\n);\r\n\r\n\r\n\r\nALTER TABLE ONLY public.t\r\n    ADD CONSTRAINT t_pkey PRIMARY KEY (id);\r\n"
	want := header + "CREATE TABLE public.t (\n    id integer NOT NULL\n);\n\nALTER TABLE ONLY public.t\n    ADD CONSTRAINT t_pkey PRIMARY KEY (id);\n"
	if got := string(normalize([]byte(in))); got != want {
		t.Errorf("normalize =\n%q\nwant\n%q", got, want)
	}
}

func TestRunRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, args := range [][]string{nil, {"schema"}, {"schema", "load"}, {"schema", "dump", "-out"}, {"migrate", "up"}} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("run(%v) = %v, want the usage error", args, err)
		}
	}
}

func TestRunNeedsADatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	err := run(t.Context(), []string{"schema", "dump"})
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("run without DATABASE_URL = %v, want an error naming it", err)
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
