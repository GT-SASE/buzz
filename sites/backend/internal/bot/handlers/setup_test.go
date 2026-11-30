package handlers

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ports: sites/discord-bot/test/db/setup-command.test.ts

var setupOptions = []string{"eboard_role", "events_directors_role", "events_committee_role", "treasury_role", "marketing_role"}

var setupLabels = map[string]string{
	"eboard_role":           "E-board",
	"events_directors_role": "Events Directors",
	"events_committee_role": "Events Committee",
	"treasury_role":         "Treasury Committee",
	"marketing_role":        "Marketing Committee",
}

// shownLabel is how the chosen roles are listed: E-board is saved as the admin role too.
func shownLabel(option string) string {
	if option == "eboard_role" {
		return "E-board (also admin)"
	}
	return setupLabels[option]
}

var (
	manageRolesBit = lib.Perm(discord.BitManageRoles)
	chosenRoles    = map[string]discord.GuildRole{
		"eboard_role":           role(testsupport.FakeID(), "Board", nil, 5, false),
		"events_directors_role": role(testsupport.FakeID(), "Directors", nil, 5, false),
		"events_committee_role": role(testsupport.FakeID(), "Committee", nil, 5, false),
		"treasury_role":         role(testsupport.FakeID(), "Treasury", nil, 5, false),
		"marketing_role":        role(testsupport.FakeID(), "Marketing", nil, 5, false),
	}
)

func draftOf(roles map[string]discord.GuildRole) bot.SetupRoles {
	return bot.SetupRoles{
		OfficerRoleID:         roles["events_directors_role"].ID,
		AdminRoleID:           roles["eboard_role"].ID,
		EboardRoleID:          roles["eboard_role"].ID,
		EventsCommitteeRoleID: roles["events_committee_role"].ID,
		TreasuryRoleID:        roles["treasury_role"].ID,
		MarketingRoleID:       roles["marketing_role"].ID,
	}
}

// roleList is what Discord lists: @everyone and the chosen roles.
func roleList(extra ...discord.GuildRole) []discord.GuildRole {
	list := []discord.GuildRole{role(guildID, "@everyone", nil, 0, false)}
	for _, option := range setupOptions {
		list = append(list, chosenRoles[option])
	}
	return append(list, extra...)
}

// setupPayload is a /setup command choosing the chosen roles, each also given in
// `resolved` as Discord does. Pass roles to choose others.
func setupPayload(overrides map[string]discord.GuildRole, fields obj, extraOptions ...any) obj {
	roles := map[string]discord.GuildRole{}
	for option, chosen := range chosenRoles {
		roles[option] = chosen
	}
	for option, chosen := range overrides {
		roles[option] = chosen
	}
	var options []any
	resolved := obj{}
	for _, option := range setupOptions {
		options = append(options, obj{"name": option, "type": discord.OptionRole, "value": roles[option].ID})
		resolved[roles[option].ID] = obj{
			"id": roles[option].ID, "name": roles[option].Name, "managed": roles[option].Managed,
			"position": roles[option].Position, "permissions": roles[option].Permissions.String(),
		}
	}
	return commandPayload("setup", fields, obj{"options": append(options, extraOptions...), "resolved": obj{"roles": resolved}})
}

// firstCustomID is the custom_id on the first button of a reply, such as Confirm.
func firstCustomID(e edit) string {
	if len(e.Components) == 0 {
		return ""
	}
	row, _ := e.Components[0].(obj)
	buttons, _ := row["components"].([]any)
	if len(buttons) == 0 {
		return ""
	}
	button, _ := buttons[0].(obj)
	id, _ := button["custom_id"].(string)
	return id
}

type setupWorld2 struct {
	*world
	router *Router
}

// setupCommandWorld is a world on the real router, with Discord listing the roles.
func setupCommandWorld(t *testing.T, config *configRow, data fakeData) *setupWorld2 {
	t.Helper()
	w := newWorld(t, data)
	if config != nil {
		w.setConfig(config)
	}
	router, _ := registry(t)
	return &setupWorld2{world: w, router: router}
}

func defaultRoles() fakeData { return fakeData{roles: roleList()} }

// show runs /setup as who and returns the Confirm button's custom_id.
func (w *setupWorld2) show(who obj, roles map[string]discord.GuildRole) string {
	w.t.Helper()
	before := len(w.discord.all())
	w.run(w.router, setupPayload(roles, obj{"member": who}))
	edits := w.discord.all()
	if len(edits) <= before {
		w.t.Fatal("/setup was not answered")
	}
	return firstCustomID(edits[before])
}

type draftRow struct {
	actor, officer, admin, eboard, committee, treasury, marketing, fingerprint string
}

func (w *setupWorld2) drafts() []draftRow {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT actor_id, officer_role_id, admin_role_id, eboard_role_id,
		events_committee_role_id, treasury_role_id, marketing_role_id, fingerprint
		FROM discord_bot.setup_drafts WHERE guild_id = $1`, guildID)
	if err != nil {
		w.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (draftRow, error) {
		var d draftRow
		err := row.Scan(&d.actor, &d.officer, &d.admin, &d.eboard, &d.committee, &d.treasury, &d.marketing, &d.fingerprint)
		return d, err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *setupWorld2) expectNothingSaved() {
	w.t.Helper()
	if changes := w.changes(); len(changes) != 0 {
		w.t.Fatalf("saved %v", changes)
	}
}

func (w *setupWorld2) expectBound(version int32) {
	w.t.Helper()
	got := w.config()
	chosen := draftOf(chosenRoles)
	if got == nil || got.version != version || got.officer != chosen.OfficerRoleID || got.admin != chosen.AdminRoleID ||
		got.eboard == nil || *got.eboard != chosen.EboardRoleID || got.committee == nil || *got.committee != chosen.EventsCommitteeRoleID ||
		got.treasury == nil || *got.treasury != chosen.TreasuryRoleID || got.mk == nil || *got.mk != chosen.MarketingRoleID {
		w.t.Fatalf("config = %+v, want the chosen roles at version %d", got, version)
	}
}

func fingerprint() string { return bot.SetupDraftFingerprint(draftOf(chosenRoles)) }

func configured() *configRow {
	c := defaultConfig()
	return &c
}

func TestSetupRegistration(t *testing.T) {
	_, commands := registry(t)
	var setup *CommandDefinition
	for i := range commands {
		if commands[i].Name == "setup" {
			setup = &commands[i]
		}
	}
	// it("is hidden by default, top level, with five required role options described within Discord's limit")
	if setup == nil || setup.DefaultMemberPermissions != "0" || len(setup.Options) != len(setupOptions) {
		t.Fatalf("setup = %+v", setup)
	}
	for i, option := range setup.Options {
		if option.Name != setupOptions[i] || option.Type != discord.OptionRole || !option.Required {
			t.Errorf("option %d = %+v", i, option)
		}
		if length := len([]rune(option.Description)); length == 0 || length > 100 {
			t.Errorf("option %s has a description of %d characters", option.Name, length)
		}
	}
}

func TestSetupCommand(t *testing.T) {
	t.Run("defers privately and shows the five roles, by the club's names, with a Confirm button", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())

		got := w.run(w.router, setupPayload(nil, nil))

		requireEqual(t, got.reply, obj{
			"type": float64(discord.ResponseDeferredChannelMessageWithSource),
			"data": obj{"flags": float64(discord.MessageFlagEphemeral)},
		})
		edits := w.discord.all()
		if len(edits) != 1 {
			t.Fatalf("edits = %d", len(edits))
		}
		for _, option := range setupOptions {
			if want := shownLabel(option) + ": " + chosenRoles[option].Name; !strings.Contains(edits[0].Content, want) {
				t.Errorf("content lacks %q: %s", want, edits[0].Content)
			}
		}
		if !strings.Contains(edits[0].Content, "Roles that may be able to grant these: none found. The server owner may also be able to.") {
			t.Errorf("content = %s", edits[0].Content)
		}
		if regexp.MustCompile(`(?i)\bonly\b`).MatchString(edits[0].Content) {
			t.Errorf("content says only: %s", edits[0].Content)
		}
		if id := firstCustomID(edits[0]); id != "setup.confirm:0:"+fingerprint() {
			t.Errorf("custom_id = %s", id)
		}
	})

	t.Run("saves only a draft for this member, with the fingerprint Confirm carries", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())

		w.run(w.router, setupPayload(nil, nil))

		chosen := draftOf(chosenRoles)
		requireEqual(t, w.drafts(), []draftRow{{
			actor: memberID, officer: chosen.OfficerRoleID, admin: chosen.AdminRoleID, eboard: chosen.EboardRoleID,
			committee: chosen.EventsCommitteeRoleID, treasury: chosen.TreasuryRoleID, marketing: chosen.MarketingRoleID,
			fingerprint: fingerprint(),
		}})
		w.expectNothingSaved()
		if w.claims() != 0 || w.config() != nil {
			t.Fatal("/setup changed more than the draft")
		}
	})

	for _, tt := range []struct {
		name  string
		who   obj
		setUp bool
	}{
		{"a plain member", plainMember, true},
		{"an officer", officer, true},
		{"the bound admin role, which does not reach bindings", adminMember, true},
		{"a non-admin before setup", plainMember, false},
		{"high permission bits that are not Administrator", member(memberID, nil, new(big.Int).Or(new(big.Int).Lsh(big.NewInt(1), 54), big.NewInt(7)).String()), false},
	} {
		t.Run("refuses "+tt.name+", with no reply content", func(t *testing.T) {
			var config *configRow
			if tt.setUp {
				config = configured()
			}
			w := setupCommandWorld(t, config, defaultRoles())

			got := w.run(w.router, setupPayload(nil, obj{"member": tt.who}))

			want := lib.RefusedMessage
			if !tt.setUp {
				want = wantNotReady
			}
			if got.content() != want || got.deferred || len(w.discord.all()) != 0 || len(w.drafts()) != 0 {
				t.Fatalf("content %q, deferred %v, edits %v, drafts %v", got.content(), got.deferred, w.discord.all(), w.drafts())
			}
		})
	}

	for _, tt := range []struct {
		name   string
		option string
		chosen discord.GuildRole
		text   string
	}{
		{"@everyone", "treasury_role", role(guildID, "@everyone", nil, 0, false), "The Treasury Committee role can't be \\@everyone"},
		{"a managed role", "eboard_role", role(testsupport.FakeID(), "Some Bot", nil, 0, true), "The E-board role can't be Some Bot, because an integration controls who holds it."},
	} {
		t.Run("rejects "+tt.name+", naming it, with no button or draft", func(t *testing.T) {
			w := setupCommandWorld(t, nil, defaultRoles())

			w.run(w.router, setupPayload(map[string]discord.GuildRole{tt.option: tt.chosen}, nil))

			edit := w.discord.last()
			if !strings.Contains(edit.Content, tt.text) || len(edit.Components) != 0 || edit.Components == nil || len(w.drafts()) != 0 {
				t.Fatalf("edit = %+v, drafts %v", edit, w.drafts())
			}
		})
	}

	t.Run("renders a hostile name as inert text that never pings or unfurls", func(t *testing.T) {
		// A right-to-left override and a zero-width space, by code point.
		rlo, zwsp := string(rune(0x202e)), string(rune(0x200b))
		name := fmt.Sprintf("@everyone <@&%s> [click](https://evil.example) **bold**\n# System %sx%s discord.gg/abcdef", officerRole, rlo, zwsp)
		granter := role(testsupport.FakeID(), name, lib.PermAdministrator(), 5, false)
		w := setupCommandWorld(t, nil, fakeData{roles: roleList(granter)})

		w.run(w.router, setupPayload(map[string]discord.GuildRole{"treasury_role": role(chosenRoles["treasury_role"].ID, name, nil, 5, false)}, nil))

		edit := w.discord.last()
		for _, token := range []string{"@everyone", "<@&", "[click", "**bold", "discord.gg"} {
			for i := 0; i < len(edit.Content); {
				at := strings.Index(edit.Content[i:], token)
				if at < 0 {
					break
				}
				if at+i == 0 || edit.Content[at+i-1] != '\\' {
					t.Errorf("a live %q in %q", token, edit.Content)
				}
				i += at + len(token)
			}
		}
		if strings.Contains(edit.Content, "\n#") || strings.Contains(edit.Content, rlo) || strings.Contains(edit.Content, zwsp) {
			t.Errorf("content = %q", edit.Content)
		}
		requireEqual(t, edit.AllowedMentions, obj{"parse": []any{}, "users": []any{}})
		if edit.Flags != discord.MessageFlagSuppressEmbeds {
			t.Errorf("flags = %d", edit.Flags)
		}
	})

	t.Run("ignores options it does not ask for, so nothing forges the audit actor", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())
		forged := testsupport.FakeID()

		w.run(w.router, setupPayload(nil, nil,
			obj{"name": "p_actor_id", "type": 3, "value": forged},
			obj{"name": "p_guild_id", "type": 3, "value": forged}))
		w.run(w.router, componentPayload(firstCustomID(w.discord.all()[0]), obj{"member": administrator}, nil))

		requireEqual(t, w.changes(), []string{memberID + " role_bindings"})
		w.expectBound(1)
	})

	t.Run("says who could grant the roles, and that it could not check when the lookup fails", func(t *testing.T) {
		manager := role(testsupport.FakeID(), "Mods", manageRolesBit, 9, false)
		w := setupCommandWorld(t, nil, fakeData{roles: roleList(manager)})
		failing := setupCommandWorld(t, nil, fakeData{rolesFail: true})

		w.run(w.router, setupPayload(nil, nil))
		failing.run(failing.router, setupPayload(nil, nil))

		if got := w.discord.last().Content; !strings.Contains(got, "Roles that may be able to grant these: Mods. The server owner may also be able to.") {
			t.Errorf("content = %s", got)
		}
		edit := failing.discord.last()
		if !strings.Contains(edit.Content, "could not check") || len(edit.Components) != 1 {
			t.Errorf("edit = %+v", edit)
		}
	})
}

func TestSetupConfirm(t *testing.T) {
	t.Run("saves the five roles from the draft this member was shown, with E-board as admin", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())

		w.run(w.router, componentPayload(w.show(administrator, nil), nil, nil))

		requireEqual(t, w.changes(), []string{memberID + " role_bindings"})
		w.expectBound(1)
		edit := w.discord.all()[1]
		if !strings.Contains(edit.Content, "Saved.") || len(edit.Components) != 0 || edit.Components == nil {
			t.Fatalf("edit = %+v", edit)
		}
		for _, option := range setupOptions {
			if want := shownLabel(option) + ": " + chosenRoles[option].Name; !strings.Contains(edit.Content, want) {
				t.Errorf("content lacks %q: %s", want, edit.Content)
			}
		}
	})

	for _, tt := range []struct {
		name   string
		fields obj
	}{
		{"a plain member", obj{"member": plainMember}},
		{"an officer", obj{"member": officer}},
		{"the bound admin role", obj{"member": adminMember}},
		{"a former administrator", obj{"member": member(memberID, nil, "0")}},
		{"a click on a message that is not private", obj{"message": obj{"flags": 0}}},
	} {
		t.Run("refuses "+tt.name+", even with a copied button", func(t *testing.T) {
			w := setupCommandWorld(t, configured(), defaultRoles())
			customID := w.show(administrator, nil)

			got := w.run(w.router, componentPayload(customID, tt.fields, nil))

			if got.content() != lib.RefusedMessage || got.reply["data"].(obj)["flags"] != ephemeralFlags {
				t.Fatalf("reply = %v", got.reply)
			}
			w.expectNothingSaved()
			if w.claims() != 0 || len(w.discord.all()) != 1 {
				t.Fatalf("claims %d, edits %d", w.claims(), len(w.discord.all()))
			}
		})
	}

	t.Run("gives a replayed Confirm no second write", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())
		payload := componentPayload(w.show(administrator, nil), nil, nil)

		w.run(w.router, payload)
		w.run(w.router, payload)

		if len(w.changes()) != 1 || len(w.discord.all()) != 2 {
			t.Fatalf("changes %v, edits %d", w.changes(), len(w.discord.all()))
		}
	})

	t.Run("lets one of two admins win the first setup and a rebind, with one audit row each", func(t *testing.T) {
		w := setupCommandWorld(t, nil, defaultRoles())
		race := func(customID string) {
			t.Helper()
			before := len(w.discord.all())
			w.runTogether(w.router, componentPayload(customID, nil, nil), componentPayload(customID, nil, nil))
			var saved, stale int
			for _, e := range w.discord.all()[before:] {
				if strings.Contains(e.Content, "Saved.") {
					saved++
				}
				if strings.Contains(e.Content, "Someone else changed the roles") {
					stale++
				}
			}
			if saved != 1 || stale != 1 {
				t.Fatalf("saved %d times and stale %d times, want once each", saved, stale)
			}
		}

		race(w.show(administrator, nil))
		if len(w.changes()) != 1 {
			t.Fatalf("changes = %v", w.changes())
		}
		race(w.show(administrator, map[string]discord.GuildRole{
			"treasury_role": chosenRoles["marketing_role"], "marketing_role": chosenRoles["treasury_role"],
		}))

		got := w.config()
		if len(w.changes()) != 2 || got == nil || got.version != 2 || got.treasury == nil || *got.treasury != chosenRoles["marketing_role"].ID {
			t.Fatalf("changes %v, config %+v", w.changes(), got)
		}
	})

	swapped := map[string]discord.GuildRole{"treasury_role": chosenRoles["marketing_role"], "marketing_role": chosenRoles["treasury_role"]}
	for _, tt := range []struct {
		name  string
		click func(w *setupWorld2) obj
	}{
		{"a fingerprint that is not the draft's", func(w *setupWorld2) obj {
			w.show(administrator, nil)
			return componentPayload("setup.confirm:0:0123456789abcdef", nil, nil)
		}},
		{"an earlier Confirm once /setup was run again with other roles", func(w *setupWorld2) obj {
			first := w.show(administrator, nil)
			w.show(administrator, swapped)
			return componentPayload(first, nil, nil)
		}},
		{"a draft older than an hour", func(w *setupWorld2) obj {
			customID := w.show(administrator, nil)
			w.exec(`UPDATE discord_bot.setup_drafts SET created_at = now() - interval '3601 seconds'`)
			return componentPayload(customID, nil, nil)
		}},
		{"another administrator's draft, even with the same button", func(w *setupWorld2) obj {
			return componentPayload(w.show(administrator, nil), obj{"member": member(testsupport.FakeID(), nil, administratorBit)}, nil)
		}},
	} {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			w := setupCommandWorld(t, nil, defaultRoles())
			payload := tt.click(w)

			w.run(w.router, payload)

			w.expectNothingSaved()
			edit := w.discord.last()
			if !strings.Contains(edit.Content, "no longer matches your latest /setup") || !strings.Contains(edit.Content, "Nothing was changed") ||
				len(edit.Components) != 0 || edit.Components == nil {
				t.Fatalf("edit = %+v", edit)
			}
		})
	}

	t.Run("refuses with a refresh message when someone saved first, leaving their roles", func(t *testing.T) {
		config := defaultConfig()
		config.version = 3
		w := setupCommandWorld(t, &config, defaultRoles())
		customID := w.show(administrator, nil)
		config.version = 4
		w.setConfig(&config)

		w.run(w.router, componentPayload(customID, nil, nil))

		w.expectNothingSaved()
		edit := w.discord.all()[1]
		got := w.config()
		if !strings.Contains(edit.Content, "Someone else changed the roles") || len(edit.Components) != 0 ||
			got.officer != officerRole || got.admin != adminRole || got.version != 4 {
			t.Fatalf("edit %+v, config %+v", edit, got)
		}
	})

	withoutTreasury := func() []discord.GuildRole {
		var list []discord.GuildRole
		for _, r := range roleList() {
			if r.ID != chosenRoles["treasury_role"].ID {
				list = append(list, r)
			}
		}
		return list
	}
	managedEboard := func() []discord.GuildRole {
		list := roleList()
		for i := range list {
			if list[i].ID == chosenRoles["eboard_role"].ID {
				list[i].Managed = true
			}
		}
		return list
	}
	for _, tt := range []struct {
		name string
		data fakeData
		text string
	}{
		{"the Treasury Committee role was deleted", fakeData{roles: withoutTreasury()}, "The Treasury Committee role could not be found, so nothing was changed."},
		{"the E-board role became managed", fakeData{roles: managedEboard()}, "The E-board role can't be " + chosenRoles["eboard_role"].Name + ", because an integration controls who holds it."},
		{"Discord can't confirm the roles", fakeData{rolesFail: true}, "nothing was changed"},
	} {
		t.Run("refuses when "+tt.name+" since the panel opened", func(t *testing.T) {
			w := setupCommandWorld(t, nil, defaultRoles())
			customID := w.show(administrator, nil)
			later := &fakeDiscord{t: t, data: tt.data}
			deps := w.deps
			deps.Discord = func() (client.Client, error) { return later, nil }

			w.runWith(w.router, componentPayload(customID, nil, nil), deps)

			w.expectNothingSaved()
			edits := later.all()
			if len(edits) != 1 || !strings.Contains(edits[0].Content, tt.text) || len(edits[0].Components) != 0 || edits[0].Components == nil {
				t.Fatalf("edits = %+v", edits)
			}
		})
	}
}
