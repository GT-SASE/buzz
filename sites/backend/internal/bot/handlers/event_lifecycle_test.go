package handlers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /event status, list, close and delete, the picker of their event option, and the
// refusals every command that names an event shares, from the router down to a real
// schema.
//
// ports: sites/discord-bot/test/db/event-lifecycle.test.ts.

// eventOpt is the `event` option of a subcommand.
func eventOpt(value string) []any { return []any{strOpt("event", value)} }

// picker is the autocomplete request of a subcommand's event option.
func picker(sub, typed string, fields obj) obj {
	return base(with(obj{
		"type": discord.InteractionApplicationCommandAutocomplete,
		"data": obj{
			"type": discord.CommandTypeChatInput, "name": "event",
			"options": []any{obj{"type": discord.OptionSubcommand, "name": sub, "options": []any{
				obj{"name": "event", "type": discord.OptionString, "value": typed, "focused": true},
			}}},
		},
	}, fields))
}

type pickerChoice struct{ Name, Value string }

func (w *eventWorld) choices(sub, typed string, fields obj) []pickerChoice {
	w.t.Helper()
	got := w.runEvent(picker(sub, typed, fields))
	if got.reply["type"] != float64(discord.ResponseApplicationCommandAutocompleteResult) || got.deferred {
		w.t.Fatalf("reply %v, deferred %v", got.reply, got.deferred)
	}
	raw, _ := got.reply["data"].(obj)["choices"].([]any)
	out := make([]pickerChoice, len(raw))
	for i, c := range raw {
		m := c.(obj)
		out[i] = pickerChoice{m["name"].(string), m["value"].(string)}
	}
	return out
}

// seeded is an event with the post a Discord would hold for it.
type seeded struct {
	id, threadID, overviewID string
}

func (w *eventWorld) seed(change func(*eventSeed)) seeded {
	w.t.Helper()
	spec := eventSeed{createdBy: memberID}
	if change != nil {
		change(&spec)
	}
	if spec.threadStatus != "pending" && spec.threadID == "" {
		spec.threadID = w.addThread(theForum, spec.name)
		spec.overviewID = testsupport.FakeID()
	}
	id := w.addEvent(spec)
	return seeded{id: id, threadID: spec.threadID, overviewID: spec.overviewID}
}

// confirmID is what the button shows for the row as it stands.
func (w *eventWorld) confirmID(eventID string) string {
	w.t.Helper()
	event, err := w.store.GetEvent(w.t.Context(), guildID, eventID)
	if err != nil && !isInvalid(err) {
		w.t.Fatal(err)
	}
	version := strings.Repeat("0", 16)
	if event != nil {
		list, err := w.store.ListEventTasks(w.t.Context(), guildID, eventID)
		if err != nil {
			w.t.Fatal(err)
		}
		version = deleteVersion(*event, events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated})
	}
	return "event.delete.confirm:" + eventID + ":" + version
}

func (w *eventWorld) confirmClick(eventID string, fields obj) obj {
	return componentPayload(w.confirmID(eventID), fields, nil)
}

// reminderListed is whether a task is still to be reminded of.
func (w *eventWorld) reminderListed(taskID string) bool {
	w.t.Helper()
	list, err := w.store.ListReminderCandidates(w.t.Context(), "2099-12-31")
	if err != nil {
		w.t.Fatal(err)
	}
	return slices.ContainsFunc(list.Rows, func(row bot.ReminderCandidate) bool { return row.TaskID == taskID })
}

func TestEventPicker(t *testing.T) {
	t.Parallel()
	subs := []string{"link", "status", "close", "delete", "assign", "unassign", "pickup", "undo"}

	// ports: event-lifecycle.test.ts the event picker is registered on exactly the commands that have a route for it
	t.Run("is registered on exactly the commands that have a route for it", func(t *testing.T) {
		t.Parallel()
		_, commands := registry(t)
		var withPicker []string
		for _, command := range commands {
			if command.Name != "event" {
				continue
			}
			for _, sub := range command.Options {
				if slices.ContainsFunc(sub.Options, func(o CommandOption) bool { return o.Autocomplete }) {
					withPicker = append(withPicker, sub.Name)
				}
			}
		}
		slices.Sort(withPicker)
		want := slices.Clone(subs)
		slices.Sort(want)
		requireEqual(t, withPicker, want)
	})

	// ports: event-lifecycle.test.ts the event picker offers name, date and short ID on every command, and submits the full ID
	t.Run("offers name, date and short ID on every command, and submits the full ID", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(func(s *eventSeed) { s.name, s.date = "Fall Social", "2099-03-04" })
		for _, sub := range subs {
			requireEqual(t, w.choices(sub, "fall", officerFields()), []pickerChoice{{"Fall Social - 2099-03-04 - " + event.id[:8], event.id}})
		}
	})

	// ports: event-lifecycle.test.ts the event picker offers a member who is not an officer nothing, and reads no event
	t.Run("offers a member who is not an officer nothing, and reads no event", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.seed(nil)
		before := w.sent.n.Load()
		if got := w.choices("status", "", obj{"member": plainOf(memberID)}); len(got) != 0 {
			t.Errorf("choices %v", got)
		}
		// The guild's config is read to decide, and nothing else.
		if read := w.sent.n.Load() - before; read > 1 {
			t.Errorf("%d statements", read)
		}
	})

	// ports: event-lifecycle.test.ts the event picker offers no deleted event and no other guild's event
	t.Run("offers no deleted event and no other guild's event", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		gone := w.seed(func(s *eventSeed) { s.name = "Gone" })
		w.exec(`UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, gone.id)
		w.foreignEvent("active")
		if got := w.choices("status", "", officerFields()); len(got) != 0 {
			t.Errorf("choices %v", got)
		}
	})

	// ports: event-lifecycle.test.ts the event picker offers at most 25 choices, and says when an event is closed
	t.Run("offers at most 25 choices, and says when an event is closed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for i := range 30 {
			w.seed(func(s *eventSeed) { s.name, s.status = "Event "+strconv.Itoa(i), "closed" })
		}
		got := w.choices("status", "Event", officerFields())
		if len(got) != 25 || !strings.Contains(got[0].Name, " - closed") {
			t.Errorf("%d choices, first %q", len(got), got[0].Name)
		}
	})

	// ports: event-lifecycle.test.ts the event picker shows a stored hostile name inertly
	t.Run("shows a stored hostile name inertly", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.seed(func(s *eventSeed) { s.name = "@everyone [x](https://evil.example) **y**" })
		got := w.choices("status", "", officerFields())
		if len(got) != 1 || regexp.MustCompile("[@<>#\\[\\]`|*~:/\\\\.\n\r]").MatchString(got[0].Name) {
			t.Errorf("choices %v", got)
		}
	})

	// ports: event-lifecycle.test.ts the event picker reports a database failure as no choices
	t.Run("reports a database failure as no choices", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.seed(nil)
		w.exec(`REVOKE SELECT ON discord_bot.events FROM bot_app`)
		// The tier is decided from the config, which still reads.
		if got := w.choices("status", "", officerFields()); len(got) != 0 {
			t.Errorf("choices %v", got)
		}
	})
}

// unusable is every way to name an event that must look the same to the caller.
func (w *eventWorld) unusable() map[string]string {
	deleted := w.seed(func(s *eventSeed) { s.name = "Deleted" })
	w.exec(`UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, deleted.id)
	return map[string]string{
		"a value never offered": unknownID,
		"a deleted event's ID":  deleted.id,
		"another guild's event": w.foreignEvent("active"),
		"a malformed value":     "x' OR '1'='1",
	}
}

func TestEventChoosing(t *testing.T) {
	t.Parallel()
	for _, sub := range []string{"status", "close", "delete"} {
		t.Run("/event "+sub+", choosing the event", func(t *testing.T) {
			t.Parallel()

			// ports: event-lifecycle.test.ts /event %s, choosing the event refuses %s
			t.Run("refuses what names no usable event", func(t *testing.T) {
				t.Parallel()
				w := newEventWorld(t)
				bystander := w.seed(func(s *eventSeed) { s.name = "Bystander" })
				for label, value := range w.unusable() {
					got := w.runEvent(eventCommand(sub, eventOpt(value), officerFields(), nil))
					// The row is read after the acknowledgement, which is private.
					acknowledged(t, got)
					requireEqual(t, w.reply(), refusal)
					if len(w.ed.posts()) != 0 || len(w.ed.edits()) != 0 {
						t.Errorf("%s: something was posted", label)
					}
					if state := w.event(bystander.id); state.Status != "active" || state.Deleted {
						t.Errorf("%s: the bystander changed: %+v", label, state)
					}
				}
			})

			// ports: event-lifecycle.test.ts /event %s, choosing the event takes the whole short ID of an event that is %s, typed and not chosen
			for _, state := range []string{"active", "closed"} {
				t.Run("takes the whole short ID of an event that is "+state+", typed and not chosen", func(t *testing.T) {
					t.Parallel()
					w := newEventWorld(t)
					event := w.seed(func(s *eventSeed) { s.status = state })
					w.runEvent(eventCommand(sub, eventOpt(event.id[:8]), officerFields(), nil))
					if w.reply() == refusal {
						t.Error("a whole short ID was refused")
					}
				})
			}

			// ports: event-lifecycle.test.ts /event %s, choosing the event tells an officer what to do outside a post when no event is named
			t.Run("tells an officer what to do outside a post when no event is named", func(t *testing.T) {
				t.Parallel()
				w := newEventWorld(t)
				w.seed(nil)
				w.runEvent(eventCommand(sub, nil, officerFields(), nil))
				requireContains(t, w.reply(), "choose the event")
				if len(w.ed.posts()) != 0 {
					t.Error("something was posted")
				}
			})

			// ports: event-lifecycle.test.ts /event %s, choosing the event refuses a member who is not an officer, reading no event
			t.Run("refuses a member who is not an officer, reading no event", func(t *testing.T) {
				t.Parallel()
				w := newEventWorld(t)
				event := w.seed(nil)
				got := w.runEvent(eventCommand(sub, eventOpt(event.id), obj{"member": plainOf(memberID)}, nil))
				if got.content() != refusal || got.deferred {
					t.Errorf("reply %q, deferred %v", got.content(), got.deferred)
				}
				if state := w.event(event.id); state.Status != "active" || state.Deleted || len(w.ed.posts()) != 0 {
					t.Errorf("event %+v", state)
				}
			})
		})
	}
}

func TestEventStatus(t *testing.T) {
	t.Parallel()

	// ports: event-lifecycle.test.ts /event status answers privately and posts nothing
	t.Run("answers privately and posts nothing", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.addTask(event.id, "")
		got := w.runEvent(eventCommand("status", eventOpt(event.id), officerFields(), nil))
		acknowledged(t, got)
		if len(w.ed.posts()) != 0 || len(w.ed.edits()) != 0 {
			t.Error("something was posted")
		}
		requireContains(t, w.reply(), "**Fall Social**", "Tasks: 1 open, 0 done", "<#"+event.threadID+">", event.id[:8])
		if edit := w.discord.last(); len(edit.Components) != 0 {
			t.Errorf("the private reply carries buttons: %v", edit.Components)
		}
	})

	// ports: event-lifecycle.test.ts /event status defaults to the post it is run in
	t.Run("defaults to the post it is run in", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.seed(func(s *eventSeed) { s.name = "Another" })
		event := w.seed(func(s *eventSeed) { s.name = "This One" })
		w.runEvent(eventCommand("status", nil, with(officerFields(), inThread(event.threadID)), nil))
		requireContains(t, w.reply(), "**This One**")
	})

	// ports: event-lifecycle.test.ts /event status explains an event with %s
	t.Run("explains an event with no post yet, and one whose post has gone", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		pending := w.seed(func(s *eventSeed) { s.threadStatus = "pending" })
		w.runEvent(eventCommand("status", eventOpt(pending.id), officerFields(), nil))
		requireContains(t, w.reply(), "none yet")
		missing := w.seed(func(s *eventSeed) { s.threadStatus = "missing" })
		w.runEvent(eventCommand("status", eventOpt(missing.id), officerFields(), nil))
		requireContains(t, w.reply(), "/event link")
	})

	t.Run("says when the event's forum is no longer managed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.setForumStatus(theForum, "removed")
		w.runEvent(eventCommand("status", eventOpt(event.id), officerFields(), nil))
		requireContains(t, w.reply(), "no longer managed")
	})
}

func TestEventList(t *testing.T) {
	t.Parallel()

	t.Run("lists the events, active first, privately, and says when there are none", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.runEvent(eventCommand("list", nil, officerFields(), nil))
		requireContains(t, w.reply(), "no events yet")

		closed := w.seed(func(s *eventSeed) { s.name, s.status = "Old One", "closed" })
		active := w.seed(func(s *eventSeed) { s.name = "New One" })
		pending := w.seed(func(s *eventSeed) { s.name, s.threadStatus = "Not Posted", "pending" })
		got := w.runEvent(eventCommand("list", nil, officerFields(), nil))
		acknowledged(t, got)
		reply := w.reply()
		requireContains(t, reply, "**Events**", "**New One**", "**Old One**", "Closed", "no post yet", "ID "+active.id[:8], "ID "+closed.id[:8], "ID "+pending.id[:8])
		if strings.Index(reply, "New One") > strings.Index(reply, "Old One") {
			t.Error("a closed event came before an active one")
		}
		w.setForumStatus(theForum, "removed")
		w.runEvent(eventCommand("list", nil, officerFields(), nil))
		requireContains(t, w.reply(), "(forum no longer managed)")
	})

	t.Run("refuses a member who is not an officer", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		got := w.runEvent(eventCommand("list", nil, obj{"member": plainOf(memberID)}, nil))
		if got.content() != refusal {
			t.Errorf("reply %q", got.content())
		}
	})

	// ports: event-lifecycle.test.ts /event delete is gone from every read once deleted
	t.Run("leaves out a deleted event", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.runEvent(w.confirmClick(event.id, officerFields()))
		w.runEvent(eventCommand("status", eventOpt(event.id), officerFields(), nil))
		requireEqual(t, w.reply(), refusal)
		w.runEvent(eventCommand("list", nil, officerFields(), nil))
		requireContains(t, w.reply(), "no events yet")
		if got := w.choices("status", "", officerFields()); len(got) != 0 {
			t.Errorf("choices %v", got)
		}
	})
}

func TestEventClose(t *testing.T) {
	t.Parallel()
	closeEvent := func(w *eventWorld, id string) ran {
		return w.runEvent(eventCommand("close", eventOpt(id), officerFields(), nil))
	}

	// ports: event-lifecycle.test.ts /event close closes, adds one line, refreshes the overview, and stops reminders
	t.Run("closes, adds one line, refreshes the overview, and stops reminders", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		task := w.addTask(event.id, "")
		if !w.reminderListed(task) {
			t.Fatal("the task has no reminder to stop")
		}

		acknowledged(t, closeEvent(w, event.id))

		if w.event(event.id).Status != "closed" {
			t.Error("the event is not closed")
		}
		lines := w.ed.postsIn(event.threadID)
		if len(lines) != 1 {
			t.Fatalf("%d lines", len(lines))
		}
		requireContains(t, lines[0].Content, "closed by <@"+memberID+">")
		edit, ok := w.ed.lastEdit(event.overviewID)
		if !ok {
			t.Fatal("the overview was not edited")
		}
		requireContains(t, edit.Content, "Status: Closed")
		if w.reminderListed(task) {
			t.Error("the task is still to be reminded of")
		}
		reply := w.reply()
		requireContains(t, reply, "Closed **Fall Social**", "no command to reopen", "maintainer")
		if strings.Contains(reply, "overview") {
			t.Errorf("reply %q", reply)
		}
	})

	// ports: event-lifecycle.test.ts /event close adds one line from a replayed request, and none on a second close
	t.Run("adds one line from a replayed request, and none on a second close", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		payload := eventCommand("close", eventOpt(event.id), officerFields(), nil)
		w.runEvent(payload)
		w.runEvent(payload)
		closeEvent(w, event.id)
		if len(w.ed.postsIn(event.threadID)) != 1 {
			t.Errorf("%d lines", len(w.ed.postsIn(event.threadID)))
		}
		requireContains(t, w.reply(), "already closed")
	})

	// ports: event-lifecycle.test.ts /event close refuses an event with no post yet
	t.Run("refuses an event with no post yet", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(func(s *eventSeed) { s.threadStatus = "pending" })
		closeEvent(w, event.id)
		if w.event(event.id).Status != "active" {
			t.Error("the event was closed")
		}
		requireContains(t, w.reply(), "no post yet")
	})

	// ports: event-lifecycle.test.ts /event close closes an event %s, and posts nothing
	t.Run("closes an event in a removed forum, or whose post has gone, and posts nothing", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		inRemoved := w.seed(nil)
		w.setForumStatus(theForum, "removed")
		// The client refuses a post in a forum that is no longer managed.
		w.ed.sendErr = failure(client.OpSendMessage, client.Failure{Kind: client.FailureUnmanagedTarget, ChannelID: theForum})
		gone := w.seed(func(s *eventSeed) { s.threadStatus = "missing" })
		for _, id := range []string{inRemoved.id, gone.id} {
			closeEvent(w, id)
			if w.event(id).Status != "closed" {
				t.Errorf("%s was not closed", id)
			}
		}
		if len(w.ed.posts()) != 0 {
			t.Errorf("%d messages", len(w.ed.posts()))
		}
	})

	// ports: event-lifecycle.test.ts /event close stays closed when the line fails
	t.Run("stays closed when the line fails", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 500, 0)
		closeEvent(w, event.id)
		if w.event(event.id).Status != "closed" {
			t.Error("the event is not closed")
		}
		requireContains(t, w.reply(), "couldn't add a line")
	})

	t.Run("redraws the overview a second close finds out of date", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.ed.editErr = apiRefusal(client.OpEditMessage, 500, 0)
		closeEvent(w, event.id)
		requireContains(t, w.reply(), "may still say Active")
		w.ed.editErr = nil
		closeEvent(w, event.id)
		requireContains(t, w.reply(), "its overview now shows that")
		edit, _ := w.ed.lastEdit(event.overviewID)
		requireContains(t, edit.Content, "Status: Closed")
	})
}

// ports: event-lifecycle.test.ts keeps a stored hostile name inert through close, the delete prompt and Confirm
func TestEventHostileNameStaysInert(t *testing.T) {
	t.Parallel()
	w := newEventWorld(t)
	event := w.seed(func(s *eventSeed) { s.name = "@everyone <@&1> [x](https://evil.example)" })
	w.runEvent(eventCommand("close", eventOpt(event.id), officerFields(), nil))
	w.runEvent(eventCommand("delete", eventOpt(event.id), officerFields(), nil))
	w.runEvent(w.confirmClick(event.id, officerFields()))

	var sent []string
	for _, p := range slices.Concat(w.ed.posts(), w.ed.edits()) {
		sent = append(sent, p.Content)
	}
	for _, e := range w.discord.all() {
		sent = append(sent, e.Content)
	}
	if len(sent) <= 2 {
		t.Fatalf("%d texts", len(sent))
	}
	mention := regexp.MustCompile(`<[@#][0-9]+>`)
	for _, text := range sent {
		if testsupport.HasLiveSyntax(mention.ReplaceAllString(strings.ReplaceAll(text, "**", ""), "")) {
			t.Errorf("live text in %q", text)
		}
	}
}

func TestEventDelete(t *testing.T) {
	t.Parallel()
	ask := func(w *eventWorld, id string) ran {
		return w.runEvent(eventCommand("delete", eventOpt(id), officerFields(), nil))
	}
	// shownConfirm is the custom_id of the button on the private reply.
	shownConfirm := func(w *eventWorld) string {
		edit := w.discord.last()
		for _, row := range edit.Components {
			for _, c := range row.(obj)["components"].([]any) {
				return c.(obj)["custom_id"].(string)
			}
		}
		return ""
	}

	// ports: event-lifecycle.test.ts /event delete only asks first, privately, shows the task count and changes nothing
	t.Run("only asks first, privately, shows the task count and changes nothing", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.addTask(event.id, "")
		w.addTask(event.id, "")
		got := ask(w, event.id)
		// What it says goes back through Discord, not in the response to this request.
		acknowledged(t, got)
		if len(w.ed.posts()) != 0 {
			t.Error("something was posted")
		}
		requireContains(t, w.reply(), "Fall Social", "all its tasks (2)")
		requireEqual(t, shownConfirm(w), w.confirmID(event.id))
		if w.event(event.id).Deleted {
			t.Error("it was deleted by asking")
		}
	})

	// ports: event-lifecycle.test.ts /event delete Confirm deletes the event and its tasks, adds one line, stops reminders
	t.Run("deletes the event and its tasks, adds one line, stops reminders", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		task := w.addTask(event.id, "")
		ask(w, event.id)

		got := w.runEvent(componentPayload(shownConfirm(w), officerFields(), nil))

		if got.reply["type"] != float64(discord.ResponseDeferredMessageUpdate) {
			t.Errorf("reply %v", got.reply)
		}
		if !w.event(event.id).Deleted || w.count(`SELECT count(*)::int FROM discord_bot.tasks WHERE deleted_at IS NOT NULL`) != 1 {
			t.Error("the event and its task are not deleted")
		}
		lines := w.ed.posts()
		if len(lines) != 1 || lines[0].ThreadID != event.threadID {
			t.Fatalf("lines %+v", lines)
		}
		requireContains(t, lines[0].Content, "deleted by <@"+memberID+">", "This post stays")
		if w.reminderListed(task) {
			t.Error("the task is still to be reminded of")
		}
		requireContains(t, w.reply(), "Deleted **Fall Social**")
		if final := w.discord.last(); len(final.Components) != 0 {
			t.Errorf("components %v", final.Components)
		}
	})

	// ports: event-lifecycle.test.ts /event delete Confirm deletes nothing when a task was added after it was shown
	t.Run("deletes nothing when a task was added after it was shown", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		stale := w.confirmClick(event.id, officerFields())
		w.addTask(event.id, "")
		w.runEvent(stale)
		if w.event(event.id).Deleted || len(w.ed.posts()) != 0 {
			t.Error("the event was deleted unseen")
		}
		requireContains(t, w.reply(), "changed after this was shown")
	})

	// ports: event-lifecycle.test.ts /event delete Confirm makes one change and one line from a replayed click, and refuses a second click
	t.Run("makes one change and one line from a replayed click, and refuses a second click", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		click := w.confirmClick(event.id, officerFields())
		w.runEvent(click)
		w.runEvent(click)
		w.runEvent(w.confirmClick(event.id, officerFields()))
		requireEqual(t, w.reply(), refusal)
		if len(w.ed.posts()) != 1 {
			t.Errorf("%d lines", len(w.ed.posts()))
		}
	})

	// ports: event-lifecycle.test.ts /event delete Confirm refuses a member who is not an officer, from the click's own payload
	t.Run("refuses a member who is not an officer, from the click's own payload", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		ask(w, event.id)
		got := w.runEvent(w.confirmClick(event.id, obj{"member": plainOf(memberID)}))
		if got.content() != refusal || got.deferred || w.event(event.id).Deleted {
			t.Errorf("reply %q, deferred %v", got.content(), got.deferred)
		}
	})

	// ports: event-lifecycle.test.ts /event delete Confirm refuses %s
	t.Run("refuses what names no usable event", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for label, value := range w.unusable() {
			before := w.events("TRUE")
			got := w.runEvent(w.confirmClick(value, officerFields()))
			// A malformed ID is refused at once, and a well-formed one once the row is read.
			// Which of the two is not known until the reply is read: the first, which has no
			// edit behind it, is all there is to read.
			var reply string
			if data, ok := got.reply["data"].(obj); ok {
				reply, _ = data["content"].(string)
			} else {
				reply = w.reply()
			}
			if reply != refusal || len(w.ed.posts()) != 0 {
				t.Errorf("%s: reply %q", label, reply)
			}
			requireEqual(t, w.events("TRUE"), before)
		}
	})

	// ports: event-lifecycle.test.ts /event delete Confirm deletes an event with no post yet, with no line and no complaint
	t.Run("deletes an event with no post yet, with no line and no complaint", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(func(s *eventSeed) { s.threadStatus = "pending" })
		w.runEvent(w.confirmClick(event.id, officerFields()))
		if !w.event(event.id).Deleted || len(w.ed.posts()) != 0 {
			t.Error("the event was not deleted quietly")
		}
		if strings.Contains(w.reply(), "couldn't add") {
			t.Errorf("reply %q", w.reply())
		}
	})

	t.Run("deletes, and says the line was not added, when the post cannot be reached", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		event := w.seed(nil)
		w.ed.sendErr = apiRefusal(client.OpSendMessage, 500, 0)
		w.runEvent(w.confirmClick(event.id, officerFields()))
		if !w.event(event.id).Deleted {
			t.Error("the event was not deleted")
		}
		requireContains(t, w.reply(), "Deleted **Fall Social**", "couldn't add a line")
	})
}
