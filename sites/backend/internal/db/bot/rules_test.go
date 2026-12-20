package bot

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Rules the schema enforces whoever calls it: the bot's grants, the row history's
// privileges, the CHECKs and keys, and the interaction claim. Ports of
// test/db/db-rules.test.ts.
//
// Not ported here:
//   - "task reminder claims", "closing a stale claim" and "event reminder claims" call
//     the reminder code, so they are TestTaskReminderClaims, TestClosingAStaleClaim and
//     TestEventReminderClaims in reminders_test.go.
//   - "queryAs keeps its role while the bot's runner shares the connection" guards
//     PGlite's one session, which queryAs and the bot's runner shared. Here each call
//     takes its own pooled connection, and queryAs's SET LOCAL ends with its transaction.
//   - The migration ledger (goose's) is checked by TestBotAppHasNoPrivilegeOnTheMigrationLedger, so the
//     grants cases over LEDGER_TABLES are not run here.

const (
	insufficientPrivilege = "42501"
	foreignKeyViolation   = "23503"
	checkViolation        = "23514"
	uniqueViolation       = "23505"

	// fixtureDueDate is the due date of insertTask's task.
	fixtureDueDate = "2030-01-10"
)

var (
	// allTables are the tables bot_app reads.
	allTables = []string{
		"config_audit", "event_reminder_log", "event_step_assignees", "event_steps", "events",
		"guild_config", "interaction_claims", "job_runs", "managed_channels", "reminder_log",
		"setup_drafts", "tasks",
	}
	// noReadTables are written by the bot and never read back, so bot_app has no SELECT on them.
	noReadTables = []string{"row_versions"}
	// countedTables are read by the bot to count, with nothing seeded here.
	countedTables = []string{"task_reassignments"}
	// deletableTables are the only ones the bot deletes from: claims are worth keeping for a day.
	deletableTables = []string{"interaction_claims"}
)

// eachOf runs fn as a parallel subtest for each item. caseText has one %s for the item.
func eachOf(t *testing.T, caseText string, items []string, fn func(t *testing.T, item string)) {
	t.Helper()
	for _, item := range items {
		t.Run(fmt.Sprintf(caseText, item), func(t *testing.T) {
			t.Parallel()
			fn(t, item)
		})
	}
}

// wantCode fails the test unless the statement, run as the role, ends with this
// SQLSTATE, "" for success. Any other kind of failure ends the test.
func wantCode(t testing.TB, b *testdb.Bot, role, want, sql string, args ...any) {
	t.Helper()
	got := ""
	if _, err := queryAs(t.Context(), b, role, sql, args...); err != nil {
		if got = sqlstate(err); got == "" {
			t.Fatalf("%s as %s: %v", sql, role, err)
		}
	}
	if got != want {
		t.Errorf("%s as %s: SQLSTATE %q, want %q", sql, role, got, want)
	}
}

// refused is wantCode for a statement the role has no privilege to run.
func refused(t testing.TB, b *testdb.Bot, role, sql string) {
	t.Helper()
	wantCode(t, b, role, insufficientPrivilege, sql)
}

// textColumn runs SQL as the superuser and returns its one column of text.
func textColumn(t testing.TB, b *testdb.Bot, sql string, args ...any) []string {
	t.Helper()
	rows, err := b.Admin.Query(t.Context(), sql, args...)
	noError(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	noError(t, err)
	return out
}

// insertEvent puts an event with a step of every kind in the guild's channel, as the superuser.
func insertEvent(t testing.TB, b *testdb.Bot, g guild) string {
	t.Helper()
	id := query(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
		VALUES ($1, $2, 'General meeting', '2030-01-15', $3) RETURNING id::text AS id`,
		g.GuildID, g.ChannelID, fakeID())[0]["id"].(string)
	exec(t, b, `INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
		SELECT $1::uuid, $2::discord_bot.discord_id, kind FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind`,
		id, g.GuildID)
	return id
}

// insertTaskSQL takes the event, the guild, the assignee and the creator.
const insertTaskSQL = `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
	VALUES ($1, $2, $3, 'Book the room', '` + fixtureDueDate + `', $4)`

// insertTask puts an open task on the event, as the superuser.
func insertTask(t testing.TB, b *testdb.Bot, g guild, eventID string) string {
	t.Helper()
	return query(t, b, insertTaskSQL+" RETURNING id::text AS id", eventID, g.GuildID, fakeID(), fakeID())[0]["id"].(string)
}

// seedEveryTable puts a row in each table bot_app reads, so a read that returns
// nothing proves nothing.
func seedEveryTable(t testing.TB, s *Store, b *testdb.Bot) {
	t.Helper()
	g := insertGuild(t, s) // guild_config, managed_channels and config_audit
	eventID := insertEvent(t, b, g)
	taskID := insertTask(t, b, g, eventID)
	person := fakeID()
	exec(t, b, `INSERT INTO discord_bot.reminder_log (task_id, kind, due_date) VALUES ($1, 'due_day', $2)`, taskID, fixtureDueDate)
	exec(t, b, `INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by)
		VALUES ($1, $2, 'budget_sheet', $3, $3)`, eventID, g.GuildID, person)
	exec(t, b, `INSERT INTO discord_bot.event_reminder_log (event_id, kind, reminder_date) VALUES ($1, 'daily_steps', current_date)`, eventID)
	exec(t, b, `INSERT INTO discord_bot.setup_drafts
		(guild_id, actor_id, officer_role_id, admin_role_id, eboard_role_id, events_committee_role_id, treasury_role_id, marketing_role_id, fingerprint)
		VALUES ($1, $2, $2, $2, $2, $2, $2, $2, 'draft-fingerprint')`, g.GuildID, person)
	exec(t, b, `INSERT INTO discord_bot.interaction_claims (interaction_id) VALUES ($1)`, fakeID())
	exec(t, b, `INSERT INTO discord_bot.job_runs (job_name, status, finished_at) VALUES ('reminders', 'succeeded', now())`)
}

// ports: test/db/db-rules.test.ts describe("grants")
func TestGrants(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	seedEveryTable(t, s, b)

	// ports: test/db/db-rules.test.ts grants bot_app can read %s, and another role cannot read or write it
	eachOf(t, "bot_app can read %s, and another role cannot read or write it", allTables, func(t *testing.T, table string) {
		rows, err := queryAs(t.Context(), b, testdb.BotApp, "SELECT * FROM discord_bot."+table)
		noError(t, err)
		if len(rows) == 0 {
			t.Errorf("bot_app read no row of %s", table)
		}
		for _, sql := range []string{
			"SELECT * FROM discord_bot." + table,
			"INSERT INTO discord_bot." + table + " DEFAULT VALUES",
			"DELETE FROM discord_bot." + table,
		} {
			refused(t, b, testdb.OtherRole, sql)
		}
	})

	// The columns a write may change are granted by name, so a column the code never
	// writes, such as a row's key, is refused even on a table the bot updates.
	// ports: test/db/db-rules.test.ts grants bot_app cannot update %s.%s
	eachOf(t, "bot_app cannot update %s", []string{
		"config_audit.guild_id",
		"event_reminder_log.event_id",
		"event_reminder_log.kind",
		"event_step_assignees.user_id",
		"event_steps.guild_id",
		"event_steps.kind",
		"guild_config.guild_id",
		"guild_config.created_at",
		"job_runs.job_name",
		"job_runs.started_at",
		"job_runs.heartbeat_at",
		"managed_channels.guild_id",
		"managed_channels.channel_id",
		"reminder_log.task_id",
		"reminder_log.due_date",
		"setup_drafts.guild_id",
		"interaction_claims.interaction_id",
		"task_reassignments.actor_id",
		"row_versions.old_row",
	}, func(t *testing.T, item string) {
		table, column, _ := strings.Cut(item, ".")
		refused(t, b, testdb.BotApp, fmt.Sprintf("UPDATE discord_bot.%s SET %[2]s = %[2]s", table, column))
	})

	// ports: test/db/db-rules.test.ts grants bot_app cannot update any column of %s
	eachOf(t, "bot_app cannot update any column of %s", []string{"config_audit", "interaction_claims", "task_reassignments"}, func(t *testing.T, table string) {
		columns := textColumn(t, b, `SELECT column_name::text FROM information_schema.columns
			WHERE table_schema = 'discord_bot' AND table_name = $1 AND is_identity = 'NO'`, table)
		if len(columns) == 0 {
			t.Fatalf("no column of %s listed", table)
		}
		for _, column := range columns {
			refused(t, b, testdb.BotApp, fmt.Sprintf("UPDATE discord_bot.%s SET %[2]s = %[2]s", table, column))
		}
	})

	everyTable := slices.Concat(allTables, countedTables, noReadTables)

	// ports: test/db/db-rules.test.ts grants bot_app cannot DELETE from %s
	eachOf(t, "bot_app cannot DELETE from %s", slices.DeleteFunc(slices.Clone(everyTable), func(table string) bool {
		return slices.Contains(deletableTables, table)
	}), func(t *testing.T, table string) {
		refused(t, b, testdb.BotApp, "DELETE FROM discord_bot."+table)
	})

	// ports: test/db/db-rules.test.ts grants bot_app cannot TRUNCATE %s
	eachOf(t, "bot_app cannot TRUNCATE %s", everyTable, func(t *testing.T, table string) {
		refused(t, b, testdb.BotApp, "TRUNCATE discord_bot."+table)
	})

	// ports: test/db/db-rules.test.ts grants bot_app may delete from the tables DELETABLE_TABLES names, and nothing else
	t.Run("bot_app may delete from the tables DELETABLE_TABLES names, and nothing else", func(t *testing.T) {
		t.Parallel()
		got := textColumn(t, b, `SELECT DISTINCT table_name::text FROM information_schema.table_privileges
			WHERE table_schema = 'discord_bot' AND grantee = $1 AND privilege_type IN ('DELETE', 'TRUNCATE')`, testdb.BotApp)
		slices.Sort(got)
		if !slices.Equal(got, deletableTables) {
			t.Errorf("bot_app may delete from %v, want %v", got, deletableTables)
		}
	})

	// ports: test/db/db-rules.test.ts grants bot_app cannot read %s
	eachOf(t, "bot_app cannot read %s", noReadTables, func(t *testing.T, table string) {
		refused(t, b, testdb.BotApp, "SELECT * FROM discord_bot."+table)
	})

	// ports: test/db/db-rules.test.ts grants bot_app cannot run %s
	eachOf(t, "bot_app cannot run %s", []string{
		"ALTER TABLE discord_bot.tasks ADD COLUMN forged text",
		"ALTER TABLE discord_bot.tasks DISABLE TRIGGER ALL",
		"CREATE TABLE discord_bot.forged (id int)",
		"ALTER ROLE bot_app CREATEROLE",
	}, func(t *testing.T, sql string) {
		refused(t, b, testdb.BotApp, sql)
	})

	// The TypeScript case also expects no password. testdb sets one, because here the
	// role logs in with it, so that column of the check has nothing to assert.
	// ports: test/db/db-rules.test.ts grants bot_app logs in with no other attribute, password, role or object, and a timeout
	t.Run("bot_app logs in with no other attribute, password, role or object, and a timeout", func(t *testing.T) {
		t.Parallel()
		type roleAttributes struct {
			CanLogin, Super, Inherit, CreateRole, CreateDB, Replication, BypassRLS bool
			NoRoles, OwnsNothing                                                   bool
			Settings                                                               []string
		}
		var got roleAttributes
		err := b.Admin.QueryRow(t.Context(), `SELECT rolcanlogin, rolsuper, rolinherit, rolcreaterole, rolcreatedb,
				rolreplication, rolbypassrls,
				NOT EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member = a.oid) AS no_roles,
				NOT EXISTS (SELECT 1 FROM pg_class WHERE relowner = a.oid)
					AND NOT EXISTS (SELECT 1 FROM pg_proc WHERE proowner = a.oid)
					AND NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspowner = a.oid) AS owns_nothing,
				(SELECT array_agg(s) FROM pg_db_role_setting, unnest(setconfig) AS s WHERE setrole = a.oid) AS settings
			FROM pg_authid a WHERE rolname = $1`, testdb.BotApp).Scan(
			&got.CanLogin, &got.Super, &got.Inherit, &got.CreateRole, &got.CreateDB, &got.Replication, &got.BypassRLS,
			&got.NoRoles, &got.OwnsNothing, &got.Settings)
		noError(t, err)
		// Sorted here, not by the server, whose collation orders TimeZone differently.
		slices.Sort(got.Settings)
		want := roleAttributes{
			CanLogin: true, NoRoles: true, OwnsNothing: true,
			Settings: []string{"TimeZone=UTC", "idle_in_transaction_session_timeout=15s", "statement_timeout=10s"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("bot_app = %+v, want %+v", got, want)
		}
	})
}

// ports: test/db/db-rules.test.ts describe("row history")
func TestRowHistory(t *testing.T) {
	t.Parallel()
	b := testdb.NewBot(t)

	// ports: test/db/db-rules.test.ts row history %s cannot read, change or remove the row history, and only the bot adds to it
	eachOf(t, "%s cannot read, change or remove the row history, and only the bot adds to it", []string{testdb.BotApp, testdb.OtherRole}, func(t *testing.T, role string) {
		type access struct{ TableSelect, TableInsert, ColumnSelect bool }
		var got access
		err := b.Admin.QueryRow(t.Context(), `SELECT
				has_table_privilege($1::text, 'discord_bot.row_versions', 'SELECT'),
				has_table_privilege($1::text, 'discord_bot.row_versions', 'INSERT'),
				has_column_privilege($1::text, 'discord_bot.row_versions', 'old_row', 'SELECT')`, role).Scan(
			&got.TableSelect, &got.TableInsert, &got.ColumnSelect)
		noError(t, err)
		if want := (access{TableInsert: role == testdb.BotApp}); got != want {
			t.Errorf("%s has %+v, want %+v", role, got, want)
		}

		statements := []string{
			"SELECT * FROM discord_bot.row_versions",
			"SELECT old_row FROM discord_bot.row_versions",
			"UPDATE discord_bot.row_versions SET old_row = '{}'",
			"DELETE FROM discord_bot.row_versions",
			"TRUNCATE discord_bot.row_versions",
		}
		if role != testdb.BotApp {
			statements = append(statements, "INSERT INTO discord_bot.row_versions (source_table, operation, row_id, old_row) VALUES ('x', 'UPDATE', 'x', '{}')")
		}
		for _, sql := range statements {
			refused(t, b, role, sql)
		}
	})
}

// ports: test/db/db-rules.test.ts describe("schema constraints")
func TestSchemaConstraints(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	g, other := insertGuild(t, s), insertGuild(t, s)

	// ports: test/db/db-rules.test.ts schema constraints rejects an event on another guild's channel, and a task on another guild's event
	t.Run("rejects an event on another guild's channel, and a task on another guild's event", func(t *testing.T) {
		t.Parallel()
		wantCode(t, b, testdb.BotApp, foreignKeyViolation, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
			VALUES ($1, $2, 'Social', '2030-02-01', $3)`, g.GuildID, other.ChannelID, fakeID())
		wantCode(t, b, testdb.BotApp, foreignKeyViolation, insertTaskSQL, insertEvent(t, b, other), g.GuildID, fakeID(), fakeID())
	})

	// ports: test/db/db-rules.test.ts schema constraints keeps completed_at in step with task status
	t.Run("keeps completed_at in step with task status", func(t *testing.T) {
		t.Parallel()
		taskID := insertTask(t, b, g, insertEvent(t, b, g))
		update := func(set, want string) {
			t.Helper()
			wantCode(t, b, testdb.BotApp, want, "UPDATE discord_bot.tasks SET "+set+" WHERE id = $1", taskID)
		}
		update("status = 'done'", checkViolation)
		update("completed_at = now()", checkViolation)
		update("status = 'done', completed_at = now()", "")
	})

	// ports: test/db/db-rules.test.ts schema constraints a task's due date of %s gives %p
	for _, c := range []struct{ dueDate, want string }{
		{"infinity", checkViolation},
		{"0044-03-15 BC", checkViolation},
		{"1999-12-31", checkViolation},
		{"10000-01-01", checkViolation},
		{"2000-01-01", ""},
		{"9999-12-31", ""},
	} {
		t.Run(fmt.Sprintf("a task's due date of %s gives %s", c.dueDate, cmp.Or(c.want, "undefined")), func(t *testing.T) {
			t.Parallel()
			wantCode(t, b, testdb.BotApp, c.want, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
				VALUES ($1, $2, $3, 'Dated', $4::date, $3)`, insertEvent(t, b, g), g.GuildID, fakeID(), c.dueDate)
		})
	}

	// ports: test/db/db-rules.test.ts schema constraints keeps one reminder_log row per task, kind and due date, with sent_at before message_id
	t.Run("keeps one reminder_log row per task, kind and due date, with sent_at before message_id", func(t *testing.T) {
		t.Parallel()
		taskID := insertTask(t, b, g, insertEvent(t, b, g))
		insertLog := func(dueDate, want string) {
			t.Helper()
			wantCode(t, b, testdb.MigrationOwner, want,
				`INSERT INTO discord_bot.reminder_log (task_id, kind, due_date) VALUES ($1, 'one_day', $2)`, taskID, dueDate)
		}
		insertLog(fixtureDueDate, "")
		insertLog(fixtureDueDate, uniqueViolation)
		insertLog("2030-02-02", "")
		insertLog("1999-12-31", checkViolation)

		update := func(set, want string, args ...any) {
			t.Helper()
			wantCode(t, b, testdb.MigrationOwner, want,
				"UPDATE discord_bot.reminder_log SET "+set+" WHERE task_id = $1 AND due_date = '"+fixtureDueDate+"'",
				append([]any{taskID}, args...)...)
		}
		update("state = 'sent'", checkViolation)
		update("message_id = $2", checkViolation, fakeID())
		update("state = 'sent', sent_at = now(), message_id = $2", "", fakeID())
	})
}

// ports: test/db/db-rules.test.ts describe("claimInteraction")
func TestClaimInteraction(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := t.Context()
	// The subtests run one after another: expiry deletes every claim a day old, which
	// would take the aged rows of the others from under them.
	claim := func(t *testing.T, interactionID string) bool {
		t.Helper()
		claimed, err := s.ClaimInteraction(ctx, interactionID)
		noError(t, err)
		return claimed
	}
	claimAged := func(t *testing.T, hours int) string {
		t.Helper()
		id := fakeID()
		exec(t, b, `INSERT INTO discord_bot.interaction_claims (interaction_id, claimed_at)
			VALUES ($1, now() - make_interval(hours => $2))`, id, hours)
		return id
	}
	remaining := func(t *testing.T, ids ...string) []string {
		t.Helper()
		return textColumn(t, b, "SELECT interaction_id::text FROM discord_bot.interaction_claims WHERE interaction_id = ANY($1)", ids)
	}

	// ports: test/db/db-rules.test.ts claimInteraction is true for the first claim of each interaction and false after, even on replay
	t.Run("is true for the first claim of each interaction and false after, even on replay", func(t *testing.T) {
		interactionID := fakeID()
		if !claim(t, interactionID) {
			t.Error("first claim = false, want true")
		}
		if claim(t, interactionID) {
			t.Error("replayed claim = true, want false")
		}
		if !claim(t, fakeID()) {
			t.Error("claim of another interaction = false, want true")
		}
	})

	// The claim is a plain insert, so it belongs to the transaction of the change it guards.
	// ports: test/db/db-rules.test.ts claimInteraction rolls back with the transaction, so a failed change can be retried
	t.Run("rolls back with the transaction, so a failed change can be retried", func(t *testing.T) {
		interactionID := fakeID()
		tx, err := b.Pool.Begin(ctx)
		noError(t, err)
		claimed, err := New(tx).ClaimInteraction(ctx, interactionID)
		noError(t, err)
		if claimed != 1 {
			t.Errorf("claim in the transaction inserted %d rows, want 1", claimed)
		}
		noError(t, tx.Rollback(ctx))
		if !claim(t, interactionID) {
			t.Error("claim after the rollback = false, want true")
		}
	})

	// ports: test/db/db-rules.test.ts claimInteraction is closed to other roles, as is expiry
	t.Run("is closed to other roles, as is expiry", func(t *testing.T) {
		refused(t, b, testdb.OtherRole, "INSERT INTO discord_bot.interaction_claims (interaction_id) VALUES ('"+fakeID()+"')")
		refused(t, b, testdb.OtherRole, "DELETE FROM discord_bot.interaction_claims")
	})

	// ports: test/db/db-rules.test.ts claimInteraction lets bot_app delete a claim only once it is a day old, whatever it asks for
	t.Run("lets bot_app delete a claim only once it is a day old, whatever it asks for", func(t *testing.T) {
		old, recent := claimAged(t, 25), claimAged(t, 1)
		wantCode(t, b, testdb.BotApp, "", "DELETE FROM discord_bot.interaction_claims WHERE interaction_id = ANY($1)", []string{old, recent})
		wantCode(t, b, testdb.BotApp, "", "DELETE FROM discord_bot.interaction_claims")
		if got := remaining(t, old, recent); !slices.Equal(got, []string{recent}) {
			t.Errorf("claims left = %v, want only the recent %v", got, recent)
		}
	})

	// ports: test/db/db-rules.test.ts claimInteraction expires claims older than a day and keeps the rest
	t.Run("expires claims older than a day and keeps the rest", func(t *testing.T) {
		old, recent := claimAged(t, 25), claimAged(t, 23)
		expired, err := s.ExpireInteractionClaims(ctx)
		noError(t, err)
		if expired < 1 {
			t.Errorf("expired %d claims, want at least 1", expired)
		}
		if got := remaining(t, old, recent); !slices.Equal(got, []string{recent}) {
			t.Errorf("claims left = %v, want only the recent %v", got, recent)
		}
	})
}
