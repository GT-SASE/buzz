package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // isUsableTimeZone must know the same names wherever the bot runs.

	"github.com/jackc/pgx/v5"
)

const recentChanges = 5

// GetGuildConfig is nil for a guild that has not run /setup.
func (s *Store) GetGuildConfig(ctx context.Context, guildID string) (*GuildConfig, error) {
	return read(ctx, s, func(ctx context.Context, q *Queries) (*GuildConfig, error) {
		return optional(q.GetGuildConfig(ctx, guildID))
	})
}

// RoleBindings is /setup's write: the six roles, saved against the version the
// panel read. A nil optional role is stored as unbound, not left as it was.
type RoleBindings struct {
	GuildID         string
	ActorID         string
	ExpectedVersion int32
	// OfficerRoleID is shown as Events Directors.
	OfficerRoleID         string
	AdminRoleID           string
	EboardRoleID          *string
	EventsCommitteeRoleID *string
	TreasuryRoleID        *string
	MarketingRoleID       *string
}

// versionOf reads the version a recorded update wrote.
type versionOf struct {
	Version int32 `json:"version"`
}

// ApplyRoleBindings returns the new config version. A stale version fails as
// StaleVersion.
func (s *Store) ApplyRoleBindings(ctx context.Context, in RoleBindings) (int32, error) {
	roles := map[string]*string{
		"officer_role_id":          &in.OfficerRoleID,
		"admin_role_id":            &in.AdminRoleID,
		"eboard_role_id":           in.EboardRoleID,
		"events_committee_role_id": in.EventsCommitteeRoleID,
		"treasury_role_id":         in.TreasuryRoleID,
		"marketing_role_id":        in.MarketingRoleID,
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (int32, error) {
		current, err := q.LockGuildConfig(ctx, in.GuildID)
		var version int32
		var oldValues []byte
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if in.ExpectedVersion != 0 {
				return 0, raise("CF409")
			}
			// A concurrent first setup can pass the check above. The conflict returns no
			// row, which is reported as a stale version.
			version, err = q.InsertGuildConfig(ctx, InsertGuildConfigParams{
				GuildID: in.GuildID, OfficerRoleID: in.OfficerRoleID, AdminRoleID: in.AdminRoleID,
				EboardRoleID: in.EboardRoleID, EventsCommitteeRoleID: in.EventsCommitteeRoleID,
				TreasuryRoleID: in.TreasuryRoleID, MarketingRoleID: in.MarketingRoleID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, raise("CF409")
			}
			if err != nil {
				return 0, err
			}
		case err != nil:
			return 0, err
		default:
			if current.Version != in.ExpectedVersion {
				return 0, raise("CF409")
			}
			if oldValues, err = json.Marshal(map[string]*string{
				"officer_role_id":          &current.OfficerRoleID,
				"admin_role_id":            &current.AdminRoleID,
				"eboard_role_id":           current.EboardRoleID,
				"events_committee_role_id": current.EventsCommitteeRoleID,
				"treasury_role_id":         current.TreasuryRoleID,
				"marketing_role_id":        current.MarketingRoleID,
			}); err != nil {
				return 0, err
			}
			saved, err := updateRecorded[versionOf](ctx, tx, tableGuildConfig, []assign{
				set("officer_role_id", in.OfficerRoleID),
				set("admin_role_id", in.AdminRoleID),
				set("eboard_role_id", in.EboardRoleID),
				set("events_committee_role_id", in.EventsCommitteeRoleID),
				set("treasury_role_id", in.TreasuryRoleID),
				set("marketing_role_id", in.MarketingRoleID),
				setExpr("version", "version + 1"),
			}, "guild_id = $1", in.GuildID)
			if err != nil {
				return 0, err
			}
			if len(saved) == 0 {
				return 0, raise("CF409")
			}
			version = saved[0].Version
		}

		newValues, err := json.Marshal(roles)
		if err != nil {
			return 0, err
		}
		return version, q.InsertConfigAudit(ctx, InsertConfigAuditParams{
			GuildID: in.GuildID, ActorID: in.ActorID, Action: "role_bindings",
			OldValues: oldValues, NewValues: newValues, VersionAfter: version,
		})
	})
}

// A /setup draft stays usable this long. Older ones read as absent.
const setupDraftTTL = time.Hour

// SetupRoles are the six roles /setup chooses. OfficerRoleID is the role shown as
// Events Directors.
type SetupRoles struct {
	OfficerRoleID         string
	AdminRoleID           string
	EboardRoleID          string
	EventsCommitteeRoleID string
	TreasuryRoleID        string
	MarketingRoleID       string
}

// SetupDraftFingerprint is a short, fixed-length digest of the six roles in a
// fixed order, for a Confirm custom_id to carry. A click whose fingerprint
// differs from the stored draft's was shown other roles than the draft now holds.
func SetupDraftFingerprint(r SetupRoles) string {
	ids := []string{r.OfficerRoleID, r.AdminRoleID, r.EboardRoleID, r.EventsCommitteeRoleID, r.TreasuryRoleID, r.MarketingRoleID}
	sum := sha256.Sum256([]byte(strings.Join(ids, ":")))
	// Hex, so it fits the router's fingerprint field.
	return hex.EncodeToString(sum[:])[:16]
}

// Roles are the draft's roles, in the shape SetupDraftFingerprint takes.
func (d SetupDraft) Roles() SetupRoles {
	return SetupRoles{d.OfficerRoleID, d.AdminRoleID, d.EboardRoleID, d.EventsCommitteeRoleID, d.TreasuryRoleID, d.MarketingRoleID}
}

// SaveSetupDraft stores what /setup showed, replacing the guild's earlier draft.
// The fingerprint is worked out here from the roles, so a draft and its fingerprint
// always agree. It returns the fingerprint for the Confirm button.
func (s *Store) SaveSetupDraft(ctx context.Context, guildID, actorID string, roles SetupRoles) (string, error) {
	fingerprint := SetupDraftFingerprint(roles)
	_, err := transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (struct{}, error) {
		// A draft already there is changed with its history; two first drafts at once
		// leave one row, and the second changes it.
		made, err := q.InsertSetupDraft(ctx, InsertSetupDraftParams{
			GuildID: guildID, ActorID: actorID, OfficerRoleID: roles.OfficerRoleID, AdminRoleID: roles.AdminRoleID,
			EboardRoleID: roles.EboardRoleID, EventsCommitteeRoleID: roles.EventsCommitteeRoleID,
			TreasuryRoleID: roles.TreasuryRoleID, MarketingRoleID: roles.MarketingRoleID, Fingerprint: fingerprint,
		})
		if err != nil || made > 0 {
			return struct{}{}, err
		}
		// Everything but the guild, which is the draft's key and is not granted for update.
		_, err = updateRecorded[struct{}](ctx, tx, tableSetupDrafts, []assign{
			set("actor_id", actorID),
			set("officer_role_id", roles.OfficerRoleID),
			set("admin_role_id", roles.AdminRoleID),
			set("eboard_role_id", roles.EboardRoleID),
			set("events_committee_role_id", roles.EventsCommitteeRoleID),
			set("treasury_role_id", roles.TreasuryRoleID),
			set("marketing_role_id", roles.MarketingRoleID),
			set("fingerprint", fingerprint),
			setExpr("created_at", "now()"),
		}, "guild_id = $1", guildID)
		return struct{}{}, err
	})
	return fingerprint, err
}

// GetSetupDraft is the guild's draft from the last hour, or nil. Pass the
// fingerprint the click carried: a draft with another fingerprint, or one saved by
// another member, also reads as nil, so a stale button can never apply roles it
// did not show.
func (s *Store) GetSetupDraft(ctx context.Context, guildID, actorID, fingerprint string, now time.Time) (*SetupDraft, error) {
	draft, err := read(ctx, s, func(ctx context.Context, q *Queries) (*SetupDraft, error) {
		return optional(q.GetSetupDraft(ctx, GetSetupDraftParams{
			GuildID: guildID, ActorID: actorID, Fingerprint: fingerprint, CreatedAt: now.Add(-setupDraftTTL),
		}))
	})
	// The fingerprint is stored as given, so check it still matches the roles beside it.
	if draft != nil && SetupDraftFingerprint(draft.Roles()) != draft.Fingerprint {
		return nil, err
	}
	return draft, err
}

// ConfigChangeInput is /config's write. A nil RemindersEnabled or Timezone leaves
// the setting alone.
type ConfigChangeInput struct {
	GuildID          string
	ActorID          string
	ExpectedVersion  int32
	RemindersEnabled *bool
	AddChannelIDs    []string
	RemoveChannelIDs []string
	// Timezone is checked by the database to exist.
	Timezone *string
}

// maxChannelsPerChange is the most a Discord select menu can submit at once.
const maxChannelsPerChange = 25

// isUsableTimeZone is whether the name is one a time zone database knows.
// Factory is a name in the database that no place uses, so it is refused by name.
func isUsableTimeZone(name string) bool {
	if name == "" || strings.EqualFold(name, "factory") || strings.EqualFold(name, "local") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

type configSaved struct {
	Version          int32  `json:"version"`
	RemindersEnabled bool   `json:"reminders_enabled"`
	Timezone         string `json:"timezone"`
}

// ApplyConfigChange returns the new config version. A stale version fails as
// StaleVersion.
func (s *Store) ApplyConfigChange(ctx context.Context, in ConfigChangeInput) (int32, error) {
	if in.Timezone != nil && (!isStoredText(*in.Timezone, maxTimezoneLength) || !isUsableTimeZone(*in.Timezone)) {
		return 0, fail(InvalidInput, "")
	}
	added := uniqueSorted(in.AddChannelIDs)
	removed := uniqueSorted(in.RemoveChannelIDs)
	if (in.RemindersEnabled == nil && in.Timezone == nil && len(in.AddChannelIDs) == 0 && len(in.RemoveChannelIDs) == 0) ||
		len(in.AddChannelIDs) > maxChannelsPerChange || len(in.RemoveChannelIDs) > maxChannelsPerChange ||
		slices.ContainsFunc(added, func(id string) bool { return slices.Contains(removed, id) }) {
		return 0, fail(Constraint, "22023")
	}

	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (int32, error) {
		current, err := q.LockGuildConfig(ctx, in.GuildID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && current.Version != in.ExpectedVersion) {
			return 0, raise("CF409")
		}
		if err != nil {
			return 0, err
		}

		oldChannels, err := q.ListActiveChannelIDs(ctx, in.GuildID)
		if err != nil {
			return 0, err
		}
		oldChannels = orEmpty(oldChannels)
		addedIDs := slices.DeleteFunc(slices.Clone(added), func(id string) bool { return slices.Contains(oldChannels, id) })

		if len(added) > 0 {
			// New channels are inserted; one already there is made active again, with history.
			if err := q.InsertManagedChannels(ctx, InsertManagedChannelsParams{GuildID: in.GuildID, ChannelIds: added}); err != nil {
				return 0, err
			}
			if _, err := updateRecorded[struct{}](ctx, tx, tableManagedChannels, []assign{set("status", "active")},
				"guild_id = $1 AND channel_id = ANY($2::text[]) AND status <> 'active'", in.GuildID, added); err != nil {
				return 0, err
			}
		}
		if len(removed) > 0 {
			moved, err := updateRecorded[struct{}](ctx, tx, tableManagedChannels, []assign{set("status", "removed")},
				"guild_id = $1 AND channel_id = ANY($2::text[]) AND status <> 'removed'", in.GuildID, removed)
			if err != nil {
				return 0, err
			}
			if len(moved) != len(removed) {
				return 0, raise("22023") // a channel to remove is not managed
			}
		}
		newChannels, err := q.ListActiveChannelIDs(ctx, in.GuildID)
		if err != nil {
			return 0, err
		}
		newChannels = orEmpty(newChannels)

		sets := []assign{setExpr("version", "version + 1")}
		if in.RemindersEnabled != nil {
			sets = append(sets, set("reminders_enabled", *in.RemindersEnabled))
		}
		if in.Timezone != nil {
			sets = append(sets, set("timezone", *in.Timezone))
		}
		saved, err := updateRecorded[configSaved](ctx, tx, tableGuildConfig, sets, "guild_id = $1", in.GuildID)
		if err != nil {
			return 0, err
		}
		if len(saved) == 0 {
			return 0, raise("CF409")
		}
		updated := saved[0]

		oldValues, err := json.Marshal(map[string]any{
			"reminders_enabled": current.RemindersEnabled, "timezone": current.Timezone, "active_channel_ids": oldChannels,
		})
		if err != nil {
			return 0, err
		}
		newValues, err := json.Marshal(map[string]any{
			"reminders_enabled": updated.RemindersEnabled, "timezone": updated.Timezone,
			"active_channel_ids": newChannels, "added_channel_ids": addedIDs, "removed_channel_ids": removed,
		})
		if err != nil {
			return 0, err
		}
		return updated.Version, q.InsertConfigAudit(ctx, InsertConfigAuditParams{
			GuildID: in.GuildID, ActorID: in.ActorID, Action: "settings",
			OldValues: oldValues, NewValues: newValues, VersionAfter: updated.Version,
		})
	})
}

// orEmpty is the list itself, or an empty one for nil, so it marshals as [] and not null.
func orEmpty(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

// uniqueSorted is a sorted copy without repeats, never nil.
func uniqueSorted(ids []string) []string {
	out := append([]string{}, ids...)
	slices.Sort(out)
	return slices.Compact(out)
}

// ListRecentConfigChanges is the latest changes for the config panel, newest first.
func (s *Store) ListRecentConfigChanges(ctx context.Context, guildID string) (Capped[ConfigAudit], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ConfigAudit, error) {
		return q.ListRecentConfigChanges(ctx, ListRecentConfigChangesParams{GuildID: guildID, Limit: recentChanges + 1})
	})
	return capped(rows, recentChanges), err
}
