package bot

import (
	"context"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Races between real connections, ported from sites/discord-bot/test/db-concurrency.
// Each test has its own database, as the other files do, and the cases of a
// describe are its subtests. The helpers are in race_test.go.

const (
	// attempts is how many instances send the same write at once.
	attempts = 8
	// lockWait is how long BeginJobRun and FinishJobRun give a job's lock.
	lockWait = 3 * time.Second
	// longestWait is longer than any wait a statement here should make.
	longestWait = 10 * time.Second
	// fireRounds is how often a race between two calls is fired.
	fireRounds = 25
)

// wantUnavailable fails unless err is the bot's Unavailable error, whatever its code:
// a spent deadline reads as no code, or as 57014 if the server cancelled first.
func wantUnavailable(t testing.TB, err error) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got.Category != Unavailable {
		t.Fatalf("got %v, want %s", err, Unavailable)
	}
}

// pastSlot is a slot start before every run these tests make. The TypeScript tests
// take slotStart(new Date()) from the reminders plan, which is not ported yet.
func pastSlot() time.Time { return time.Now().Add(-time.Hour) }

func startJob(ctx context.Context, s *Store, jobName JobName) (string, error) {
	return s.BeginJobRun(ctx, JobBegin{JobName: jobName, StaleAfterSeconds: 120, SlotStart: pastSlot()})
}

func finishJob(ctx context.Context, s *Store, id string) (JobRun, error) {
	return s.FinishJobRun(ctx, JobFinish{ID: id, Now: time.Now()})
}

// lockOf is the job's lock, as BeginJobRun and FinishJobRun take it, for a transaction
// to hold.
func lockOf(jobName string) stmt {
	return stmt{"SELECT pg_advisory_xact_lock(hashtextextended('job_runs:' || $1::text, 0))", []any{jobName}}
}

// ports: test/db-concurrency/bot-writes.test.ts describe("the same write from several instances at once")
func TestConcurrencySameWrite(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db-concurrency/bot-writes.test.ts the same write from several instances at once: a retried interaction is claimed by exactly one of them
	t.Run("a retried interaction is claimed by exactly one of them", func(t *testing.T) {
		id := fakeID()
		claimed := 0
		for _, result := range together(attempts, func(int) (bool, error) { return s.ClaimInteraction(ctx, id) }) {
			noError(t, result.err)
			if result.value {
				claimed++
			}
		}
		if claimed != 1 {
			t.Fatalf("%d of %d callers claimed the interaction, want 1", claimed, attempts)
		}
	})

	// ports: test/db-concurrency/bot-writes.test.ts the same write from several instances at once: two saves of the same config version leave one winner and one audit row each for it
	t.Run("two saves of the same config version leave one winner and one audit row each for it", func(t *testing.T) {
		// insertGuild leaves the guild at version 2 with two audit rows.
		g := insertGuild(t, s)
		save := func(i int) (int32, error) {
			enabled := i == 1
			return s.ApplyConfigChange(ctx, ConfigChangeInput{
				GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 2, RemindersEnabled: &enabled,
			})
		}
		wantOneWinner(t, together(3, save), StaleVersion, "CF409")

		var version int32
		if err := b.Admin.QueryRow(ctx, "SELECT version FROM discord_bot.guild_config WHERE guild_id = $1", g.GuildID).Scan(&version); err != nil {
			t.Fatal(err)
		}
		if version != 3 {
			t.Errorf("version = %d, want 3", version)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.config_audit WHERE guild_id = $1", g.GuildID); n != 3 {
			t.Errorf("audit rows = %d, want 3", n)
		}
	})

	// ports: test/db-concurrency/bot-writes.test.ts the same write from several instances at once: two first setups of one server leave one config row
	t.Run("two first setups of one server leave one config row", func(t *testing.T) {
		guildID := fakeID()
		setup := func(int) (int32, error) {
			return s.ApplyRoleBindings(ctx, RoleBindings{
				GuildID: guildID, ActorID: fakeID(), ExpectedVersion: 0, OfficerRoleID: fakeID(), AdminRoleID: fakeID(),
			})
		}
		wantOneWinner(t, together(3, setup), StaleVersion, "CF409")

		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.guild_config WHERE guild_id = $1", guildID); n != 1 {
			t.Errorf("config rows = %d, want 1", n)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.config_audit WHERE guild_id = $1", guildID); n != 1 {
			t.Errorf("audit rows = %d, want 1", n)
		}
	})
}

// A caller that gave up on a write must not leave it running: no COMMIT after the
// caller was told it failed, and no lock held for the rest of the transaction.
//
// testLock is the advisory lock the transactions that outlive their deadline hold.
const testLock = "hashtextextended('deadline_test', 0)"

// lockFree is whether the superuser can take testLock, which it lets go again at once.
func lockFree(t testing.TB, b *testdb.Bot) bool {
	t.Helper()
	ctx := context.Background()
	// Advisory locks belong to a session, so the try and the unlock share a connection.
	conn, err := b.Admin.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	var free bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock("+testLock+")").Scan(&free); err != nil {
		t.Fatal(err)
	}
	if free {
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_unlock_all()"); err != nil {
			t.Fatal(err)
		}
	}
	return free
}

// ports: test/db-concurrency/bot-writes.test.ts describe("a write that outlives its deadline")
func TestConcurrencyWriteDeadline(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	// The pool has a connection ready, so the deadline is spent in the transaction and
	// not on dialling.
	noError(t, s.pool.Ping(ctx))
	// The TypeScript test used 400 ms. Under the race detector and a busy machine, the
	// transaction needs longer than that to reach its write, so the deadline is a second.
	slow := s.WithDeadline(time.Second)

	// outlive runs a transaction under the one-second deadline that holds the lock and has
	// written a claim, then does what after does. It returns the claim's ID and what
	// the call returned.
	outlive := func(t *testing.T, after func(ctx context.Context, tx pgx.Tx) error) (string, error) {
		t.Helper()
		id := fakeID()
		written := false
		_, err := transact(ctx, slow, func(ctx context.Context, q *Queries, tx pgx.Tx) (struct{}, error) {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock("+testLock+")"); err != nil {
				return struct{}{}, err
			}
			if _, err := q.ClaimInteraction(ctx, id); err != nil {
				return struct{}{}, err
			}
			written = true
			return struct{}{}, after(ctx, tx)
		})
		if !written {
			t.Fatalf("the transaction never got as far as the write that must not commit: %v", err)
		}
		return id, err
	}

	// gone fails unless the server let go of the lock and holds nothing open for the
	// bot, and the claim never committed.
	gone := func(t *testing.T, id string) {
		t.Helper()
		if !within(waitLimit, func() bool { return lockFree(t, b) }) {
			t.Fatal("the lock of the abandoned transaction is still held")
		}
		const idle = "SELECT count(*)::int FROM pg_stat_activity WHERE usename = 'bot_app' AND datname = current_database() AND state LIKE 'idle in transaction%'"
		if n := countOf(t, b, idle); n != 0 {
			t.Errorf("%d bot_app transactions are idle, want 0", n)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.interaction_claims WHERE interaction_id = $1", id); n != 0 {
			t.Errorf("the abandoned transaction committed its claim (%d rows)", n)
		}
	}

	// ports: test/db-concurrency/bot-writes.test.ts a write that outlives its deadline: a slow statement is cancelled by the server, leaving no row and no lock
	t.Run("a slow statement is cancelled by the server, leaving no row and no lock", func(t *testing.T) {
		id, err := outlive(t, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "SELECT pg_sleep(3)")
			return err
		})
		wantUnavailable(t, err)
		gone(t, id)
	})

	// ports: test/db-concurrency/bot-writes.test.ts a write that outlives its deadline: a transaction idle between statements is dropped, so it cannot commit later
	t.Run("a transaction idle between statements is dropped, so it cannot commit later", func(t *testing.T) {
		dropped := false
		id, err := outlive(t, func(ctx context.Context, tx pgx.Tx) error {
			// Idle in the transaction, as a caller that stopped sending would be. The server
			// must end it on its own, while this side sends nothing.
			dropped = within(5*time.Second, func() bool { return lockFree(t, b) })
			_, err := tx.Exec(ctx, "SELECT 1")
			return err
		})
		wantUnavailable(t, err)
		if !dropped {
			t.Error("the server did not drop the idle transaction by itself within 5s")
		}
		gone(t, id)
	})
}

// ports: test/db-concurrency/bot-writes.test.ts describe("the same transaction from several instances at once")
func TestConcurrencySameTransaction(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()

	// ports: test/db-concurrency/bot-writes.test.ts the same transaction from several instances at once: two start and finish pairs of one job never leave two runs open or a success unseen
	t.Run("two start and finish pairs of one job never leave two runs open or a success unseen", func(t *testing.T) {
		for round := range 10 {
			jobName := JobName("pair_" + fakeID())
			id, err := startJob(ctx, s, jobName)
			noError(t, err)
			if id == "" {
				t.Fatalf("round %d: no first run", round)
			}
			results := together(3, func(i int) (string, error) {
				if i == 0 {
					_, err := finishJob(ctx, s, id)
					return "", err
				}
				return startJob(ctx, s, jobName)
			})
			noError(t, results[0].err)
			for _, started := range results[1:] {
				noError(t, started.err)
				if started.value != "" {
					t.Fatalf("round %d: a start got run %s beside the finish", round, started.value)
				}
			}
		}
	})
}

// The role the bot logs in as, on a real server with password logins, reached the way
// production reaches it. Only a real connection shows what bot_app itself may do once
// connected, and that it cannot turn into another role.
//
// ports: test/db-concurrency/config-quotas-locks.test.ts describe("the bot's role over a real connection")
func TestConcurrencyBotRole(t *testing.T) {
	t.Parallel()
	_, b := newStore(t)
	ctx := context.Background()

	// ports: test/db-concurrency/config-quotas-locks.test.ts the bot's role over a real connection: is logged in as bot_app, with its own statement timeout and UTC
	t.Run("is logged in as bot_app, with its own statement timeout and UTC", func(t *testing.T) {
		r := newRacers(t, b)
		var user, timeout, zone string
		err := r.t1.QueryRow(ctx,
			"SELECT current_user, current_setting('statement_timeout'), current_setting('TimeZone')").Scan(&user, &timeout, &zone)
		noError(t, err)
		if user != "bot_app" || timeout != "10s" || zone != "UTC" {
			t.Fatalf("got user %q, statement_timeout %q, TimeZone %q, want bot_app, 10s, UTC", user, timeout, zone)
		}
	})

	// ports: test/db-concurrency/config-quotas-locks.test.ts the bot's role over a real connection: cannot run %s
	for _, sql := range []string{
		"DELETE FROM discord_bot.tasks",
		"DELETE FROM discord_bot.config_audit",
		"TRUNCATE discord_bot.tasks",
		"TRUNCATE discord_bot.interaction_claims",
		"ALTER TABLE discord_bot.tasks DISABLE TRIGGER ALL",
		"CREATE TABLE discord_bot.forged (id int)",
		"SELECT * FROM discord_bot.row_versions",
		"UPDATE discord_bot.config_audit SET action = action",
		"UPDATE discord_bot.guild_config SET guild_id = guild_id",
		"SET ROLE migration_owner",
	} {
		t.Run("cannot run "+sql, func(t *testing.T) {
			r := newRacers(t, b)
			_, err := r.t1.Exec(ctx, sql)
			if got := sqlstate(err); got != "42501" {
				t.Fatalf("got SQLSTATE %q (%v), want 42501", got, err)
			}
		})
	}

	// ports: test/db-concurrency/config-quotas-locks.test.ts the bot's role over a real connection: is refused with a wrong password
	t.Run("is refused with a wrong password", func(t *testing.T) {
		u, err := url.Parse(b.BotURL)
		noError(t, err)
		u.User = url.UserPassword(testdb.BotApp, b.BotPassword+"-wrong")
		conn, err := pgx.Connect(ctx, u.String())
		if err == nil {
			_ = conn.Close(ctx)
		}
		if got := sqlstate(err); got != "28P01" {
			t.Fatalf("got SQLSTATE %q (%v), want 28P01", got, err)
		}
	})
}

// Two panels saving at once, or two first setups of the same server. Each save names
// the version it read, and the one that loses must be told its view is stale rather
// than overwrite the other.
//
// ports: test/db-concurrency/config-quotas-locks.test.ts describe("two config saves at once")
func TestConcurrencyConfigSaves(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)

	// A save in progress, as the bot's transaction leaves it: the config row changed
	// and its audit row written, none of it committed.
	const changeSQL = `WITH changed AS (
	    UPDATE discord_bot.guild_config SET reminders_enabled = $4, version = version + 1
	    WHERE guild_id = $1 AND version = $2 RETURNING guild_id, version)
	  INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, new_values, version_after)
	  SELECT guild_id, $3, 'settings', '{}', version FROM changed`
	const bindingsSQL = `WITH changed AS (
	    UPDATE discord_bot.guild_config SET officer_role_id = $4, admin_role_id = $5, version = version + 1
	    WHERE guild_id = $1 AND version = $2 RETURNING guild_id, version)
	  INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, new_values, version_after)
	  SELECT guild_id, $3, 'role_bindings', '{}', version FROM changed`
	const firstSetupSQL = `WITH made AS (
	    INSERT INTO discord_bot.guild_config (guild_id, officer_role_id, admin_role_id)
	    VALUES ($1, $3, $4) RETURNING guild_id, version)
	  INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, new_values, version_after)
	  SELECT guild_id, $2, 'role_bindings', '{}', version FROM made`

	// bindings is the bot's own save of a full set of role bindings.
	bindings := func(guildID string, expectedVersion int32) RoleBindings {
		eboard, committee, treasury, marketing := fakeID(), fakeID(), fakeID(), fakeID()
		return RoleBindings{
			GuildID: guildID, ActorID: fakeID(), ExpectedVersion: expectedVersion, OfficerRoleID: fakeID(), AdminRoleID: fakeID(),
			EboardRoleID: &eboard, EventsCommitteeRoleID: &committee, TreasuryRoleID: &treasury, MarketingRoleID: &marketing,
		}
	}
	auditRows := func(t *testing.T, guildID string) int {
		t.Helper()
		return countOf(t, b, "SELECT count(*)::int FROM discord_bot.config_audit WHERE guild_id = $1", guildID)
	}

	// ports: test/db-concurrency/config-quotas-locks.test.ts two config saves at once: settings: the save that waited %s
	for _, c := range []struct {
		name, finish string
		stale        bool
		enabled      bool
	}{
		{"gets CF409 and changes nothing", "COMMIT", true, false},
		{"goes through if the first rolls back", "ROLLBACK", false, true},
	} {
		t.Run("settings: the save that waited "+c.name, func(t *testing.T) {
			// insertGuild leaves the guild at version 2 with two audit rows.
			g := insertGuild(t, s)
			r := newRacers(t, b)
			on := true
			version, err := race(t, r, []stmt{{changeSQL, []any{g.GuildID, int32(2), fakeID(), false}}},
				func(ctx context.Context) (int32, error) {
					return s.ApplyConfigChange(ctx, ConfigChangeInput{
						GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 2, RemindersEnabled: &on,
					})
				}, c.finish)

			if c.stale {
				wantError(t, err, StaleVersion, "CF409")
			} else {
				noError(t, err)
				if version != 3 {
					t.Errorf("version = %d, want 3", version)
				}
			}
			var saved int32
			var enabled bool
			err = b.Admin.QueryRow(context.Background(),
				"SELECT version, reminders_enabled FROM discord_bot.guild_config WHERE guild_id = $1", g.GuildID).Scan(&saved, &enabled)
			noError(t, err)
			if saved != 3 || enabled != c.enabled {
				t.Errorf("config = version %d, reminders_enabled %v, want 3, %v", saved, enabled, c.enabled)
			}
			if n := auditRows(t, g.GuildID); n != 3 {
				t.Errorf("audit rows = %d, want 3", n)
			}
		})
	}

	// ports: test/db-concurrency/config-quotas-locks.test.ts two config saves at once: role bindings: the save that waited gets CF409 and changes nothing
	t.Run("role bindings: the save that waited gets CF409 and changes nothing", func(t *testing.T) {
		g := insertGuild(t, s)
		r := newRacers(t, b)
		_, err := race(t, r, []stmt{{bindingsSQL, []any{g.GuildID, int32(2), fakeID(), fakeID(), fakeID()}}},
			func(ctx context.Context) (int32, error) { return s.ApplyRoleBindings(ctx, bindings(g.GuildID, 2)) }, "COMMIT")

		wantError(t, err, StaleVersion, "CF409")
		if n := auditRows(t, g.GuildID); n != 3 {
			t.Errorf("audit rows = %d, want 3", n)
		}
	})

	// ports: test/db-concurrency/config-quotas-locks.test.ts two config saves at once: first setup: the setup that waited %s, leaving one config row and one audit row
	for _, c := range []struct {
		name, finish string
		stale        bool
	}{
		{"gets CF409", "COMMIT", true},
		{"goes through if the first rolls back", "ROLLBACK", false},
	} {
		t.Run("first setup: the setup that waited "+c.name+", leaving one config row and one audit row", func(t *testing.T) {
			guildID, actor, officer, admin := fakeID(), fakeID(), fakeID(), fakeID()
			saved := bindings(guildID, 0)
			r := newRacers(t, b)
			version, err := race(t, r, []stmt{{firstSetupSQL, []any{guildID, actor, officer, admin}}},
				func(ctx context.Context) (int32, error) { return s.ApplyRoleBindings(ctx, saved) }, c.finish)

			if c.stale {
				wantError(t, err, StaleVersion, "CF409")
			} else {
				noError(t, err)
				if version != 1 {
					t.Errorf("version = %d, want 1", version)
				}
			}
			// The first setup keeps its roles unless it rolled back.
			wantOfficer := saved.OfficerRoleID
			if c.stale {
				wantOfficer = officer
			}
			var gotVersion int32
			var gotOfficer string
			err = b.Admin.QueryRow(context.Background(),
				"SELECT version, officer_role_id FROM discord_bot.guild_config WHERE guild_id = $1", guildID).Scan(&gotVersion, &gotOfficer)
			noError(t, err)
			if gotVersion != 1 || gotOfficer != wantOfficer {
				t.Errorf("config = version %d, officer %s, want 1, %s", gotVersion, gotOfficer, wantOfficer)
			}
			if n := auditRows(t, guildID); n != 1 {
				t.Errorf("audit rows = %d, want 1", n)
			}
		})
	}
}

// The morning cron and the recovery cron, or a retried invocation, running at once.
// The job lock keeps the second run out.
//
// ports: test/db-concurrency/reminder-runs.test.ts describe("two overlapping reminder runs")
func TestConcurrencyReminderRuns(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db-concurrency/reminder-runs.test.ts two overlapping reminder runs: only one of two starts gets the run
	t.Run("only one of two starts gets the run", func(t *testing.T) {
		r := newRacers(t, b)
		// A start in progress: its running row, which the other start's insert waits on.
		id, err := race(t, r, []stmt{{"INSERT INTO discord_bot.job_runs (job_name) VALUES ($1) RETURNING id", []any{"reminders"}}},
			func(ctx context.Context) (string, error) { return startJob(ctx, s, JobReminders) }, "COMMIT")
		noError(t, err)
		if id != "" {
			t.Fatalf("the second start got run %s, want none", id)
		}
	})

	// ports: test/db-concurrency/reminder-runs.test.ts two overlapping reminder runs: a start waits for a finish in progress, then sees its success
	t.Run("a start waits for a finish in progress, then sees its success", func(t *testing.T) {
		running, err := startJob(ctx, s, JobHealthCheck)
		noError(t, err)
		if running == "" {
			t.Fatal("no first run")
		}

		r := newRacers(t, b)
		id, err := race(t, r, []stmt{
			lockOf(string(JobHealthCheck)),
			{"UPDATE discord_bot.job_runs SET status = 'succeeded', finished_at = now() WHERE id = $1 AND status = 'running'", []any{running}},
		}, func(ctx context.Context) (string, error) { return startJob(ctx, s, JobHealthCheck) }, "COMMIT")

		noError(t, err)
		if id != "" {
			t.Fatalf("the second start got run %s, want none", id)
		}
		if got := statusesOf(t, b, string(JobHealthCheck)); !slices.Equal(got, []string{"succeeded"}) {
			t.Errorf("statuses = %v, want [succeeded]", got)
		}
	})
}

// Two claims of one reminder at once: whoever inserts first holds it.
//
// ports: test/db-concurrency/reminder-runs.test.ts describe("two overlapping reminder runs")
func TestConcurrencyReminderClaims(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db-concurrency/reminder-runs.test.ts two overlapping reminder runs: only one of two claims on a task reminder gets a token
	t.Run("only one of two claims on a task reminder gets a token", func(t *testing.T) {
		_, taskID := openTask(t, s, b)
		r := newRacers(t, b)
		token, err := race(t, r, []stmt{{"INSERT INTO discord_bot.reminder_log (task_id, kind, due_date) VALUES ($1, 'one_day', $2)", []any{taskID, fixtureDueDate}}},
			func(ctx context.Context) (string, error) {
				return s.ClaimReminder(ctx, ReminderKey{TaskID: taskID, Kind: "one_day", DueDate: fixtureDueDate}, nil)
			}, "COMMIT")
		noError(t, err)
		if token != "" {
			t.Fatalf("the second claim got token %s, want none", token)
		}
		rows := query(t, b, "SELECT attempts, state::text AS state FROM discord_bot.reminder_log WHERE task_id = $1", taskID)
		if len(rows) != 1 || rows[0]["attempts"] != int32(1) || rows[0]["state"] != "claimed" {
			t.Errorf("log = %v", rows)
		}
	})

	// ports: test/db-concurrency/reminder-runs.test.ts two overlapping reminder runs: only one of two claims on an event's step reminder gets a token
	t.Run("only one of two claims on an event's step reminder gets a token", func(t *testing.T) {
		g, _ := openTask(t, s, b)
		var eventID string
		noError(t, b.Admin.QueryRow(ctx, "SELECT id FROM discord_bot.events WHERE guild_id = $1", g.GuildID).Scan(&eventID))
		// A step reminder can be claimed only for today or yesterday in the guild's zone.
		zone, err := time.LoadLocation("America/New_York")
		noError(t, err)
		today := time.Now().In(zone).Format(time.DateOnly)

		r := newRacers(t, b)
		token, err := race(t, r, []stmt{{"INSERT INTO discord_bot.event_reminder_log (event_id, kind, reminder_date) VALUES ($1, 'daily_steps', $2)", []any{eventID, today}}},
			func(ctx context.Context) (string, error) {
				return s.ClaimEventReminder(ctx, EventReminderKey{EventID: eventID, Kind: "daily_steps", ReminderDate: today})
			}, "COMMIT")
		noError(t, err)
		if token != "" {
			t.Fatalf("the second claim got token %s, want none", token)
		}
		if n := countOf(t, b, "SELECT count(*)::int FROM discord_bot.event_reminder_log WHERE event_id = $1", eventID); n != 1 {
			t.Errorf("%d log rows, want 1", n)
		}
	})
}

// The job lock against its other users. A wrong lock order shows up as a deadlock or
// a wait that never ends, not as a wrong answer. Each test names its own job.
//
// ports: test/db-concurrency/reminder-runs.test.ts describe("the job lock")
func TestConcurrencyJobLock(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	newJob := func() JobName { return JobName("lock_order_" + fakeID()) }
	startRun := func(t *testing.T, jobName JobName) string {
		t.Helper()
		id, err := startJob(ctx, s, jobName)
		noError(t, err)
		if id == "" {
			t.Fatalf("no run for %s", jobName)
		}
		return id
	}
	// holdLockElsewhere holds the job's lock from another session, until released.
	holdLockElsewhere := func(t *testing.T, r *racers, jobName JobName) {
		t.Helper()
		_, err := r.t1.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended('job_runs:' || $1::text, 0))", string(jobName))
		noError(t, err)
	}
	release := func(t *testing.T, r *racers) {
		t.Helper()
		_, err := r.t1.Exec(ctx, "SELECT pg_advisory_unlock_all()")
		noError(t, err)
	}
	wantStatuses := func(t *testing.T, jobName JobName, want ...string) {
		t.Helper()
		if got := statusesOf(t, b, string(jobName)); !slices.Equal(got, want) {
			t.Errorf("statuses of %s = %v, want %v", jobName, got, want)
		}
	}

	// ports: test/db-concurrency/reminder-runs.test.ts the job lock: the waiting start gets the run if the first one rolls back
	t.Run("the waiting start gets the run if the first one rolls back", func(t *testing.T) {
		jobName := newJob()
		r := newRacers(t, b)
		id, err := race(t, r, []stmt{
			lockOf(string(jobName)),
			{"INSERT INTO discord_bot.job_runs (job_name) VALUES ($1) RETURNING id", []any{string(jobName)}},
		}, func(ctx context.Context) (string, error) { return startJob(ctx, s, jobName) }, "ROLLBACK")
		noError(t, err)
		if id == "" {
			t.Fatal("the waiting start got no run")
		}
	})

	// ports: test/db-concurrency/reminder-runs.test.ts the job lock: a start never slips in beside a success when fired together
	t.Run("a start never slips in beside a success when fired together", func(t *testing.T) {
		for round := range fireRounds {
			jobName := newJob()
			id := startRun(t, jobName)
			results := together(2, func(i int) (string, error) {
				if i == 0 {
					_, err := finishJob(ctx, s, id)
					return "", err
				}
				return startJob(ctx, s, jobName)
			})
			noError(t, results[0].err)
			noError(t, results[1].err)
			if results[1].value != "" {
				t.Fatalf("round %d: a start got run %s beside the success", round, results[1].value)
			}
			wantStatuses(t, jobName, "succeeded")
		}
	})

	// ports: test/db-concurrency/reminder-runs.test.ts the job lock: a start gives up on a lock another session holds, and works once it is free
	t.Run("a start gives up on a lock another session holds, and works once it is free", func(t *testing.T) {
		jobName := newJob()
		r := newRacers(t, b)
		holdLockElsewhere(t, r, jobName)

		before := time.Now()
		id, err := startJob(ctx, s, jobName)
		waited := time.Since(before)

		wantError(t, err, Unavailable, "55P03")
		if id != "" {
			t.Errorf("got run %s while the lock was held", id)
		}
		if waited < lockWait-100*time.Millisecond || waited >= longestWait {
			t.Errorf("waited %s, want about %s", waited, lockWait)
		}
		wantStatuses(t, jobName)

		release(t, r)
		if id := startRun(t, jobName); id == "" {
			t.Error("no run once the lock was free")
		}
	})

	// ports: test/db-concurrency/reminder-runs.test.ts the job lock: a finish gives up on a lock another session holds, and leaves the run open
	t.Run("a finish gives up on a lock another session holds, and leaves the run open", func(t *testing.T) {
		jobName := newJob()
		id := startRun(t, jobName)
		r := newRacers(t, b)
		holdLockElsewhere(t, r, jobName)

		_, err := finishJob(ctx, s, id)

		wantError(t, err, Unavailable, "55P03")
		wantStatuses(t, jobName, "running")

		release(t, r)
		_, err = finishJob(ctx, s, id)
		noError(t, err)
		wantStatuses(t, jobName, "succeeded")
	})
}

// sqlLog records the SQL text of every statement a pool sends.
type sqlLog struct {
	mu  sync.Mutex
	sql []string
}

func (l *sqlLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sql = append(l.sql, data.SQL)
	return ctx
}

func (l *sqlLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// sent is how many statements naming this text went out.
func (l *sqlLog) sent(text string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, sql := range l.sql {
		if strings.Contains(sql, text) {
			n++
		}
	}
	return n
}

// ports: sites/discord-bot/src/db/foundation.test.ts describe("client")
func TestConcurrencyClient(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: sites/discord-bot/src/db/foundation.test.ts client: abandons a query at its deadline, aborts it and reports it as unavailable
	t.Run("abandons a query at its deadline, aborts it and reports it as unavailable", func(t *testing.T) {
		noError(t, s.pool.Ping(ctx))
		short := s.WithDeadline(10 * time.Millisecond)

		started := time.Now()
		_, err := read(ctx, short, func(ctx context.Context, q *Queries) (struct{}, error) {
			_, err := q.db.Exec(ctx, "SELECT pg_sleep(30) /* abandoned */")
			return struct{}{}, err
		})
		elapsed := time.Since(started)

		wantUnavailable(t, err)
		if elapsed >= time.Second {
			t.Errorf("abandoned after %s, want under 1s", elapsed)
		}
		// Aborted: the server stops running it long before the role's 10 s limit.
		const running = "SELECT count(*)::int FROM pg_stat_activity WHERE usename = 'bot_app' AND datname = current_database() AND state = 'active' AND query LIKE '%abandoned%' AND pid <> pg_backend_pid()"
		if !within(5*time.Second, func() bool { return countOf(t, b, running) == 0 }) {
			t.Error("the server is still running the abandoned query")
		}
	})

	// ports: sites/discord-bot/src/db/foundation.test.ts client: never sends a statement twice, read or write, whatever the failure
	t.Run("never sends a statement twice, read or write, whatever the failure", func(t *testing.T) {
		// Whatever the work fails with, read and transact run it once.
		for _, failure := range []struct {
			name string
			err  error
		}{
			{"a server error", &pgconn.PgError{Code: "57P01"}},
			{"a lost connection", io.ErrUnexpectedEOF},
			{"an error that is not the database's", errors.New("not a database error")},
		} {
			t.Run(failure.name, func(t *testing.T) {
				calls := 0
				_, err := read(ctx, s, func(context.Context, *Queries) (int, error) { calls++; return 0, failure.err })
				if err == nil || calls != 1 {
					t.Errorf("read: err = %v after %d runs, want an error after 1", err, calls)
				}
				calls = 0
				_, err = transact(ctx, s, func(context.Context, *Queries, pgx.Tx) (int, error) { calls++; return 0, failure.err })
				if err == nil || calls != 1 {
					t.Errorf("transact: err = %v after %d runs, want an error after 1", err, calls)
				}
			})
		}

		// A real failure: the server ends the pool's only connection, which the pool has
		// no way to know yet, so the statement goes out on a dead connection.
		t.Run("the server ends the connection", func(t *testing.T) {
			log := &sqlLog{}
			cfg, err := pgxpool.ParseConfig(b.BotURL)
			noError(t, err)
			cfg.MaxConns = 1
			cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
			cfg.ConnConfig.Tracer = log
			cfg.ShouldPing = func(context.Context, pgxpool.ShouldPingParams) bool { return false }
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			noError(t, err)
			t.Cleanup(pool.Close)
			store := NewStore(pool)

			terminate := func() {
				t.Helper()
				var pid int32
				noError(t, pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
				var ended bool
				noError(t, b.Admin.QueryRow(ctx, "SELECT pg_terminate_backend($1)", pid).Scan(&ended))
				if !ended || !within(waitLimit, func() bool {
					return countOf(t, b, "SELECT count(*)::int FROM pg_stat_activity WHERE pid = $1", pid) == 0
				}) {
					t.Fatalf("backend %d did not end", pid)
				}
			}

			terminate()
			_, err = store.GetGuildConfig(ctx, fakeID())
			wantUnavailable(t, err)
			if n := log.sent("guild_config"); n != 1 {
				t.Errorf("a read sent %d statements, want 1", n)
			}

			terminate()
			_, err = store.ClaimInteraction(ctx, fakeID())
			wantUnavailable(t, err)
			// A write is a transaction: on a dead connection its BEGIN fails and the claim
			// itself never goes out. Either way nothing is sent twice.
			if n := log.sent("interaction_claims"); n > 1 {
				t.Errorf("a write sent the claim %d times, want at most once", n)
			}
			if n := log.sent("begin"); n != 1 {
				t.Errorf("a write sent BEGIN %d times, want once", n)
			}
		})
	})
}
