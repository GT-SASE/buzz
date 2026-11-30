package handlers

import (
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ClubRole is one of the five roles /setup chooses, with the names the club uses for
// them. The officer role is stored as officer_role_id and is called Events Directors
// everywhere it is shown. The club has no separate admin role: E-board is the admin,
// so /setup saves the E-board role as admin_role_id too.
//
// ports: sites/discord-bot/src/handlers/club-roles.ts.
type ClubRole struct {
	// Option is the /setup option that chooses it.
	Option      string
	Description string
	Label       safetext.SafeText
	// Column is where guild_config and the audit rows keep it.
	Column string
	// bound is the role's ID in a config row, nil if it has not been chosen.
	bound func(*bot.GuildConfig) *string
	// drafted is the role's ID among the roles of a draft.
	drafted func(bot.SetupRoles) string
}

var (
	eboardRole = &ClubRole{
		Option:      "eboard_role",
		Description: "E-board: the bot's admins, can create events, assign steps and approve budgets",
		Label:       lit("E-board"),
		Column:      "eboard_role_id",
		bound:       func(c *bot.GuildConfig) *string { return c.EboardRoleID },
		drafted:     func(r bot.SetupRoles) string { return r.EboardRoleID },
	}
	eventsDirectorsRole = &ClubRole{
		Option:      "events_directors_role",
		Description: "Events Directors: can create events, assign steps and approve budgets",
		Label:       lit("Events Directors"),
		Column:      "officer_role_id",
		bound:       func(c *bot.GuildConfig) *string { return &c.OfficerRoleID },
		drafted:     func(r bot.SetupRoles) string { return r.OfficerRoleID },
	}
	eventsCommitteeRole = &ClubRole{
		Option:      "events_committee_role",
		Description: "Events Committee members, who work on the event steps",
		Label:       lit("Events Committee"),
		Column:      "events_committee_role_id",
		bound:       func(c *bot.GuildConfig) *string { return c.EventsCommitteeRoleID },
		drafted:     func(r bot.SetupRoles) string { return r.EventsCommitteeRoleID },
	}
	treasuryRole = &ClubRole{
		Option:      "treasury_role",
		Description: "Treasury Committee: pinged for budget sheets, can approve them",
		Label:       lit("Treasury Committee"),
		Column:      "treasury_role_id",
		bound:       func(c *bot.GuildConfig) *string { return c.TreasuryRoleID },
		drafted:     func(r bot.SetupRoles) string { return r.TreasuryRoleID },
	}
	marketingRole = &ClubRole{
		Option:      "marketing_role",
		Description: "Marketing Committee: pinged when an Engage post is up",
		Label:       lit("Marketing Committee"),
		Column:      "marketing_role_id",
		bound:       func(c *bot.GuildConfig) *string { return c.MarketingRoleID },
		drafted:     func(r bot.SetupRoles) string { return r.MarketingRoleID },
	}

	// clubRoles is the order /setup asks for them and /config shows them.
	clubRoles = []*ClubRole{eboardRole, eventsDirectorsRole, eventsCommitteeRole, treasuryRole, marketingRole}

	// adminLabel is the admin role, which /setup sets to E-board but an older row can
	// hold apart.
	adminLabel = lit("Admin")
	// eboardAdminLabel is E-board's label where it is shown as the admin role too.
	eboardAdminLabel = join(eboardRole.Label, lit(" (also admin)"))
)

// chosenLabel is the label to show a chosen role under, naming E-board as the admin too.
func chosenLabel(role *ClubRole) safetext.SafeText {
	if role == eboardRole {
		return eboardAdminLabel
	}
	return role.Label
}

// chooseRoleText is what to say where a role is needed but has not been chosen.
func chooseRoleText(role *ClubRole) safetext.SafeText {
	return join(lit("Run /setup to choose the "), role.Label, lit(" role."))
}

// roleOf is the bound role's ID, or "" if it has not been chosen.
func roleOf(config *bot.GuildConfig, role *ClubRole) string {
	if id := role.bound(config); id != nil {
		return *id
	}
	return ""
}

// isChosen says whether a role holds an ID that can be shown as a mention.
func isChosen(id string) bool { return lib.IsSnowflake(id) }
