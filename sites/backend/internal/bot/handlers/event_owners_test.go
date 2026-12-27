package handlers

import (
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The people picked on /event create. The command itself is go-p16's, so these call what it
// calls: reading the options before anything is created, putting the people on their steps
// before the post is drawn, and pinging them in it afterwards.
//
// ports: sites/discord-bot/test/db/event-workflow-commands.test.ts "/event create puts the
// people picked on their steps, and pings each in the post", in the parts that are this
// file's and not the create command's.

// pickedPayload is /event create with the people picked, who are all resolved as members
// unless extra says otherwise.
func pickedPayload(options []any, resolved obj) obj {
	return eventCommand("create", options, obj{"member": officerOf(testsupport.FakeID())}, resolved)
}

// residents is `resolved` for these people, who are members of the guild.
func residents(ids ...string) obj {
	users, members := obj{}, obj{}
	for _, id := range ids {
		users[id] = obj{"id": id, "username": "someone"}
		members[id] = obj{"roles": []any{}}
	}
	return obj{"users": users, "members": members}
}

func readOwners(t *testing.T, payload obj) (startingOwners, string, bool) {
	t.Helper()
	interaction, _ := verify(t, payload)
	owners, problem, ok := readStartingOwners(interaction)
	return owners, problem.String(), ok
}

func TestReadStartingOwners(t *testing.T) {
	t.Parallel()
	budget, engage := testsupport.FakeID(), testsupport.FakeID()

	t.Run("reads the people picked", func(t *testing.T) {
		t.Parallel()
		owners, _, ok := readOwners(t, pickedPayload([]any{wfUser("budget", budget), wfUser("engage", engage)}, residents(budget, engage)))

		requireEqual(t, owners, startingOwners{budget: budget, engage: engage})
		requireEqual(t, ok, true)
	})

	t.Run("reads one person, or none", func(t *testing.T) {
		t.Parallel()
		owners, _, ok := readOwners(t, pickedPayload([]any{wfUser("engage", engage)}, residents(engage)))
		requireEqual(t, owners, startingOwners{engage: engage})
		requireEqual(t, ok, true)

		owners, _, ok = readOwners(t, pickedPayload(nil, nil))
		requireEqual(t, owners, startingOwners{})
		requireEqual(t, ok, true)
	})

	t.Run("refuses a person who is no member, who is a bot, or who is not in the payload", func(t *testing.T) {
		t.Parallel()
		robot, stranger := testsupport.FakeID(), testsupport.FakeID()
		for name, c := range map[string]struct {
			options  []any
			resolved obj
			problem  string
		}{
			"no member": {
				[]any{wfUser("budget", stranger)}, obj{"users": obj{stranger: obj{"id": stranger}}},
				"That person isn't a member of this server.",
			},
			"a bot": {
				[]any{wfUser("engage", robot)}, human(robot, obj{"bot": true}),
				"Steps can't be given to bots.",
			},
			"not in the payload": {
				[]any{wfUser("engage", stranger)}, nil,
				"That person isn't a member of this server.",
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				owners, problem, ok := readOwners(t, pickedPayload(c.options, c.resolved))

				requireEqual(t, [3]any{owners, problem, ok}, [3]any{startingOwners{}, c.problem, false})
			})
		}
	})

	t.Run("refuses the whole command for one bad person beside a good one", func(t *testing.T) {
		t.Parallel()
		robot := testsupport.FakeID()
		resolved := residents(budget, robot)
		resolved["users"].(obj)[robot].(obj)["bot"] = true

		owners, problem, ok := readOwners(t, pickedPayload([]any{wfUser("budget", budget), wfUser("engage", robot)}, resolved))

		requireEqual(t, [3]any{owners, problem, ok}, [3]any{startingOwners{}, "Steps can't be given to bots.", false})
	})

	t.Run("offers the two options of /event create", func(t *testing.T) {
		t.Parallel()
		var names []string
		for _, option := range startingOwnerOptions() {
			if option.Type != discord.OptionUser || option.Required {
				t.Errorf("option %+v", option)
			}
			names = append(names, option.Name)
		}
		requireEqual(t, names, []string{"budget", "engage"})
	})
}

func TestStartingOwners(t *testing.T) {
	t.Parallel()
	budget, engage := testsupport.FakeID(), testsupport.FakeID()
	texts := func(notes []safetext.SafeText) []string {
		out := make([]string, len(notes))
		for i, note := range notes {
			out[i] = note.String()
		}
		return out
	}
	eventOf := func(w *eventWorld, id string) bot.DiscordBotEvent {
		event, err := w.store.GetEvent(w.t.Context(), guildID, id)
		if err != nil || event == nil {
			w.t.Fatalf("event %s: %v, %v", id, event, err)
		}
		return *event
	}

	// ports: "/event create puts the people picked on their steps, and pings each in the post": the steps
	t.Run("puts the people picked on their steps, and says who is newly on one", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{})

		notes, started := assignStartingOwners(t.Context(), w.finishContext(), eventOf(w, id), startingOwners{budget: budget, engage: engage})

		requireEqual(t, texts(notes), []string{"Budget Sheet: <@" + budget + ">.", "Engage post: <@" + engage + ">."})
		requireEqual(t, started, startedOwners{
			{bot.DiscordBotEventStepKindBudgetSheet, budget}, {bot.DiscordBotEventStepKindEngagePost, engage},
		})
		requireEqual(t, w.owners(id, "budget_sheet"), []string{budget})
		requireEqual(t, w.owners(id, "engage_post"), []string{engage})
		// Nothing is posted yet: the post is drawn after this.
		requireEqual(t, len(w.ed.posts()), 0)
	})

	t.Run("still owes a ping to someone put on by a try whose post failed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := eventOf(w, w.addEvent(eventSeed{}))
		assignStartingOwners(t.Context(), w.finishContext(), event, startingOwners{budget: budget})

		_, started := assignStartingOwners(t.Context(), w.finishContext(), event, startingOwners{budget: budget})

		requireEqual(t, started, startedOwners{{bot.DiscordBotEventStepKindBudgetSheet, budget}})
	})

	t.Run("names someone already on the step, and does not ping them again", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{threadID: testsupport.FakeID()})
		event := eventOf(w, id)
		assignStartingOwners(t.Context(), w.finishContext(), event, startingOwners{budget: budget})

		notes, started := assignStartingOwners(t.Context(), w.finishContext(), event, startingOwners{budget: budget})

		requireEqual(t, texts(notes), []string{"Budget Sheet: <@" + budget + ">."})
		requireEqual(t, len(started), 0)
	})

	t.Run("puts nobody on a step nobody was picked for", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{})

		notes, started := assignStartingOwners(t.Context(), w.finishContext(), eventOf(w, id), startingOwners{})

		requireEqual(t, len(notes)+len(started), 0)
	})

	t.Run("tells the officer to use /event assign when a step can't take the person", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{status: "closed"})

		notes, started := assignStartingOwners(t.Context(), w.finishContext(), eventOf(w, id), startingOwners{budget: budget})

		requireEqual(t, texts(notes), []string{"I couldn't put <@" + budget + "> on Budget Sheet. Use /event assign to try again."})
		requireEqual(t, len(started), 0)
		requireEqual(t, w.owners(id, "budget_sheet"), []string(nil))
		requireContains(t, w.logs.String(), "event workflow starting owner failed")
	})

	// ports: "/event create puts the people picked on their steps, and pings each in the post": the pings
	t.Run("pings each in the post once it exists, from the event read again", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{})
		stale := eventOf(w, id)
		_, started := assignStartingOwners(t.Context(), w.finishContext(), stale, startingOwners{budget: budget, engage: engage})
		// The post is made after the owners are put on their steps, so the row held has none.
		thread := testsupport.FakeID()
		w.exec(`UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1`, id, thread)

		notes := tellStartingOwners(t.Context(), w.finishContext(), stale, started)

		requireEqual(t, len(notes), 0)
		sent := w.ed.postsIn(thread)
		if len(sent) != 2 || sent[0].Content != "<@"+budget+"> you're on Budget Sheet for **Fall Social**." ||
			sent[1].Content != "<@"+engage+"> you're on Engage post for **Fall Social**." {
			t.Fatalf("posted %+v", sent)
		}
		requirePings(t, sent[0], []string{budget}, nil)
		requirePings(t, sent[1], []string{engage}, nil)
	})

	t.Run("says whom it could not tell, when the post is missing or refuses", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{})
		event := eventOf(w, id)
		started := startedOwners{{bot.DiscordBotEventStepKindBudgetSheet, budget}}
		want := []string{"I couldn't tell <@" + budget + "> in the event's post, so let them know yourself."}

		requireEqual(t, texts(tellStartingOwners(t.Context(), w.finishContext(), event, started)), want)

		thread := testsupport.FakeID()
		w.exec(`UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1`, id, thread)
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 403, 50001)
		requireEqual(t, texts(tellStartingOwners(t.Context(), w.finishContext(), event, started)), want)
		requireEqual(t, len(w.ed.posts()), 0)
	})

	t.Run("pings nobody when nobody is newly on a step", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		id := w.addEvent(eventSeed{threadID: testsupport.FakeID()})

		notes := tellStartingOwners(t.Context(), w.finishContext(), eventOf(w, id), nil)

		requireEqual(t, len(notes), 0)
		requireEqual(t, len(w.ed.posts()), 0)
	})
}
