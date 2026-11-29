package bot

import (
	"context"
	"slices"
	"testing"
	"time"
)

// ports: test/db/access-layer.test.ts describe("config")
func TestConfig(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()

	t.Run("sets up a guild, reads it back and refuses a stale version", func(t *testing.T) {
		t.Parallel()
		guildID, officer, admin, treasury := fakeID(), fakeID(), fakeID(), fakeID()
		bindings := RoleBindings{
			GuildID: guildID, ActorID: fakeID(), ExpectedVersion: 0,
			OfficerRoleID: officer, AdminRoleID: admin, TreasuryRoleID: &treasury,
		}

		none, err := s.GetGuildConfig(ctx, guildID)
		noError(t, err)
		if none != nil {
			t.Fatalf("config before setup = %+v, want none", none)
		}
		version, err := s.ApplyRoleBindings(ctx, bindings)
		noError(t, err)
		if version != 1 {
			t.Fatalf("version = %d, want 1", version)
		}
		got, err := s.GetGuildConfig(ctx, guildID)
		noError(t, err)
		if got == nil || got.GuildID != guildID || got.OfficerRoleID != officer || got.AdminRoleID != admin ||
			got.EboardRoleID != nil || got.EventsCommitteeRoleID != nil || got.MarketingRoleID != nil ||
			got.TreasuryRoleID == nil || *got.TreasuryRoleID != treasury ||
			got.Timezone != "America/New_York" || !got.RemindersEnabled || got.Version != 1 {
			t.Fatalf("config = %+v", got)
		}
		_, err = s.ApplyRoleBindings(ctx, bindings)
		wantError(t, err, StaleVersion, "CF409")
	})

	t.Run("applies a change, and lists the five newest audit rows", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		change := func(version int32, mutate func(*ConfigChangeInput)) (int32, error) {
			in := ConfigChangeInput{GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: version}
			mutate(&in)
			return s.ApplyConfigChange(ctx, in)
		}
		zone := "Europe/London"
		version, err := change(2, func(in *ConfigChangeInput) { in.Timezone = &zone })
		noError(t, err)
		if version != 3 {
			t.Fatalf("version = %d, want 3", version)
		}
		got, err := s.GetGuildConfig(ctx, g.GuildID)
		noError(t, err)
		if got == nil || got.Timezone != zone {
			t.Fatalf("timezone = %+v, want %s", got, zone)
		}
		for v := int32(3); v < 8; v++ {
			on := v%2 == 0
			_, err := change(v, func(in *ConfigChangeInput) { in.RemindersEnabled = &on })
			noError(t, err)
		}
		recent, err := s.ListRecentConfigChanges(ctx, g.GuildID)
		noError(t, err)
		var versions []int32
		for _, row := range recent.Rows {
			versions = append(versions, row.VersionAfter)
		}
		if !slices.Equal(versions, []int32{8, 7, 6, 5, 4}) || !recent.Truncated {
			t.Fatalf("versions = %v truncated = %v, want [8 7 6 5 4] true", versions, recent.Truncated)
		}
	})
}

// ports: test/db/access-layer.test.ts it("keeps one setup draft per guild, readable for an hour by the member who made it")
func TestSetupDraft(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	roles := func() SetupRoles {
		return SetupRoles{fakeID(), fakeID(), fakeID(), fakeID(), fakeID(), fakeID()}
	}
	guildID, actorID := fakeID(), fakeID()
	second := roles()

	firstPrint, err := s.SaveSetupDraft(ctx, guildID, actorID, roles())
	noError(t, err)
	secondPrint, err := s.SaveSetupDraft(ctx, guildID, actorID, second)
	noError(t, err)
	now := time.Now()
	read := func(fingerprint, by string, at time.Time) *SetupDraft {
		t.Helper()
		draft, err := s.GetSetupDraft(ctx, guildID, by, fingerprint, at)
		noError(t, err)
		return draft
	}

	if read(firstPrint, actorID, now) != nil {
		t.Error("the replaced draft's fingerprint still reads")
	}
	got := read(secondPrint, actorID, now)
	if got == nil || got.GuildID != guildID || got.ActorID != actorID || got.TreasuryRoleID != second.TreasuryRoleID || got.Fingerprint != secondPrint {
		t.Errorf("draft = %+v", got)
	}
	if read(secondPrint, fakeID(), now) != nil {
		t.Error("another member read the draft")
	}
	if read(secondPrint, actorID, now.Add(2*time.Hour)) != nil {
		t.Error("a draft two hours old still reads")
	}
	if n := query(t, b, "SELECT count(*)::int AS count FROM discord_bot.setup_drafts WHERE guild_id = $1", guildID)[0]["count"]; n != int32(1) {
		t.Errorf("drafts = %v, want 1", n)
	}
}
