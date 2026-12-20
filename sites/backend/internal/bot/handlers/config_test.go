package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ports: sites/discord-bot/test/db/config-command.test.ts

var (
	viewBit          = lib.Perm(discord.BitViewChannel)
	sendBit          = lib.Perm(discord.BitSendMessages)
	sendInThreadsBit = lib.Perm(discord.BitSendMessagesInThreads)
	allNeeded        = new(big.Int).Or(new(big.Int).Or(viewBit, sendBit), sendInThreadsBit)

	theForum    = testsupport.FakeID()
	newForum    = testsupport.FakeID()
	textChannel = testsupport.FakeID()
	botRole     = testsupport.FakeID()
	eboardID    = testsupport.FakeID()
)

// privateForum is a private forum where the bot's own role has been granted what it needs.
func privateForum(id string, overwrites ...discord.PermissionOverwrite) discord.GuildChannel {
	if overwrites == nil {
		overwrites = []discord.PermissionOverwrite{
			{ID: guildID, Type: 0, Allow: new(big.Int), Deny: viewBit},
			{ID: botRole, Type: 0, Allow: allNeeded, Deny: new(big.Int)},
		}
	}
	return discord.GuildChannel{ID: id, Name: "events", Type: discord.ChannelGuildForum, Overwrites: overwrites}
}

func configData(overrides func(*fakeData)) fakeData {
	data := fakeData{
		roles:      []discord.GuildRole{role(guildID, "Role", viewBit, 1, false), role(botRole, "Role", nil, 1, false)},
		channels:   []discord.GuildChannel{privateForum(theForum), privateForum(newForum), func() discord.GuildChannel { c := privateForum(textChannel); c.Type = 0; return c }()},
		botRoleIDs: []string{botRole},
	}
	if overrides != nil {
		overrides(&data)
	}
	return data
}

type configWorld struct {
	*world
	router *Router
	posts  *fakePosts
}

// newConfigWorld is a guild that has run /setup, with the one managed forum, and a
// Discord that lists it.
func newConfigWorld(t *testing.T, config *configRow, forums map[string]string, data fakeData) *configWorld {
	t.Helper()
	return configWorldOn(t, newWorld(t, data), config, forums)
}

// configWorldOn is newConfigWorld on a world the caller built, which a test that sets
// the environment makes with buildWorld because it cannot run in parallel.
func configWorldOn(t *testing.T, w *world, config *configRow, forums map[string]string) *configWorld {
	t.Helper()
	if config != nil {
		w.setConfig(config)
		for id, status := range forums {
			w.addChannel(id, status)
		}
	}
	router, _ := registry(t)
	posts := &fakePosts{}
	w.deps.Posts = posts
	return &configWorld{world: w, router: router, posts: posts}
}

func defaultForums() map[string]string { return map[string]string{theForum: "active"} }

func (w *configWorld) panel(payload obj) ran { return w.run(w.router, payload) }

// fakePosts records the posts it was asked to redraw.
type fakePosts struct {
	mu       sync.Mutex
	redrawn  []string
	handoffs []string
	updated  bool
}

func (f *fakePosts) RefreshOverview(_ context.Context, _ *FinishContext, event bot.DiscordBotEvent) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.redrawn = append(f.redrawn, event.ID)
	return f.updated
}

func (f *fakePosts) RetryHandoffs(_ context.Context, _ *FinishContext, event bot.DiscordBotEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handoffs = append(f.handoffs, event.ID)
}

func componentsOf(e edit) []obj {
	var all []obj
	for _, row := range e.Components {
		inner, _ := row.(obj)["components"].([]any)
		for _, c := range inner {
			all = append(all, c.(obj))
		}
	}
	return all
}

func customIDs(e edit) []string {
	var ids []string
	for _, c := range componentsOf(e) {
		id, _ := c["custom_id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func addPayload(channelID string, fields obj, version int, channel obj) obj {
	if channel == nil {
		channel = obj{"id": channelID, "type": 15}
	}
	return componentPayload(fmt.Sprintf("config.add:%d", version), fields, obj{
		"component_type": discord.ComponentChannelSelect, "values": []any{channelID},
		"resolved": obj{"channels": obj{channelID: channel}},
	})
}

func removePayload(channelID any, fields obj, version int) obj {
	return componentPayload(fmt.Sprintf("config.remove:%d", version), fields, obj{
		"component_type": discord.ComponentStringSelect, "values": []any{channelID},
	})
}

func boundConfig() configRow {
	c := defaultConfig()
	officerID, committee, treasury, marketing := testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID()
	c.officer, c.admin = officerID, eboardID
	c.eboard, c.committee, c.treasury, c.mk = &eboardID, &committee, &treasury, &marketing
	return c
}

// seedChange puts an audit row in, as the superuser.
func (w *world) seedChange(actor, action string, oldValues, newValues any, createdAt string) {
	w.t.Helper()
	encode := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			w.t.Fatal(err)
		}
		return string(b)
	}
	w.exec(`INSERT INTO discord_bot.config_audit (guild_id, actor_id, action, old_values, new_values, version_after, created_at)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, 2, $6::timestamptz)`,
		guildID, actor, action, encode(oldValues), encode(newValues), createdAt)
}

func (w *world) seedOpenTasks(channelID string, n int) {
	w.t.Helper()
	var eventID string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
		VALUES ($1, $2, 'General meeting', '2099-01-15', $3) RETURNING id::text`, guildID, channelID, testsupport.FakeID()).Scan(&eventID); err != nil {
		w.t.Fatal(err)
	}
	w.exec(`INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		SELECT $1::uuid, $2, $3, 'Book the room', '2099-01-10', $3 FROM generate_series(1, $4)`, eventID, guildID, testsupport.FakeID(), n)
}

func settingsChange(forums ...string) (any, any) {
	return obj{"reminders_enabled": true, "active_channel_ids": []string{}},
		obj{"reminders_enabled": true, "active_channel_ids": forums}
}

func TestConfigCommand(t *testing.T) {
	t.Run("defers privately and draws the panel for the bound admin role", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		got := w.panel(commandPayload("config", obj{"member": adminMember}, nil))

		requireEqual(t, got.reply, obj{
			"type": float64(discord.ResponseDeferredChannelMessageWithSource),
			"data": obj{"flags": float64(discord.MessageFlagEphemeral)},
		})
		edit := w.discord.all()[0]
		if !strings.Contains(edit.Content, "Reminders: **on**") || !strings.Contains(edit.Content, "<#"+theForum+">") {
			t.Errorf("content = %s", edit.Content)
		}
		requireEqual(t, customIDs(edit), []string{"config.add:3", "config.reminders-off:3", "config.view", "config.remove:3"})
	})

	for name, who := range map[string]obj{"a member": plainMember, "an officer": officer} {
		t.Run("refuses "+name+" with the fixed reply", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

			got := w.panel(commandPayload("config", obj{"member": who}, nil))

			if got.content() != lib.RefusedMessage || got.deferred || len(w.discord.all()) != 0 {
				t.Fatalf("content %q, deferred %v, edits %v", got.content(), got.deferred, w.discord.all())
			}
		})
	}

	t.Run("says the server is not set up to an administrator before setup", func(t *testing.T) {
		w := newConfigWorld(t, nil, nil, configData(nil))

		got := w.panel(commandPayload("config", obj{"member": administrator}, nil))

		if got.content() != wantNotReady || got.deferred || len(w.discord.all()) != 0 {
			t.Fatalf("content %q, deferred %v", got.content(), got.deferred)
		}
	})
}

func TestConfigWhatDiscordSaysAboutAManagedForum(t *testing.T) {
	t.Run("warns when @everyone can view it", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(func(d *fakeData) {
			d.channels = []discord.GuildChannel{privateForum(theForum, []discord.PermissionOverwrite{}...)}
			d.channels[0].Overwrites = nil
		}))

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		if !strings.Contains(edit.Content, "<#"+theForum+">: \\@everyone can view this forum") {
			t.Errorf("content = %s", edit.Content)
		}
		requireEqual(t, edit.AllowedMentions, obj{"parse": []any{}, "users": []any{}})
	})

	t.Run("keeps working when a managed forum was deleted, and offers its removal", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(func(d *fakeData) { d.channels = nil }))

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		if !strings.Contains(edit.Content, "<#"+theForum+">: deleted from Discord") {
			t.Errorf("content = %s", edit.Content)
		}
		remove := componentsOf(edit)[len(componentsOf(edit))-1]
		requireEqual(t, remove["options"], []any{obj{"label": "Forum " + theForum, "value": theForum}})
	})

	t.Run("shows a channel name only as a harmless select label", func(t *testing.T) {
		name := "@everyone <@&123> [click](https://evil.example) " + string(rune(0x202e)) + "evil"
		w := newConfigWorld(t, configured(), defaultForums(), configData(func(d *fakeData) {
			d.channels = []discord.GuildChannel{privateForum(theForum)}
			d.channels[0].Name = name
		}))

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		options := componentsOf(edit)[len(componentsOf(edit))-1]["options"].([]any)
		label := options[0].(obj)["label"].(string)
		if regexp.MustCompile(`[@<>\[\]:/.\x{202e}]`).MatchString(label) || strings.Contains(edit.Content, "evil") {
			t.Errorf("label %q, content %s", label, edit.Content)
		}
	})

	t.Run("stays within Discord's limits with hundreds of forums", func(t *testing.T) {
		w := newConfigWorld(t, configured(), nil, configData(func(d *fakeData) { d.channels = nil }))
		w.exec(`INSERT INTO discord_bot.managed_channels (guild_id, channel_id)
			SELECT $1, (300000000000000000 + n)::text FROM generate_series(1, 300) AS n`, guildID)

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		options := componentsOf(edit)[len(componentsOf(edit))-1]["options"].([]any)
		if !strings.Contains(edit.Content, "And 285 more.") || safetext.TextLength(edit.Content) > 2000 || len(options) != 25 {
			t.Errorf("content = %s (%d units), %d options", edit.Content, safetext.TextLength(edit.Content), len(options))
		}
	})
}

func TestConfigTheRoles(t *testing.T) {
	t.Run("shows all five bound roles as mentions that ping nobody, with E-board as admin", func(t *testing.T) {
		config := boundConfig()
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		want := strings.Join([]string{
			"**Roles**",
			"E-board (also admin): <@&" + *config.eboard + ">",
			"Events Directors: <@&" + config.officer + ">",
			"Events Committee: <@&" + *config.committee + ">",
			"Treasury Committee: <@&" + *config.treasury + ">",
			"Marketing Committee: <@&" + *config.mk + ">",
		}, "\n")
		if strings.Contains(edit.Content, "Admin:") || !strings.Contains(edit.Content, want) || strings.Contains(edit.Content, "Run /setup") {
			t.Errorf("content = %s", edit.Content)
		}
		requireEqual(t, edit.AllowedMentions, obj{"parse": []any{}, "users": []any{}})
	})

	t.Run("says to run /setup when treasury_role_id is unset", func(t *testing.T) {
		config := boundConfig()
		config.treasury = nil
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(commandPayload("config", nil, nil))

		content := w.discord.all()[0].Content
		if !strings.Contains(content, "Treasury Committee: Run /setup to choose the Treasury Committee role.") || strings.Count(content, "Run /setup") != 1 {
			t.Errorf("content = %s", content)
		}
	})

	t.Run("shows an older admin role that is not E-board on its own line", func(t *testing.T) {
		config := boundConfig()
		config.admin = adminRole
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(commandPayload("config", nil, nil))

		content := w.discord.all()[0].Content
		if !strings.Contains(content, "Admin: <@&"+adminRole+">\nE-board: <@&"+eboardID+">") {
			t.Errorf("content = %s", content)
		}
	})
}

func TestConfigTheLastChanges(t *testing.T) {
	t.Run("names the actor by mention, without pinging", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
		actor := testsupport.FakeID()
		before, after := settingsChange(theForum)
		w.seedChange(actor, "settings", before, after, "2030-01-02T03:04:05Z")

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		if !strings.Contains(edit.Content, "<@"+actor+">: added <#"+theForum+">") || !strings.Contains(edit.Content, "2030\\-01\\-02") {
			t.Errorf("content = %s", edit.Content)
		}
		requireEqual(t, edit.AllowedMentions, obj{"parse": []any{}, "users": []any{}})
	})

	bound := boundConfig()
	unbound := obj{
		"officer_role_id": bound.officer, "admin_role_id": eboardID, "eboard_role_id": nil,
		"events_committee_role_id": *bound.committee, "treasury_role_id": nil, "marketing_role_id": *bound.mk,
	}
	rebound := obj{
		"officer_role_id": bound.officer, "admin_role_id": eboardID, "eboard_role_id": eboardID,
		"events_committee_role_id": *bound.committee, "treasury_role_id": *bound.treasury, "marketing_role_id": *bound.mk,
	}
	for _, tt := range []struct {
		name                 string
		action               string
		oldValues, newValues any
		text                 string
	}{
		{"several changed roles, including the four added later", "role_bindings", unbound, rebound, "changed the roles: E-board, Treasury Committee"},
		{"reminders off", "settings", obj{"reminders_enabled": true}, obj{"reminders_enabled": false}, "turned reminders off"},
	} {
		t.Run("describes "+tt.name, func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
			w.seedChange(testsupport.FakeID(), tt.action, tt.oldValues, tt.newValues, "2030-01-02T03:04:05Z")

			w.panel(commandPayload("config", nil, nil))

			if content := w.discord.all()[0].Content; !strings.Contains(content, tt.text) {
				t.Errorf("content = %s", content)
			}
		})
	}

	t.Run("renders no text from stored values", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
		w.seedChange(testsupport.FakeID(), "settings",
			obj{"active_channel_ids": []any{"canary", 1}},
			obj{
				"active_channel_ids": []any{"<@&canary>"}, "added_channel_ids": []any{"<@&canary>"},
				"removed_channel_ids": "canary", "reminders_enabled": true, "canary": "canary",
			}, "2030-01-02T03:04:05Z")

		w.panel(commandPayload("config", nil, nil))

		if content := w.discord.all()[0].Content; strings.Contains(content, "canary") {
			t.Errorf("content = %s", content)
		}
	})
}

func TestConfigReplays(t *testing.T) {
	for name, click := range map[string]func() obj{
		"reminders off": func() obj { return componentPayload("config.reminders-off:3", nil, nil) },
		"add":           func() obj { return addPayload(newForum, nil, 3, nil) },
	} {
		t.Run("gives a replayed "+name+" no second write", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
			payload := click()

			w.panel(payload)
			w.panel(payload)

			if w.claims() != 1 || w.settingsSaves() != 1 || len(w.discord.all()) != 1 {
				t.Fatalf("claims %d, saves %d, edits %d, want 1 each", w.claims(), w.settingsSaves(), len(w.discord.all()))
			}
		})
	}
}

func TestEveryButtonAndSelectOnThePanel(t *testing.T) {
	for name, click := range map[string]func() obj{
		"Refresh":       func() obj { return componentPayload("config.view", nil, nil) },
		"Reminders on":  func() obj { return componentPayload("config.reminders-on:3", nil, nil) },
		"Reminders off": func() obj { return componentPayload("config.reminders-off:3", nil, nil) },
		"Add":           func() obj { return addPayload(newForum, nil, 3, nil) },
		"Remove":        func() obj { return removePayload(theForum, nil, 3) },
		"Remove it":     func() obj { return componentPayload("config.remove-yes:3:"+theForum, nil, nil) },
	} {
		t.Run(name+" refuses a non-admin holding a copied panel, and an admin on a public message", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

			copied := w.panel(with(click(), obj{"member": plainMember}))
			onPublic := w.panel(with(click(), obj{"message": obj{"flags": 0}}))

			for _, got := range []ran{copied, onPublic} {
				if got.content() != lib.RefusedMessage || got.reply["data"].(obj)["flags"] != ephemeralFlags {
					t.Fatalf("reply = %v", got.reply)
				}
			}
			if len(w.discord.all()) != 0 || w.settingsSaves() != 0 || w.claims() != 0 {
				t.Fatalf("edits %d, saves %d, claims %d", len(w.discord.all()), w.settingsSaves(), w.claims())
			}
		})
	}
}

func TestConfigReminders(t *testing.T) {
	now := time.Date(2026, time.November, 3, 12, 0, 0, 0, time.UTC)
	runAt := fmt.Sprintf("<t:%d:t>", time.Date(2026, time.November, 3, slotStartHourUTC, 0, 0, 0, time.UTC).Unix())
	off := func() *configRow { c := defaultConfig(); c.reminders = false; return &c }

	t.Run("says while they are off that turning them on waits for the next day's run", func(t *testing.T) {
		w := newConfigWorld(t, off(), defaultForums(), configData(nil))
		w.deps.Now = func() time.Time { return now }

		w.panel(commandPayload("config", nil, nil))

		edit := w.discord.all()[0]
		ids := customIDs(edit)
		if !strings.Contains(edit.Content, "Reminders: **off**") || !slices.Contains(ids, "config.reminders-on:3") || slices.Contains(ids, "config.reminders-off:3") ||
			!strings.Contains(edit.Content, "Turning them on after the day's run (around "+runAt+") does not reopen it: they resume with the next day's run.") {
			t.Errorf("content = %s, ids %v", edit.Content, ids)
		}
	})

	t.Run("says when turning them on takes effect", func(t *testing.T) {
		w := newConfigWorld(t, off(), defaultForums(), configData(nil))
		w.deps.Now = func() time.Time { return now }

		w.panel(componentPayload("config.reminders-on:3", nil, nil))

		if content := w.discord.all()[0].Content; !strings.Contains(content, "If the day's run (around "+runAt+") has already happened, they resume with the next day's run.") {
			t.Errorf("content = %s", content)
		}
	})

	for _, tt := range []struct {
		customID string
		value    bool
		text     string
	}{
		{"config.reminders-off:3", false, "Reminders are off"},
		{"config.reminders-on:3", true, "Reminders are on"},
	} {
		t.Run(tt.customID+" sets it through the versioned function", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

			w.panel(componentPayload(tt.customID, nil, nil))

			edit := w.discord.all()[0]
			config := w.config()
			requireEqual(t, w.changes(), []string{memberID + " settings"})
			if config.version != 4 || config.reminders != tt.value || !strings.Contains(edit.Content, tt.text) || !slices.Contains(customIDs(edit), "config.add:4") {
				t.Fatalf("config %+v, edit %+v", config, edit)
			}
		})
	}

	t.Run("lets only one of two panels shown at the same version save", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		w.runTogether(w.router, addPayload(newForum, nil, 3, nil), componentPayload("config.reminders-off:3", nil, nil))

		stale := 0
		for _, e := range w.discord.all() {
			if strings.Contains(e.Content, "nothing was saved") {
				stale++
			}
		}
		if w.config().version != 4 || w.settingsSaves() != 1 || stale != 1 {
			t.Fatalf("version %d, saves %d, stale panels %d, want 4, 1, 1", w.config().version, w.settingsSaves(), stale)
		}
	})

	t.Run("refuses a stale version and redraws with the current one", func(t *testing.T) {
		config := defaultConfig()
		config.version = 5
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(componentPayload("config.reminders-off:3", nil, nil))

		edit := w.discord.all()[0]
		if !w.config().reminders || !strings.Contains(edit.Content, "nothing was saved") || !slices.Contains(customIDs(edit), "config.reminders-off:5") {
			t.Fatalf("edit = %+v", edit)
		}
	})
}

func TestConfigAddingAForum(t *testing.T) {
	t.Run("adds it, with the guild and actor from the payload and the version from the custom_id", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		w.panel(addPayload(newForum, nil, 3, nil))

		requireEqual(t, w.changes(), []string{memberID + " settings"})
		if _, added := w.channelStatuses()[newForum]; !added || w.config().version != 4 || !strings.Contains(w.discord.all()[0].Content, "Added <#"+newForum+">.") {
			t.Fatalf("statuses %v, edit %q", w.channelStatuses(), w.discord.all()[0].Content)
		}
	})

	t.Run("answers already managed for an active forum, without writing", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		w.panel(addPayload(theForum, nil, 3, nil))

		edit := w.discord.all()[0]
		if w.settingsSaves() != 0 || !strings.Contains(edit.Content, "<#"+theForum+"> is already managed") || !slices.Contains(customIDs(edit), "config.add:3") {
			t.Fatalf("edit = %+v", edit)
		}
	})

	for _, tt := range []struct {
		name    string
		payload func() obj
	}{
		{"a text channel in resolved", func() obj { return addPayload(textChannel, nil, 3, obj{"id": textChannel, "type": 0}) }},
		{"two channels at once", func() obj {
			return componentPayload("config.add:3", nil, obj{
				"component_type": discord.ComponentChannelSelect, "values": []any{newForum, theForum},
				"resolved": obj{"channels": obj{newForum: obj{"id": newForum, "type": 15}, theForum: obj{"id": theForum, "type": 15}}},
			})
		}},
	} {
		t.Run("refuses "+tt.name+", with no write", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

			w.panel(tt.payload())

			edit := w.discord.all()[0]
			if w.settingsSaves() != 0 || !strings.Contains(edit.Content, "not a forum") || !slices.Contains(customIDs(edit), "config.add:3") {
				t.Fatalf("edit = %+v", edit)
			}
		})
	}

	t.Run("names each of the bot's permissions missing in the forum, from its overwrites", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(func(d *fakeData) {
			d.channels = []discord.GuildChannel{privateForum(newForum,
				discord.PermissionOverwrite{ID: guildID, Type: 0, Allow: new(big.Int), Deny: viewBit},
				discord.PermissionOverwrite{ID: botRole, Type: 0, Allow: viewBit, Deny: new(big.Int)})}
		}))

		w.panel(addPayload(newForum, nil, 3, nil))

		if got := w.discord.all()[0].Content; w.settingsSaves() != 0 || !strings.Contains(got, "missing these permissions in that forum: Send Messages, Send Messages in Threads.") {
			t.Fatalf("content = %s", got)
		}
	})

	for name, data := range map[string]func(*fakeData){
		"the channel list":        func(d *fakeData) { d.channelsFail = true },
		"the bot's member record": func(d *fakeData) { d.botRoleIDsFail = true },
	} {
		t.Run("cannot check, and writes nothing, if "+name+" can't be read", func(t *testing.T) {
			w := newConfigWorld(t, configured(), defaultForums(), configData(data))

			w.panel(addPayload(newForum, nil, 3, nil))

			if got := w.discord.all()[0].Content; w.settingsSaves() != 0 || !strings.Contains(got, "would not confirm") {
				t.Fatalf("content = %s", got)
			}
		})
	}

	t.Run("refuses a stale version and redraws", func(t *testing.T) {
		config := defaultConfig()
		config.version = 5
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(addPayload(newForum, nil, 3, nil))

		edit := w.discord.all()[0]
		if _, added := w.channelStatuses()[newForum]; added || !strings.Contains(edit.Content, "nothing was saved") || !slices.Contains(customIDs(edit), "config.add:5") {
			t.Fatalf("edit = %+v", edit)
		}
	})

	t.Run("says it may have saved when the write fails for another reason", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
		w.breakWrite("config_audit")

		w.panel(addPayload(newForum, nil, 3, nil))

		if got := w.discord.all()[0].Content; !strings.Contains(got, "may or may not have been saved") {
			t.Fatalf("content = %s", got)
		}
	})
}

func TestConfigRemovingAForum(t *testing.T) {
	t.Run("warns with the open-task count and writes nothing on the first click", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
		w.seedOpenTasks(theForum, 7)

		w.panel(removePayload(theForum, nil, 3))

		edit := w.discord.all()[0]
		if !strings.Contains(edit.Content, "7 open task(s)") || !strings.Contains(edit.Content, "stop posting") ||
			w.settingsSaves() != 0 || w.claims() != 0 || w.channelStatuses()[theForum] != "active" {
			t.Fatalf("edit = %+v", edit)
		}
		requireEqual(t, customIDs(edit), []string{"config.remove-yes:3:" + theForum, "config.view"})
	})

	t.Run("removes it on the second click, keeping its tasks", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))
		w.seedOpenTasks(theForum, 2)

		w.panel(componentPayload("config.remove-yes:3:"+theForum, nil, nil))

		edit := w.discord.all()[0]
		requireEqual(t, w.changes(), []string{memberID + " settings"})
		if w.config().version != 4 || w.channelStatuses()[theForum] != "removed" ||
			!strings.Contains(edit.Content, "Removed <#"+theForum+">.") || !strings.Contains(edit.Content, "adding it again resumes") ||
			w.count(`SELECT count(*)::int FROM discord_bot.tasks WHERE status = 'open' AND deleted_at IS NULL`) != 2 {
			t.Fatalf("edit = %+v", edit)
		}
	})

	t.Run("says so if another click already removed it", func(t *testing.T) {
		w := newConfigWorld(t, configured(), map[string]string{theForum: "removed"}, configData(nil))

		w.panel(componentPayload("config.remove-yes:3:"+theForum, nil, nil))

		if got := w.discord.all()[0].Content; !strings.Contains(got, "no longer possible") {
			t.Fatalf("content = %s", got)
		}
	})

	t.Run("answers that a forum that is not managed is not managed", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		w.panel(removePayload(newForum, nil, 3))

		if got := w.discord.all()[0].Content; !strings.Contains(got, "That forum is not managed, so nothing was changed.") {
			t.Fatalf("content = %s", got)
		}
	})

	t.Run("redraws the panel when the version it carried is old", func(t *testing.T) {
		config := defaultConfig()
		config.version = 5
		w := newConfigWorld(t, &config, defaultForums(), configData(nil))

		w.panel(removePayload(theForum, nil, 3))

		if got := w.discord.all()[0].Content; !strings.Contains(got, "nothing was saved") {
			t.Fatalf("content = %s", got)
		}
	})
}

// eventRow is an event with a post, as the events table holds it.
func (w *world) seedEvent(channelID, status string) string {
	w.t.Helper()
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events
		(guild_id, channel_id, name, event_date, thread_id, overview_message_id, status, thread_status, created_by)
		VALUES ($1, $2, 'General meeting', '2030-01-15', $3, $4, $5::discord_bot.event_status, 'active', $6) RETURNING id::text`,
		guildID, channelID, testsupport.FakeID(), testsupport.FakeID(), status, testsupport.FakeID()).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestConfigAddingAForumBack(t *testing.T) {
	t.Run("redraws a closed event's post and says so", func(t *testing.T) {
		w := newConfigWorld(t, configured(), map[string]string{theForum: "removed"}, configData(nil))
		closed := w.seedEvent(theForum, "closed")
		w.posts.updated = true

		w.panel(addPayload(theForum, nil, 3, nil))

		edit := w.discord.all()[0]
		requireEqual(t, w.posts.redrawn, []string{closed})
		if w.channelStatuses()[theForum] != "active" || len(w.posts.handoffs) != 0 ||
			!strings.Contains(edit.Content, "Added <#"+theForum+">. Its 1 event post(s) are up to date.") {
			t.Fatalf("statuses %v, handoffs %v, edit %q", w.channelStatuses(), w.posts.handoffs, edit.Content)
		}
	})

	t.Run("sends the hand-offs an active event is owed, and says how far it got", func(t *testing.T) {
		w := newConfigWorld(t, configured(), map[string]string{theForum: "removed"}, configData(nil))
		active := w.seedEvent(theForum, "active")
		w.seedEvent(theForum, "closed")

		w.panel(addPayload(theForum, nil, 3, nil))

		requireEqual(t, w.posts.handoffs, []string{active})
		if got := w.discord.all()[0].Content; !strings.Contains(got, "Added <#"+theForum+">. Updated 0 of its event posts. 2 could not be updated.") {
			t.Fatalf("content = %s", got)
		}
	})

	t.Run("says the posts could not be checked when it cannot list them", func(t *testing.T) {
		w := newConfigWorld(t, configured(), map[string]string{theForum: "removed"}, configData(nil))
		w.seedEvent(theForum, "closed")
		w.breakRead("events")

		w.panel(addPayload(theForum, nil, 3, nil))

		got := w.discord.all()[0].Content
		if !strings.Contains(got, "Its event posts could not be checked, so some may be out of date.") || w.channelStatuses()[theForum] != "active" {
			t.Fatalf("content = %s", got)
		}
	})

	t.Run("adds a forum it has no row for without looking for posts", func(t *testing.T) {
		w := newConfigWorld(t, configured(), defaultForums(), configData(nil))

		w.panel(addPayload(newForum, nil, 3, nil))

		if len(w.posts.redrawn) != 0 || !strings.Contains(w.discord.all()[0].Content, "Added <#"+newForum+">.") {
			t.Fatalf("redrawn %v, edit %q", w.posts.redrawn, w.discord.all()[0].Content)
		}
	})
}
