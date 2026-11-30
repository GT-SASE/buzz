package discord

import (
	"math/big"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// GuildRole is a role as Discord reports it.
type GuildRole struct {
	ID string
	// Name is set by any member with Manage Roles, so render it only once escaped.
	Name        string
	Permissions *big.Int
	Position    int
	// Managed means an integration owns the role: Discord assigns it and nobody
	// can grant it.
	Managed bool
}

// PermissionOverwrite is one channel overwrite.
type PermissionOverwrite struct {
	ID string
	// Type is OverwriteForRole or OverwriteForMember.
	Type  int
	Allow *big.Int
	Deny  *big.Int
}

// GuildChannel is a channel as Discord reports it.
type GuildChannel struct {
	ID string
	// Name is set by anyone who can manage the channel, so escape it to render it.
	Name       string
	Type       int
	Overwrites []PermissionOverwrite
}

// ChannelAccessInput is what a channel permission needs. MemberID may be empty.
type ChannelAccessInput struct {
	GuildID       string
	Roles         []GuildRole
	Channel       GuildChannel
	MemberRoleIDs []string
	MemberID      string
}

// hasPermissions says whether every permission of the roles and overwrites is set.
func hasPermissions(input ChannelAccessInput) bool {
	for _, role := range input.Roles {
		if role.Permissions == nil {
			return false
		}
	}
	for _, overwrite := range input.Channel.Overwrites {
		if overwrite.Allow == nil || overwrite.Deny == nil {
			return false
		}
	}
	return true
}

func allPermissions() *big.Int {
	return new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
}

// ChannelPermissions works out what someone can do in a channel from the
// guild's roles and the channel's overwrites, in the order Discord documents:
// the @everyone role and the member's roles, then Administrator, then the
// @everyone overwrite, the role overwrites and the member overwrite. It returns
// nil if the @everyone role is missing or any permission it reads is nil, which
// means the data is not usable.
func ChannelPermissions(input ChannelAccessInput) *big.Int {
	if !hasPermissions(input) {
		return nil
	}
	var everyone *GuildRole
	for i := range input.Roles {
		if input.Roles[i].ID == input.GuildID {
			everyone = &input.Roles[i]
			break
		}
	}
	if everyone == nil {
		return nil
	}
	held := make(map[string]struct{}, len(input.MemberRoleIDs))
	for _, id := range input.MemberRoleIDs {
		held[id] = struct{}{}
	}
	permissions := new(big.Int).Set(everyone.Permissions)
	for _, role := range input.Roles {
		if _, ok := held[role.ID]; ok {
			permissions.Or(permissions, role.Permissions)
		}
	}
	if lib.HasPermission(permissions, lib.PermAdministrator()) {
		return allPermissions()
	}

	apply := func(allow, deny *big.Int) {
		permissions.AndNot(permissions, deny)
		permissions.Or(permissions, allow)
	}
	for _, overwrite := range input.Channel.Overwrites {
		if overwrite.ID == input.GuildID {
			apply(overwrite.Allow, overwrite.Deny)
		}
	}
	roleAllow := new(big.Int)
	roleDeny := new(big.Int)
	for _, overwrite := range input.Channel.Overwrites {
		if _, ok := held[overwrite.ID]; ok && overwrite.Type == OverwriteForRole {
			roleAllow.Or(roleAllow, overwrite.Allow)
			roleDeny.Or(roleDeny, overwrite.Deny)
		}
	}
	apply(roleAllow, roleDeny)
	for _, overwrite := range input.Channel.Overwrites {
		if overwrite.Type == OverwriteForMember && overwrite.ID == input.MemberID {
			apply(overwrite.Allow, overwrite.Deny)
		}
	}
	return permissions
}

// EveryoneCanView returns whether the @everyone role can view the channel, and
// false for its second value when the data does not allow an answer.
func EveryoneCanView(guildID string, roles []GuildRole, channel GuildChannel) (canView, known bool) {
	permissions := ChannelPermissions(ChannelAccessInput{GuildID: guildID, Roles: roles, Channel: channel})
	if permissions == nil {
		return false, false
	}
	return lib.HasPermission(permissions, lib.Perm(BitViewChannel)), true
}
