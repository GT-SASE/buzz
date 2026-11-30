package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The message that follows a finished step: what it says and whom it pings, and the
// hand-offs a done step is still owed when its post or forum comes back.
//
// ports: sites/discord-bot/src/events/overview.test.ts describe("handoffMessage"), and
// retryHandoffs from test/db/event-workflow-commands.test.ts.

// sentMessage is what Discord would be sent for a message: its text and its mentions.
func sentMessage(t testing.TB, input discord.MessageInput) (content string, mentions obj) {
	t.Helper()
	body, err := discord.NewChannelMessage(input)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Content         string `json:"content"`
		AllowedMentions obj    `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(body.JSON(), &wire); err != nil {
		t.Fatal(err)
	}
	return wire.Content, wire.AllowedMentions
}

func TestHandoffMessage(t *testing.T) {
	t.Parallel()
	treasury, marketing := testsupport.FakeID(), testsupport.FakeID()
	config := func(change func(*bot.GuildConfig)) *bot.GuildConfig {
		c := &bot.GuildConfig{GuildID: guildID, TreasuryRoleID: &treasury, MarketingRoleID: &marketing}
		if change != nil {
			change(c)
		}
		return c
	}
	fall := bot.DiscordBotEvent{Name: "Fall Social"}
	noPings := obj{"parse": []any{}, "users": []any{}}

	// ports: handoffMessage "pings only Treasury for Budget Sheet and only Marketing for Engage"
	t.Run("pings only Treasury for Budget Sheet and only Marketing for Engage", func(t *testing.T) {
		t.Parallel()
		sheet, err := handoffMessage(config(nil), fall, bot.DiscordBotEventStepKindBudgetSheet)
		if err != nil {
			t.Fatal(err)
		}
		content, mentions := sentMessage(t, sheet)
		requireEqual(t, content, "<@&"+treasury+"> Budget Sheet for **Fall Social** is done.")
		requireEqual(t, mentions, obj{"parse": []any{}, "users": []any{}, "roles": []any{treasury}})

		engage, err := handoffMessage(config(nil), fall, bot.DiscordBotEventStepKindEngagePost)
		if err != nil {
			t.Fatal(err)
		}
		content, mentions = sentMessage(t, engage)
		requireEqual(t, content, "<@&"+marketing+"> Engage post for **Fall Social** is up.")
		requireEqual(t, mentions, obj{"parse": []any{}, "users": []any{}, "roles": []any{marketing}})
		if told := toldText(bot.DiscordBotEventStepKindBudgetSheet, config(nil)).String(); !strings.HasPrefix(told, "I let the ") {
			t.Errorf("told %q", told)
		}
	})

	// ports: handoffMessage "only notes that the budget is approved, pinging nobody"
	t.Run("only notes that the budget is approved, pinging nobody", func(t *testing.T) {
		t.Parallel()
		input, err := handoffMessage(config(nil), fall, bot.DiscordBotEventStepKindBudgetApproved)
		if err != nil {
			t.Fatal(err)
		}
		content, mentions := sentMessage(t, input)
		requireEqual(t, content, "The budget for **Fall Social** is approved.")
		requireEqual(t, mentions, noPings)
		requireEqual(t, toldText(bot.DiscordBotEventStepKindBudgetApproved, config(nil)).String(), "I said so in the event's post.")
	})

	// ports: handoffMessage "pings nobody for %s and says to choose the %s role when it is unset"
	for _, c := range []struct {
		name   string
		kind   bot.DiscordBotEventStepKind
		role   string
		change func(*bot.GuildConfig)
	}{
		{"budget_sheet", bot.DiscordBotEventStepKindBudgetSheet, "Treasury Committee", func(c *bot.GuildConfig) { c.TreasuryRoleID = nil }},
		// @everyone is never a role to ping.
		{"engage_post", bot.DiscordBotEventStepKindEngagePost, "Marketing Committee", func(c *bot.GuildConfig) { c.MarketingRoleID = &guildID }},
	} {
		t.Run("pings nobody for "+c.name+" and says to choose the role when it is unset", func(t *testing.T) {
			t.Parallel()
			unset := config(c.change)

			input, err := handoffMessage(unset, fall, c.kind)
			if err != nil {
				t.Fatal(err)
			}

			content, mentions := sentMessage(t, input)
			requireContains(t, content, "Run /setup to choose the "+c.role+" role")
			requireEqual(t, mentions, noPings)
			requireContains(t, toldText(c.kind, unset).String(), "so nobody was pinged")
		})
	}

	// ports: handoffMessage "keeps a hostile event name inert"
	t.Run("keeps a hostile event name inert", func(t *testing.T) {
		t.Parallel()
		hostile := bot.DiscordBotEvent{Name: "@everyone <@&1> **x**"}

		input, err := handoffMessage(config(nil), hostile, bot.DiscordBotEventStepKindBudgetSheet)
		if err != nil {
			t.Fatal(err)
		}

		content, _ := sentMessage(t, input)
		name := content[strings.Index(content, "**")+2 : len(content)-len(" is done.")]
		if testsupport.HasLiveSyntax(name[:len(name)-2]) {
			t.Errorf("the name %q is live", name)
		}
		requireEqual(t, input.MentionRoleIDs, []string{treasury})
		requireEqual(t, input.RoleGuildID, guildID)
		requireEqual(t, len(input.MentionUserIDs), 0)
	})
}

// workflowContext is what a Finish step reads for an event world: its guild's settings,
// as the router loads them.
func (w *eventWorld) workflowContext() *FinishContext {
	w.t.Helper()
	fc := w.finishContext()
	config, err := w.store.GetGuildConfig(w.t.Context(), guildID)
	if err != nil || config == nil {
		w.t.Fatalf("the guild's settings: %v, %v", config, err)
	}
	fc.Config = config
	return fc
}

// retry runs the hand-offs the event is owed, from the row as it is now.
func (w *eventWorld) retry(eventID string) {
	w.t.Helper()
	event, err := w.store.GetEvent(w.t.Context(), guildID, eventID)
	if err != nil || event == nil {
		w.t.Fatalf("event %s: %v, %v", eventID, event, err)
	}
	(eventPosts{}).RetryHandoffs(w.t.Context(), w.workflowContext(), *event)
}

func TestRetryHandoffs(t *testing.T) {
	t.Parallel()
	// A click names the event by ID, so the thread and message here are only what the
	// click's payload carries.
	unposted := func(w *eventWorld) wfEvent {
		return wfEvent{id: w.addEvent(eventSeed{}), thread: testsupport.FakeID(), message: testsupport.FakeID()}
	}
	givePost := func(w *eventWorld, ev wfEvent) {
		w.exec(`UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1`, ev.id, ev.thread)
	}

	t.Run("sends the hand-off a done step is owed once the event has a post, and only once", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := unposted(w)

		w.click(events.StepButtonBudgetSheet, ev, wfOfficer())
		requireContains(t, w.reply(), "Marked Budget Sheet done for **Fall Social**.",
			"This event has no post I can use right now, so nobody was told yet. Once it has one again through /event link, they are told there.")
		if w.stepRows(ev.id)["budget_sheet"].claimed {
			t.Fatal("the hand-off was claimed with nowhere to send it")
		}
		givePost(w, ev)

		w.retry(ev.id)
		w.retry(ev.id)

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "<@&"+wfTreasury+"> Budget Sheet for **Fall Social** is done." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], nil, []string{wfTreasury})
		if step := w.stepRows(ev.id)["budget_sheet"]; !step.claimed || !step.sent {
			t.Errorf("step %+v", step)
		}
	})

	t.Run("waits for the forum to be managed again", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.setForumStatus(theForum, "removed")

		w.click(events.StepButtonEngagePost, ev, wfOfficer())
		requireContains(t, w.reply(), "This event's forum is not one I manage right now, so nobody was told yet. Once it is added back with /config, they are told in the event's post.")
		w.retry(ev.id)
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 0)
		w.setForumStatus(theForum, "active")
		w.retry(ev.id)

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "<@&"+wfMarketing+"> Engage post for **Fall Social** is up." {
			t.Fatalf("posted %+v", sent)
		}
	})

	t.Run("does not ask Treasury to look at a sheet once the budget is approved, but notes the approval", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindBudgetSheet)
		w.finish(ev, bot.DiscordBotEventStepKindBudgetApproved)

		w.retry(ev.id)

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "The budget for **Fall Social** is approved." {
			t.Fatalf("posted %+v", sent)
		}
		if w.stepRows(ev.id)["budget_sheet"].claimed {
			t.Error("the Budget Sheet hand-off was claimed")
		}
	})

	t.Run("sends nothing for a closed event", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindEngagePost)
		w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, ev.id)

		w.retry(ev.id)

		requireEqual(t, len(w.ed.posts()), 0)
	})
}
