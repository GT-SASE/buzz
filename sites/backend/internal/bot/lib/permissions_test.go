// ports: sites/discord-bot/src/lib/permissions.test.ts
//
// The "column left out gives undefined" row of "object-scoped actions" is the zero Live
// of a resource, which refuses: "refuses a row whose loader did not say it is live".
//
// Not ported:
//   - "has an entry for every registered command and subcommand" reads the
//     command registry of src/handlers, which is not in this package. The check
//     belongs where the Go registry lives, and can use IsAction.
//   - The @ts-expect-error type checks of "requires the row by type". Their
//     runtime assertions are ported.

package lib

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var (
	guild         = strings.Repeat("1", 18)
	otherGuild    = strings.Repeat("2", 18)
	officerRole   = strings.Repeat("3", 18)
	adminRole     = strings.Repeat("4", 18)
	unrelatedRole = strings.Repeat("5", 18)
	user          = strings.Repeat("6", 18)
	otherUser     = strings.Repeat("7", 18)
	eboardRole    = strings.Repeat("8", 18)
	treasuryRole  = strings.Repeat("9", 18)
	marketingRole = strings.Repeat("12", 9)
)

func ptr(s string) *string { return &s }

var config = AuthorizationConfig{
	GuildID:         guild,
	OfficerRoleID:   officerRole,
	AdminRoleID:     adminRole,
	EBoardRoleID:    ptr(eboardRole),
	TreasuryRoleID:  ptr(treasuryRole),
	MarketingRoleID: ptr(marketingRole),
}

var (
	event       = EventResource{GuildID: guild, Live: true}
	ownTask     = TaskResource{EventResource: event, AssigneeID: user}
	othersTask  = TaskResource{EventResource: event, AssigneeID: otherUser}
	foreignConf = withGuild(config, otherGuild)
)

func withGuild(c AuthorizationConfig, guildID string) AuthorizationConfig {
	c.GuildID = guildID
	return c
}

type kind struct {
	name  string
	actor Actor
}

func actorWith(isAdministrator bool, roleIDs ...string) Actor {
	roles := make(map[string]struct{}, len(roleIDs))
	for _, id := range roleIDs {
		roles[id] = struct{}{}
	}
	return Actor{UserID: user, GuildID: guild, RoleIDs: roles, IsAdministrator: isAdministrator}
}

var (
	member        = kind{"member", actorWith(false, unrelatedRole)}
	officer       = kind{"officer", actorWith(false, officerRole)}
	admin         = kind{"admin", actorWith(false, adminRole)}
	administrator = kind{"administrator", actorWith(true)}
	eboard        = kind{"eboard", actorWith(false, eboardRole)}
	treasury      = kind{"treasury", actorWith(false, treasuryRole)}
	marketing     = kind{"marketing", actorWith(false, marketingRole)}
	everyKind     = []kind{member, officer, eboard, treasury, marketing, admin, administrator}
)

type expectedRow struct {
	action Action
	tier   Tier
	scope  Scope
}

// expectedActions is written out by hand, so a slip in the policy would have to
// be made twice.
var expectedActions = []expectedRow{
	{"setup", "bindings", "none"},
	{"config.view", "admin", "none"},
	{"config.change", "admin", "none"},
	{"event.create", "officer", "none"},
	{"event.link", "officer", "none"},
	{"event.status", "officer", "event"},
	{"event.list", "officer", "none"},
	{"event.close", "officer", "event"},
	{"event.delete", "officer", "event"},
	{"event.assign", "officer", "event"},
	{"event.unassign", "officer", "event"},
	{"event.pickup", "officer", "event"},
	{"event.undo", "officer", "event"},
	{"event.approve_budget", "budget", "event"},
	{"event.picture_done", "marketing", "event"},
	{"event.slides_off", "officer", "event"},
	{"event.step_done", "self", "none"},
	{"task.assign", "officer", "event"},
	{"task.edit", "officer", "task"},
	{"task.delete", "officer", "task"},
	{"task.done", "self", "task"},
	{"task.reopen", "officer", "task"},
	{"ping", "public", "none"},
	{"mytasks", "self", "none"},
}

func expectedPolicy() map[Action]Tier {
	policy := make(map[Action]Tier, len(expectedActions))
	for _, row := range expectedActions {
		policy[row.action] = row.tier
	}
	return policy
}

func actionsInScope(scopes ...Scope) []Action {
	var actions []Action
	for _, row := range expectedActions {
		if slices.Contains(scopes, row.scope) {
			actions = append(actions, row.action)
		}
	}
	return actions
}

var officerTaskScoped = []Action{"task.edit", "task.delete", "task.reopen"}

// rowFor is a row that passes every object check, for tests about the tier
// alone.
func rowFor(action Action) Resource {
	if action == "task.done" {
		return &ownTask
	}
	return &othersTask
}

func names(kinds []kind) []string {
	var out []string
	for _, k := range kinds {
		out = append(out, k.name)
	}
	return out
}

func TestCommandPolicy(t *testing.T) {
	t.Parallel()

	t.Run("maps each action to its tier, and nothing else", func(t *testing.T) {
		if got := CommandPolicy(); !reflect.DeepEqual(got, expectedPolicy()) {
			t.Errorf("got %v", got)
		}

		// Beyond the TypeScript case: the scope of each action as well.
		scopes := make(map[Action]Scope)
		for action, row := range commands {
			scopes[action] = row.scope
		}
		wantScopes := make(map[Action]Scope)
		for _, row := range expectedActions {
			wantScopes[row.action] = row.scope
		}
		if !reflect.DeepEqual(scopes, wantScopes) {
			t.Errorf("scopes = %v", scopes)
		}
	})

	t.Run("refuses an object-scoped action with no row, even for the highest tier", func(t *testing.T) {
		for _, action := range actionsInScope(ScopeEvent, ScopeTask) {
			if got := Authorize(action, administrator.actor, &config, nil); got != (Decision{}) {
				t.Errorf("%s: got %+v", action, got)
			}
		}
	})

	// Go only: the copy cannot change the policy.
	t.Run("hands out a copy", func(t *testing.T) {
		policy := CommandPolicy()
		delete(policy, "ping")
		policy["mytasks"] = TierAdmin
		if !reflect.DeepEqual(CommandPolicy(), expectedPolicy()) {
			t.Error("the policy changed")
		}
	})
}

func TestThePublicTier(t *testing.T) {
	t.Parallel()

	t.Run("refuses at load a public action with a scope", func(t *testing.T) {
		err := assertPublicRowsUnscoped([]commandRow{{"x", TierPublic, ScopeEvent}})
		if err == nil || !strings.Contains(err.Error(), "must have scope none") {
			t.Errorf("got %v", err)
		}
		err = assertPublicRowsUnscoped([]commandRow{
			{"x", TierPublic, ScopeNone},
			{"y", TierOfficer, ScopeEvent},
		})
		if err != nil {
			t.Errorf("got %v", err)
		}
	})

	// /ping reveals nothing, and has to work before setup so that a new deployment
	// can be checked.
	t.Run("allows only ping before setup, for a member", func(t *testing.T) {
		var allowed []Action
		for action := range CommandPolicy() {
			if Authorize(action, member.actor, nil, nil).Allowed() {
				allowed = append(allowed, action)
			}
		}
		if !reflect.DeepEqual(allowed, []Action{"ping"}) {
			t.Errorf("got %v", allowed)
		}
	})
}

func TestUnmappedActions(t *testing.T) {
	t.Parallel()

	for _, action := range []string{
		"constructor",
		"__proto__",
		"",
		"EVENT.CREATE",
		"event.close:autocomplete",
	} {
		t.Run(fmt.Sprintf("refuses %q for every kind of actor", action), func(t *testing.T) {
			if IsAction(action) {
				t.Error("IsAction")
			}
			for _, who := range everyKind {
				if got := Authorize(Action(action), who.actor, &config, &ownTask); got != (Decision{}) {
					t.Errorf("%s with config: got %+v", who.name, got)
				}
				if got := Authorize(Action(action), who.actor, nil, &ownTask); got != (Decision{}) {
					t.Errorf("%s without config: got %+v", who.name, got)
				}
			}
		})
	}
}

func TestTiers(t *testing.T) {
	t.Parallel()

	allowedBy := map[Tier][]kind{
		TierPublic:    everyKind,
		TierSelf:      everyKind,
		TierOfficer:   {officer, eboard, admin, administrator},
		TierBudget:    {officer, eboard, treasury, admin, administrator},
		TierMarketing: {officer, eboard, marketing, admin, administrator},
		TierAdmin:     {admin, administrator},
		TierBindings:  {administrator},
	}

	// One action per tier. task.done has its own tests, because being the assignee
	// matters there.
	for _, row := range []struct {
		action Action
		tier   Tier
	}{
		{"ping", "public"},
		{"mytasks", "self"},
		{"event.close", "officer"},
		{"event.approve_budget", "budget"},
		{"event.picture_done", "marketing"},
		{"config.change", "admin"},
		{"setup", "bindings"},
	} {
		t.Run(fmt.Sprintf("%s allows only tier %s", row.action, row.tier), func(t *testing.T) {
			for _, who := range everyKind {
				got := Authorize(row.action, who.actor, &config, rowFor(row.action)).Allowed()
				if want := slices.Contains(names(allowedBy[row.tier]), who.name); got != want {
					t.Errorf("%s: got %t, want %t", who.name, got, want)
				}
			}
		})
	}
}

func TestBeforeSetup(t *testing.T) {
	t.Parallel()

	// A nil config is both the null and the undefined of the TypeScript.
	for _, label := range []string{"null", "undefined"} {
		t.Run(fmt.Sprintf("with config %s allows only setup", label), func(t *testing.T) {
			if !Authorize("setup", administrator.actor, nil, nil).Allowed() {
				t.Error("setup refused")
			}
			policy := expectedPolicy()
			for action, tier := range policy {
				if action != "setup" && tier != TierPublic {
					if got := Authorize(action, administrator.actor, nil, rowFor(action)); got != (Decision{}) {
						t.Errorf("%s: got %+v", action, got)
					}
				}
			}
		})
	}
}

func TestAnotherGuildsConfig(t *testing.T) {
	t.Parallel()

	t.Run("refuses every action, whatever the actor holds", func(t *testing.T) {
		holdsAll := actorWith(true, officerRole, adminRole)
		for action, tier := range expectedPolicy() {
			if tier == TierPublic {
				continue
			}
			if got := Authorize(action, holdsAll, &foreignConf, rowFor(action)); got != (Decision{}) {
				t.Errorf("%s: got %+v", action, got)
			}
		}
	})
}

func TestObjectScopedActions(t *testing.T) {
	t.Parallel()

	for _, action := range slices.Concat(actionsInScope(ScopeEvent), officerTaskScoped) {
		t.Run(string(action)+" needs an officer and a live row in the guild, even for an admin", func(t *testing.T) {
			if !Authorize(action, officer.actor, &config, &othersTask).Allowed() {
				t.Error("officer refused")
			}
			if got := Authorize(action, member.actor, &config, &ownTask); got != (Decision{}) {
				t.Errorf("member: got %+v", got)
			}
			foreign := othersTask
			foreign.GuildID = otherGuild
			deleted := othersTask
			deleted.Live = false
			for _, who := range []kind{officer, administrator} {
				for i, row := range []Resource{
					nil,
					&foreign,
					&deleted,
					// Go only: a nil pointer is an absent row as well.
					(*TaskResource)(nil),
					(*EventResource)(nil),
				} {
					if got := Authorize(action, who.actor, &config, row); got != (Decision{}) {
						t.Errorf("%s with row %d: got %+v", who.name, i, got)
					}
				}
			}
		})
	}

	t.Run("lets task.done through for the assignee or the officer tier", func(t *testing.T) {
		if !Authorize("task.done", member.actor, &config, &ownTask).Allowed() {
			t.Error("assignee refused")
		}
		if !Authorize("task.done", officer.actor, &config, &othersTask).Allowed() {
			t.Error("officer refused")
		}
		foreign := ownTask
		foreign.GuildID = otherGuild
		deleted := ownTask
		deleted.Live = false
		for i, row := range []Resource{&othersTask, &foreign, &deleted, &event} {
			if got := Authorize("task.done", member.actor, &config, row); got != (Decision{}) {
				t.Errorf("row %d: got %+v", i, got)
			}
		}
	})

	t.Run("refuses a row whose loader did not say it is live", func(t *testing.T) {
		unvouched := &TaskResource{EventResource: EventResource{GuildID: guild}, AssigneeID: user}
		for _, action := range []Action{"task.done", "task.edit", "event.close"} {
			if got := Authorize(action, officer.actor, &config, unvouched); got != (Decision{}) {
				t.Errorf("%s: got %+v", action, got)
			}
		}
	})

	t.Run("requires the row by type", func(t *testing.T) {
		if got := Authorize("event.close", officer.actor, &config, nil); got != (Decision{}) {
			t.Errorf("event.close with no row: got %+v", got)
		}
		if got := Authorize("task.done", member.actor, &config, &event); got != (Decision{}) {
			t.Errorf("task.done with an event row: got %+v", got)
		}
		if !Authorize("mytasks", member.actor, &config, &ownTask).Allowed() {
			t.Error("mytasks takes no row")
		}
		if !Authorize("event.link", officer.actor, &config, &event).Allowed() {
			t.Error("event.link has no existing row to check")
		}
	})
}

func TestTheEventWorkflow(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		label    string
		who      kind
		expected bool
	}{
		{"a member", member, false},
		{"Events Directors", officer, true},
		{"Treasury", treasury, true},
		{"the Administrator bit", administrator, true},
	} {
		t.Run(fmt.Sprintf("budget approval for %s is %t", row.label, row.expected), func(t *testing.T) {
			if got := HoldsTierFor("event.approve_budget", row.who.actor, &config); got != row.expected {
				t.Errorf("got %t", got)
			}
		})
	}

	t.Run("lets an assignee or the officer tier complete a step, and no one else", func(t *testing.T) {
		// Anyone in a set-up guild gets past the gate. CanCompleteStep decides.
		if !Authorize("event.step_done", member.actor, &config, nil).Allowed() {
			t.Error("member refused at the gate")
		}
		if !CanCompleteStep(member.actor, &config, []string{user}) {
			t.Error("assignee refused")
		}
		if CanCompleteStep(member.actor, &config, []string{otherUser}) {
			t.Error("another assignee allowed")
		}
		if CanCompleteStep(treasury.actor, &config, nil) {
			t.Error("treasury allowed")
		}
		if !CanCompleteStep(eboard.actor, &config, nil) {
			t.Error("eboard refused")
		}
	})

	t.Run("refuses with no config, or another guild's", func(t *testing.T) {
		for i, check := range []func(*AuthorizationConfig) bool{
			func(c *AuthorizationConfig) bool { return HoldsTierFor("event.approve_budget", treasury.actor, c) },
			func(c *AuthorizationConfig) bool { return CanCompleteStep(officer.actor, c, []string{user}) },
			func(c *AuthorizationConfig) bool { return IsOfficer(administrator.actor, c) },
			func(c *AuthorizationConfig) bool { return HoldsTierFor("task.done", administrator.actor, c) },
		} {
			if check(nil) {
				t.Errorf("check %d allowed with no config", i)
			}
			if check(&foreignConf) {
				t.Errorf("check %d allowed with another guild's config", i)
			}
		}
	})
}

func TestAutocompleteScope(t *testing.T) {
	t.Parallel()

	t.Run("lists the guild for officers and refuses a member", func(t *testing.T) {
		for _, who := range []kind{officer, administrator} {
			for _, command := range []Action{"event.close", "task.done"} {
				got, ok := AutocompleteScope(command, who.actor, &config)
				if !ok || !reflect.DeepEqual(got, AutocompleteFilter{GuildID: guild}) {
					t.Errorf("%s %s: got %+v, %t", who.name, command, got, ok)
				}
			}
		}
		if got, ok := AutocompleteScope("event.close", member.actor, &config); ok {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("limits task.done to a member's own tasks", func(t *testing.T) {
		got, ok := AutocompleteScope("task.done", member.actor, &config)
		if !ok || !reflect.DeepEqual(got, AutocompleteFilter{GuildID: guild, AssigneeID: ptr(user)}) {
			t.Errorf("got %+v, %t", got, ok)
		}
	})

	for _, command := range []string{"mytasks", "constructor", "event.close:autocomplete"} {
		t.Run(fmt.Sprintf("refuses %q, which has no autocomplete option", command), func(t *testing.T) {
			if IsAutocompleteCommand(command) {
				t.Error("IsAutocompleteCommand")
			}
			if got, ok := AutocompleteScope(Action(command), administrator.actor, &config); ok {
				t.Errorf("got %+v", got)
			}
		})
	}

	// Go only: every command in the list is an action, and none is the other way
	// round for the unscoped ones.
	t.Run("lists only actions of the policy", func(t *testing.T) {
		for _, command := range autocompleteCommands {
			if !IsAction(string(command)) {
				t.Errorf("%s is not an action", command)
			}
		}
	})
}

func TestABoundRoleThatEqualsTheGuildID(t *testing.T) {
	t.Parallel()

	holdsGuildID := actorWith(false, guild)
	allBound := AuthorizationConfig{
		GuildID:         guild,
		OfficerRoleID:   guild,
		AdminRoleID:     guild,
		EBoardRoleID:    ptr(guild),
		TreasuryRoleID:  ptr(guild),
		MarketingRoleID: ptr(guild),
	}

	t.Run("does not give anyone a tier", func(t *testing.T) {
		if IsOfficer(holdsGuildID, &allBound) {
			t.Error("officer")
		}
		if HoldsTierFor("event.approve_budget", holdsGuildID, &allBound) {
			t.Error("budget")
		}
		if HoldsTierFor("event.picture_done", holdsGuildID, &allBound) {
			t.Error("marketing")
		}
		if got := Authorize("config.view", holdsGuildID, &allBound, nil); got != (Decision{}) {
			t.Errorf("config.view: got %+v", got)
		}
		if got, ok := AutocompleteScope("event.close", holdsGuildID, &allBound); ok {
			t.Errorf("autocomplete: got %+v", got)
		}
	})
}

func TestTheRefusal(t *testing.T) {
	t.Parallel()

	// The value is a struct with no exported field, so there is nothing to
	// freeze, and the zero value of a Decision is a refusal.
	t.Run("is one frozen object for every cause", func(t *testing.T) {
		causes := []Decision{
			Authorize("constructor", member.actor, &config, nil),
			Authorize("event.create", member.actor, &config, nil),
			Authorize("mytasks", member.actor, nil, nil),
			Authorize("task.done", member.actor, &config, &othersTask),
			Authorize("mytasks", member.actor, &foreignConf, nil),
		}

		for i, cause := range causes {
			if cause != (Decision{}) {
				t.Errorf("cause %d: got %+v", i, cause)
			}
		}
		if (Decision{}).Allowed() {
			t.Error("the zero Decision is allowed")
		}
		if (Decision{}).Message() != "You can't do that, or it doesn't exist." {
			t.Errorf("message = %q", (Decision{}).Message())
		}
		if got := Authorize("mytasks", member.actor, &config, nil); !got.Allowed() || got.Message() != "" {
			t.Errorf("got %+v", got)
		}
	})
}

func TestHoldsTierFor(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		action   Action
		who      kind
		expected bool
	}{
		{"task.edit", member, false},
		{"task.edit", officer, true},
		{"task.done", member, true},
		{"config.change", officer, false},
	} {
		t.Run(string(row.action), func(t *testing.T) {
			if got := HoldsTierFor(row.action, row.who.actor, &config); got != row.expected {
				t.Errorf("%s: got %t", row.who.name, got)
			}
		})
	}
}

func TestUsableRoleID(t *testing.T) {
	t.Parallel()

	// Go only: the TypeScript exercises usableRoleId through the cases above and
	// through the reminder renderer.
	t.Run("is the role, unless it is unset or the guild's own ID", func(t *testing.T) {
		if got, ok := UsableRoleID(guild, ptr(officerRole)); !ok || got != officerRole {
			t.Errorf("a role: got %q, %t", got, ok)
		}
		if got, ok := UsableRoleID(guild, nil); ok {
			t.Errorf("unset: got %q", got)
		}
		if got, ok := UsableRoleID(guild, ptr(guild)); ok {
			t.Errorf("@everyone: got %q", got)
		}
	})
}
