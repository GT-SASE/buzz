package main

import (
	neturl "net/url"
	"strings"
	"testing"
)

func TestRunRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, args := range [][]string{
		nil, {"schema"}, {"schema", "dump"},
		{"migrate"}, {"migrate", "up"}, {"migrate", "down", "buzz"}, {"migrate", "up", "other"}, {"migrate", "up", "buzz", "bot"},
	} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("run(%v) = %v, want the usage error", args, err)
		}
	}
}

func TestMigrateNeedsADatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DATABASE_URL_UNPOOLED", "")
	for _, verb := range []string{"up", "adopt"} {
		err := run(t.Context(), []string{"migrate", verb, "buzz"})
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("migrate %s without DATABASE_URL = %v, want an error naming it", verb, err)
		}
	}
}

// A pooler cannot hold the lock a migration takes. One that cannot be mapped to a
// direct endpoint is refused before anything connects.
func TestMigrateRefusesAPoolerItCannotMap(t *testing.T) {
	t.Setenv("DATABASE_URL_UNPOOLED", "")
	t.Setenv("DATABASE_URL", "postgres://owner@db-pooler.example.com/buzz?sslmode=require")
	err := run(t.Context(), []string{"migrate", "up", "buzz"})
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL_UNPOOLED") {
		t.Errorf("migrate up on an unmappable pooler = %v, want a refusal naming DATABASE_URL_UNPOOLED", err)
	}
}

func TestMigrateURL(t *testing.T) {
	t.Parallel()
	const (
		pooled = "postgresql://owner@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require"
		direct = "postgresql://owner@ep-quiet-sun-123456.us-east-2.aws.neon.tech/buzz?sslmode=require"
		tuned  = direct + "&connect_timeout=5"
	)
	env := func(pairs ...string) func(string) string {
		return func(name string) string {
			for i := 0; i < len(pairs); i += 2 {
				if pairs[i] == name {
					return pairs[i+1]
				}
			}
			return ""
		}
	}
	for _, c := range []struct {
		name    string
		getenv  func(string) string
		want    string
		wantErr string
	}{
		{"maps the pooled DATABASE_URL Vercel has to the direct host", env("DATABASE_URL", pooled), direct, ""},
		{"uses a direct DATABASE_URL as it is", env("DATABASE_URL", direct), direct, ""},
		{"prefers DATABASE_URL_UNPOOLED, as written", env("DATABASE_URL", pooled, "DATABASE_URL_UNPOOLED", tuned), tuned, ""},
		{"maps a pooled DATABASE_URL_UNPOOLED too", env("DATABASE_URL_UNPOOLED", pooled), direct, ""},
		{"falls back when DATABASE_URL_UNPOOLED is empty", env("DATABASE_URL", direct, "DATABASE_URL_UNPOOLED", ""), direct, ""},
		{"leaves local Postgres alone", env("DATABASE_URL", "postgres://postgres@localhost:5432/buzz"), "postgres://postgres@localhost:5432/buzz", ""},
		{"refuses a pooler it cannot map", env("DATABASE_URL", "postgres://u@db-pooler.example.com/buzz"), "", "DATABASE_URL_UNPOOLED"},
		{"asks for a URL", env(), "", "DATABASE_URL is not set"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := migrateURL(c.getenv)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Errorf("migrateURL = %q, %v, want an error naming %q", got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("migrateURL = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// Two connection strings that name different databases are not guessed between: the
// one a migration would run on is the wrong one half the time.
func TestMigrateURLRefusesTwoDifferentDatabases(t *testing.T) {
	t.Parallel()
	const base = "postgresql://owner@ep-quiet-sun-123456.us-east-2.aws.neon.tech/buzz?sslmode=require"
	env := func(unpooled, pooled string) func(string) string {
		return func(name string) string {
			switch name {
			case "DATABASE_URL_UNPOOLED":
				return unpooled
			case "DATABASE_URL":
				return pooled
			}
			return ""
		}
	}
	for _, c := range []struct{ name, unpooled, pooled, wantInErr string }{
		{
			"another host",
			base,
			"postgresql://owner@ep-other-moon-654321-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require",
			"host",
		},
		{
			"another database",
			base,
			"postgresql://owner@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/other?sslmode=require",
			"database",
		},
		{
			"another user",
			base,
			"postgresql://reader@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require",
			"user",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := migrateURL(env(c.unpooled, c.pooled))
			if err == nil || !strings.Contains(err.Error(), "they differ in "+c.wantInErr) {
				t.Errorf("migrateURL = %q, %v, want a refusal that says they differ in %s", got, err, c.wantInErr)
			}
			if err != nil && (strings.Contains(err.Error(), "owner") || strings.Contains(err.Error(), "reader")) {
				t.Errorf("the refusal names a user: %v", err)
			}
		})
	}

	// The same database, pooled and direct, is the usual case on Vercel. A pooler of
	// another provider cannot be mapped, so there is nothing to compare it with.
	if got, err := migrateURL(env(base, "postgresql://owner@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require")); err != nil || got != base {
		t.Errorf("one database named twice = %q, %v, want it accepted as %q", got, err, base)
	}
	if got, err := migrateURL(env(base, "postgresql://u@db-pooler.example.com/buzz")); err != nil || got != base {
		t.Errorf("an unmappable DATABASE_URL beside DATABASE_URL_UNPOOLED = %q, %v, want %q", got, err, base)
	}
}

// What a migration prints before it runs names the database and nobody who can use it.
func TestTargetNamesNoCredentials(t *testing.T) {
	t.Parallel()
	// Not a postgres:// literal: the secret scan flags a password in one.
	u := neturl.URL{
		Scheme: "postgresql", User: neturl.UserPassword("owner", "a-password"),
		Host: "ep-quiet-sun-123456.us-east-2.aws.neon.tech:5432", Path: "/buzz", RawQuery: "sslmode=require",
	}
	got := target(u.String())
	if got != "ep-quiet-sun-123456.us-east-2.aws.neon.tech:5432/buzz" {
		t.Errorf("target = %q", got)
	}
}
