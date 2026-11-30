package lib

import (
	"fmt"
	"slices"
)

// Who may do what. Every command, button, select and modal calls Authorize, and
// every autocomplete request calls AutocompleteScope, with an Actor parsed from
// that interaction, including a submit from a panel opened earlier. Nothing in a
// custom_id or an autocomplete value grants anything: they only name a row,
// which the caller then loads by that ID and the signed guild.

// Tier is the kind of person an action needs.
//
// Officer and admin stack: an admin also holds officer rights, because a Discord
// Administrator can grant themselves any role anyway, and refusing them would
// add no security. The officer tier is the Events Directors role
// (officer_role_id), the E-board role, or admin. Budget is the officer tier or
// the Treasury role, for approving an event's budget. Marketing is the officer
// tier or the Marketing role, for marking an event's Engage picture added.
// Bindings stands apart. It needs the Administrator bit, so holding
// admin_role_id does not reach it. Public is for an action that reveals nothing
// and changes nothing, and is the only tier that works before setup besides
// bindings.
type Tier string

const (
	TierPublic    Tier = "public"
	TierSelf      Tier = "self"
	TierOfficer   Tier = "officer"
	TierBudget    Tier = "budget"
	TierMarketing Tier = "marketing"
	TierAdmin     Tier = "admin"
	TierBindings  Tier = "bindings"
)

// Scope is what row an action needs. "event" is the row named, or the parent of
// a new task. event.link is "none": it can create a row from an existing
// thread, so there may be no row to check, and its handler must confirm the
// thread's guild and parent, and read any row named in its event option within
// the signed guild. event.step_done is "none" too: who may mark Budget Sheet,
// Engage post or Slides done depends on the step's assignees, so its handler
// loads the event and its steps within the signed guild and calls
// CanCompleteStep on them.
type Scope string

const (
	ScopeNone  Scope = "none"
	ScopeEvent Scope = "event"
	ScopeTask  Scope = "task"
)

// Action is a command, subcommand or panel. An Action that is not in the policy
// is refused, so converting any string to one is safe.
type Action string

const (
	ActionPing               Action = "ping"
	ActionSetup              Action = "setup"
	ActionConfigView         Action = "config.view"
	ActionConfigChange       Action = "config.change"
	ActionEventCreate        Action = "event.create"
	ActionEventLink          Action = "event.link"
	ActionEventStatus        Action = "event.status"
	ActionEventList          Action = "event.list"
	ActionEventClose         Action = "event.close"
	ActionEventDelete        Action = "event.delete"
	ActionEventAssign        Action = "event.assign"
	ActionEventUnassign      Action = "event.unassign"
	ActionEventPickup        Action = "event.pickup"
	ActionEventUndo          Action = "event.undo"
	ActionEventApproveBudget Action = "event.approve_budget"
	ActionEventPictureDone   Action = "event.picture_done"
	ActionEventSlidesOff     Action = "event.slides_off"
	ActionEventStepDone      Action = "event.step_done"
	ActionTaskAssign         Action = "task.assign"
	ActionTaskEdit           Action = "task.edit"
	ActionTaskDelete         Action = "task.delete"
	ActionTaskDone           Action = "task.done"
	ActionTaskReopen         Action = "task.reopen"
	ActionMyTasks            Action = "mytasks"
)

type commandRow struct {
	action Action
	tier   Tier
	scope  Scope
}

// commandTiers names the tier and scope of every action, so none can default to
// no row check.
var commandTiers = []commandRow{
	{ActionPing, TierPublic, ScopeNone},
	{ActionSetup, TierBindings, ScopeNone},
	{ActionConfigView, TierAdmin, ScopeNone},
	{ActionConfigChange, TierAdmin, ScopeNone},
	{ActionEventCreate, TierOfficer, ScopeNone},
	{ActionEventLink, TierOfficer, ScopeNone},
	{ActionEventStatus, TierOfficer, ScopeEvent},
	{ActionEventList, TierOfficer, ScopeNone},
	{ActionEventClose, TierOfficer, ScopeEvent},
	{ActionEventDelete, TierOfficer, ScopeEvent},
	{ActionEventAssign, TierOfficer, ScopeEvent},
	{ActionEventUnassign, TierOfficer, ScopeEvent},
	{ActionEventPickup, TierOfficer, ScopeEvent},
	{ActionEventUndo, TierOfficer, ScopeEvent},
	{ActionEventApproveBudget, TierBudget, ScopeEvent},
	{ActionEventPictureDone, TierMarketing, ScopeEvent},
	{ActionEventSlidesOff, TierOfficer, ScopeEvent},
	{ActionEventStepDone, TierSelf, ScopeNone},
	{ActionTaskAssign, TierOfficer, ScopeEvent},
	{ActionTaskEdit, TierOfficer, ScopeTask},
	{ActionTaskDelete, TierOfficer, ScopeTask},
	{ActionTaskDone, TierSelf, ScopeTask},
	{ActionTaskReopen, TierOfficer, ScopeTask},
	{ActionMyTasks, TierSelf, ScopeNone},
}

// assertPublicRowsUnscoped: a public action skips the config read, so it can
// have no row to check.
func assertPublicRowsUnscoped(rows []commandRow) error {
	for _, row := range rows {
		if row.tier == TierPublic && row.scope != ScopeNone {
			return fmt.Errorf("public action %s must have scope none", row.action)
		}
	}
	return nil
}

func init() {
	if err := assertPublicRowsUnscoped(commandTiers); err != nil {
		panic(err)
	}
}

// commands is the only source of tiers and scopes. An action that is not here is
// refused.
var commands = func() map[Action]commandRow {
	byAction := make(map[Action]commandRow, len(commandTiers))
	for _, row := range commandTiers {
		byAction[row.action] = row
	}
	return byAction
}()

// CommandPolicy maps each action to its tier. It returns a new map each time, so
// a caller cannot change the policy.
func CommandPolicy() map[Action]Tier {
	policy := make(map[Action]Tier, len(commands))
	for action, row := range commands {
		policy[action] = row.tier
	}
	return policy
}

// ScopeOf is the row an action needs, so a router can refuse a gate that does not
// match it, as the TypeScript types do. It returns false for an Action not in the
// policy.
func ScopeOf(action Action) (Scope, bool) {
	row, ok := commands[action]
	return row.scope, ok
}

// IsAction says whether a name from a payload is an Action in the policy.
func IsAction(name string) bool {
	_, ok := commands[Action(name)]
	return ok
}

// autocompleteCommands is listed by hand: the commands with an event or task
// picker option.
var autocompleteCommands = []Action{
	ActionTaskAssign,
	ActionEventLink,
	ActionEventStatus,
	ActionEventClose,
	ActionEventDelete,
	ActionEventAssign,
	ActionEventUnassign,
	ActionEventPickup,
	ActionEventUndo,
	ActionTaskEdit,
	ActionTaskDelete,
	ActionTaskDone,
	ActionTaskReopen,
}

// IsAutocompleteCommand says whether a name from a payload is a command with an
// autocomplete option.
func IsAutocompleteCommand(name string) bool {
	return slices.Contains(autocompleteCommands, Action(name))
}

// AutocompleteFilter says which rows an autocomplete query may list, on top of
// leaving out deleted ones. A nil AssigneeID lists the whole guild.
type AutocompleteFilter struct {
	GuildID    string
	AssigneeID *string
}

// AuthorizationConfig holds the columns of a guild_config row that decide
// access. The E-board, Treasury and Marketing roles are nil until /setup has
// chosen them, and a nil role is held by nobody.
type AuthorizationConfig struct {
	GuildID string
	// OfficerRoleID is shown as Events Directors.
	OfficerRoleID   string
	AdminRoleID     string
	EBoardRoleID    *string
	TreasuryRoleID  *string
	MarketingRoleID *string
}

// EventResource holds the columns of an events row that decide access. Live is
// true only when the loader read deleted_at as NULL. The zero value is a row the
// loader did not vouch for and is refused, as the TypeScript refuses a query that
// left the column out.
type EventResource struct {
	GuildID string
	Live    bool
}

// TaskResource holds the columns of a tasks row that decide access.
type TaskResource struct {
	EventResource
	AssigneeID string
}

// Resource is the row an object-scoped action is about, as an *EventResource or
// a *TaskResource. A nil Resource, or a nil pointer in one, is an absent row.
type Resource interface {
	columns() (guildID string, live bool, assigneeID string, ok bool)
}

func (e *EventResource) columns() (string, bool, string, bool) {
	if e == nil {
		return "", false, "", false
	}
	return e.GuildID, e.Live, "", true
}

func (t *TaskResource) columns() (string, bool, string, bool) {
	if t == nil {
		return "", false, "", false
	}
	return t.GuildID, t.Live, t.AssigneeID, true
}

// RefusedMessage is the one text a refusal carries. Callers show it and nothing
// else, so a member cannot use replies to find out which rows exist.
const RefusedMessage = "You can't do that, or it doesn't exist."

// Decision is the outcome of Authorize. The zero value is the one refusal,
// shared by unknown action, wrong tier, before setup, absent row, another
// guild's row and deleted row.
type Decision struct {
	allowed bool
}

func decision(ok bool) Decision {
	return Decision{allowed: ok}
}

func (d Decision) Allowed() bool {
	return d.allowed
}

// Message is RefusedMessage for a refusal, and empty for an allowed decision.
func (d Decision) Message() string {
	if d.allowed {
		return ""
	}
	return RefusedMessage
}

// UsableRoleID is a bound role's ID, or false when it is unset or the guild's
// own ID, which is @everyone. The database refuses that binding, and a role
// bound that way never counts or is pinged, since it would cover everyone.
func UsableRoleID(guildID string, roleID *string) (string, bool) {
	if roleID == nil || *roleID == guildID {
		return "", false
	}
	return *roleID, true
}

func holdsBoundRole(actor Actor, roleID *string) bool {
	usable, ok := UsableRoleID(actor.GuildID, roleID)
	if !ok {
		return false
	}
	_, held := actor.RoleIDs[usable]
	return held
}

func isAdmin(actor Actor, config *AuthorizationConfig) bool {
	return actor.IsAdministrator || holdsBoundRole(actor, &config.AdminRoleID)
}

func inGuild(actor Actor, config *AuthorizationConfig) bool {
	return config != nil && config.GuildID == actor.GuildID
}

// IsOfficer is true for the Events Directors role (officer_role_id), the E-board
// role and anyone who is an admin, in the actor's guild.
func IsOfficer(actor Actor, config *AuthorizationConfig) bool {
	return inGuild(actor, config) &&
		(holdsBoundRole(actor, &config.OfficerRoleID) ||
			holdsBoundRole(actor, config.EBoardRoleID) ||
			isAdmin(actor, config))
}

// canApproveBudget is true for the officer tier and the Treasury role, in the
// actor's guild.
func canApproveBudget(actor Actor, config *AuthorizationConfig) bool {
	return inGuild(actor, config) &&
		(holdsBoundRole(actor, config.TreasuryRoleID) || IsOfficer(actor, config))
}

// canAddPicture is true for the officer tier and the Marketing role, in the
// actor's guild.
func canAddPicture(actor Actor, config *AuthorizationConfig) bool {
	return inGuild(actor, config) &&
		(holdsBoundRole(actor, config.MarketingRoleID) || IsOfficer(actor, config))
}

// CanCompleteStep says whether the actor may mark Budget Sheet, Engage post or
// Slides done: someone assigned to that step, or the officer tier. Pass the
// step's live assignees as loaded for this event in the actor's guild.
func CanCompleteStep(actor Actor, config *AuthorizationConfig, assigneeIDs []string) bool {
	return inGuild(actor, config) &&
		(slices.Contains(assigneeIDs, actor.UserID) || IsOfficer(actor, config))
}

// holdsTier needs a config that is not nil.
func holdsTier(tier Tier, actor Actor, config *AuthorizationConfig) bool {
	switch tier {
	case TierPublic, TierSelf:
		return true
	case TierOfficer:
		return IsOfficer(actor, config)
	case TierBudget:
		return canApproveBudget(actor, config)
	case TierMarketing:
		return canAddPicture(actor, config)
	case TierAdmin:
		return isAdmin(actor, config)
	case TierBindings:
		return actor.IsAdministrator
	}
	return false
}

// Authorize decides one request. An object-scoped action needs its row: pass
// what the lookup returned, an *EventResource or a *TaskResource, with nil or a
// nil pointer for none, so an absent row gets the same refusal as a forbidden
// one. An action with no object ignores resource, and task.done needs a
// *TaskResource, since the assignee decides it. Go cannot check at compile time
// that the row matches the action, as the TypeScript does, so a handler must pass
// the row its action names.
//
// This is a check at one moment. A write that depends on it must repeat the
// conditions in its own predicate (ID, guild, assignee, not deleted) and check
// how many rows changed, because the row can change after this returns.
func Authorize(action Action, actor Actor, config *AuthorizationConfig, resource Resource) Decision {
	row, ok := commands[action]
	if !ok {
		return Decision{}
	}
	if row.tier == TierPublic {
		return Decision{allowed: true}
	}

	if config == nil {
		return decision(row.tier == TierBindings && actor.IsAdministrator)
	}
	if config.GuildID != actor.GuildID {
		return Decision{}
	}
	if row.scope == ScopeNone {
		return decision(holdsTier(row.tier, actor, config))
	}
	if resource == nil {
		return Decision{}
	}
	guildID, live, assigneeID, ok := resource.columns()
	if !ok || guildID != actor.GuildID || !live {
		return Decision{}
	}
	if row.tier == TierSelf {
		return decision((assigneeID != "" && assigneeID == actor.UserID) || IsOfficer(actor, config))
	}
	return decision(holdsTier(row.tier, actor, config))
}

// HoldsTierFor is the tier alone, for a route with no time to read its row
// before answering Discord. It settles nothing about any row, so the route's
// later work must still call Authorize on the row it loads.
func HoldsTierFor(action Action, actor Actor, config *AuthorizationConfig) bool {
	row, ok := commands[action]
	return ok && inGuild(actor, config) && holdsTier(row.tier, actor, config)
}

// AutocompleteScope decides one autocomplete request, which has no row to
// check, and says what its query may list. It returns false when refused, and
// the caller answers with no choices. A self-tier command lists only the actor's
// own rows unless they are an officer. The query must also apply the filter and
// leave out deleted rows.
func AutocompleteScope(command Action, actor Actor, config *AuthorizationConfig) (AutocompleteFilter, bool) {
	row, ok := commands[command]
	if !ok || !IsAutocompleteCommand(string(command)) ||
		!inGuild(actor, config) || !holdsTier(row.tier, actor, config) {
		return AutocompleteFilter{}, false
	}
	if row.tier == TierSelf && !IsOfficer(actor, config) {
		userID := actor.UserID
		return AutocompleteFilter{GuildID: actor.GuildID, AssigneeID: &userID}, true
	}
	return AutocompleteFilter{GuildID: actor.GuildID}, true
}
