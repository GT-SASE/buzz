package bot

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Each SQLSTATE the bot's own errors are mapped from (errors.go). Ports of
// test/db/error-codes.test.ts. Only CF409 has a Go write to raise it so far;
// TestSQLSTATECategories checks the mapping of every code, including the ones whose
// cases wait for the write that raises them:
//   - CF410, a step on a closed event: completeEventStep (P28).
//   - CF412, a reminder for a task that changed since it was read: claimReminder (P29).
//   - CF425, Engage picture added while Engage post is open: completeEventStep (P28).
//   - CF429, an event's hundred-and-first task: createTask (P27).
//   - CF430, an officer's fifty-first task in a day: createTask (P27).
//   - CF431, an eleventh person on a step: assignEventStep (P28).

// ports: test/db/error-codes.test.ts describe("the SQLSTATEs of the bot's own errors")
func TestSQLSTATEsOfTheBotsOwnErrors(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)

	// ports: test/db/error-codes.test.ts the SQLSTATEs of the bot's own errors CF409: a stale config version
	t.Run("CF409: a stale config version", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		off := false
		_, err := s.ApplyConfigChange(context.Background(), ConfigChangeInput{
			GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 1, RemindersEnabled: &off,
		})
		wantError(t, err, StaleVersion, "CF409")
	})
}

// TestSQLSTATECategories is the table behind every case of the file above, and of
// "maps %s to %s" in foundation.test.ts: a code the server sends reads as its category
// and keeps its code, by its own entry or by its class.
//
// ports: test/db/error-codes.test.ts the SQLSTATEs of the bot's own errors CF410, CF412, CF425, CF429, CF430 and CF431 (the mapping only)
func TestSQLSTATECategories(t *testing.T) {
	t.Parallel()
	cases := []struct {
		code     string
		category Category
	}{
		// The bot's own checks.
		{"CF409", StaleVersion},
		{"CF410", ParentUnavailable},
		{"CF412", TaskChanged},
		{"CF425", StepNotReady},
		{"CF429", EventTaskLimit},
		{"CF430", ActorTaskLimit},
		{"CF431", StepAssigneeLimit},
		// What its statements are expected to meet.
		{"23505", Conflict},
		{"23502", Constraint},
		{"23503", Constraint},
		{"23514", Constraint},
		{"22023", Constraint},
		{"22P02", Constraint},
		{"22P05", Constraint},
		{"22007", Constraint},
		{"22008", Constraint},
		{"42501", Forbidden},
		// Lost a lock or was cancelled.
		{"40001", Unavailable},
		{"40P01", Unavailable},
		{"55P03", Unavailable},
		{"57014", Unavailable},
		{"25P03", Unavailable}, // idle in transaction past its limit
		{"25P04", Unavailable}, // transaction past its limit
		// By class: a refused login or role, and a server that could not do the work now.
		{"28000", Forbidden},
		{"28P01", Forbidden},
		{"08006", Unavailable},
		{"53300", Unavailable},
		{"57P01", Unavailable},
		{"58030", Unavailable},
		{"XX000", Unavailable},
		// Anything else is a fault in the code.
		{"42601", Unexpected},
		{"23001", Unexpected},
		{"40002", Unexpected},
		{"0A000", Unexpected},
	}

	tested := map[string]bool{}
	for _, c := range cases {
		tested[c.code] = true
		t.Run(c.code, func(t *testing.T) {
			t.Parallel()
			wantFailure(t, failureOf(&pgconn.PgError{Severity: "ERROR", Code: c.code, Message: driverText}), c.category, c.code)
		})
	}

	t.Run("every code in the table has a case", func(t *testing.T) {
		t.Parallel()
		for code := range categoryByCode {
			if !tested[code] {
				t.Errorf("%s is in categoryByCode and has no case here", code)
			}
		}
	})

	// The TypeScript check is that the code is five characters of 0-9 and A-Z.
	t.Run("a code that is not a SQLSTATE reads as unavailable, with no code", func(t *testing.T) {
		t.Parallel()
		for _, code := range []string{"", "abc", "cf409", "CF4091"} {
			wantFailure(t, failureOf(&pgconn.PgError{Severity: "ERROR", Code: code, Message: driverText}), Unavailable, "")
		}
	})
}
