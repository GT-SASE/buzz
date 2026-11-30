package bot

import (
	"context"
	"regexp"
	"testing"
	"time"
)

// The "setup drafts" part of sites/discord-bot/src/db/foundation.test.ts. The
// fingerprint test needs no database; the stored-draft one does, and skips without it.

func newSetupRoles() SetupRoles {
	return SetupRoles{fakeID(), fakeID(), fakeID(), fakeID(), fakeID(), fakeID()}
}

// ports: src/db/foundation.test.ts setup drafts fingerprints the six roles in order, in a short custom_id-safe form
func TestSetupDraftFingerprint(t *testing.T) {
	t.Parallel()
	roles := newSetupRoles()
	fingerprint := SetupDraftFingerprint(roles)
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(fingerprint) {
		t.Errorf("fingerprint = %q, want 16 lowercase hex digits", fingerprint)
	}
	if again := SetupDraftFingerprint(roles); again != fingerprint {
		t.Errorf("fingerprint of the same roles = %q, want %q", again, fingerprint)
	}
	swapped := roles
	swapped.TreasuryRoleID, swapped.MarketingRoleID = roles.MarketingRoleID, roles.TreasuryRoleID
	if SetupDraftFingerprint(swapped) == fingerprint {
		t.Error("two roles swapped keep the fingerprint")
	}
}

// ports: src/db/foundation.test.ts setup drafts ignores a stored draft whose fingerprint does not match its roles
func TestSetupDraftIgnoresAMismatchedFingerprint(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	roles := newSetupRoles()
	fingerprint := SetupDraftFingerprint(roles)
	actorID := fakeID()
	// store puts a draft in by hand, as the superuser, with the treasury role as given.
	store := func(treasuryRoleID string) string {
		guildID := fakeID()
		exec(t, b, `INSERT INTO discord_bot.setup_drafts
			(guild_id, actor_id, officer_role_id, admin_role_id, eboard_role_id, events_committee_role_id, treasury_role_id, marketing_role_id, fingerprint)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			guildID, actorID, roles.OfficerRoleID, roles.AdminRoleID, roles.EboardRoleID, roles.EventsCommitteeRoleID,
			treasuryRoleID, roles.MarketingRoleID, fingerprint)
		return guildID
	}
	read := func(guildID string) *SetupDraft {
		t.Helper()
		draft, err := s.GetSetupDraft(context.Background(), guildID, actorID, fingerprint, time.Now())
		noError(t, err)
		return draft
	}

	if read(store(roles.TreasuryRoleID)) == nil {
		t.Error("a draft whose fingerprint matches its roles does not read")
	}
	if read(store(fakeID())) != nil {
		t.Error("a draft whose fingerprint does not match its roles reads")
	}
}
