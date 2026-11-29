package bot

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Ports of test/db/config-writes.test.ts: /setup's and /config's writes, as the bot
// sends them. The TypeScript file sits with the P26 command tests in the plan; the
// code these cases check is P25's, so they land with it.

const invalidParameter = "22023"

type configRow struct {
	Version          int32
	RemindersEnabled bool
	Timezone         string
}

func configOf(t testing.TB, b *testdb.Bot, guildID string) *configRow {
	t.Helper()
	rows := query(t, b, "SELECT version, reminders_enabled, timezone FROM discord_bot.guild_config WHERE guild_id = $1", guildID)
	if len(rows) == 0 {
		return nil
	}
	return &configRow{rows[0]["version"].(int32), rows[0]["reminders_enabled"].(bool), rows[0]["timezone"].(string)}
}

func channelsOf(t testing.TB, b *testdb.Bot, guildID string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, row := range query(t, b, "SELECT channel_id, status FROM discord_bot.managed_channels WHERE guild_id = $1", guildID) {
		out[row["channel_id"].(string)] = row["status"].(string)
	}
	return out
}

func auditRows(t testing.TB, b *testdb.Bot, guildID string) []map[string]any {
	t.Helper()
	return query(t, b, `SELECT actor_id, action, old_values, new_values, version_after
		FROM discord_bot.config_audit WHERE guild_id = $1 ORDER BY id`, guildID)
}

// setUpGuild is a guild with roles bound and no channel, at config version 1.
func setUpGuild(t testing.TB, s *Store) string {
	t.Helper()
	guildID := fakeID()
	_, err := s.ApplyRoleBindings(context.Background(), RoleBindings{
		GuildID: guildID, ActorID: fakeID(), OfficerRoleID: fakeID(), AdminRoleID: fakeID(),
	})
	noError(t, err)
	return guildID
}

func ptr[T any](v T) *T { return &v }

// ports: test/db/config-writes.test.ts describe("applyRoleBindings")
func TestApplyRoleBindings(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	// ports: test/db/config-writes.test.ts applyRoleBindings creates the config, rebinds every role, unbinds on null and audits each change
	t.Run("creates the config, rebinds every role, unbinds on null and audits each change", func(t *testing.T) {
		t.Parallel()
		guildID, officer, admin, newOfficer := fakeID(), fakeID(), fakeID(), fakeID()
		eboard, committee, treasury, marketing := fakeID(), fakeID(), fakeID(), fakeID()
		apply := func(expected int32, officerID string, more RoleBindings) int32 {
			t.Helper()
			more.GuildID, more.ActorID, more.ExpectedVersion = guildID, fakeID(), expected
			more.OfficerRoleID, more.AdminRoleID = officerID, admin
			version, err := s.ApplyRoleBindings(ctx, more)
			noError(t, err)
			return version
		}
		if v := apply(0, officer, RoleBindings{}); v != 1 {
			t.Fatalf("first version = %d, want 1", v)
		}
		if v := apply(1, newOfficer, RoleBindings{
			EboardRoleID: &eboard, EventsCommitteeRoleID: &committee, TreasuryRoleID: &treasury, MarketingRoleID: &marketing,
		}); v != 2 {
			t.Fatalf("second version = %d, want 2", v)
		}

		bound := query(t, b, `SELECT officer_role_id, eboard_role_id, events_committee_role_id, treasury_role_id, marketing_role_id
			FROM discord_bot.guild_config WHERE guild_id = $1`, guildID)
		want := map[string]any{
			"officer_role_id": newOfficer, "eboard_role_id": eboard, "events_committee_role_id": committee,
			"treasury_role_id": treasury, "marketing_role_id": marketing,
		}
		if len(bound) != 1 || !reflect.DeepEqual(bound[0], want) {
			t.Fatalf("bound = %v, want %v", bound, want)
		}

		first := map[string]any{
			"officer_role_id": officer, "admin_role_id": admin, "eboard_role_id": nil,
			"events_committee_role_id": nil, "treasury_role_id": nil, "marketing_role_id": nil,
		}
		audit := auditRows(t, b, guildID)
		if audit[0]["action"] != "role_bindings" || audit[0]["old_values"] != nil || audit[0]["version_after"] != int32(1) ||
			!reflect.DeepEqual(audit[0]["new_values"], first) {
			t.Errorf("first audit row = %v", audit[0])
		}
		if !reflect.DeepEqual(audit[1]["old_values"], first) {
			t.Errorf("second audit row's old values = %v, want %v", audit[1]["old_values"], first)
		}
		newValues := audit[1]["new_values"].(map[string]any)
		if newValues["officer_role_id"] != newOfficer || newValues["marketing_role_id"] != marketing {
			t.Errorf("second audit row's new values = %v", newValues)
		}

		apply(2, newOfficer, RoleBindings{})
		after := query(t, b, "SELECT eboard_role_id FROM discord_bot.guild_config WHERE guild_id = $1", guildID)
		if len(after) != 1 || after[0]["eboard_role_id"] != nil {
			t.Errorf("eboard role after an unbind = %v, want null", after)
		}
	})

	// ports: test/db/config-writes.test.ts applyRoleBindings rejects the guild ID (@everyone) as the %s role
	for _, which := range []string{"officer", "admin", "treasury"} {
		t.Run("rejects the guild ID (@everyone) as the "+which+" role", func(t *testing.T) {
			t.Parallel()
			guildID := fakeID()
			in := RoleBindings{GuildID: guildID, ActorID: fakeID(), OfficerRoleID: fakeID(), AdminRoleID: fakeID()}
			switch which {
			case "officer":
				in.OfficerRoleID = guildID
			case "admin":
				in.AdminRoleID = guildID
			default:
				in.TreasuryRoleID = &guildID
			}
			_, err := s.ApplyRoleBindings(ctx, in)
			wantError(t, err, Constraint, checkViolation)
			if configOf(t, b, guildID) != nil {
				t.Error("a config was left behind")
			}
		})
	}

	// ports: test/db/config-writes.test.ts applyRoleBindings rejects %s as stale and changes nothing
	for _, c := range []struct {
		name    string
		setUp   bool
		version int32
	}{
		{"a version behind the row", true, 5},
		{"a second first-time setup", true, 0},
		{"a non-zero version with no config", false, 1},
	} {
		t.Run("rejects "+c.name+" as stale and changes nothing", func(t *testing.T) {
			t.Parallel()
			guildID := fakeID()
			if c.setUp {
				guildID = setUpGuild(t, s)
			}
			before := configOf(t, b, guildID)
			_, err := s.ApplyRoleBindings(ctx, RoleBindings{
				GuildID: guildID, ActorID: fakeID(), ExpectedVersion: c.version, OfficerRoleID: fakeID(), AdminRoleID: fakeID(),
			})
			wantError(t, err, StaleVersion, "CF409")
			if !reflect.DeepEqual(configOf(t, b, guildID), before) {
				t.Errorf("config = %v, want it left as %v", configOf(t, b, guildID), before)
			}
			want := 0
			if c.setUp {
				want = 1
			}
			if n := len(auditRows(t, b, guildID)); n != want {
				t.Errorf("audit rows = %d, want %d", n, want)
			}
		})
	}
}

// ports: test/db/config-writes.test.ts describe("applyConfigChange")
func TestApplyConfigChange(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	apply := func(guildID string, expected int32, change ConfigChangeInput) (int32, error) {
		change.GuildID, change.ExpectedVersion = guildID, expected
		if change.ActorID == "" {
			change.ActorID = fakeID()
		}
		return s.ApplyConfigChange(ctx, change)
	}

	// ports: test/db/config-writes.test.ts applyConfigChange turns reminders off, bumps the version and audits old and new values
	t.Run("turns reminders off, bumps the version and audits old and new values", func(t *testing.T) {
		t.Parallel()
		guildID, actor := setUpGuild(t, s), fakeID()
		version, err := apply(guildID, 1, ConfigChangeInput{RemindersEnabled: ptr(false), ActorID: actor})
		noError(t, err)
		if version != 2 {
			t.Fatalf("version = %d, want 2", version)
		}
		if c := configOf(t, b, guildID); c == nil || c.RemindersEnabled {
			t.Errorf("config = %v, want reminders off", c)
		}
		got := auditRows(t, b, guildID)[1]
		want := map[string]any{
			"actor_id": actor, "action": "settings", "version_after": int32(2),
			"old_values": map[string]any{"reminders_enabled": true, "timezone": "America/New_York", "active_channel_ids": []any{}},
			"new_values": map[string]any{
				"reminders_enabled": false, "timezone": "America/New_York", "active_channel_ids": []any{},
				"added_channel_ids": []any{}, "removed_channel_ids": []any{},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("audit row = %v, want %v", got, want)
		}
	})

	// ports: test/db/config-writes.test.ts applyConfigChange adds, removes and re-adds a channel, keeping its row
	t.Run("adds, removes and re-adds a channel, keeping its row", func(t *testing.T) {
		t.Parallel()
		guildID, channel := setUpGuild(t, s), fakeID()
		_, err := apply(guildID, 1, ConfigChangeInput{AddChannelIDs: []string{channel}})
		noError(t, err)
		_, err = apply(guildID, 2, ConfigChangeInput{RemoveChannelIDs: []string{channel}})
		noError(t, err)
		if got := channelsOf(t, b, guildID); !reflect.DeepEqual(got, map[string]string{channel: "removed"}) {
			t.Fatalf("channels = %v, want %s removed", got, channel)
		}
		version, err := apply(guildID, 3, ConfigChangeInput{AddChannelIDs: []string{channel}})
		noError(t, err)
		if version != 4 {
			t.Errorf("version = %d, want 4", version)
		}
		if got := channelsOf(t, b, guildID); !reflect.DeepEqual(got, map[string]string{channel: "active"}) {
			t.Errorf("channels = %v, want %s active", got, channel)
		}
	})

	// ports: test/db/config-writes.test.ts applyConfigChange allows adding 25 channels at once but not 26
	t.Run("allows adding 25 channels at once but not 26", func(t *testing.T) {
		t.Parallel()
		guildID := setUpGuild(t, s)
		ids := func(n int) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = fakeID()
			}
			return out
		}
		_, err := apply(guildID, 1, ConfigChangeInput{AddChannelIDs: ids(26)})
		wantError(t, err, Constraint, invalidParameter)
		if c := configOf(t, b, guildID); c.Version != 1 {
			t.Errorf("version = %d after a refused change, want 1", c.Version)
		}
		version, err := apply(guildID, 1, ConfigChangeInput{AddChannelIDs: ids(25)})
		noError(t, err)
		if version != 2 {
			t.Errorf("version = %d, want 2", version)
		}
	})

	// ports: test/db/config-writes.test.ts applyConfigChange rejects %s and rolls everything back
	shared := fakeID()
	for _, c := range []struct {
		name     string
		expected int32
		change   ConfigChangeInput
		category Category
		code     string
	}{
		{"no change", 1, ConfigChangeInput{}, Constraint, invalidParameter},
		{"a stale version", 0, ConfigChangeInput{RemindersEnabled: ptr(false), AddChannelIDs: []string{fakeID()}}, StaleVersion, "CF409"},
		{"a channel both added and removed", 1, ConfigChangeInput{
			RemindersEnabled: ptr(false), AddChannelIDs: []string{shared}, RemoveChannelIDs: []string{shared},
		}, Constraint, invalidParameter},
		{"a channel that cannot be removed", 1, ConfigChangeInput{
			RemindersEnabled: ptr(false), AddChannelIDs: []string{fakeID()}, RemoveChannelIDs: []string{fakeID()},
		}, Constraint, invalidParameter},
		{"an actor that is not an ID", 1, ConfigChangeInput{RemindersEnabled: ptr(false), ActorID: "nobody"}, Constraint, checkViolation},
	} {
		t.Run("rejects "+c.name+" and rolls everything back", func(t *testing.T) {
			t.Parallel()
			guildID := setUpGuild(t, s)
			_, err := apply(guildID, c.expected, c.change)
			wantError(t, err, c.category, c.code)
			if got := configOf(t, b, guildID); !reflect.DeepEqual(got, &configRow{1, true, "America/New_York"}) {
				t.Errorf("config = %v, want it unchanged", got)
			}
			if got := channelsOf(t, b, guildID); len(got) != 0 {
				t.Errorf("channels = %v, want none", got)
			}
			if n := len(auditRows(t, b, guildID)); n != 1 {
				t.Errorf("audit rows = %d, want 1", n)
			}
		})
	}

	// ports: test/db/config-writes.test.ts applyConfigChange refuses an unknown time zone before it reaches the database
	t.Run("refuses an unknown time zone before it reaches the database", func(t *testing.T) {
		t.Parallel()
		guildID := setUpGuild(t, s)
		_, err := apply(guildID, 1, ConfigChangeInput{Timezone: ptr("Mars/Phobos")})
		wantError(t, err, InvalidInput, "")
		if c := configOf(t, b, guildID); c.Version != 1 {
			t.Errorf("version = %d, want 1", c.Version)
		}
	})
}

// A trigger on config_audit is shared by every test in the database, so this one has its own.
//
// ports: test/db/config-writes.test.ts applyConfigChange rolls everything back if the audit row cannot be written
func TestApplyConfigChangeRollsBackIfTheAuditRowCannotBeWritten(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	guildID := setUpGuild(t, s)
	exec(t, b, `
		CREATE FUNCTION discord_bot.test_fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'audit unavailable' USING ERRCODE = 'XX999'; END; $$;
		CREATE TRIGGER test_fail_audit BEFORE INSERT ON discord_bot.config_audit
		  FOR EACH ROW EXECUTE FUNCTION discord_bot.test_fail_audit();`)

	_, err := s.ApplyConfigChange(context.Background(), ConfigChangeInput{
		GuildID: guildID, ActorID: fakeID(), ExpectedVersion: 1, RemindersEnabled: ptr(false), AddChannelIDs: []string{fakeID()},
	})
	wantError(t, err, Unavailable, "XX999")
	if c := configOf(t, b, guildID); !reflect.DeepEqual(c, &configRow{1, true, "America/New_York"}) {
		t.Errorf("config = %v, want it unchanged", c)
	}
	if got := channelsOf(t, b, guildID); len(got) != 0 {
		t.Errorf("channels = %v, want none", got)
	}
}

// ports: test/db/config-writes.test.ts markChannelUnavailable marks an active channel once, leaving the version and audit alone, until it is added again
func TestMarkChannelUnavailable(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	guildID, channel := setUpGuild(t, s), fakeID()
	_, err := s.ApplyConfigChange(ctx, ConfigChangeInput{GuildID: guildID, ActorID: fakeID(), ExpectedVersion: 1, AddChannelIDs: []string{channel}})
	noError(t, err)
	mark := func() bool {
		t.Helper()
		changed, err := s.MarkChannelUnavailable(ctx, guildID, channel)
		noError(t, err)
		return changed
	}

	if !mark() {
		t.Error("the first mark changed nothing")
	}
	if mark() {
		t.Error("the second mark changed something")
	}
	if got := channelsOf(t, b, guildID); !reflect.DeepEqual(got, map[string]string{channel: "unavailable"}) {
		t.Errorf("channels = %v, want %s unavailable", got, channel)
	}
	if c := configOf(t, b, guildID); c.Version != 2 {
		t.Errorf("version = %d, want 2", c.Version)
	}
	if n := len(auditRows(t, b, guildID)); n != 2 {
		t.Errorf("audit rows = %d, want 2", n)
	}
	// The health check reads the latest of these, so the finding is kept either way.
	runs := query(t, b, "SELECT count(*)::int AS n FROM discord_bot.job_runs WHERE job_name = 'mark_channel_unavailable' AND status = 'succeeded'")
	if runs[0]["n"] != int32(2) {
		t.Errorf("job_runs rows = %v, want 2", runs[0]["n"])
	}

	_, err = s.ApplyConfigChange(ctx, ConfigChangeInput{GuildID: guildID, ActorID: fakeID(), ExpectedVersion: 2, AddChannelIDs: []string{channel}})
	noError(t, err)
	if got := channelsOf(t, b, guildID); got[channel] != "active" {
		t.Errorf("channel after it is added again = %q, want active", got[channel])
	}
}

// ports: test/db/config-writes.test.ts other roles cannot write any of the config tables
func TestOtherRolesCannotWriteTheConfigTables(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	guildID := setUpGuild(t, s)
	for _, sql := range []string{
		"INSERT INTO discord_bot.guild_config (guild_id, officer_role_id, admin_role_id) VALUES ('" + fakeID() + "', '" + fakeID() + "', '" + fakeID() + "')",
		"UPDATE discord_bot.guild_config SET reminders_enabled = false WHERE guild_id = '" + guildID + "'",
		"UPDATE discord_bot.managed_channels SET status = 'unavailable' WHERE guild_id = '" + guildID + "'",
		"INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, new_values, version_after) VALUES ('" + guildID + "', '" + fakeID() + "', 'settings', '{}', 9)",
	} {
		_, err := queryAs(context.Background(), b, testdb.OtherRole, sql)
		if got := sqlstate(err); got != "42501" {
			t.Errorf("%s: SQLSTATE %q, want 42501", sql, got)
		}
	}
}

// uniqueSorted keeps the channel lists the audit row holds in a fixed order.
func TestUniqueSorted(t *testing.T) {
	t.Parallel()
	if got := uniqueSorted([]string{"b", "a", "b"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("uniqueSorted = %v, want [a b]", got)
	}
	if got := uniqueSorted(nil); got == nil || len(got) != 0 {
		t.Errorf("uniqueSorted(nil) = %#v, want an empty, non-nil list", got)
	}
}
