package handlers

import (
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The event workflow from the router down to a real schema: /event assign, unassign,
// pickup and undo, the overview's buttons, and the ping each finished step sends. Each case
// here is a case of the TypeScript's tests, which ran on PGlite: they say which in their
// `ports:` lines. The create-time pieces are in event_owners_test.go, and the hand-offs on
// their own in event_handoff_test.go.
//
// ports: sites/discord-bot/test/db/event-workflow-commands.test.ts and task-notices.test.ts.

var (
	wfTreasury  = testsupport.FakeID()
	wfMarketing = testsupport.FakeID()
)

func wfPtr[T any](v T) *T { return &v }

func wfOfficer() obj                      { return officerOf(testsupport.FakeID()) }
func wfPlain() obj                        { return plainOf(testsupport.FakeID()) }
func wfTreasurer(id string) obj           { return member(id, []string{wfTreasury}, "0") }
func wfMarketer(id string) obj            { return member(id, []string{wfMarketing}, "0") }
func wfUser(name, id string) obj          { return obj{"name": name, "type": discord.OptionUser, "value": id} }
func wfFreshTreasurer() obj               { return wfTreasurer(testsupport.FakeID()) }
func wfButtonID(prefix, id string) string { return prefix + ":" + id }

// bindCommittees sets the Treasury and Marketing roles that hand-offs ping, either of
// which may be left unset.
func (w *eventWorld) bindCommittees(treasury, marketing *string) {
	w.t.Helper()
	w.exec(`UPDATE discord_bot.guild_config SET treasury_role_id = $2, marketing_role_id = $3 WHERE guild_id = $1`, guildID, treasury, marketing)
}

// workflowWorld is an event world whose guild has chosen both committees.
func workflowWorld(t *testing.T) *eventWorld {
	t.Helper()
	w := newEventWorld(t)
	w.bindCommittees(&wfTreasury, &wfMarketing)
	return w
}

// wfEvent is an event with a post and an overview message.
type wfEvent struct{ id, thread, message string }

// seedPosted is an event with its post and overview, as /event create leaves it.
func (w *eventWorld) seedPosted(seed eventSeed) wfEvent {
	w.t.Helper()
	seed.threadID, seed.overviewID = testsupport.FakeID(), testsupport.FakeID()
	return wfEvent{id: w.addEvent(seed), thread: seed.threadID, message: seed.overviewID}
}

func (w *eventWorld) assign(ev wfEvent, step, userID string, who obj) ran {
	w.t.Helper()
	options := []any{strOpt("event", ev.id), strOpt("step", step), wfUser("user", userID)}
	return w.run(w.router, eventCommand("assign", options, obj{"member": who}, human(userID, nil)))
}

func (w *eventWorld) unassign(ev wfEvent, step, userID string, who obj) ran {
	w.t.Helper()
	options := []any{strOpt("event", ev.id), strOpt("step", step), wfUser("user", userID)}
	return w.run(w.router, eventCommand("unassign", options, obj{"member": who}, human(userID, nil)))
}

func (w *eventWorld) pickup(ev wfEvent, text string, who obj) ran {
	w.t.Helper()
	return w.run(w.router, eventCommand("pickup", []any{strOpt("event", ev.id), strOpt("time", text)}, obj{"member": who}, nil))
}

func (w *eventWorld) undo(ev wfEvent, step string, who obj) ran {
	w.t.Helper()
	return w.run(w.router, eventCommand("undo", []any{strOpt("event", ev.id), strOpt("step", step)}, obj{"member": who}, nil))
}

// clickPayload is a click on a button of the event's public overview.
func clickPayload(prefix string, ev wfEvent, who obj) obj {
	fields := with(obj{"member": who, "message": obj{"id": ev.message, "flags": suppressEmbeds}}, inThread(ev.thread))
	return componentPayload(wfButtonID(prefix, ev.id), fields, nil)
}

func (w *eventWorld) click(prefix string, ev wfEvent, who obj) ran {
	w.t.Helper()
	return w.run(w.router, clickPayload(prefix, ev, who))
}

// reply is what the last interaction told the clicker or officer.
func (w *eventWorld) reply() string { return w.discord.last().Content }

// finish marks a step done as the database layer does, with no ping.
func (w *eventWorld) finish(ev wfEvent, kind bot.DiscordBotEventStepKind) {
	w.t.Helper()
	done, err := w.store.CompleteEventStep(w.t.Context(), bot.StepRef{GuildID: guildID, EventID: ev.id, Kind: kind}, testsupport.FakeID())
	if err != nil || !done {
		w.t.Fatalf("finishing %s: %v, %v", kind, done, err)
	}
}

// wfStepRow is a step as the database holds it.
type wfStepRow struct {
	status        string
	completedBy   *string
	claimed, sent bool
}

func (w *eventWorld) stepRows(eventID string) map[string]wfStepRow {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT kind::text, status::text, completed_by,
		handoff_claimed_at IS NOT NULL, handoff_sent_at IS NOT NULL FROM discord_bot.event_steps WHERE event_id = $1`, eventID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]wfStepRow{}
	for rows.Next() {
		var kind string
		var row wfStepRow
		if err := rows.Scan(&kind, &row.status, &row.completedBy, &row.claimed, &row.sent); err != nil {
			w.t.Fatal(err)
		}
		out[kind] = row
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// owners are the live people on a step, oldest first.
func (w *eventWorld) owners(eventID, kind string) []string {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT user_id FROM discord_bot.event_step_assignees
		WHERE event_id = $1 AND kind = $2::discord_bot.event_step_kind AND removed_at IS NULL ORDER BY created_at, id`, eventID, kind)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// pickupTimeOf is the event's pickup time as HH:MM, or nil.
func (w *eventWorld) pickupTimeOf(eventID string) *string {
	w.t.Helper()
	var text *string
	if err := w.b.Admin.QueryRow(w.t.Context(), `SELECT to_char(pickup_time, 'HH24:MI') FROM discord_bot.events WHERE id = $1`, eventID).Scan(&text); err != nil {
		w.t.Fatal(err)
	}
	return text
}

// overview is the latest edit of the event's overview message.
func (w *eventWorld) overview(ev wfEvent) post {
	w.t.Helper()
	edit, ok := w.ed.lastEdit(ev.message)
	if !ok {
		w.t.Fatal("the overview was never redrawn")
	}
	return edit
}

// requirePings fails unless the message pings exactly these users and roles.
func requirePings(t testing.TB, p post, users, roles []string) {
	t.Helper()
	if len(p.Mentions.Parse) != 0 || !slices.Equal(p.Mentions.Users, users) || !slices.Equal(p.Mentions.Roles, roles) {
		t.Errorf("mentions %+v, want users %v and roles %v", p.Mentions, users, roles)
	}
}

// requireNoWrites fails if anything was posted or edited in an event's post.
func (w *eventWorld) requireNoWrites() {
	w.t.Helper()
	if len(w.ed.posts()) != 0 || len(w.ed.edits()) != 0 {
		w.t.Errorf("posts %d, edits %d", len(w.ed.posts()), len(w.ed.edits()))
	}
}

func allButtons(ev wfEvent) []string {
	return []string{
		wfButtonID(events.StepButtonBudgetSheet, ev.id), wfButtonID(events.StepButtonEngagePost, ev.id),
		wfButtonID(events.StepButtonBudgetApproved, ev.id), wfButtonID(events.StepButtonSlides, ev.id),
		wfButtonID(events.SlidesOffPrefix, ev.id),
	}
}

func TestEventAssignAndUnassign(t *testing.T) {
	t.Parallel()

	// ports: "/event assign and unassign puts a member on Budget Sheet, pings only them in the post, and redraws"
	t.Run("puts a member on Budget Sheet, pings only them in the post, and redraws", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()

		w.assign(ev, "budget_sheet", person, wfOfficer())

		requireEqual(t, w.owners(ev.id, "budget_sheet"), []string{person})
		requireContains(t, w.reply(), "Put <@"+person+"> on Budget Sheet for **Fall Social**.")
		edit := w.overview(ev)
		requireContains(t, edit.Content, "**Checklist**", "⬜ Budget Sheet: <@"+person+">", "⬜ Engage post: nobody assigned", "⬜ Food pickup: time not set, nobody assigned")
		requirePings(t, edit, nil, nil)
		requireEqual(t, edit.buttons(), allButtons(ev))
		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "<@"+person+"> you're on Budget Sheet for **Fall Social**." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], []string{person}, nil)
	})

	// ports: "/event assign and unassign refuses %s and writes nothing"
	for name, who := range map[string]func() obj{
		"a member with no role": wfPlain,
		"Treasury":              wfFreshTreasurer,
	} {
		t.Run("refuses "+name+" and writes nothing", func(t *testing.T) {
			t.Parallel()
			w := workflowWorld(t)
			ev := w.seedPosted(eventSeed{})

			got := w.assign(ev, "budget_sheet", testsupport.FakeID(), who())

			if got.content() != refusal || got.deferred {
				t.Errorf("content %q, deferred %v", got.content(), got.deferred)
			}
			requireEqual(t, w.owners(ev.id, "budget_sheet"), []string(nil))
			w.requireNoWrites()
		})
	}

	// ports: "/event assign and unassign takes someone off a step and redraws"
	t.Run("takes someone off a step and redraws", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "budget_sheet", person, wfOfficer())

		w.unassign(ev, "budget_sheet", person, wfOfficer())

		requireEqual(t, w.owners(ev.id, "budget_sheet"), []string(nil))
		requireContains(t, w.reply(), "Took <@"+person+"> off Budget Sheet")
		requireContains(t, w.overview(ev).Content, "⬜ Budget Sheet: nobody assigned")
	})

	t.Run("takes off someone who has left the server", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "budget_sheet", person, wfOfficer())

		// Discord resolves the user and sends no member for them.
		options := []any{strOpt("event", ev.id), strOpt("step", "budget_sheet"), wfUser("user", person)}
		left := obj{"users": obj{person: obj{"id": person, "username": "gone"}}}
		w.run(w.router, eventCommand("unassign", options, obj{"member": wfOfficer()}, left))

		requireContains(t, w.reply(), "Took <@"+person+"> off Budget Sheet")
		requireEqual(t, w.owners(ev.id, "budget_sheet"), []string(nil))
	})

	t.Run("says so when the person is not on the step, or is already on it", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()

		w.unassign(ev, "slides", person, wfOfficer())
		requireContains(t, w.reply(), "<@"+person+"> isn't on Slides for **Fall Social**, so nothing was changed.")
		w.assign(ev, "slides", person, wfOfficer())
		w.assign(ev, "slides", person, wfOfficer())

		requireContains(t, w.reply(), "<@"+person+"> is already on Slides for **Fall Social**, so nothing was changed.")
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 1)
	})

	t.Run("refuses a step it cannot assign, a person who is no member or a bot, and a closed event", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()

		w.assign(ev, "engage_picture", person, wfOfficer())
		requireContains(t, w.reply(), "Choose Budget Sheet, Engage post, Slides or Food pickup")

		stranger := testsupport.FakeID()
		options := []any{strOpt("event", ev.id), strOpt("step", "slides"), wfUser("user", stranger)}
		w.run(w.router, eventCommand("assign", options, obj{"member": wfOfficer()}, obj{"users": obj{stranger: obj{"id": stranger}}}))
		requireContains(t, w.reply(), "That person isn't a member of this server.")

		robot := testsupport.FakeID()
		options = []any{strOpt("event", ev.id), strOpt("step", "slides"), wfUser("user", robot)}
		w.run(w.router, eventCommand("assign", options, obj{"member": wfOfficer()}, human(robot, obj{"bot": true})))
		requireContains(t, w.reply(), "Steps can't be given to bots.")

		w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, ev.id)
		w.assign(ev, "slides", person, wfOfficer())
		requireContains(t, w.reply(), "That event is closed, so its steps can't change.")
		requireEqual(t, w.owners(ev.id, "slides"), []string(nil))
		requireEqual(t, len(w.ed.posts()), 0)
	})

	t.Run("states the cap when a step is full", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		for range bot.MaxAssigneesPerStep {
			if _, err := w.store.AssignEventStep(t.Context(), bot.StepRef{GuildID: guildID, EventID: ev.id, Kind: bot.DiscordBotEventStepKindEngagePost}, testsupport.FakeID(), testsupport.FakeID()); err != nil {
				t.Fatal(err)
			}
		}

		w.assign(ev, "engage_post", testsupport.FakeID(), wfOfficer())

		requireContains(t, w.reply(), "Engage post already has "+strconv.Itoa(bot.MaxAssigneesPerStep)+" people, the most it can have. Unassign someone first. Nothing was changed.")
		requireEqual(t, len(w.ed.posts()), 0)
	})

	t.Run("answers a command with no event named, outside a post, and one that names no event", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		person := testsupport.FakeID()
		options := []any{strOpt("step", "slides"), wfUser("user", person)}
		w.run(w.router, eventCommand("assign", options, obj{"member": wfOfficer()}, human(person, nil)))
		requireEqual(t, w.reply(), noEvent.String())

		options = []any{strOpt("event", "not an event"), strOpt("step", "slides"), wfUser("user", person)}
		w.run(w.router, eventCommand("assign", options, obj{"member": wfOfficer()}, human(person, nil)))
		requireEqual(t, w.reply(), pickFromList.String())

		options = []any{strOpt("event", unknownID), strOpt("step", "slides"), wfUser("user", person)}
		w.run(w.router, eventCommand("assign", options, obj{"member": wfOfficer()}, human(person, nil)))
		requireEqual(t, w.reply(), refusal)
	})

	t.Run("takes the event from the post it runs in", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		options := []any{strOpt("step", "slides"), wfUser("user", person)}

		w.run(w.router, eventCommand("assign", options, with(obj{"member": wfOfficer()}, inThread(ev.thread)), human(person, nil)))

		requireEqual(t, w.owners(ev.id, "slides"), []string{person})
	})
}

func TestEventPickup(t *testing.T) {
	t.Parallel()
	// 5:30 PM on the event's date in the guild's zone, New York, in winter.
	pickupAt := "<t:" + strconv.FormatInt(time.Date(2099, 1, 15, 22, 30, 0, 0, time.UTC).Unix(), 10) + ":t>"

	// ports: "/event pickup sets the time and the people before the budget is approved"
	t.Run("sets the time and the people before the budget is approved", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{date: "2099-01-15"})
		person := testsupport.FakeID()

		w.pickup(ev, "5:30 PM", wfOfficer())
		w.assign(ev, "food_pickup", person, wfOfficer())

		requireEqual(t, w.pickupTimeOf(ev.id), wfPtr("17:30"))
		requireEqual(t, w.owners(ev.id, "food_pickup"), []string{person})
	})

	// ports: "/event pickup finishes the step once approved with people on it, and shows the time"
	t.Run("finishes the step once approved with people on it, and shows the time", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{date: "2099-01-15"})
		w.finish(ev, bot.DiscordBotEventStepKindBudgetApproved)
		person := testsupport.FakeID()
		w.assign(ev, "food_pickup", person, wfOfficer())
		requireContains(t, w.reply(), "Set the pickup time with /event pickup.")

		w.pickup(ev, "5:30 PM", wfOfficer())

		requireEqual(t, w.stepStatus(ev.id, "food_pickup"), "done")
		requireContains(t, w.reply(), "Food pickup for **Fall Social** is at "+pickupAt+` on 2099\-01\-15.`)
		requireContains(t, w.overview(ev).Content, "✅ Food pickup: at "+pickupAt+", <@"+person+">")
	})

	// ports: "/event pickup refuses a time it can't read, and a member who is not an officer"
	t.Run("refuses a time it can't read, and a member who is not an officer", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		w.pickup(ev, "half five", wfOfficer())
		requireContains(t, w.reply(), "Enter the pickup time")

		got := w.pickup(ev, "5:30 PM", wfFreshTreasurer())

		requireEqual(t, got.content(), refusal)
		requireEqual(t, w.pickupTimeOf(ev.id), (*string)(nil))
	})

	t.Run("says to add the people when the time is set and nobody is on it", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		w.pickup(ev, "17:30", wfOfficer())

		requireContains(t, w.reply(), "Add the people picking up with /event assign step:Food pickup.")
	})
}

func TestEventButtons(t *testing.T) {
	t.Parallel()

	// ports: "the overview's buttons refuses someone not on Budget Sheet who is not an officer"
	t.Run("refuses someone not on Budget Sheet who is not an officer", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.assign(ev, "budget_sheet", testsupport.FakeID(), wfOfficer())

		w.click(events.StepButtonBudgetSheet, ev, wfPlain())

		requireEqual(t, w.reply(), refusal)
		requireEqual(t, w.stepRows(ev.id)["budget_sheet"].status, "open")
		// Only the assign's ping.
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 1)
	})

	// ports: "the overview's buttons lets the assignee finish Budget Sheet, pings Treasury once and hides the button"
	t.Run("lets the assignee finish Budget Sheet, pings Treasury once and hides the button", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "budget_sheet", person, wfOfficer())

		first := clickPayload(events.StepButtonBudgetSheet, ev, plainOf(person))
		got := w.run(w.router, first)
		// The same delivery again, and a second click by someone else.
		w.run(w.router, first)
		w.click(events.StepButtonBudgetSheet, ev, wfOfficer())

		if !got.deferred || got.reply["type"] != float64(discord.ResponseDeferredChannelMessageWithSource) {
			t.Errorf("reply %v", got.reply)
		}
		step := w.stepRows(ev.id)["budget_sheet"]
		if step.status != "done" || step.completedBy == nil || *step.completedBy != person || !step.sent {
			t.Errorf("step %+v", step)
		}
		pings := w.ed.postsIn(ev.thread)[1:]
		if len(pings) != 1 || pings[0].Content != "<@&"+wfTreasury+"> Budget Sheet for **Fall Social** is done." {
			t.Fatalf("pings %+v", pings)
		}
		requirePings(t, pings[0], nil, []string{wfTreasury})
		requireContains(t, w.reply(), "Budget Sheet for **Fall Social** is already done")
		edit := w.overview(ev)
		requireContains(t, edit.Content, "✅ Budget Sheet: <@"+person+">")
		requireEqual(t, edit.buttons(), allButtons(ev)[1:])
	})

	// ports: "the overview's buttons loses the ping rather than sending it twice when the post can't be reached"
	t.Run("loses the ping rather than sending it twice when the post can't be reached", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 403, 50001)

		w.click(events.StepButtonBudgetSheet, ev, wfOfficer())
		requireContains(t, w.reply(), "I couldn't post in the event's post")
		w.ed.sendErr = nil
		w.click(events.StepButtonBudgetSheet, ev, wfOfficer())

		requireEqual(t, len(w.ed.posts()), 0)
		step := w.stepRows(ev.id)["budget_sheet"]
		if !step.claimed || step.sent {
			t.Errorf("the ping should be claimed and never sent, got %+v", step)
		}
	})

	// ports: "the overview's buttons lets an officer finish Engage post with nobody assigned, and pings Marketing"
	t.Run("lets an officer finish Engage post with nobody assigned, and pings Marketing", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		w.click(events.StepButtonEngagePost, ev, wfOfficer())

		requireEqual(t, w.stepRows(ev.id)["engage_post"].status, "done")
		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "<@&"+wfMarketing+"> Engage post for **Fall Social** is up." {
			t.Fatalf("posted %+v", sent)
		}
		requireContains(t, w.reply(), "I let the Marketing Committee know")
	})

	// ports: "the overview's buttons says to run /setup, and pings nobody, when the role is not chosen"
	t.Run("says to run /setup, and pings nobody, when the role is not chosen", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.bindCommittees(&wfTreasury, nil)
		ev := w.seedPosted(eventSeed{})

		w.click(events.StepButtonEngagePost, ev, wfOfficer())

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "Engage post for **Fall Social** is up. Run /setup to choose the Marketing Committee role, so the next one pings it." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], nil, nil)
	})

	// ports: "the overview's buttons does not let Marketing or a Budget Sheet assignee approve the budget"
	t.Run("does not let Marketing or a Budget Sheet assignee approve the budget", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "budget_sheet", person, wfOfficer())

		for _, who := range []obj{wfMarketer(testsupport.FakeID()), plainOf(person)} {
			got := w.click(events.StepButtonBudgetApproved, ev, who)
			// Refused by the tier, before the acknowledgement.
			if got.content() != refusal || got.deferred {
				t.Errorf("content %q, deferred %v", got.content(), got.deferred)
			}
		}
		requireEqual(t, w.stepRows(ev.id)["budget_approved"].status, "open")
	})

	// ports: "the overview's buttons lets Treasury approve, and says so once in the post without a ping"
	t.Run("lets Treasury approve, and says so once in the post without a ping", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		approver := testsupport.FakeID()

		w.click(events.StepButtonBudgetApproved, ev, wfTreasurer(approver))
		requireContains(t, w.reply(), "I said so in the event's post.")
		w.click(events.StepButtonBudgetApproved, ev, wfFreshTreasurer())

		step := w.stepRows(ev.id)["budget_approved"]
		if step.status != "done" || step.completedBy == nil || *step.completedBy != approver {
			t.Errorf("step %+v", step)
		}
		pings := w.ed.postsIn(ev.thread)
		if len(pings) != 1 || pings[0].Content != "The budget for **Fall Social** is approved." {
			t.Fatalf("pings %+v", pings)
		}
		requirePings(t, pings[0], nil, nil)
		requireContains(t, w.overview(ev).Content, "✅ Budget approved by <@"+approver+">")
	})

	// ports: "the overview's buttons refuses a closed event and a deleted one"
	t.Run("refuses a closed event and a deleted one", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		closed := w.seedPosted(eventSeed{status: "closed"})
		w.click(events.StepButtonBudgetApproved, closed, wfOfficer())
		requireContains(t, w.reply(), "That event is closed")

		deleted := w.seedPosted(eventSeed{})
		w.exec(`UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, deleted.id)
		w.click(events.StepButtonBudgetSheet, deleted, wfOfficer())

		requireEqual(t, w.reply(), refusal)
		requireEqual(t, len(w.ed.edits()), 0)
	})

	t.Run("answers an event that does not exist with the one refusal", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		stranger := wfEvent{id: unknownID, thread: ev.thread, message: ev.message}

		w.click(events.StepButtonBudgetSheet, stranger, wfOfficer())

		requireEqual(t, w.reply(), refusal)
		requireEqual(t, w.stepRows(ev.id)["budget_sheet"].status, "open")
	})

	t.Run("pings once when two people click at the same time", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		w.runTogether(w.router,
			clickPayload(events.StepButtonBudgetSheet, ev, wfOfficer()),
			clickPayload(events.StepButtonBudgetSheet, ev, wfOfficer()),
			clickPayload(events.StepButtonBudgetSheet, ev, wfOfficer()))

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "<@&"+wfTreasury+"> Budget Sheet for **Fall Social** is done." {
			t.Fatalf("posted %+v", sent)
		}
		if step := w.stepRows(ev.id)["budget_sheet"]; !step.claimed || !step.sent {
			t.Errorf("step %+v", step)
		}
	})

	// The fake Discord fails any message with a live ping to everyone or a masked link.
	t.Run("keeps a hostile event name inert in every message it sends", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{name: "@everyone <@&1> **x** [a](b.c)"})
		person := testsupport.FakeID()

		w.assign(ev, "budget_sheet", person, wfOfficer())
		w.click(events.StepButtonBudgetSheet, ev, wfOfficer())
		w.click(events.StepButtonBudgetApproved, ev, wfOfficer())
		w.undo(ev, "budget_sheet", wfOfficer())
		w.pickup(ev, "5:30 PM", wfOfficer())

		if len(w.ed.postsIn(ev.thread)) != 4 {
			t.Errorf("posted %+v", w.ed.postsIn(ev.thread))
		}
		for _, text := range w.discord.all() {
			opening := strings.Index(text.Content, "**") + 2
			name := text.Content[opening : opening+strings.Index(text.Content[opening:], "**")]
			if testsupport.HasLiveSyntax(name) {
				t.Errorf("the name in %q is live", text.Content)
			}
		}
	})

	t.Run("says the picture can't be marked while Engage post is open", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		w.click(events.StepButtonEngagePicture, ev, wfOfficer())

		requireContains(t, w.reply(), "Engage post for **Fall Social** isn't done yet, so the picture can't be marked added.")
		requireEqual(t, w.stepRows(ev.id)["engage_picture"].status, "open")
	})
}

func TestEventPictureAndSlides(t *testing.T) {
	t.Parallel()

	// ports: "Engage picture added, Slides and No slides needed shows Engage picture added once Engage post is done, for Marketing and not a member"
	t.Run("shows Engage picture added once Engage post is done, for Marketing and not a member", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.assign(ev, "engage_post", testsupport.FakeID(), wfOfficer())
		pictureButton := wfButtonID(events.StepButtonEngagePicture, ev.id)
		if slices.Contains(w.overview(ev).buttons(), pictureButton) {
			t.Fatal("the picture button is shown before Engage post is done")
		}
		w.click(events.StepButtonEngagePost, ev, wfOfficer())
		if !slices.Contains(w.overview(ev).buttons(), pictureButton) {
			t.Fatal("the picture button is not shown once Engage post is done")
		}

		refused := w.click(events.StepButtonEngagePicture, ev, wfPlain())
		requireEqual(t, refused.content(), refusal)
		posts := len(w.ed.postsIn(ev.thread))
		adder := testsupport.FakeID()
		w.click(events.StepButtonEngagePicture, ev, wfMarketer(adder))

		step := w.stepRows(ev.id)["engage_picture"]
		if step.status != "done" || step.completedBy == nil || *step.completedBy != adder {
			t.Errorf("step %+v", step)
		}
		requireEqual(t, len(w.ed.postsIn(ev.thread)), posts)
		requireContains(t, w.overview(ev).Content, "✅ Engage picture added by <@"+adder+">")
	})

	// ports: "Engage picture added, Slides and No slides needed lets a Slides assignee mark Slides done, pinging nobody"
	t.Run("lets a Slides assignee mark Slides done, pinging nobody", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "slides", person, wfOfficer())

		w.click(events.StepButtonSlides, ev, plainOf(person))

		requireEqual(t, w.stepRows(ev.id)["slides"].status, "done")
		requireContains(t, w.reply(), "Marked Slides done for **Fall Social**.")
		// Only the assign's ping.
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 1)
	})

	// ports: "Engage picture added, Slides and No slides needed lets an officer mark Slides not needed, refuses a member, and assigning undoes it"
	t.Run("lets an officer mark Slides not needed, refuses a member, and assigning undoes it", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		refused := w.click(events.SlidesOffPrefix, ev, wfPlain())
		requireEqual(t, refused.content(), refusal)
		w.click(events.SlidesOffPrefix, ev, wfOfficer())

		edit := w.overview(ev)
		requireContains(t, edit.Content, "➖ Slides: not needed")
		if slices.Contains(edit.buttons(), wfButtonID(events.StepButtonSlides, ev.id)) {
			t.Error("the Slides button is still shown")
		}
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 0)

		person, who := testsupport.FakeID(), testsupport.FakeID()
		w.assign(ev, "slides", person, officerOf(who))

		requireContains(t, w.overview(ev).Content, "⬜ Slides: <@"+person+">")
		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 2 || sent[1].Content != "No slides needed undone by <@"+who+">." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], []string{person}, nil)
		requirePings(t, sent[1], nil, nil)
	})

	t.Run("says Slides is already done or not needed for a second click", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.click(events.SlidesOffPrefix, ev, wfOfficer())
		requireContains(t, w.reply(), "Marked Slides not needed for **Fall Social**.")

		w.click(events.SlidesOffPrefix, ev, wfOfficer())

		requireContains(t, w.reply(), "Slides for **Fall Social** is already done or not needed, so nothing was changed.")
	})
}

func TestEventUndo(t *testing.T) {
	t.Parallel()

	// ports: "/event undo reopens a step, notes who did it without a ping, and redraws"
	t.Run("reopens a step, notes who did it without a ping, and redraws", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindBudgetApproved)
		who := testsupport.FakeID()

		w.undo(ev, "budget_approved", officerOf(who))

		requireEqual(t, w.stepRows(ev.id)["budget_approved"].status, "open")
		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "Budget approved reopened by <@"+who+">." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], nil, nil)
		if !slices.Contains(w.overview(ev).buttons(), wfButtonID(events.StepButtonBudgetApproved, ev.id)) {
			t.Error("the budget button is not back")
		}

		w.undo(ev, "budget_approved", wfOfficer())
		requireContains(t, w.reply(), "Budget approved for **Fall Social** isn't done, so there's nothing to undo.")
	})

	// ports: "/event undo reopens Engage picture added along with Engage post"
	t.Run("reopens Engage picture added along with Engage post", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindEngagePost)
		w.finish(ev, bot.DiscordBotEventStepKindEngagePicture)
		who := testsupport.FakeID()

		w.undo(ev, "engage_post", officerOf(who))

		rows := w.stepRows(ev.id)
		requireEqual(t, [2]string{rows["engage_post"].status, rows["engage_picture"].status}, [2]string{"open", "open"})
		last := func() post { sent := w.ed.postsIn(ev.thread); return sent[len(sent)-1] }
		requireEqual(t, last().Content, "Engage post reopened by <@"+who+">. This also reopened Engage picture added.")
		requirePings(t, last(), nil, nil)

		// Without the picture added, the line is the plain one.
		w.finish(ev, bot.DiscordBotEventStepKindEngagePost)
		w.undo(ev, "engage_post", officerOf(who))
		requireEqual(t, last().Content, "Engage post reopened by <@"+who+">.")
		requirePings(t, last(), nil, nil)
	})

	// ports: "/event undo undoes No slides needed"
	t.Run("undoes No slides needed", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.click(events.SlidesOffPrefix, ev, wfOfficer())
		who := testsupport.FakeID()

		w.undo(ev, "slides_needed", officerOf(who))

		sent := w.ed.postsIn(ev.thread)
		if len(sent) != 1 || sent[0].Content != "No slides needed undone by <@"+who+">." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], nil, nil)
		requireContains(t, w.overview(ev).Content, "⬜ Slides: nobody assigned")
		requireContains(t, w.reply(), "Slides for **Fall Social** is needed again.")

		w.undo(ev, "slides_needed", wfOfficer())
		requireContains(t, w.reply(), "Slides for **Fall Social** isn't marked not needed, so there's nothing to undo.")
	})

	// ports: "/event undo refuses a member who is not an officer"
	t.Run("refuses a member who is not an officer", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindBudgetApproved)

		got := w.undo(ev, "budget_approved", wfFreshTreasurer())

		requireEqual(t, got.content(), refusal)
		requireEqual(t, w.stepRows(ev.id)["budget_approved"].status, "done")
	})

	t.Run("refuses a step it does not know, and Food pickup, which has nothing to undo", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})

		for _, step := range []string{"food_pickup", "nothing", ""} {
			w.undo(ev, step, wfOfficer())
			requireContains(t, w.reply(), "Choose a step from the step option's list.")
		}
	})

	t.Run("says when the note could not be posted, and when the overview is behind", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.finish(ev, bot.DiscordBotEventStepKindBudgetApproved)
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 403, 50001)
		w.ed.editErr = apiRefusal(client.OpEditMessage, 403, 50001)

		w.undo(ev, "budget_approved", wfOfficer())

		requireContains(t, w.reply(), "Reopened Budget approved for **Fall Social**.",
			"I couldn't note it in the event's post.",
			"The change is saved, but I couldn't update the event's overview")
		requireEqual(t, w.stepRows(ev.id)["budget_approved"].status, "open")
	})
}

// ports: task-notices "the person's access to the forum: warns the officer when someone is put on an event step"
func TestEventStepReachWarning(t *testing.T) {
	t.Parallel()
	forumFor := func(w *eventWorld, memberRoles ...string) {
		crew := testsupport.FakeID()
		w.ed.roles = []discord.GuildRole{role(guildID, "everyone", viewBit, 0, false), role(crew, "crew", nil, 1, false)}
		w.ed.channel = &discord.GuildChannel{ID: theForum, Name: "forum", Type: discord.ChannelGuildForum, Overwrites: []discord.PermissionOverwrite{
			{ID: guildID, Type: discord.OverwriteForRole, Allow: new(big.Int), Deny: viewBit},
			{ID: crew, Type: discord.OverwriteForRole, Allow: viewBit, Deny: new(big.Int)},
		}}
		if len(memberRoles) > 0 {
			w.ed.memberRoles = []string{crew}
		}
	}

	t.Run("warns the officer when someone is put on an event step", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		forumFor(w)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()

		w.assign(ev, "budget_sheet", person, wfOfficer())

		requireContains(t, w.reply(), "Put <@"+person+"> on Budget Sheet", "<@"+person+"> can't view this event's forum", "see the step in /mytasks")
		requireEqual(t, len(w.ed.postsIn(ev.thread)), 1)
	})

	t.Run("does not warn when the person can view it", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		forumFor(w, "crew")
		ev := w.seedPosted(eventSeed{})

		w.assign(ev, "budget_sheet", testsupport.FakeID(), wfOfficer())

		if strings.Contains(w.reply(), "can't view") {
			t.Errorf("reply %q", w.reply())
		}
	})

	t.Run("says reminders for the step are off when the forum is no longer managed", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.setForumStatus(theForum, "removed")

		w.assign(ev, "budget_sheet", testsupport.FakeID(), wfOfficer())

		requireContains(t, w.reply(), "This event's forum is no longer managed, so reminders for this step are off until an admin adds the forum back with /config.")
	})

	t.Run("says the person was not told in the post, and still saves", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 403, 50001)
		person := testsupport.FakeID()

		w.assign(ev, "budget_sheet", person, wfOfficer())

		requireContains(t, w.reply(), "I couldn't tell <@"+person+"> in the event's post, so let them know yourself.")
		requireEqual(t, w.owners(ev.id, "budget_sheet"), []string{person})
	})
}

func TestWorkflowRegistration(t *testing.T) {
	t.Parallel()
	router, commands := registry(t)

	var names []string
	for _, definition := range commands {
		if definition.Name != "event" {
			continue
		}
		for _, option := range definition.Options {
			names = append(names, option.Name)
		}
	}
	requireEqual(t, names, []string{"create", "link", "status", "list", "close", "delete", "assign", "unassign", "pickup", "undo"})

	prefixes := []string{
		events.StepButtonBudgetSheet, events.StepButtonEngagePost, events.StepButtonEngagePicture,
		events.StepButtonBudgetApproved, events.StepButtonSlides, events.SlidesOffPrefix,
	}
	for _, route := range router.Routes() {
		if route.Surface == SurfaceComponent {
			prefixes = slices.DeleteFunc(prefixes, func(prefix string) bool { return prefix == route.Key && route.OnPublicMessage })
		}
	}
	if len(prefixes) != 0 {
		t.Errorf("no public button route for %v", prefixes)
	}
}
