package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// ports: test/db/reminder-run.test.ts describe("the job lock"), and the cases of
// src/db/job-runs.ts that the TypeScript reminder tests reach through the cron.
// The reminders' own cases are in reminders_test.go (the claims) and in
// internal/bot/reminders (the runs and the health check). The races of the job lock
// are in concurrency_test.go.
//
// Not ported: "works the slot out in UTC whatever the session's zone". pgx sends the
// slot as an instant, so no session zone can move it.
func TestJobRuns(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	slot := time.Now().UTC().Truncate(time.Hour)

	begin := func(name JobName, slotStart time.Time) string {
		t.Helper()
		id, err := s.BeginJobRun(ctx, JobBegin{JobName: name, StaleAfterSeconds: 120, SlotStart: slotStart})
		noError(t, err)
		return id
	}
	finish := func(id string, results JobResults, failure *RunFailure) (JobRun, error) {
		return s.FinishJobRun(ctx, JobFinish{ID: id, Now: time.Now(), Results: results, Failure: failure})
	}
	// insertRun is a run that finished, as an earlier invocation left it.
	insertRun := func(name JobName, status string, startedAt time.Time) {
		t.Helper()
		exec(t, b, `INSERT INTO discord_bot.job_runs (job_name, status, started_at, heartbeat_at, finished_at)
			VALUES ($1, $2::discord_bot.job_run_status, $3, $3, $3)`, string(name), status, startedAt)
	}
	statuses := func(name JobName) []string {
		t.Helper()
		var out []string
		for _, row := range query(t, b, "SELECT status::text AS status FROM discord_bot.job_runs WHERE job_name = $1 ORDER BY started_at", string(name)) {
			out = append(out, row["status"].(string))
		}
		return out
	}
	// each test names its own job, so rows of the others do not count
	job := func() JobName { return JobName("job_" + fakeID()) }

	// ports: test/db/reminder-run.test.ts the job lock gives the first caller a run and refuses a second while it is live
	t.Run("gives the first caller a run and refuses a second while it is live", func(t *testing.T) {
		t.Parallel()
		name := job()
		id := begin(name, slot)
		if id == "" {
			t.Fatal("the first caller got no run")
		}
		latest, err := s.GetLatestJobRun(ctx, name)
		noError(t, err)
		if latest == nil || latest.ID != id || latest.Status != DiscordBotJobRunStatusRunning {
			t.Errorf("latest run = %+v, want %s running", latest, id)
		}
		if second := begin(name, slot); second != "" {
			t.Errorf("a second caller got run %s while the first was live", second)
		}
	})

	// ports: test/db/reminder-run.test.ts the job lock %s
	for _, c := range []struct {
		name   string
		status string
		offset time.Duration
		runs   bool
	}{
		{"makes the later cron a no-op after a good morning run", "succeeded", 0, false},
		{"lets the later cron run after a failed morning run", "failed", 0, true},
		{"does not count a success from before this slot", "succeeded", -time.Second, true},
		{"does not count a success stamped in the future", "succeeded", 30 * 365 * 24 * time.Hour, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			name := job()
			insertRun(name, c.status, slot.Add(c.offset))
			if got := begin(name, slot) != ""; got != c.runs {
				t.Errorf("begin started a run = %v, want %v", got, c.runs)
			}
		})
	}

	// ports: test/db/reminder-run.test.ts the job lock closes a run the platform killed and starts a new one
	t.Run("closes a run the platform killed and starts a new one", func(t *testing.T) {
		t.Parallel()
		name := job()
		dead := begin(name, slot)
		exec(t, b, "UPDATE discord_bot.job_runs SET heartbeat_at = now() - interval '3 minutes' WHERE job_name = $1", string(name))
		if again := begin(name, slot); again == "" || again == dead {
			t.Fatalf("second run = %q, want a new run after %s", again, dead)
		}
		row := query(t, b, "SELECT status::text AS status, error FROM discord_bot.job_runs WHERE id = $1", dead)[0]
		if row["status"] != "failed" || row["error"] != "abandoned" {
			t.Errorf("the dead run = %v, want failed and abandoned", row)
		}
	})

	// ports: test/db/reminder-run.test.ts the job lock is closed to a role with no grants: %s
	for _, sql := range []string{
		"INSERT INTO discord_bot.job_runs (job_name) VALUES ('reminders')",
		"UPDATE discord_bot.job_runs SET status = 'failed', finished_at = now()",
	} {
		t.Run("is closed to a role with no grants: "+sql, func(t *testing.T) {
			t.Parallel()
			_, err := queryAs(ctx, b, testdb.OtherRole, sql)
			if got := sqlstate(err); got != "42501" {
				t.Errorf("SQLSTATE %q, want 42501", got)
			}
		})
	}

	// The cases below are the Go port's own: finish and the stored shape of a run.
	t.Run("finishes a run once, with its results", func(t *testing.T) {
		t.Parallel()
		name := job()
		id := begin(name, slot)
		eventID := "11111111-2222-4333-8444-555555555555"
		run, err := finish(id, JobResults{
			Counts:   map[string]int{"reminders_sent": 3},
			EventIDs: map[string][]string{"skipped_event_ids": {eventID}},
		}, nil)
		noError(t, err)
		if run.Status != DiscordBotJobRunStatusSucceeded || run.FinishedAt == nil || run.Error.Valid {
			t.Errorf("run = %+v, want succeeded with a finish time and no error", run)
		}
		if got := string(run.Results); !strings.Contains(got, `"reminders_sent": 3`) || !strings.Contains(got, eventID) {
			t.Errorf("results = %s", got)
		}
		if _, err := finish(id, JobResults{}, nil); err == nil {
			t.Error("a second finish succeeded")
		} else {
			wantError(t, err, NotFound, "")
		}
		if _, err := finish("99999999-9999-4999-8999-999999999999", JobResults{}, nil); err == nil {
			t.Error("a finish of an unknown run succeeded")
		} else {
			wantError(t, err, NotFound, "")
		}
		if got, want := statuses(name), []string{"succeeded"}; len(got) != 1 || got[0] != want[0] {
			t.Errorf("statuses = %v, want %v", got, want)
		}
	})

	t.Run("stores a failure as its category and code, never as text", func(t *testing.T) {
		t.Parallel()
		name := job()
		run, err := finish(begin(name, slot), JobResults{}, &RunFailure{Category: "unavailable", Code: "57014"})
		noError(t, err)
		if run.Status != DiscordBotJobRunStatusFailed || !run.Error.Valid || run.Error.String != "unavailable:57014" {
			t.Errorf("run = %+v, want failed with unavailable:57014", run)
		}
		later, err := s.GetLatestSucceededJobRun(ctx, name)
		noError(t, err)
		if later != nil {
			t.Errorf("a failed run is the latest success: %+v", later)
		}
		failed, err := s.GetLatestJobRun(ctx, name)
		noError(t, err)
		if failed == nil || failed.ID != run.ID {
			t.Errorf("latest run = %+v, want %s", failed, run.ID)
		}
	})

	for _, c := range []struct {
		name    string
		results JobResults
		failure *RunFailure
	}{
		{"a result key that is not lower-case letters and underscores", JobResults{Counts: map[string]int{"Sent": 1}}, nil},
		{"event IDs under a name that does not end in _event_ids", JobResults{EventIDs: map[string][]string{"skipped": {"11111111-2222-4333-8444-555555555555"}}}, nil},
		{"an event ID that is not a UUID", JobResults{EventIDs: map[string][]string{"skipped_event_ids": {"not-a-uuid"}}}, nil},
		{"more event IDs than a run may keep", JobResults{EventIDs: map[string][]string{"skipped_event_ids": make([]string, MaxEventIDsInResults+1)}}, nil},
		{"a key used as a count and as event IDs", JobResults{
			Counts: map[string]int{"skipped_event_ids": 1}, EventIDs: map[string][]string{"skipped_event_ids": nil},
		}, nil},
		{"a failure category with message text in it", JobResults{}, &RunFailure{Category: "boom: user 42 not found"}},
		{"a failure code that is not a code", JobResults{}, &RunFailure{Category: "unavailable", Code: "has a space"}},
	} {
		t.Run("refuses "+c.name, func(t *testing.T) {
			t.Parallel()
			name := job()
			id := begin(name, slot)
			_, err := finish(id, c.results, c.failure)
			wantError(t, err, InvalidInput, "")
			if got := statuses(name); len(got) != 1 || got[0] != "running" {
				t.Errorf("statuses = %v, want the run left open", got)
			}
		})
	}
}
