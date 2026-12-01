package main

import (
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
		other  = "postgresql://owner@ep-other-moon-654321.us-east-2.aws.neon.tech/buzz?sslmode=require"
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
		{"prefers DATABASE_URL_UNPOOLED", env("DATABASE_URL", pooled, "DATABASE_URL_UNPOOLED", other), other, ""},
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
