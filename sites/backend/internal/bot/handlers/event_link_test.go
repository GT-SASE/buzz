package handlers

import (
	"regexp"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// /event link, and the event whose post was deleted, from the router down to a real schema.
//
// ports: sites/discord-bot/test/db/event-create-link.test.ts describe("/event link") and
// describe("an event whose post was deleted").

var inertName = regexp.MustCompile("[@<>#\\[\\]`|*_~:/\\\\.\n\r]")

// linkIn is `/event link` run inside a post.
func linkIn(threadID string, fields obj, options ...any) obj {
	return eventCommand("link", options, with(fields, inThread(threadID)), nil)
}

func linkDate(threadID string, fields obj) obj {
	return linkIn(threadID, fields, strOpt("date", futureDate))
}

// shownOverviews are every overview text the bot drew in posts, in order: the first
// messages of forum posts, new messages, and edits.
func (w *eventWorld) shownOverviews() []string {
	var out []string
	for _, p := range w.ed.forumPosts() {
		out = append(out, p.Content)
	}
	for _, p := range w.ed.posts() {
		out = append(out, p.Content)
	}
	for _, p := range w.ed.edits() {
		out = append(out, p.Content)
	}
	return out
}

func lastOverview(texts []string) string {
	for i := len(texts) - 1; i >= 0; i-- {
		if strings.Contains(texts[i], "Status:") {
			return texts[i]
		}
	}
	return ""
}

func TestEventLink(t *testing.T) {
	t.Parallel()

	// ports: event-create-link.test.ts /event link adopts the post, names the event after it and posts an overview
	t.Run("adopts the post, names the event after it and posts an overview", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		threadID := w.addThread(theForum, "Spring Gala")

		w.runEvent(linkDate(threadID, officerFields()))

		rows := w.events("TRUE")
		sent := w.ed.posts()
		if len(rows) != 1 || len(sent) != 1 {
			t.Fatalf("%d events, %d messages", len(rows), len(sent))
		}
		event, overview := rows[0], sent[0]
		if overview.ThreadID != threadID {
			t.Errorf("the overview went to %s", overview.ThreadID)
		}
		requireContains(t, overview.Content, "**Spring Gala**", "Created by <@"+memberID+">")
		if event.Name != "Spring Gala" || event.Date != futureDate || event.ThreadID == nil || *event.ThreadID != threadID ||
			event.ThreadStatus != "active" || event.Status != "active" || event.OverviewID == nil || *event.OverviewID != overview.MessageID {
			t.Errorf("event %+v", event)
		}
		if got := w.count(`SELECT count(*)::int FROM discord_bot.events WHERE channel_id = $1 AND created_by = $2`, theForum, memberID); got != 1 {
			t.Errorf("the row was not made in the post's forum by the officer: %d", got)
		}
		requireContains(t, w.reply(), "Linked this post")
	})

	// ports: event-create-link.test.ts /event link makes one row and one overview from a replayed request
	t.Run("makes one row and one overview from a replayed request", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		payload := linkDate(w.addThread(theForum, "A Post"), officerFields())
		w.runEvent(payload)
		w.runEvent(payload)
		if len(w.events("TRUE")) != 1 || len(w.ed.posts()) != 1 {
			t.Errorf("%d events, %d messages", len(w.events("TRUE")), len(w.ed.posts()))
		}
	})

	// ports: event-create-link.test.ts /event link names the event inertly from a hostile title
	t.Run("names the event inertly from a hostile title", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.runEvent(linkDate(w.addThread(theForum, "<@&1> **Official** @everyone"), officerFields()))
		rows := w.events("TRUE")
		if len(rows) != 1 || inertName.MatchString(rows[0].Name) {
			t.Fatalf("events %+v", rows)
		}
		for _, p := range w.ed.posts() {
			if strings.Contains(p.Content, "<@&") {
				t.Errorf("a role mention in %q", p.Content)
			}
		}
	})

	// ports: event-create-link.test.ts /event link refuses a post titled with %s
	t.Run("refuses a post with no usable title", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		for _, title := range []string{"", "@#/:"} {
			w.runEvent(linkDate(w.addThread(theForum, title), officerFields()))
			w.refusedWith("title")
		}
	})

	// ports: event-create-link.test.ts /event link what it refuses
	t.Run("refuses a channel it must not adopt, whatever the payload claims", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		unmanaged, removed := testsupport.FakeID(), testsupport.FakeID()
		w.ed.channels[unmanaged] = client.ChannelSummary{ID: unmanaged, Type: discord.ChannelGuildForum, GuildID: guildID}
		w.addChannel(removed, "removed")
		w.ed.channels[removed] = client.ChannelSummary{ID: removed, Type: discord.ChannelGuildForum, GuildID: guildID}
		other := testsupport.FakeID()
		foreignThread := testsupport.FakeID()
		w.ed.channels[foreignThread] = client.ChannelSummary{ID: foreignThread, Type: discord.ChannelPublicThread, GuildID: other, ParentID: theForum, Name: "Odd post"}
		inUnmanaged := testsupport.FakeID()
		w.ed.channels[inUnmanaged] = client.ChannelSummary{ID: inUnmanaged, Type: discord.ChannelPublicThread, GuildID: guildID, ParentID: unmanaged, Name: "Odd post"}
		inRemoved := w.addThread(removed, "In old forum")

		for name, payload := range map[string]obj{
			"a forum itself": eventCommand("link", []any{strOpt("date", futureDate)},
				with(officerFields(), obj{"channel": obj{"id": theForum, "type": discord.ChannelGuildForum}}), nil),
			"a thread whose payload claims a managed parent Discord denies": linkDate(inUnmanaged, officerFields()),
			"another guild's thread":    linkDate(foreignThread, officerFields()),
			"a post in a removed forum": linkDate(inRemoved, officerFields()),
		} {
			w.runEvent(payload)
			if len(w.events("TRUE")) != 0 || len(w.ed.posts()) != 0 {
				t.Errorf("%s: something was stored or posted", name)
			}
			requireContains(t, w.reply(), "Run this inside")
		}
	})

	// ports: event-create-link.test.ts /event link says it could not confirm what Discord says the channel is
	t.Run("says nothing was changed when Discord cannot say what the channel is", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		threadID := w.addThread(theForum, "A Post")
		w.ed.describeErr[threadID] = networkFailure(client.OpReadChannel)
		w.runEvent(linkDate(threadID, officerFields()))
		w.refusedWith("could not confirm")
	})

	// ports: event-create-link.test.ts /event link refuses a post already held by an event
	t.Run("refuses a post already held by an event", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		threadID := w.addThread(theForum, "A Post")
		w.runEvent(linkDate(threadID, officerFields()))
		w.runEvent(linkDate(threadID, officerFields()))
		if len(w.events("TRUE")) != 1 || len(w.ed.posts()) != 1 {
			t.Errorf("%d events, %d messages", len(w.events("TRUE")), len(w.ed.posts()))
		}
		requireContains(t, w.reply(), "already belongs")
	})

	// ports: event-create-link.test.ts /event link posts its own overview, with its tasks, when a pending event adopts someone else's post
	t.Run("posts its own overview, with its tasks, when a pending event adopts someone else's post", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.ed.createErr = forbidden(client.OpCreateThread)
		w.runEvent(createPayload(strOpt("name", "A Post")))
		pending := w.events("TRUE")[0]
		w.addTask(pending.ID, "")
		threadID := w.addThread(theForum, "A Post")

		w.runEvent(linkDate(threadID, officerFields()))

		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ID != pending.ID || rows[0].ThreadID == nil || *rows[0].ThreadID != threadID {
			t.Fatalf("events %+v", rows)
		}
		// The post's first message is that person's, so the bot could never edit it.
		if rows[0].OverviewID == nil || *rows[0].OverviewID == threadID {
			t.Errorf("the overview is the post's first message: %+v", rows[0])
		}
		requireContains(t, lastOverview(w.shownOverviews()), "Book the room")
	})

	// ports: event-create-link.test.ts /event link refuses a member who is not an officer, with nothing written or sent
	t.Run("refuses a member who is not an officer, with nothing written or sent", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		got := w.runEvent(linkDate(w.addThread(theForum, "A Post"), obj{"member": plainOf(memberID)}))
		if got.content() != refusal || len(w.events("TRUE")) != 0 || len(w.ed.posts()) != 0 {
			t.Errorf("reply %q", got.content())
		}
	})
}

// lostWorld is an event with one task, in the state the first send to a deleted post
// leaves it: its row says the post is missing.
type lostWorld struct {
	*eventWorld
	id, oldThread string
}

func newLostWorld(t *testing.T) *lostWorld {
	t.Helper()
	w := newEventWorld(t)
	w.runEvent(createPayload())
	event := w.events("TRUE")[0]
	w.addTask(event.ID, "")
	w.exec(`UPDATE discord_bot.events SET thread_status = 'missing' WHERE id = $1`, event.ID)
	return &lostWorld{eventWorld: w, id: event.ID, oldThread: *event.ThreadID}
}

func TestLostEvent(t *testing.T) {
	t.Parallel()

	// ports: event-create-link.test.ts an event whose post was deleted gets a new post on the same row from /event create, showing its tasks
	t.Run("gets a new post on the same row from /event create, showing its tasks", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		before := len(w.ed.forumPosts())

		w.runEvent(createPayload())

		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ID != w.id || rows[0].ThreadStatus != "active" || *rows[0].ThreadID == w.oldThread {
			t.Fatalf("events %+v", rows)
		}
		if posts := w.ed.forumPosts(); len(posts) != before+1 {
			t.Fatalf("%d posts", len(posts))
		}
		requireContains(t, lastOverview(w.shownOverviews()), "Book the room")
		requireContains(t, w.reply(), "had lost its post", "reminders start again")
	})

	// ports: event-create-link.test.ts an event whose post was deleted keeps the row and its tasks when the new post is refused or unconfirmed
	t.Run("keeps the row and its tasks when the new post is refused or unconfirmed", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		w.ed.createErr = forbidden(client.OpCreateThread)
		w.runEvent(createPayload())
		requireContains(t, w.reply(), "tasks are kept")

		w.ed.createErr = networkFailure(client.OpCreateThread)
		w.runEvent(createPayload())
		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ID != w.id || rows[0].ThreadStatus != "missing" {
			t.Fatalf("events %+v", rows)
		}
		want := "Discord didn't confirm the post, so it may have been made. The event and its tasks are kept. If **Fall Social** is in <#" + theForum +
			">, run /event link inside it and choose this event. If it isn't, make the post yourself in <#" + theForum + "> and run /event link inside it."
		requireEqual(t, w.reply(), want)
	})

	// ports: event-create-link.test.ts an event whose post was deleted moves to someone else's post of the same title, with its tasks in a new overview
	t.Run("moves to someone else's post of the same title, with its tasks in a new overview", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		threadID := w.addThread(theForum, "Fall Social")

		w.runEvent(linkDate(threadID, officerFields()))

		rows := w.events("TRUE")
		if len(rows) != 1 || rows[0].ID != w.id || rows[0].ThreadID == nil || *rows[0].ThreadID != threadID || rows[0].ThreadStatus != "active" {
			t.Fatalf("events %+v", rows)
		}
		requireContains(t, lastOverview(w.shownOverviews()), "Book the room")
		requireContains(t, w.reply(), "reminders start again")
	})

	// ports: event-create-link.test.ts an event whose post was deleted /event link with the event chosen takes the event's whole short ID when it is typed and not chosen
	t.Run("takes the event's whole short ID when it is typed and not chosen", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		threadID := w.addThread(theForum, "Replacement Thread")
		w.runEvent(linkIn(threadID, officerFields(), strOpt("event", w.id[:8])))
		rows := w.events("TRUE")
		if rows[0].ID != w.id || rows[0].ThreadID == nil || *rows[0].ThreadID != threadID || rows[0].ThreadStatus != "active" {
			t.Fatalf("events %+v", rows)
		}
	})

	// ports: event-create-link.test.ts an event whose post was deleted /event link with the event chosen moves the row to a post with another title, keeping its name
	t.Run("moves the row to a post with another title, keeping its name", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		threadID := w.addThread(theForum, "Replacement Thread")
		w.runEvent(linkIn(threadID, officerFields(), strOpt("event", w.id)))
		rows := w.events("TRUE")
		if rows[0].ID != w.id || rows[0].Name != "Fall Social" || *rows[0].ThreadID != threadID || rows[0].ThreadStatus != "active" {
			t.Fatalf("events %+v", rows)
		}
		requireContains(t, w.reply(), "reminders start again")
	})

	// ports: event-create-link.test.ts an event whose post was deleted /event link with the event chosen refuses a deleted event and another guild's event
	t.Run("refuses a deleted event and another guild's event", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		w.exec(`UPDATE discord_bot.events SET deleted_at = now()`)
		foreign := w.foreignEvent("missing")
		for _, id := range []string{w.id, foreign} {
			w.runEvent(linkIn(w.addThread(theForum, "Replacement"), officerFields(), strOpt("event", id)))
			requireEqual(t, w.reply(), refusal)
		}
		if rows := w.events("thread_status = 'active'"); len(rows) != 0 {
			t.Errorf("events %+v", rows)
		}
	})

	// ports: event-create-link.test.ts an event whose post was deleted /event link with the event chosen asks for a date or an event when given neither
	t.Run("asks for a date or an event when given neither", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		w.runEvent(linkIn(w.addThread(theForum, "A Post"), officerFields()))
		w.refusedWith("event option")
	})

	t.Run("will not move an event to a post in another forum, nor give a closed event a post", func(t *testing.T) {
		t.Parallel()
		w := newLostWorld(t)
		other := testsupport.FakeID()
		w.addChannel(other, "active")
		w.ed.channels[other] = client.ChannelSummary{ID: other, Type: discord.ChannelGuildForum, GuildID: guildID}
		w.runEvent(linkIn(w.addThread(other, "Elsewhere"), officerFields(), strOpt("event", w.id)))
		requireContains(t, w.reply(), "belongs to <#"+theForum+">")

		w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, w.id)
		w.runEvent(linkIn(w.addThread(theForum, "Replacement"), officerFields(), strOpt("event", w.id)))
		requireContains(t, w.reply(), "is closed, so it can't take a new post")
		if rows := w.events("thread_status = 'active'"); len(rows) != 0 {
			t.Errorf("events %+v", rows)
		}
	})
}

// foreignEvent is an event of another guild, in the given post state, and its ID.
func (w *eventWorld) foreignEvent(threadStatus string) string {
	w.t.Helper()
	forum := w.foreignForum()
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events
		(guild_id, channel_id, name, event_date, created_by, thread_id, thread_status)
		VALUES ($1, $2, 'Theirs', '2099-01-15', $3, $4, $5::discord_bot.thread_status) RETURNING id::text`,
		w.foreign, forum, memberID, testsupport.FakeID(), threadStatus).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}
