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
	for _, verb := range []string{"up", "adopt"} {
		err := run(t.Context(), []string{"migrate", verb, "buzz"})
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("migrate %s without DATABASE_URL = %v, want an error naming it", verb, err)
		}
	}
}

// A pooler cannot hold the lock a migration takes, so it is refused before it
// connects.
func TestMigrateRefusesAPooler(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://owner@ep-quiet-sun-123456-pooler.us-east-2.aws.neon.tech/buzz?sslmode=require")
	err := run(t.Context(), []string{"migrate", "up", "buzz"})
	if err == nil || !strings.Contains(err.Error(), "-pooler") {
		t.Errorf("migrate up on a pooler = %v, want a refusal naming -pooler", err)
	}
}
