package discord

import (
	"fmt"
	"io"
	"math/big"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Parsing for interaction payloads. Payloads are only inspected after their
// signature has passed, but the parsers still check each field they vouch for,
// so a change on Discord's side ends in a refusal and not a crash.
//
// Each parser vouches for exactly the fields it checked. Anything else on the
// payload stays an untyped JSON value until a parser has looked at it.

// GuildAccessPolicy says which application and servers an interaction may come
// from.
type GuildAccessPolicy struct {
	ApplicationID   string
	AllowedGuildIDs map[string]struct{}
}

// GuildInteraction is an interaction for this application, from a member inside
// an allowed server, where the server itself installed the application. Only
// the fields below are checked. The whole payload is behind Raw, and it holds the
// interaction token, so it stays out of JSON, being private, and out of fmt,
// being behind a function that fmt prints as an address under every verb.
type GuildInteraction struct {
	ApplicationID string
	GuildID       string
	// MemberUserID is the member's user ID, checked to be a Discord ID.
	MemberUserID string
	member       map[string]any
	raw          func() map[string]any
}

// Member is the member object, of which only the user ID is checked.
func (g GuildInteraction) Member() map[string]any { return g.member }

// Raw is the whole payload, in which only the fields above are checked.
func (g GuildInteraction) Raw() map[string]any {
	if g.raw == nil {
		return nil
	}
	return g.raw()
}

// Format keeps the payload out of logs under every fmt verb.
func (GuildInteraction) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "discord.GuildInteraction")
}

// ResolvedRole is a role from `resolved`, with its name still untrusted text.
type ResolvedRole struct {
	ID          string
	Name        string
	Managed     bool
	Position    int
	Permissions *big.Int
}

// ResolvedChannel is a channel from `resolved`. Discord does not always include
// the guild or the app's permissions, which are then empty and nil.
type ResolvedChannel struct {
	ID             string
	Type           int
	GuildID        string
	AppPermissions *big.Int
}

// ResolvedPerson is a person from `resolved`. Discord lists a user who is not in
// the guild under `users` only, so finding them under `members` too is what
// shows they belong here. Nothing else is read from either entry: names and
// nicknames are never rendered.
type ResolvedPerson struct {
	ID       string
	IsMember bool
	IsBot    bool
}

func object(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func isNumber(v any, want int) bool {
	number, ok := v.(float64)
	return ok && number == float64(want)
}

// IsPingInteraction says whether Discord is checking the endpoint.
func IsPingInteraction(value any) bool {
	return isNumber(lib.Field(value, "type"), InteractionPing)
}

// ParseAllowedGuildInteraction returns the interaction if it is for this
// application, from a member inside an allowed server, and the server itself
// installed the application.
func ParseAllowedGuildInteraction(value any, policy GuildAccessPolicy) (GuildInteraction, bool) {
	raw, ok := object(value)
	if !ok {
		return GuildInteraction{}, false
	}
	applicationID, _ := raw["application_id"].(string)
	guildID, _ := raw["guild_id"].(string)
	owners, ownersOK := object(raw["authorizing_integration_owners"])
	member, memberOK := object(raw["member"])
	user, userOK := object(lib.Field(member, "user"))
	userID, _ := user["id"].(string)
	if !lib.IsSnowflake(applicationID) || !lib.IsSnowflake(guildID) ||
		!isNumber(raw["context"], ContextGuild) || !ownersOK || !memberOK ||
		!userOK || !lib.IsSnowflake(userID) {
		return GuildInteraction{}, false
	}
	_, guildAllowed := policy.AllowedGuildIDs[guildID]
	installedBy, _ := owners["0"].(string)
	if applicationID != policy.ApplicationID || !guildAllowed || installedBy != guildID {
		return GuildInteraction{}, false
	}
	return GuildInteraction{
		ApplicationID: applicationID,
		GuildID:       guildID,
		MemberUserID:  userID,
		member:        member,
		raw:           func() map[string]any { return raw },
	}, true
}

// Actor turns the member into the Actor that authorization works from. It takes
// a GuildInteraction so that the caller must have run the allowed-server parser
// first. It returns false if the roles or permissions are missing or malformed,
// and the caller must then refuse. There is no partial Actor, because guessing
// at either field would turn a surprise from Discord into access.
func (g GuildInteraction) Actor() (lib.Actor, bool) {
	roles, ok := g.member["roles"].([]any)
	permissions := lib.ParsePermissions(g.member["permissions"])
	if !ok || permissions == nil {
		return lib.Actor{}, false
	}
	roleIDs := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		id, _ := role.(string)
		if !lib.IsSnowflake(id) {
			return lib.Actor{}, false
		}
		roleIDs[id] = struct{}{}
	}
	return lib.Actor{
		UserID:          g.MemberUserID,
		GuildID:         g.GuildID,
		RoleIDs:         roleIDs,
		IsAdministrator: lib.HasPermission(permissions, lib.PermAdministrator()),
	}, true
}

// CommandInput is a chat input command or an autocomplete request, with its
// data object loose: the options and resolved entries are read by the helpers
// below.
type CommandInput struct {
	Name string
	Data map[string]any
}

func parseCommandInput(value any, interactionType int) (CommandInput, bool) {
	if !isNumber(lib.Field(value, "type"), interactionType) {
		return CommandInput{}, false
	}
	data, ok := object(lib.Field(value, "data"))
	name, nameOK := data["name"].(string)
	if !ok || !nameOK || !isNumber(data["type"], CommandTypeChatInput) {
		return CommandInput{}, false
	}
	return CommandInput{Name: name, Data: data}, true
}

// ParseChatInputCommand returns false for anything but a slash command.
func ParseChatInputCommand(value any) (CommandInput, bool) {
	return parseCommandInput(value, InteractionApplicationCommand)
}

// ParseAutocompleteRequest returns false for anything but an autocomplete
// request for a slash command.
func ParseAutocompleteRequest(value any) (CommandInput, bool) {
	return parseCommandInput(value, InteractionApplicationCommandAutocomplete)
}

func parseCustomID(value any, interactionType int) (string, bool) {
	if !isNumber(lib.Field(value, "type"), interactionType) {
		return "", false
	}
	customID, ok := lib.Field(lib.Field(value, "data"), "custom_id").(string)
	return customID, ok
}

// ParseComponentInteraction returns the custom_id of a button or select press.
func ParseComponentInteraction(value any) (customID string, ok bool) {
	return parseCustomID(value, InteractionMessageComponent)
}

// ParseModalInteraction returns the custom_id of a modal submit.
func ParseModalInteraction(value any) (customID string, ok bool) {
	return parseCustomID(value, InteractionModalSubmit)
}

func dataOf(payload any) any {
	return lib.Field(payload, "data")
}

// optionList is the options of a command or subcommand, or none if they are
// malformed.
func optionList(container any) []any {
	options, ok := lib.Field(container, "options").([]any)
	if !ok || len(options) > safetext.LimitCommandOptions {
		return nil
	}
	return options
}

func subcommandOf(data any) (map[string]any, bool) {
	options := optionList(data)
	if len(options) == 0 {
		return nil, false
	}
	first, ok := object(options[0])
	if !ok || !isNumber(first["type"], OptionSubcommand) {
		return nil, false
	}
	return first, true
}

// CommandPath is the name a command is routed by: `name`, or `name sub` for a
// subcommand. A subcommand group gets false, because the bot registers none.
func CommandPath(command CommandInput) (string, bool) {
	if options := optionList(command.Data); len(options) > 0 {
		if first, ok := object(options[0]); ok && isNumber(first["type"], OptionSubcommandGroup) {
			return "", false
		}
	}
	subcommand, ok := subcommandOf(command.Data)
	if !ok {
		return command.Name, true
	}
	name, isString := subcommand["name"].(string)
	if !isString {
		return "", false
	}
	return command.Name + " " + name, true
}

func leafOptions(data any) []any {
	if subcommand, ok := subcommandOf(data); ok {
		return optionList(subcommand)
	}
	return optionList(data)
}

// CommandOptionValue is one option's value, if it has this name and type and
// appears once. An option the caller does not ask for by name is never read, so
// extra ones change nothing. It is nil if there is no such option.
func CommandOptionValue(payload any, name string, optionType int) any {
	var matches []map[string]any
	for _, candidate := range leafOptions(dataOf(payload)) {
		option, ok := object(candidate)
		if !ok {
			continue
		}
		if optionName, isString := option["name"].(string); isString && optionName == name {
			matches = append(matches, option)
		}
	}
	if len(matches) != 1 || !isNumber(matches[0]["type"], optionType) {
		return nil
	}
	return matches[0]["value"]
}

// FocusedOption is the option being typed in an autocomplete request.
type FocusedOption struct {
	Name  string
	Value string
}

// FocusedOptionOf returns false unless exactly one option is focused and it has
// a name and a string value.
func FocusedOptionOf(payload any) (FocusedOption, bool) {
	var focused []map[string]any
	for _, candidate := range leafOptions(dataOf(payload)) {
		if option, ok := object(candidate); ok && option["focused"] == true {
			focused = append(focused, option)
		}
	}
	if len(focused) != 1 {
		return FocusedOption{}, false
	}
	name, nameOK := focused[0]["name"].(string)
	value, valueOK := focused[0]["value"].(string)
	if !nameOK || !valueOK {
		return FocusedOption{}, false
	}
	return FocusedOption{Name: name, Value: value}, true
}

// ownEntry is an entry of a map in `data.resolved`. The ID must have the shape
// of a Discord ID.
func ownEntry(entries any, id string) (any, bool) {
	if !lib.IsSnowflake(id) {
		return nil, false
	}
	m, ok := object(entries)
	if !ok {
		return nil, false
	}
	entry, present := m[id]
	return entry, present
}

func resolvedOf(payload any) map[string]any {
	resolved, _ := object(lib.Field(dataOf(payload), "resolved"))
	return resolved
}

// ResolvedRoleOf reads a role from `data.resolved.roles`, keeping its
// permissions exact.
func ResolvedRoleOf(payload any, id string) (ResolvedRole, bool) {
	entry, found := ownEntry(resolvedOf(payload)["roles"], id)
	role, isObject := object(entry)
	entryID, idOK := role["id"].(string)
	name, nameOK := role["name"].(string)
	managed, managedOK := role["managed"].(bool)
	position, positionOK := lib.AsInt(role["position"])
	permissions := lib.ParsePermissions(role["permissions"])
	if !found || !isObject || !idOK || entryID != id || !nameOK || !managedOK ||
		!positionOK || permissions == nil {
		return ResolvedRole{}, false
	}
	return ResolvedRole{ID: id, Name: name, Managed: managed, Position: position, Permissions: permissions}, true
}

// ResolvedChannelOf reads a channel from `data.resolved.channels`.
func ResolvedChannelOf(payload any, id string) (ResolvedChannel, bool) {
	entry, found := ownEntry(resolvedOf(payload)["channels"], id)
	channel, isObject := object(entry)
	entryID, idOK := channel["id"].(string)
	channelType, typeOK := lib.AsInt(channel["type"])
	if !found || !isObject || !idOK || entryID != id || !typeOK {
		return ResolvedChannel{}, false
	}
	guildID := ""
	if raw, present := channel["guild_id"]; present {
		text, _ := raw.(string)
		if !lib.IsSnowflake(text) {
			return ResolvedChannel{}, false
		}
		guildID = text
	}
	var appPermissions *big.Int
	if raw, present := channel["app_permissions"]; present {
		// Present but malformed is not the same as absent, so it refuses the entry.
		if appPermissions = lib.ParsePermissions(raw); appPermissions == nil {
			return ResolvedChannel{}, false
		}
	}
	return ResolvedChannel{ID: id, Type: channelType, GuildID: guildID, AppPermissions: appPermissions}, true
}

// isSetFlag counts anything but absent or false, so an odd value refuses rather
// than allows.
func isSetFlag(value any, present bool) bool {
	return present && value != false
}

// ResolvedPersonOf returns false if the payload does not describe this ID as a
// user at all.
func ResolvedPersonOf(payload any, id string) (ResolvedPerson, bool) {
	resolved := resolvedOf(payload)
	entry, found := ownEntry(resolved["users"], id)
	user, isObject := object(entry)
	userID, idOK := user["id"].(string)
	if !found || !isObject || !idOK || userID != id {
		return ResolvedPerson{}, false
	}
	bot, hasBot := user["bot"]
	system, hasSystem := user["system"]
	member, hasMember := ownEntry(resolved["members"], id)
	_, memberIsObject := object(member)
	return ResolvedPerson{
		ID:       id,
		IsMember: hasMember && memberIsObject,
		IsBot:    isSetFlag(bot, hasBot) || isSetFlag(system, hasSystem),
	}, true
}

// SelectedValues is what a select submitted, or false if it is not a short list
// of strings.
func SelectedValues(payload any) ([]string, bool) {
	raw, ok := lib.Field(dataOf(payload), "values").([]any)
	if !ok || len(raw) > safetext.LimitSelectOptions {
		return nil, false
	}
	values := make([]string, len(raw))
	for i, item := range raw {
		text, isString := item.(string)
		if !isString {
			return nil, false
		}
		values[i] = text
	}
	return values, true
}

// IsComponentType says whether the component that was pressed is of this type.
func IsComponentType(payload any, componentType int) bool {
	return isNumber(lib.Field(dataOf(payload), "component_type"), componentType)
}

// IsOnEphemeralMessage says whether the message a component sits on is seen by
// its viewer alone. The router's deferred updates edit that message, so they must
// not run on a public one.
func IsOnEphemeralMessage(payload any) bool {
	return lib.HasFlag(lib.Field(lib.Field(payload, "message"), "flags"), MessageFlagEphemeral)
}
