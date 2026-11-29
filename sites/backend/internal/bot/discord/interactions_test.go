// ports: sites/discord-bot/src/discord/interactions.test.ts
package discord_test

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

var (
	roleID    = testsupport.NumberedID(1)
	channelID = testsupport.NumberedID(2)
	guildID   = testsupport.NumberedID(3)
)

type object = map[string]any

// decoded runs a value through JSON, so numbers are what a real payload holds.
func decoded(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func roleEntry(change object) object {
	entry := object{"id": roleID, "name": "Officers", "managed": false, "position": 2, "permissions": "8"}
	for key, value := range change {
		if value == nil {
			delete(entry, key)
		} else {
			entry[key] = value
		}
	}
	return entry
}

func withResolved(t *testing.T, kind string, entries any) any {
	t.Helper()
	return decoded(t, object{"data": object{"resolved": object{kind: entries}}})
}

func TestResolvedRole(t *testing.T) {
	t.Run("reads a role, keeping permissions a BigInt", func(t *testing.T) {
		role, ok := discord.ResolvedRoleOf(withResolved(t, "roles", object{roleID: roleEntry(nil)}), roleID)

		if !ok {
			t.Fatal("the role was refused")
		}
		if role.ID != roleID || role.Name != "Officers" || role.Managed || role.Position != 2 || role.Permissions.Cmp(big.NewInt(8)) != 0 {
			t.Errorf("role = %+v", role)
		}
	})

	t.Run("finds nothing under __proto__ or through the prototype", func(t *testing.T) {
		own := object{"__proto__": roleEntry(object{"id": "__proto__"})}

		if _, ok := discord.ResolvedRoleOf(withResolved(t, "roles", own), "__proto__"); ok {
			t.Error("a role was found under __proto__")
		}
		// An ID that has the shape of a Discord ID but is no key finds nothing either.
		if _, ok := discord.ResolvedRoleOf(withResolved(t, "roles", object{}), roleID); ok {
			t.Error("a role was found in an empty map")
		}
	})

	for _, tc := range []struct {
		label  string
		change object
	}{
		{"an entry filed under another role's ID", object{"id": testsupport.NumberedID(9)}},
		{"no name", object{"name": nil}},
		{"hex permissions", object{"permissions": "0x8"}},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			entries := object{roleID: roleEntry(tc.change)}
			if _, ok := discord.ResolvedRoleOf(withResolved(t, "roles", entries), roleID); ok {
				t.Error("the entry was accepted")
			}
		})
	}
}

func TestResolvedChannel(t *testing.T) {
	entry := func(change object) object {
		e := object{"id": channelID, "type": 15, "guild_id": guildID}
		for key, value := range change {
			e[key] = value
		}
		return e
	}

	t.Run("reads a channel and its guild, keeping app_permissions a BigInt", func(t *testing.T) {
		high := new(big.Int).Lsh(big.NewInt(1), 54)
		payload := withResolved(t, "channels", object{channelID: entry(object{"app_permissions": high.String()})})

		channel, ok := discord.ResolvedChannelOf(payload, channelID)

		if !ok || channel.ID != channelID || channel.Type != 15 || channel.GuildID != guildID || channel.AppPermissions.Cmp(high) != 0 {
			t.Errorf("channel = %+v, ok = %t", channel, ok)
		}
	})

	t.Run("reads a channel with no guild or permissions as having neither", func(t *testing.T) {
		payload := withResolved(t, "channels", object{channelID: object{"id": channelID, "type": 0}})

		channel, ok := discord.ResolvedChannelOf(payload, channelID)

		if !ok || channel.GuildID != "" || channel.AppPermissions != nil {
			t.Errorf("channel = %+v, ok = %t", channel, ok)
		}
	})

	for _, tc := range []struct {
		label  string
		change object
	}{
		{"a type that is not a number", object{"type": "15"}},
		{"a malformed guild", object{"guild_id": "x"}},
		{"a null guild", object{"guild_id": nil}},
		{"hex app_permissions", object{"app_permissions": "0x8"}},
		{"null app_permissions", object{"app_permissions": nil}},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			payload := withResolved(t, "channels", object{channelID: entry(tc.change)})
			if _, ok := discord.ResolvedChannelOf(payload, channelID); ok {
				t.Error("the entry was accepted")
			}
		})
	}
}

func TestResolvedPerson(t *testing.T) {
	person := testsupport.NumberedID(4)
	user := func(change object) object {
		u := object{"id": person, "username": "someone"}
		for key, value := range change {
			u[key] = value
		}
		return u
	}
	payload := func(t *testing.T, resolved object) any {
		t.Helper()
		return decoded(t, object{"data": object{"resolved": resolved}})
	}
	members := object{person: object{"roles": []any{}}}

	t.Run("reads a member of the guild, and tells a non-member apart", func(t *testing.T) {
		member, ok := discord.ResolvedPersonOf(payload(t, object{"users": object{person: user(nil)}, "members": members}), person)
		if !ok || member != (discord.ResolvedPerson{ID: person, IsMember: true, IsBot: false}) {
			t.Errorf("member = %+v, ok = %t", member, ok)
		}
		stranger, ok := discord.ResolvedPersonOf(payload(t, object{"users": object{person: user(nil)}}), person)
		if !ok || stranger.IsMember {
			t.Errorf("stranger = %+v, ok = %t", stranger, ok)
		}
	})

	for _, tc := range []struct {
		label  string
		change object
		isBot  bool
	}{
		{"bot true", object{"bot": true}, true},
		{"an odd system value", object{"system": 0}, true},
		{"bot false", object{"bot": false}, false},
		{"a null bot value", object{"bot": nil}, true},
	} {
		t.Run(fmt.Sprintf("reads %s as a bot", tc.label), func(t *testing.T) {
			resolved := object{"users": object{person: user(tc.change)}, "members": members}
			// A nil value must reach the payload as JSON null, which user() keeps.
			got, ok := discord.ResolvedPersonOf(payload(t, resolved), person)
			if !ok || got.IsBot != tc.isBot {
				t.Errorf("IsBot = %t, ok = %t, want %t", got.IsBot, ok, tc.isBot)
			}
		})
	}

	for _, tc := range []struct {
		label   string
		payload func(*testing.T) any
		id      string
	}{
		{"no payload", func(*testing.T) any { return nil }, person},
		{"a mismatched entry", func(t *testing.T) any {
			return payload(t, object{"users": object{person: object{"id": guildID}}})
		}, person},
		{"a key on the prototype", func(t *testing.T) any { return payload(t, object{"users": object{}}) }, "__proto__"},
	} {
		t.Run("finds nothing for "+tc.label, func(t *testing.T) {
			if _, ok := discord.ResolvedPersonOf(tc.payload(t), tc.id); ok {
				t.Error("a person was found")
			}
		})
	}
}

func TestCommandOptionValue(t *testing.T) {
	withOptions := func(t *testing.T, options any) any {
		t.Helper()
		return decoded(t, object{"data": object{"options": options}})
	}

	t.Run("reads one option of the right name and type, also inside a subcommand", func(t *testing.T) {
		option := object{"name": "role", "type": discord.OptionRole, "value": roleID}

		if got := discord.CommandOptionValue(withOptions(t, []any{option}), "role", discord.OptionRole); got != roleID {
			t.Errorf("value = %v", got)
		}
		nested := []any{object{"name": "sub", "type": discord.OptionSubcommand, "options": []any{option}}}
		if got := discord.CommandOptionValue(withOptions(t, nested), "role", discord.OptionRole); got != roleID {
			t.Errorf("value in a subcommand = %v", got)
		}
	})

	for _, tc := range []struct {
		label   string
		options []any
	}{
		{"the wrong type", []any{object{"name": "role", "type": discord.OptionString, "value": roleID}}},
		{"a duplicate", []any{
			object{"name": "role", "type": discord.OptionRole, "value": roleID},
			object{"name": "role", "type": discord.OptionRole, "value": testsupport.NumberedID(8)},
		}},
	} {
		t.Run("finds nothing with "+tc.label, func(t *testing.T) {
			if got := discord.CommandOptionValue(withOptions(t, tc.options), "role", discord.OptionRole); got != nil {
				t.Errorf("value = %v", got)
			}
		})
	}
}

func TestCommandPathAndFocusedOption(t *testing.T) {
	command := func(t *testing.T, data object) discord.CommandInput {
		t.Helper()
		data["type"] = discord.CommandTypeChatInput
		parsed, ok := discord.ParseChatInputCommand(decoded(t, object{"type": discord.InteractionApplicationCommand, "data": data}))
		if !ok {
			t.Fatal("the command was refused")
		}
		return parsed
	}

	t.Run("routes by name, or name and subcommand, and refuses a subcommand group", func(t *testing.T) {
		if path, ok := discord.CommandPath(command(t, object{"name": "ping"})); !ok || path != "ping" {
			t.Errorf("path = %q, %t", path, ok)
		}
		sub := object{"name": "event", "options": []any{object{"name": "create", "type": discord.OptionSubcommand}}}
		if path, ok := discord.CommandPath(command(t, sub)); !ok || path != "event create" {
			t.Errorf("path = %q, %t", path, ok)
		}
		group := object{"name": "event", "options": []any{object{"name": "g", "type": discord.OptionSubcommandGroup}}}
		if _, ok := discord.CommandPath(command(t, group)); ok {
			t.Error("a subcommand group was routed")
		}
		unnamed := object{"name": "event", "options": []any{object{"type": discord.OptionSubcommand}}}
		if _, ok := discord.CommandPath(command(t, unnamed)); ok {
			t.Error("a nameless subcommand was routed")
		}
	})

	t.Run("finds the one focused option, and no option when two are focused", func(t *testing.T) {
		one := decoded(t, object{"data": object{"options": []any{
			object{"name": "event", "type": discord.OptionString, "value": "abc", "focused": true},
			object{"name": "other", "type": discord.OptionString, "value": "x"},
		}}})
		if got, ok := discord.FocusedOptionOf(one); !ok || got != (discord.FocusedOption{Name: "event", Value: "abc"}) {
			t.Errorf("focused = %+v, %t", got, ok)
		}
		two := decoded(t, object{"data": object{"options": []any{
			object{"name": "a", "value": "1", "focused": true},
			object{"name": "b", "value": "2", "focused": true},
		}}})
		if _, ok := discord.FocusedOptionOf(two); ok {
			t.Error("two focused options gave one")
		}
	})
}

func TestParseActor(t *testing.T) {
	user := testsupport.NumberedID(10)
	app := testsupport.NumberedID(11)
	administrator := new(big.Int).Lsh(big.NewInt(1), 3)

	interactionWith := func(t *testing.T, member object) discord.GuildInteraction {
		t.Helper()
		member["user"] = object{"id": user}
		policy := discord.GuildAccessPolicy{ApplicationID: app, AllowedGuildIDs: map[string]struct{}{guildID: {}}}
		parsed, ok := discord.ParseAllowedGuildInteraction(decoded(t, object{
			"application_id":                 app,
			"guild_id":                       guildID,
			"context":                        discord.ContextGuild,
			"authorizing_integration_owners": object{"0": guildID},
			"member":                         member,
		}), policy)
		if !ok {
			t.Fatal("the test interaction was refused")
		}
		return parsed
	}
	withPermissions := func(t *testing.T, permissions any) (lib.Actor, bool) {
		t.Helper()
		return interactionWith(t, object{"roles": []any{}, "permissions": permissions}).Actor()
	}

	t.Run("builds an Actor from the signed member", func(t *testing.T) {
		actor, ok := interactionWith(t, object{"roles": []any{roleID}, "permissions": "0"}).Actor()

		if !ok || actor.UserID != user || actor.GuildID != guildID || actor.IsAdministrator ||
			len(actor.RoleIDs) != 1 {
			t.Errorf("actor = %+v, %t", actor, ok)
		}
		if _, held := actor.RoleIDs[roleID]; !held {
			t.Error("the role was not kept")
		}
	})

	for _, tc := range []struct {
		label    string
		bits     *big.Int
		expected bool
	}{
		{"only Administrator", administrator, true},
		{"Administrator with a bit above 2^53", new(big.Int).Or(new(big.Int).Lsh(big.NewInt(1), 60), administrator), true},
		// As a float64 this rounds up to 2^54 + 8, which has the Administrator bit.
		{"2^54 + 7, which rounds onto the bit", new(big.Int).Or(new(big.Int).Lsh(big.NewInt(1), 54), big.NewInt(7)), false},
	} {
		t.Run("reads the Administrator bit from "+tc.label, func(t *testing.T) {
			actor, ok := withPermissions(t, tc.bits.String())
			if !ok || actor.IsAdministrator != tc.expected {
				t.Errorf("IsAdministrator = %t, ok = %t, want %t", actor.IsAdministrator, ok, tc.expected)
			}
		})
	}

	for _, tc := range []struct {
		label  string
		member object
	}{
		{"missing permissions", object{"roles": []any{}}},
		// A lenient decimal parser would read "" as zero.
		{"empty permissions", object{"roles": []any{}, "permissions": ""}},
		{"hex permissions, which a lenient parser accepts", object{"roles": []any{}, "permissions": "0x8"}},
		{"negative permissions", object{"roles": []any{}, "permissions": "-8"}},
		{"permissions as a JSON number", object{"roles": []any{}, "permissions": 8}},
		{"no roles", object{"permissions": "8"}},
		{"roles as a string", object{"roles": roleID, "permissions": "8"}},
		{"one bad role ID", object{"roles": []any{roleID, "not-an-id"}, "permissions": "8"}},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			if _, ok := interactionWith(t, tc.member).Actor(); ok {
				t.Error("an Actor was built")
			}
		})
	}

	t.Run("reads nothing from the prototype, and never sees a bad user ID", func(t *testing.T) {
		member := object{"__proto__": object{"roles": []any{}, "permissions": "8"}}
		if _, ok := interactionWith(t, member).Actor(); ok {
			t.Error("an Actor was built from __proto__")
		}

		policy := discord.GuildAccessPolicy{ApplicationID: app, AllowedGuildIDs: map[string]struct{}{guildID: {}}}
		badUser := decoded(t, object{
			"application_id":                 app,
			"guild_id":                       guildID,
			"context":                        discord.ContextGuild,
			"authorizing_integration_owners": object{"0": guildID},
			"member":                         object{"user": object{"id": "not-an-id"}, "roles": []any{}, "permissions": "0"},
		})
		if _, ok := discord.ParseAllowedGuildInteraction(badUser, policy); ok {
			t.Error("a bad user ID was accepted")
		}
	})
}

func TestParseAllowedGuildInteraction(t *testing.T) {
	app := testsupport.NumberedID(11)
	user := testsupport.NumberedID(10)
	policy := discord.GuildAccessPolicy{ApplicationID: app, AllowedGuildIDs: map[string]struct{}{guildID: {}}}
	payload := func(t *testing.T, change func(object)) any {
		t.Helper()
		p := object{
			"application_id":                 app,
			"guild_id":                       guildID,
			"context":                        discord.ContextGuild,
			"authorizing_integration_owners": object{"0": guildID},
			"member":                         object{"user": object{"id": user}, "roles": []any{}, "permissions": "0"},
		}
		if change != nil {
			change(p)
		}
		return decoded(t, p)
	}

	t.Run("accepts an interaction for this application from an allowed server that installed it", func(t *testing.T) {
		got, ok := discord.ParseAllowedGuildInteraction(payload(t, nil), policy)
		if !ok || got.GuildID != guildID || got.ApplicationID != app || got.MemberUserID != user {
			t.Errorf("got = %+v, %t", got, ok)
		}
	})

	for _, tc := range []struct {
		label  string
		change func(object)
	}{
		{"another application", func(p object) { p["application_id"] = testsupport.NumberedID(99) }},
		{"a server that is not allowed", func(p object) {
			p["guild_id"] = testsupport.NumberedID(98)
			p["authorizing_integration_owners"] = object{"0": testsupport.NumberedID(98)}
		}},
		{"a direct message", func(p object) { delete(p, "guild_id") }},
		{"the bot's direct message context", func(p object) { p["context"] = discord.ContextBotDM }},
		{"a user install", func(p object) { p["authorizing_integration_owners"] = object{"1": user} }},
		{"an install by another server", func(p object) { p["authorizing_integration_owners"] = object{"0": testsupport.NumberedID(97)} }},
		{"no member", func(p object) { delete(p, "member") }},
		{"a malformed application ID", func(p object) { p["application_id"] = "x" }},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			if _, ok := discord.ParseAllowedGuildInteraction(payload(t, tc.change), policy); ok {
				t.Error("the interaction was accepted")
			}
		})
	}

	t.Run("keeps the interaction token out of fmt and JSON", func(t *testing.T) {
		const token = "unit-test-interaction-token"
		got, ok := discord.ParseAllowedGuildInteraction(payload(t, func(p object) { p["token"] = token }), policy)
		if !ok {
			t.Fatal("the interaction was refused")
		}
		type holder struct{ interaction discord.GuildInteraction }
		var text strings.Builder
		for _, value := range []any{got, &got, holder{got}, []any{got}} {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			text.Write(encoded)
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%q"} {
				fmt.Fprintf(&text, verb, value)
			}
		}
		if strings.Contains(text.String(), token) {
			t.Errorf("the token showed up in %q", text.String())
		}
		if raw := got.Raw(); raw["token"] != token {
			t.Error("Raw lost the token it is meant to give the handler")
		}
	})

	t.Run("refuses a value that is not an object", func(t *testing.T) {
		for _, value := range []any{nil, "x", float64(1), []any{}} {
			if _, ok := discord.ParseAllowedGuildInteraction(value, policy); ok {
				t.Errorf("%v was accepted", value)
			}
		}
	})
}

func TestParseTypedInteractions(t *testing.T) {
	t.Run("reads a command, an autocomplete request, a component and a modal by their types", func(t *testing.T) {
		command := decoded(t, object{"type": discord.InteractionApplicationCommand, "data": object{"type": discord.CommandTypeChatInput, "name": "ping"}})
		autocomplete := decoded(t, object{"type": discord.InteractionApplicationCommandAutocomplete, "data": object{"type": discord.CommandTypeChatInput, "name": "task"}})
		component := decoded(t, object{"type": discord.InteractionMessageComponent, "data": object{"custom_id": "a:b", "component_type": 2}})
		modal := decoded(t, object{"type": discord.InteractionModalSubmit, "data": object{"custom_id": "m"}})

		if got, ok := discord.ParseChatInputCommand(command); !ok || got.Name != "ping" {
			t.Errorf("command = %+v, %t", got, ok)
		}
		if got, ok := discord.ParseAutocompleteRequest(autocomplete); !ok || got.Name != "task" {
			t.Errorf("autocomplete = %+v, %t", got, ok)
		}
		if got, ok := discord.ParseComponentInteraction(component); !ok || got != "a:b" {
			t.Errorf("component = %q, %t", got, ok)
		}
		if !discord.IsComponentType(component, 2) || discord.IsComponentType(component, 3) {
			t.Error("IsComponentType read the wrong type")
		}
		if got, ok := discord.ParseModalInteraction(modal); !ok || got != "m" {
			t.Errorf("modal = %q, %t", got, ok)
		}
		for name, ok := range map[string]bool{
			"a command as an autocomplete request": func() bool { _, ok := discord.ParseAutocompleteRequest(command); return ok }(),
			"a command as a component":             func() bool { _, ok := discord.ParseComponentInteraction(command); return ok }(),
			"a component as a modal":               func() bool { _, ok := discord.ParseModalInteraction(component); return ok }(),
			"a modal as a command":                 func() bool { _, ok := discord.ParseChatInputCommand(modal); return ok }(),
		} {
			if ok {
				t.Errorf("read %s", name)
			}
		}
	})

	t.Run("recognises a ping, and refuses a command that is not a chat input", func(t *testing.T) {
		if !discord.IsPingInteraction(decoded(t, object{"type": discord.InteractionPing})) || discord.IsPingInteraction(nil) {
			t.Error("IsPingInteraction misread the type")
		}
		userCommand := decoded(t, object{"type": discord.InteractionApplicationCommand, "data": object{"type": 2, "name": "x"}})
		if _, ok := discord.ParseChatInputCommand(userCommand); ok {
			t.Error("a user command was read as a chat input")
		}
	})

	t.Run("reads select values only as a short list of strings", func(t *testing.T) {
		long := make([]any, 26)
		for i := range long {
			long[i] = "v"
		}
		for _, tc := range []struct {
			values any
			want   []string
			ok     bool
		}{
			{[]any{"a", "b"}, []string{"a", "b"}, true},
			{[]any{}, []string{}, true},
			{[]any{"a", float64(1)}, nil, false},
			{long, nil, false},
			{"a", nil, false},
		} {
			got, ok := discord.SelectedValues(decoded(t, object{"data": object{"values": tc.values}}))
			if ok != tc.ok || !slices.Equal(got, tc.want) {
				t.Errorf("SelectedValues(%v) = %v, %t", tc.values, got, ok)
			}
		}
	})

	t.Run("reads whether a component sits on an ephemeral message", func(t *testing.T) {
		for _, tc := range []struct {
			flags any
			want  bool
		}{{64, true}, {68, true}, {4, false}, {0, false}, {"64", false}, {nil, false}} {
			payload := decoded(t, object{"message": object{"flags": tc.flags}})
			if got := discord.IsOnEphemeralMessage(payload); got != tc.want {
				t.Errorf("flags %v: got %t", tc.flags, got)
			}
		}
		if discord.IsOnEphemeralMessage(decoded(t, object{})) {
			t.Error("a payload with no message counted as ephemeral")
		}
	})
}

func TestChannelPermissions(t *testing.T) {
	otherRole := testsupport.NumberedID(12)
	member := testsupport.NumberedID(13)
	view := lib.Perm(discord.BitViewChannel)
	send := lib.Perm(discord.BitSendMessages)
	or := func(a, b *big.Int) *big.Int { return new(big.Int).Or(a, b) }
	zero := func() *big.Int { return new(big.Int) }

	role := func(id string, permissions *big.Int) discord.GuildRole {
		return discord.GuildRole{ID: id, Name: "r", Permissions: permissions, Position: 1}
	}
	channel := func(overwrites ...discord.PermissionOverwrite) discord.GuildChannel {
		return discord.GuildChannel{ID: testsupport.NumberedID(14), Name: "c", Type: 15, Overwrites: overwrites}
	}
	overwrite := func(id string, kind int, allow, deny *big.Int) discord.PermissionOverwrite {
		return discord.PermissionOverwrite{ID: id, Type: kind, Allow: allow, Deny: deny}
	}
	permissionsWith := func(roles []discord.GuildRole, forum discord.GuildChannel, memberRoleIDs ...string) *big.Int {
		return discord.ChannelPermissions(discord.ChannelAccessInput{
			GuildID: guildID, Roles: roles, Channel: forum, MemberRoleIDs: memberRoleIDs, MemberID: member,
		})
	}
	expect := func(t *testing.T, got, want *big.Int) {
		t.Helper()
		if got == nil || got.Cmp(want) != 0 {
			t.Errorf("permissions = %v, want %v", got, want)
		}
	}

	t.Run("adds the member's roles to @everyone, and is undefined without it", func(t *testing.T) {
		if got := permissionsWith([]discord.GuildRole{role(roleID, view)}, channel()); got != nil {
			t.Errorf("permissions without @everyone = %v", got)
		}
		roles := []discord.GuildRole{role(guildID, zero()), role(roleID, view), role(otherRole, send)}
		expect(t, permissionsWith(roles, channel(), roleID), view)
	})

	t.Run("applies overwrites in order: @everyone, held roles, then the member", func(t *testing.T) {
		everyone := []discord.GuildRole{role(guildID, view)}
		allowedThenDenied := []discord.PermissionOverwrite{
			overwrite(guildID, 0, send, zero()),
			overwrite(roleID, 0, zero(), send),
		}

		expect(t, permissionsWith(everyone, channel(allowedThenDenied...), roleID), view)
		expect(t, permissionsWith(everyone, channel(allowedThenDenied...)), or(view, send))
		withMember := append(slices.Clone(allowedThenDenied), overwrite(member, 1, send, zero()))
		expect(t, permissionsWith(everyone, channel(withMember...), roleID), or(view, send))
		expect(t, permissionsWith([]discord.GuildRole{role(guildID, zero())}, channel(overwrite(testsupport.NumberedID(15), 1, view, zero()))), zero())
	})

	t.Run("gives an administrator everything, and keeps high bits exact", func(t *testing.T) {
		administrator := permissionsWith(
			[]discord.GuildRole{role(guildID, zero()), role(roleID, lib.PermAdministrator())},
			channel(overwrite(guildID, 0, zero(), or(view, send))),
			roleID)
		high := or(new(big.Int).Lsh(big.NewInt(1), 54), big.NewInt(7))

		if !lib.HasPermission(administrator, or(view, send)) {
			t.Error("an administrator lacks a permission")
		}
		expect(t, permissionsWith([]discord.GuildRole{role(guildID, high)}, channel()), high)
	})

	t.Run("reads a nil permission as data that is not usable", func(t *testing.T) {
		withNilRole := []discord.GuildRole{{ID: guildID, Name: "r"}}
		withNilOverwrite := channel(discord.PermissionOverwrite{ID: guildID, Type: 0, Allow: send})
		if got := permissionsWith(withNilRole, channel()); got != nil {
			t.Errorf("a role with no permissions gave %v", got)
		}
		if got := permissionsWith([]discord.GuildRole{role(guildID, view)}, withNilOverwrite); got != nil {
			t.Errorf("an overwrite with no deny gave %v", got)
		}
	})

	t.Run("does not change the roles it reads", func(t *testing.T) {
		everyone := role(guildID, view)
		permissionsWith([]discord.GuildRole{everyone}, channel(overwrite(guildID, 0, send, zero())))
		expect(t, everyone.Permissions, view)
	})

	for _, tc := range []struct {
		label    string
		bits     *big.Int
		list     []discord.PermissionOverwrite
		expected bool
	}{
		{"the role grants it", view, nil, true},
		{"an overwrite denies it", view, []discord.PermissionOverwrite{overwrite(guildID, 0, zero(), view)}, false},
		{"an overwrite allows it", zero(), []discord.PermissionOverwrite{overwrite(guildID, 0, view, zero())}, true},
	} {
		t.Run("lets @everyone view when "+tc.label, func(t *testing.T) {
			canView, known := discord.EveryoneCanView(guildID, []discord.GuildRole{role(guildID, tc.bits)}, channel(tc.list...))
			if !known || canView != tc.expected {
				t.Errorf("canView = %t, known = %t, want %t", canView, known, tc.expected)
			}
			if _, known := discord.EveryoneCanView(guildID, nil, channel()); known {
				t.Error("an answer was given without the @everyone role")
			}
		})
	}
}
