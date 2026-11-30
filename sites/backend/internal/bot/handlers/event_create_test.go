package handlers

import (
	"slices"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// /event create from the router down to a real schema, with a Discord that makes posts
// and can refuse or lose them.
//
// ports: sites/discord-bot/test/db/event-create-link.test.ts describe("/event create").

const futureDate = "2099-01-15"

// createPayload is `/event create` by an officer, with the options a test changes.
func createPayload(extra ...any) obj {
	return createAs(officerFields(), extra...)
}

func createAs(fields obj, extra ...any) obj {
	options := []any{strOpt("name", "Fall Social"), strOpt("date", futureDate)}
	for _, option := range extra {
		named := option.(obj)["name"]
		options = slices.DeleteFunc(options, func(o any) bool { return o.(obj)["name"] == named })
		options = append(options, option)
	}
	return eventCommand("create", options, fields, nil)
}

func forumOpt(id string) obj { return obj{"name": "forum", "type": discord.OptionChannel, "value": id} }

// refusedWith asserts nothing was stored or posted, and the reply says why.
func (w *eventWorld) refusedWith(reply string) {
	w.t.Helper()
	if rows := w.events("TRUE"); len(rows) != 0 {
		w.t.Errorf("events were stored: %+v", rows)
	}
	if len(w.ed.forumPosts()) != 0 || len(w.ed.posts()) != 0 {
		w.t.Error("something was posted")
	}
	requireContains(w.t, w.reply(), reply)
}

// acknowledged is whether the reply to the command was the private acknowledgement, with
// work to do after it.
func acknowledged(t testing.TB, r ran) {
	t.Helper()
	data, _ := r.reply["data"].(obj)
	if r.reply["type"] != float64(5) || data["flags"] != float64(64) || !r.deferred {
		t.Errorf("reply %v, deferred %v", r.reply, r.deferred)
	}
}

func TestEventCreate(t *testing.T) {
	t.Parallel()

	// ports: event-create-link.test.ts /event create makes one active row and one post, and joins them
	t.Run("makes one active row and one post, and joins them", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)

		acknowledged(t, w.runEvent(createPayload()))

		rows := w.events("TRUE")
		posts := w.ed.forumPosts()
		if len(rows) != 1 || len(posts) != 1 {
			t.Fatalf("%d events, %d posts", len(rows), len(posts))
		}
		event, made := rows[0], posts[0]
		if made.ParentID != theForum || made.Name != "Fall Social" {
			t.Errorf("post %+v", made)
		}
		if event.Name != "Fall Social" || event.Date != futureDate || event.Status != "active" || event.ThreadStatus != "active" {
			t.Errorf("event %+v", event)
		}
		if event.ThreadID == nil || event.OverviewID == nil || *event.OverviewID != *event.ThreadID || *event.ThreadID != made.ThreadID {
			t.Errorf("the row and the post are not joined: %+v", event)
		}
		if w.ed.channels[made.ThreadID].ParentID != theForum {
			t.Error("the post is not in the forum")
		}
		requireContains(t, w.reply(), "Created **Fall Social**")
		// The first post says who created it, with no ping.
		requireContains(t, made.Content, "Created by <@"+memberID+">")
		if len(made.Mentions.Users) != 0 || len(made.Mentions.Roles) != 0 {
			t.Errorf("mentions %+v", made.Mentions)
		}
		if got := w.count(`SELECT count(*)::int FROM discord_bot.events WHERE created_by = $1`, memberID); got != 1 {
			t.Errorf("created_by %d", got)
		}
	})

	// ports: event-create-link.test.ts /event create makes one row and one post from a replayed request
	t.Run("makes one row and one post from a replayed request", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		payload := createPayload()
		w.runEvent(payload)
		w.runEvent(payload)
		if len(w.events("TRUE")) != 1 || len(w.ed.forumPosts()) != 1 {
			t.Errorf("%d events, %d posts", len(w.events("TRUE")), len(w.ed.forumPosts()))
		}
	})

	// ports: event-create-link.test.ts /event create choosing a forum takes a named forum when several are managed, and refuses to guess
	t.Run("takes a named forum when several are managed, and refuses to guess", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		chosen := testsupport.FakeID()
		w.addChannel(chosen, "active")

		w.runEvent(createPayload())
		w.refusedWith("choose one")

		w.runEvent(createPayload(forumOpt(chosen)))
		if rows := w.events("TRUE"); len(rows) != 1 || rows[0].ThreadID == nil || w.ed.channels[*rows[0].ThreadID].ParentID != chosen {
			t.Errorf("events %+v", rows)
		}
	})

	// ports: event-create-link.test.ts /event create choosing a forum explains when no forum is managed
	t.Run("explains when no forum is managed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.setForumStatus(theForum, "removed")
		w.runEvent(createPayload())
		w.refusedWith("No forums are managed")
	})

	// ports: event-create-link.test.ts /event create choosing a forum refuses %s
	t.Run("refuses an unmanaged channel, and another guild's managed forum", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		foreign := w.foreignForum()
		for _, id := range []string{testsupport.FakeID(), foreign} {
			w.runEvent(createPayload(forumOpt(id)))
			w.refusedWith("isn't managed")
		}
	})

	// ports: event-create-link.test.ts /event create names and dates refuses a name with an invite or masked link: %s
	t.Run("refuses a name with an invite or masked link", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for _, c := range testsupport.HostileText {
			if !events.HasInviteOrMaskedLink(c.Text) {
				continue
			}
			w.runEvent(createPayload(strOpt("name", c.Text)))
			w.refusedWith("can't hold a server invite or a masked link")
		}
	})

	// ports: event-create-link.test.ts /event create names and dates stores and posts a tidied name, and says it was changed
	t.Run("stores and posts a tidied name, and says it was changed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.runEvent(createPayload(strOpt("name", "@everyone party **now**")))
		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].Name != "everyone party now" || w.ed.forumPosts()[0].Name != rows[0].Name {
			t.Fatalf("events %+v", rows)
		}
		requireContains(t, w.reply(), "tidied")
	})

	// ports: event-create-link.test.ts /event create names and dates refuses %s before any write or send
	t.Run("refuses an invisible or too long name before any write or send", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for _, name := range []string{testsupport.InvisibleText[0].Text, strings.Repeat("x", 101)} {
			w.runEvent(createPayload(strOpt("name", name)))
			w.refusedWith("can't be used")
		}
	})

	// ports: event-create-link.test.ts /event create names and dates refuses the date %j before any write or send
	t.Run("refuses a past or impossible date before any write or send", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for date, reply := range map[string]string{"2000-01-02": "passed", "2099-02-30": "isn't valid"} {
			w.runEvent(createPayload(strOpt("date", date)))
			w.refusedWith(reply)
		}
	})

	// ports: event-create-link.test.ts /event create refuses an event that already exists there, and points at its post
	t.Run("refuses an event that already exists there, and points at its post", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.runEvent(createPayload())
		event := w.events("TRUE")[0]
		w.runEvent(createPayload())
		if len(w.events("TRUE")) != 1 || len(w.ed.forumPosts()) != 1 {
			t.Error("a second event or post was made")
		}
		requireContains(t, w.reply(), "<#"+*event.ThreadID+">")
		requireContains(t, w.reply(), "already exists")
	})

	// ports: event-create-link.test.ts /event create refuses a member who is not an officer, with nothing written or sent
	t.Run("refuses a member who is not an officer, with nothing written or sent", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		got := w.runEvent(createAs(obj{"member": plainOf(memberID)}))
		if got.content() != refusal || got.deferred {
			t.Errorf("reply %q, deferred %v", got.content(), got.deferred)
		}
		if len(w.events("TRUE")) != 0 || len(w.ed.forumPosts()) != 0 {
			t.Error("something was written or sent")
		}
	})

	// ports: event-create-link.test.ts /event create says the server is not set up before setup, even to an officer
	t.Run("says the server is not set up before setup, even to an officer", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.exec(`DELETE FROM discord_bot.managed_channels WHERE guild_id = $1`, guildID)
		w.setConfig(nil)
		got := w.runEvent(createPayload())
		if got.content() != wantNotReady || len(w.events("TRUE")) != 0 {
			t.Errorf("reply %q", got.content())
		}
	})

	// ports: event-create-link.test.ts /event create when Discord fails keeps a pending row and no post, and recovers it when run again
	t.Run("keeps a pending row and no post, and recovers it when run again", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.ed.createErr = forbidden(client.OpCreateThread)
		w.runEvent(createPayload())
		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ThreadStatus != "pending" || rows[0].ThreadID != nil || rows[0].OverviewID != nil {
			t.Fatalf("events %+v", rows)
		}
		requireContains(t, w.reply(), "/event create")
		requireContains(t, w.reply(), "/event delete")

		w.ed.createErr = nil
		w.runEvent(createPayload())
		rows = w.events("TRUE")
		if len(rows) != 1 || rows[0].ThreadStatus != "active" {
			t.Fatalf("events %+v", rows)
		}
		requireContains(t, w.reply(), "Created")
	})

	// ports: event-create-link.test.ts /event create when Discord fails keeps the row pending and points at /event link when the post is unconfirmed
	t.Run("keeps the row pending and points at /event link when the post is unconfirmed", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.ed.createErr = networkFailure(client.OpCreateThread)
		w.runEvent(createPayload())
		if rows := w.events("TRUE"); len(rows) != 1 || rows[0].ThreadStatus != "pending" {
			t.Fatalf("events %+v", rows)
		}
		want := "Discord didn't confirm the post, so it may have been made. If **Fall Social** is in <#" + theForum +
			">, run /event link inside it and choose this event. If it isn't, make the post yourself in <#" + theForum + "> and run /event link inside it."
		requireEqual(t, w.reply(), want)
	})

	// ports: event-create-link.test.ts /event create when Discord fails makes no second post when run again after an unconfirmed post
	t.Run("makes no second post when run again after an unconfirmed post", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.ed.createErr = networkFailure(client.OpCreateThread)
		w.runEvent(createPayload())
		w.ed.createErr = nil
		w.runEvent(createPayload())
		if len(w.ed.forumPosts()) != 0 {
			t.Error("a second post was made")
		}
		if rows := w.events("TRUE"); len(rows) != 1 || rows[0].ThreadStatus != "pending" {
			t.Errorf("events %+v", rows)
		}
		want := "A post for **Fall Social** may already exist in <#" + theForum +
			">. Run /event link inside it and choose this event. If there is none, make the post yourself and run /event link there."
		requireEqual(t, w.reply(), want)
	})

	// ports: event-create-link.test.ts /event create when Discord fails names the refusal, and says to reword when the words were blocked
	t.Run("says to reword when the words were blocked, and explains other refusals", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for _, c := range []struct {
			err  error
			want string
		}{
			{apiRefusal(client.OpCreateThread, 400, 200000), "AutoMod blocked the post"},
			{apiRefusal(client.OpCreateThread, 400, 40067), "requires a tag"},
			{apiRefusal(client.OpCreateThread, 400, 160006), "limit on active posts"},
			{apiRefusal(client.OpCreateThread, 400, 99999), "Discord refused to create the post"},
		} {
			w.ed.createErr = c.err
			w.runEvent(createPayload())
			requireContains(t, w.reply(), c.want)
		}
		requireContains(t, w.reply(), "/event delete")
		// Wording blocked, the pending row cannot be retried as it is.
		w.ed.createErr = apiRefusal(client.OpCreateThread, 400, 200000)
		w.runEvent(createPayload())
		requireContains(t, w.reply(), "under different wording")
	})

	// ports: event-workflow-commands.test.ts /event create puts the people picked on their steps, and pings each in the post
	t.Run("puts the people picked on their steps, and pings each in the post", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		budget, engage := testsupport.FakeID(), testsupport.FakeID()
		w.runEvent(eventCommand("create", []any{
			strOpt("name", "Spring Gala"), strOpt("date", "2099-04-01"),
			obj{"name": "budget", "type": discord.OptionUser, "value": budget},
			obj{"name": "engage", "type": discord.OptionUser, "value": engage},
		}, officerFields(), residents(budget, engage)))

		event := w.events("TRUE")[0]
		requireEqual(t, w.owners(event.ID, "budget_sheet"), []string{budget})
		requireEqual(t, w.owners(event.ID, "engage_post"), []string{engage})
		made := w.ed.forumPosts()
		if len(made) != 1 {
			t.Fatalf("%d posts", len(made))
		}
		requireContains(t, made[0].Content, "⬜ Budget Sheet: <@"+budget+">", "⬜ Engage post: <@"+engage+">")
		if len(made[0].Mentions.Users) != 0 || len(made[0].buttons()) != 5 {
			t.Errorf("mentions %v, buttons %v", made[0].Mentions.Users, made[0].buttons())
		}
		var pinged [][]string
		for _, p := range w.ed.posts() {
			pinged = append(pinged, p.Mentions.Users)
		}
		requireEqual(t, pinged, [][]string{{budget}, {engage}})
	})

	// ports: event-create-link.test.ts /event create when the database fails names and logs a post it can't save, and /event link in it attaches it
	t.Run("names and logs a post it can't save, and /event link in it attaches it", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.denyColumnUpdate("events", "thread_id")
		w.runEvent(createPayload())
		posts := w.ed.forumPosts()
		if len(posts) != 1 {
			t.Fatalf("%d posts", len(posts))
		}
		threadID := posts[0].ThreadID
		pending := w.events("TRUE")
		if len(pending) != 1 || pending[0].ThreadStatus != "pending" {
			t.Fatalf("events %+v", pending)
		}
		requireContains(t, w.reply(), "<#"+threadID+">")
		requireContains(t, w.reply(), "/event link")
		logged := w.logs.String()
		if !strings.Contains(logged, threadID) || strings.Contains(logged, "Fall Social") {
			t.Errorf("the log %q must name the post and not the event's name", logged)
		}

		w.allowUpdates("events")
		w.runEvent(eventCommand("link", []any{strOpt("date", futureDate)}, with(officerFields(), inThread(threadID)), nil))
		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ID != pending[0].ID || rows[0].ThreadID == nil || *rows[0].ThreadID != threadID ||
			rows[0].OverviewID == nil || *rows[0].OverviewID != threadID || rows[0].ThreadStatus != "active" {
			t.Fatalf("events %+v", rows)
		}
		// Its first post is already the overview, so there is no second one.
		if len(w.ed.forumPosts()) != 1 || len(w.ed.posts()) != 0 {
			t.Errorf("%d posts, %d messages", len(w.ed.forumPosts()), len(w.ed.posts()))
		}
	})
}
