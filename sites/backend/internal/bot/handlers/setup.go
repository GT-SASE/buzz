package handlers

import (
	"context"
	"errors"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /setup chooses the five roles: E-board, Events Directors (stored as the officer
// role), Events Committee, Treasury Committee and Marketing Committee. The club has no
// separate admin role, so E-board is saved as the admin role too. Discord's
// Administrator permission still counts as admin.
//
// Discord hides the command from non-administrators by default, but a server admin
// can change that, so the router's gate checks the Administrator bit from the signed
// payload at each step: the command and the Confirm click alike. Guild and actor only
// ever come from that payload.
//
// Five role IDs do not fit a custom_id, so /setup saves them as a draft for this member
// and Confirm carries only the config version and the draft's fingerprint. Confirm
// reads the draft back for the member who clicked and that fingerprint, so it applies
// exactly the roles that member was shown, or nothing. The roles are checked again
// against Discord before they are saved.
//
// Two admins can race. The version shown is carried in Confirm's custom_id and
// compared with the database's: whoever was shown an old one gets a refresh message,
// and the write's version check settles the case where both clicks arrive at once.
//
// ports: sites/discord-bot/src/handlers/setup.ts.

const (
	maxGrantersShown = 8
	// Five chosen names and up to eight granters must fit one message.
	chosenNameLength  = 100
	granterNameLength = 50
)

var (
	staleText   = lit("Someone else changed the roles after this was shown, so nothing was changed. Run /setup again to see the current state.")
	noDraftText = lit("This Confirm no longer matches your latest /setup: it is over an hour old, someone ran /setup again since, or it was shown to another member. Nothing was changed. Run /setup again.")
)

// bindableRole is a role as /setup checks it, from the command or from Discord.
type bindableRole struct {
	id      string
	name    string
	managed bool
}

func notFoundText(label safetext.SafeText) safetext.SafeText {
	return join(lit("The "), label, lit(" role could not be found, so nothing was changed. Run /setup again."))
}

// bindingProblem is why a role cannot be bound, or false if it can.
func bindingProblem(guildID string, label safetext.SafeText, role bindableRole) (safetext.SafeText, bool) {
	if role.id == guildID {
		return join(lit("The "), label, lit(" role can't be \\@everyone, because that would cover every member.")), true
	}
	if role.managed {
		return join(lit("The "), label, lit(" role can't be "), escapedName(role.name, chosenNameLength),
			lit(", because an integration controls who holds it.")), true
	}
	return safetext.SafeText{}, false
}

type chosenRole struct {
	club *ClubRole
	role bindableRole
}

// checkBindings runs the same checks on every role, in the order they are asked for.
// It returns the chosen roles, or the problem to tell the member.
func checkBindings(guildID string, find func(*ClubRole) (bindableRole, bool)) ([]chosenRole, safetext.SafeText, bool) {
	chosen := make([]chosenRole, 0, len(clubRoles))
	for _, club := range clubRoles {
		role, ok := find(club)
		if !ok {
			return nil, notFoundText(club.Label), false
		}
		chosen = append(chosen, chosenRole{club, role})
	}
	for _, c := range chosen {
		if problem, bad := bindingProblem(guildID, c.club.Label, c.role); bad {
			return nil, problem, false
		}
	}
	return chosen, safetext.SafeText{}, true
}

func setupRolesOf(chosen []chosenRole) bot.SetupRoles {
	id := func(club *ClubRole) string {
		for _, c := range chosen {
			if c.club == club {
				return c.role.id
			}
		}
		return ""
	}
	return bot.SetupRoles{
		OfficerRoleID: id(eventsDirectorsRole),
		// E-board is the admin role.
		AdminRoleID:           id(eboardRole),
		EboardRoleID:          id(eboardRole),
		EventsCommitteeRoleID: id(eventsCommitteeRole),
		TreasuryRoleID:        id(treasuryRole),
		MarketingRoleID:       id(marketingRole),
	}
}

func chosenLines(chosen []chosenRole) safetext.SafeText {
	items := make([]safetext.SafeText, len(chosen))
	for i, c := range chosen {
		items[i] = join(chosenLabel(c.club), lit(": "), escapedName(c.role.name, chosenNameLength))
	}
	return linesOr(items, lit(""))
}

// rolesThatMayGrant is every role holding Manage Roles or Administrator, including the
// chosen role itself. Position is left out: whether one of them really can grant the
// role depends on who holds what, which the bot cannot see, so this only says who may
// be able to.
func rolesThatMayGrant(roles []discord.GuildRole) []discord.GuildRole {
	var granters []discord.GuildRole
	for _, role := range roles {
		if lib.HasPermission(role.Permissions, lib.Perm(discord.BitAdministrator)) ||
			lib.HasPermission(role.Permissions, lib.Perm(discord.BitManageRoles)) {
			granters = append(granters, role)
		}
	}
	slices.SortStableFunc(granters, func(a, b discord.GuildRole) int { return b.Position - a.Position })
	return granters
}

func grantersLine(roles []discord.GuildRole, known bool) safetext.SafeText {
	if !known {
		return lit("Roles that may be able to grant these: could not check, so review this in Server Settings. The server owner may also be able to.")
	}
	granters := rolesThatMayGrant(roles)
	names := make([]safetext.SafeText, 0, maxGrantersShown)
	for _, role := range granters[:min(len(granters), maxGrantersShown)] {
		names = append(names, escapedName(role.Name, granterNameLength))
	}
	shown, anyShown := commaList(names)
	if !anyShown {
		return lit("Roles that may be able to grant these: none found. The server owner may also be able to.")
	}
	if len(granters) > maxGrantersShown {
		return join(lit("Roles that may be able to grant these: "), shown, lit(" and more. The server owner may also be able to."))
	}
	return join(lit("Roles that may be able to grant these: "), shown, lit(". The server owner may also be able to."))
}

// guildRoles is the guild's roles as Discord reports them now, and false if it would not say.
func guildRoles(ctx context.Context, fc *FinishContext) ([]discord.GuildRole, bool) {
	roles, err := fc.Discord.GetGuildRoles(ctx, fc.Actor.GuildID)
	return roles, err == nil
}

// optionRole is the role a /setup option chose, as Discord resolved it.
func optionRole(fc *FinishContext, name string) (bindableRole, bool) {
	raw := fc.Payload.Raw()
	id, ok := discord.CommandOptionValue(raw, name, discord.OptionRole).(string)
	if !ok {
		return bindableRole{}, false
	}
	resolved, ok := discord.ResolvedRoleOf(raw, id)
	return bindableRole{resolved.ID, resolved.Name, resolved.Managed}, ok
}

func configVersion(config *bot.GuildConfig) int32 {
	if config == nil {
		return 0
	}
	return config.Version
}

// setupHandler builds /setup and its Confirm button, which names itself in the
// custom_id /setup shows.
func setupHandler() Handler {
	confirm := ComponentRoute(CustomIDInput{
		Prefix:       "setup.confirm",
		Fields:       []FieldKind{FieldVersion, FieldFingerprint},
		Gate:         NoRow(lib.ActionSetup),
		ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return confirmSetup(ctx, fc, values.Version(0), values.String(1))
		},
	})

	options := make([]CommandOption, len(clubRoles))
	for i, club := range clubRoles {
		options[i] = CommandOption{Type: discord.OptionRole, Name: club.Option, Description: club.Description, Required: true}
	}
	return Handler{
		Commands: []CommandDefinition{{
			Name:        "setup",
			Description: "Choose the club's roles for this bot",
			// Hidden unless a server admin changes it. Never relied on: see the gate.
			DefaultMemberPermissions: "0",
			Options:                  options,
		}},
		Routes: []*Route{
			CommandRoute(CommandInput{
				Path: "setup",
				Gate: NoRow(lib.ActionSetup),
				Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
					return showSetup(ctx, fc, confirm)
				},
			}),
			confirm,
		},
	}
}

func showSetup(ctx context.Context, fc *FinishContext, confirm *Route) (discord.MessageInput, error) {
	chosen, problem, ok := checkBindings(fc.Actor.GuildID, func(club *ClubRole) (bindableRole, bool) {
		return optionRole(fc, club.Option)
	})
	if !ok {
		return discord.MessageInput{Content: problem}, nil
	}

	// A pending choice for Confirm to read back. The settings are not changed yet.
	fingerprint, err := fc.DB.SaveSetupDraft(ctx, fc.Actor.GuildID, fc.Actor.UserID, setupRolesOf(chosen))
	if err != nil {
		return discord.MessageInput{}, err
	}
	roles, known := guildRoles(ctx, fc)
	id, err := confirm.ID(configVersion(fc.Config), fingerprint)
	if err != nil {
		return discord.MessageInput{}, err
	}
	button, err := discord.NewButton(discord.ButtonInput{CustomID: id, Label: safetext.PlainLit("Confirm"), Style: discord.ButtonSuccess})
	if err != nil {
		return discord.MessageInput{}, err
	}
	row, err := discord.ActionRow(button)
	if err != nil {
		return discord.MessageInput{}, err
	}
	return discord.MessageInput{
		Content: join(lit("**Check these roles, then click Confirm.**\n"), chosenLines(chosen), lit("\n"), grantersLine(roles, known)),
		// Nobody is pinged.
		Components: []discord.Row{row},
	}, nil
}

func confirmSetup(ctx context.Context, fc *FinishContext, version int32, fingerprint string) (discord.MessageInput, error) {
	guildID, userID := fc.Actor.GuildID, fc.Actor.UserID
	if configVersion(fc.Config) != version {
		return discord.MessageInput{Content: staleText}, nil
	}

	// Only the draft this member saved, with the fingerprint this button carries.
	draft, err := fc.DB.GetSetupDraft(ctx, guildID, userID, fingerprint, fc.Now())
	if err != nil {
		return discord.MessageInput{}, err
	}
	if draft == nil {
		return discord.MessageInput{Content: noDraftText}, nil
	}
	ids := draft.Roles()

	roles, known := guildRoles(ctx, fc)
	if !known {
		return discord.MessageInput{Content: lit("Could not check those roles with Discord, so nothing was changed. Click Confirm again in a moment.")}, nil
	}
	chosen, problem, ok := checkBindings(guildID, func(club *ClubRole) (bindableRole, bool) {
		i := slices.IndexFunc(roles, func(role discord.GuildRole) bool { return role.ID == club.drafted(ids) })
		if i < 0 {
			return bindableRole{}, false
		}
		return bindableRole{roles[i].ID, roles[i].Name, roles[i].Managed}, true
	})
	if !ok {
		return discord.MessageInput{Content: problem}, nil
	}

	// Literal arguments, from the signed payload, the draft and the checks above.
	saved := setupRolesOf(chosen)
	_, err = fc.DB.ApplyRoleBindings(ctx, bot.RoleBindings{
		GuildID: guildID, ActorID: userID, ExpectedVersion: version,
		OfficerRoleID: saved.OfficerRoleID, AdminRoleID: saved.AdminRoleID,
		EboardRoleID: &saved.EboardRoleID, EventsCommitteeRoleID: &saved.EventsCommitteeRoleID,
		TreasuryRoleID: &saved.TreasuryRoleID, MarketingRoleID: &saved.MarketingRoleID,
	})
	if dbErr := (*bot.Error)(nil); errors.As(err, &dbErr) && dbErr.Category == bot.StaleVersion {
		return discord.MessageInput{Content: staleText}, nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	return discord.MessageInput{Content: join(lit("Saved.\n"), chosenLines(chosen))}, nil
}
