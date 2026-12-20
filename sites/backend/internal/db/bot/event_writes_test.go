package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Ports of the event cases of test/db/access-layer.test.ts, test/db/event-create-link.test.ts
// and test/db/event-lifecycle.test.ts that reach the database: what the handlers
// there say about Discord is the handlers' to test.

const (
	eventDue  = "2030-01-10"
	unknownID = "99999999-9999-4999-8999-999999999999"
)

// eventRow is an event as the superuser reads it, so a test sees what a write left
// whatever the bot's own reads say.
func eventRow(t testing.TB, b *testdb.Bot, id string) map[string]any {
	t.Helper()
	rows := query(t, b, `SELECT status::text AS status, thread_status::text AS thread_status, thread_id, overview_message_id,
		post_attempt_at IS NOT NULL AS attempted, deleted_at IS NOT NULL AS deleted, updated_at
		FROM discord_bot.events WHERE id = $1`, id)
	if len(rows) != 1 {
		t.Fatalf("event %s: %d rows", id, len(rows))
	}
	return rows[0]
}

// newEvent is a pending event in the guild's channel, made by the bot.
func newEvent(t testing.TB, s *Store, g guild, name string) DiscordBotEvent {
	t.Helper()
	event, err := s.CreateEvent(context.Background(), NewEvent{GuildID: g.GuildID, ChannelID: g.ChannelID, ActorID: fakeID(), Name: name, EventDate: eventDue})
	noError(t, err)
	return event
}

// ports: test/db/access-layer.test.ts describe("events")
func TestEventWrites(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)

	// ports: test/db/access-layer.test.ts events creates a pending event, refusing a second by the same officer until it has a post
	t.Run("creates a pending event, refusing a second by the same officer until it has a post", func(t *testing.T) {
		t.Parallel()
		officer := fakeID()
		create := func() (DiscordBotEvent, error) {
			return s.CreateEvent(ctx, NewEvent{GuildID: g.GuildID, ChannelID: g.ChannelID, ActorID: officer, Name: "Retried", EventDate: eventDue})
		}
		first, err := create()
		noError(t, err)
		if first.Name != "Retried" || first.EventDate.Time.Format("2006-01-02") != eventDue || first.Status != DiscordBotEventStatusActive ||
			first.ThreadStatus != DiscordBotThreadStatusPending || first.ThreadID != nil || first.CreatedBy != officer {
			t.Fatalf("created %+v", first)
		}
		_, err = create()
		wantError(t, err, Conflict, "23505")

		attached, err := s.AttachEventPost(ctx, g.GuildID, first.ID, fakeID(), fakeID())
		noError(t, err)
		if attached.ThreadStatus != DiscordBotThreadStatusActive {
			t.Fatalf("attached %+v", attached)
		}
		_, err = s.AttachEventPost(ctx, g.GuildID, first.ID, fakeID(), fakeID())
		wantError(t, err, NotFound, "")
		_, err = create()
		noError(t, err)
	})

	// ports: test/db/event-workflow-commands.test.ts the event workflow functions makes the steps for a new event in the same insert
	t.Run("makes a step of every kind with the event", func(t *testing.T) {
		t.Parallel()
		rows := query(t, b, `SELECT kind::text AS kind, status::text AS status FROM discord_bot.event_steps AS step WHERE event_id = $1 ORDER BY step.kind`,
			newEvent(t, s, g, "Steps").ID)
		want := []string{"budget_sheet", "engage_post", "engage_picture", "budget_approved", "slides", "food_pickup"}
		if len(rows) != len(want) {
			t.Fatalf("steps %v", rows)
		}
		for i, kind := range want {
			if rows[i]["kind"] != kind || rows[i]["status"] != "open" {
				t.Fatalf("step %d is %v, want open %s", i, rows[i], kind)
			}
		}
	})

	// ports: test/db/access-layer.test.ts events gives the post attempt to one caller until given back, and none once posted
	t.Run("gives the post attempt to one caller until given back, and none once posted", func(t *testing.T) {
		t.Parallel()
		event := newEvent(t, s, g, "Attempted")
		claim := func() bool {
			t.Helper()
			ok, err := s.ClaimEventPostAttempt(ctx, g.GuildID, event.ID)
			noError(t, err)
			return ok
		}
		release := func() bool {
			t.Helper()
			ok, err := s.ReleaseEventPostAttempt(ctx, g.GuildID, event.ID)
			noError(t, err)
			return ok
		}
		if !claim() || claim() {
			t.Fatal("the first claim must win and the second lose")
		}
		exec(t, b, "UPDATE discord_bot.events SET post_attempt_at = now() - interval '1 day' WHERE id = $1", event.ID)
		if claim() {
			t.Fatal("an old attempt is still held until it is given back")
		}
		if !release() || !claim() {
			t.Fatal("a released attempt can be claimed again")
		}
		_, err := s.SetEventThread(ctx, g.GuildID, event.ID, fakeID())
		noError(t, err)
		if claim() || release() {
			t.Fatal("a posted event has no attempt to claim or give back")
		}
	})

	// ports: test/db/access-layer.test.ts events creates an event already attached to a post, once per live post
	t.Run("creates an event already attached to a post, once per live post", func(t *testing.T) {
		t.Parallel()
		threadID := fakeID()
		linked := func() (DiscordBotEvent, error) {
			return s.CreateLinkedEvent(ctx, NewLinkedEvent{
				NewEvent: NewEvent{GuildID: g.GuildID, ChannelID: g.ChannelID, ActorID: fakeID(), Name: "Linked", EventDate: eventDue},
				ThreadID: threadID,
			})
		}
		first, err := linked()
		noError(t, err)
		if first.ThreadID == nil || *first.ThreadID != threadID || first.ThreadStatus != DiscordBotThreadStatusActive || first.OverviewMessageID != nil {
			t.Fatalf("linked %+v", first)
		}
		_, err = linked()
		wantError(t, err, Conflict, "23505")

		_, err = s.SoftDeleteEvent(ctx, g.GuildID, first.ID)
		noError(t, err)
		again, err := linked()
		noError(t, err)
		if again.ThreadID == nil || *again.ThreadID != threadID {
			t.Fatalf("relinked %+v", again)
		}
	})

	// ports: test/db/access-layer.test.ts events links a thread, marks it missing, links again, sets the overview and closes once
	t.Run("links a thread, marks it missing, links again, sets the overview and closes once", func(t *testing.T) {
		t.Parallel()
		event := newEvent(t, s, g, "Thread")
		wantError(t, s.MarkEventThreadMissing(ctx, g.GuildID, event.ID), NotFound, "")

		threadID := fakeID()
		linked, err := s.SetEventThread(ctx, g.GuildID, event.ID, threadID)
		noError(t, err)
		if linked.ThreadID == nil || *linked.ThreadID != threadID || linked.ThreadStatus != DiscordBotThreadStatusActive {
			t.Fatalf("linked %+v", linked)
		}
		_, err = s.SetEventThread(ctx, g.GuildID, event.ID, threadID)
		wantError(t, err, NotFound, "")
		// Another live event cannot take the same thread.
		_, err = s.SetEventThread(ctx, g.GuildID, newEvent(t, s, g, "Second").ID, threadID)
		wantError(t, err, Conflict, "23505")

		noError(t, s.MarkEventThreadMissing(ctx, g.GuildID, event.ID))
		if got := eventRow(t, b, event.ID)["thread_status"]; got != "missing" {
			t.Fatalf("thread status %v", got)
		}
		relinked, err := s.SetEventThread(ctx, g.GuildID, event.ID, fakeID())
		noError(t, err)
		if relinked.ThreadStatus != DiscordBotThreadStatusActive {
			t.Fatalf("relinked %+v", relinked)
		}

		messageID := fakeID()
		overview, err := s.SetEventOverviewMessage(ctx, g.GuildID, event.ID, messageID)
		noError(t, err)
		if overview.OverviewMessageID == nil || *overview.OverviewMessageID != messageID {
			t.Fatalf("overview %+v", overview)
		}
		closed, err := s.CloseEvent(ctx, g.GuildID, event.ID)
		noError(t, err)
		if closed.Status != DiscordBotEventStatusClosed {
			t.Fatalf("closed %+v", closed)
		}
		_, err = s.CloseEvent(ctx, g.GuildID, event.ID)
		wantError(t, err, NotFound, "")
	})

	// ports: test/db/access-layer.test.ts events hides a deleted event, and changes nothing for it, another guild's or an unknown one
	t.Run("hides a deleted event, and changes nothing for it, another guild's or an unknown one", func(t *testing.T) {
		t.Parallel()
		other := insertGuild(t, s)
		foreign := insertEvent(t, b, other)
		deleted := insertEvent(t, b, g)
		exec(t, b, "UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1", deleted, fakeID())
		insertTask(t, b, g, deleted)

		// The count is of the tasks deleted with it.
		count, err := s.SoftDeleteEvent(ctx, g.GuildID, deleted)
		noError(t, err)
		if count != 1 {
			t.Fatalf("deleted %d tasks, want 1", count)
		}
		if got := query(t, b, "SELECT count(*)::int AS n FROM discord_bot.tasks WHERE event_id = $1 AND deleted_at IS NULL", deleted)[0]["n"]; got != int32(0) {
			t.Fatalf("%v live tasks left under a deleted event", got)
		}
		listed, err := s.ListEvents(ctx, g.GuildID)
		noError(t, err)
		for _, e := range listed.Rows {
			if e.ID == deleted {
				t.Fatal("a deleted event is listed")
			}
		}

		before := []map[string]any{eventRow(t, b, foreign), eventRow(t, b, deleted)}
		for _, id := range []string{foreign, deleted, unknownID} {
			writes := map[string]error{}
			_, writes["close"] = s.CloseEvent(ctx, g.GuildID, id)
			_, writes["delete"] = s.SoftDeleteEvent(ctx, g.GuildID, id)
			_, writes["thread"] = s.SetEventThread(ctx, g.GuildID, id, fakeID())
			writes["missing"] = s.MarkEventThreadMissing(ctx, g.GuildID, id)
			_, writes["overview"] = s.SetEventOverviewMessage(ctx, g.GuildID, id, fakeID())
			_, writes["post"] = s.AttachEventPost(ctx, g.GuildID, id, fakeID(), fakeID())
			for name, err := range writes {
				if failure := (*Error)(nil); !errors.As(err, &failure) || failure.Category != NotFound {
					t.Fatalf("%s on %s: got %v, want not_found", name, id, err)
				}
			}
			claimed, err := s.ClaimEventPostAttempt(ctx, g.GuildID, id)
			noError(t, err)
			if claimed {
				t.Fatalf("claimed a post attempt on %s", id)
			}
		}
		after := []map[string]any{eventRow(t, b, foreign), eventRow(t, b, deleted)}
		for i := range before {
			for column, value := range before[i] {
				if fmt.Sprint(after[i][column]) != fmt.Sprint(value) {
					t.Fatalf("a refused write changed %s of event %d: %v then %v", column, i, value, after[i][column])
				}
			}
		}
		if got := eventRow(t, b, foreign)["status"]; got != "active" {
			t.Fatalf("another guild's event is %v", got)
		}
	})

	// ports: test/db/event-lifecycle.test.ts /event delete is gone from every read once deleted
	t.Run("is gone from every read once deleted", func(t *testing.T) {
		t.Parallel()
		own := insertGuild(t, s)
		event := newEvent(t, s, own, "Gone")
		named := NewEvent{GuildID: own.GuildID, ChannelID: own.ChannelID, Name: "Gone", EventDate: eventDue}
		found, err := s.ListEventsNamed(ctx, named)
		noError(t, err)
		if len(found) != 1 || found[0].ID != event.ID {
			t.Fatalf("found %v before the delete", found)
		}
		_, err = s.SoftDeleteEvent(ctx, own.GuildID, event.ID)
		noError(t, err)
		found, err = s.ListEventsNamed(ctx, named)
		noError(t, err)
		listed, err := s.ListEvents(ctx, own.GuildID)
		noError(t, err)
		if len(found) != 0 || len(listed.Rows) != 0 {
			t.Fatalf("a deleted event is read: %v, %v", found, listed.Rows)
		}
		// A deleted event stays deleted, and its history keeps the row it was.
		if got := query(t, b, "SELECT count(*)::int AS n FROM discord_bot.row_versions WHERE source_table = 'events' AND row_id = $1", event.ID)[0]["n"]; got != int32(1) {
			t.Fatalf("%v history rows for the delete, want 1", got)
		}
	})

	// ports: test/db/access-layer.test.ts events lists active events first at the cap, then the latest dates
	t.Run("lists active events first at the cap, then the latest dates", func(t *testing.T) {
		t.Parallel()
		own := insertGuild(t, s)
		exec(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, status)
			SELECT $1::text, $2::text, 'Old ' || n, date '2030-01-15', $3::text, 'closed' FROM generate_series(1, 101) AS n`,
			own.GuildID, own.ChannelID, fakeID())
		live := newEvent(t, s, own, "Live")
		listed, err := s.ListEvents(ctx, own.GuildID)
		noError(t, err)
		if len(listed.Rows) != 100 || !listed.Truncated {
			t.Fatalf("%d rows, truncated %v, want 100 and true", len(listed.Rows), listed.Truncated)
		}
		if listed.Rows[0].ID != live.ID {
			t.Fatalf("first is %s, want the active event %s", listed.Rows[0].Name, live.Name)
		}
	})

	// ports: test/db/event-create-link.test.ts /event create refuses an event that already exists there, and points at its post
	t.Run("finds the events of one name and date in one forum", func(t *testing.T) {
		t.Parallel()
		own := insertGuild(t, s)
		first, second := newEvent(t, s, own, "Same"), newEvent(t, s, own, "Same")
		newEvent(t, s, own, "Other")
		found, err := s.ListEventsNamed(ctx, NewEvent{GuildID: own.GuildID, ChannelID: own.ChannelID, Name: "Same", EventDate: eventDue})
		noError(t, err)
		if len(found) != 2 {
			t.Fatalf("found %d events, want 2", len(found))
		}
		if found[0].ID >= found[1].ID || (found[0].ID != first.ID && found[0].ID != second.ID) {
			t.Fatalf("not the two, oldest ID first: %s, %s", found[0].ID, found[1].ID)
		}
		other, err := s.ListEventsNamed(ctx, NewEvent{GuildID: own.GuildID, ChannelID: fakeID(), Name: "Same", EventDate: eventDue})
		noError(t, err)
		if len(other) != 0 {
			t.Fatalf("another forum's events: %v", other)
		}
	})

	// ports: test/db/history-and-rules.test.ts what the triggers refused, the bot's writes refuse adds an event under a removed channel: CF410, and not under an unavailable one
	t.Run("refuses an event under a removed channel, but not under an unavailable one", func(t *testing.T) {
		t.Parallel()
		own := insertGuild(t, s)
		_, err := s.ApplyConfigChange(ctx, ConfigChangeInput{GuildID: own.GuildID, ActorID: fakeID(), ExpectedVersion: 2, RemoveChannelIDs: []string{own.ChannelID}})
		noError(t, err)
		_, err = s.CreateEvent(ctx, NewEvent{GuildID: own.GuildID, ChannelID: own.ChannelID, ActorID: fakeID(), Name: "Late", EventDate: eventDue})
		wantError(t, err, ParentUnavailable, "CF410")
		_, err = s.CreateLinkedEvent(ctx, NewLinkedEvent{
			NewEvent: NewEvent{GuildID: own.GuildID, ChannelID: own.ChannelID, ActorID: fakeID(), Name: "Late", EventDate: eventDue},
			ThreadID: fakeID(),
		})
		wantError(t, err, ParentUnavailable, "CF410")

		// A forum the health check could not reach is not one an admin removed.
		gone := insertGuild(t, s)
		marked, err := s.MarkChannelUnavailable(ctx, gone.GuildID, gone.ChannelID)
		noError(t, err)
		if !marked {
			t.Fatal("the channel was not marked unavailable")
		}
		_, err = s.CreateEvent(ctx, NewEvent{GuildID: gone.GuildID, ChannelID: gone.ChannelID, ActorID: fakeID(), Name: "Still on", EventDate: eventDue})
		noError(t, err)
	})

	// ports: test/db/event-create-link.test.ts describe("names and dates")
	t.Run("refuses a name or date the table would not take, before any query", func(t *testing.T) {
		t.Parallel()
		for name, in := range map[string]NewEvent{
			"blank name":     {Name: "  ", EventDate: eventDue},
			"long name":      {Name: strings.Repeat("a", 101), EventDate: eventDue},
			"NUL in a name":  {Name: "a\x00b", EventDate: eventDue},
			"no date":        {Name: "Social", EventDate: ""},
			"impossible day": {Name: "Social", EventDate: "2030-02-30"},
			"too early":      {Name: "Social", EventDate: "1999-12-31"},
			"not a date":     {Name: "Social", EventDate: "next friday"},
		} {
			in.GuildID, in.ChannelID, in.ActorID = g.GuildID, g.ChannelID, fakeID()
			_, err := s.CreateEvent(ctx, in)
			wantError(t, err, InvalidInput, "")
			_, err = s.ListEventsNamed(ctx, in)
			wantError(t, err, InvalidInput, "")
			_ = name
		}
		// A hostile name is stored as it is: it is the render boundary's to make inert.
		hostile := "@everyone <@123> [x](https://example.com) `code` \u202e"
		stored, err := s.CreateEvent(ctx, NewEvent{GuildID: g.GuildID, ChannelID: g.ChannelID, ActorID: fakeID(), Name: hostile, EventDate: eventDue})
		noError(t, err)
		if stored.Name != hostile {
			t.Fatalf("stored %q", stored.Name)
		}
	})

	// ports: test/db/event-workflow-commands.test.ts the event workflow functions cannot be steered to another guild's event by its ID alone
	t.Run("takes a guild and an event ID that can name an event", func(t *testing.T) {
		t.Parallel()
		_, err := s.CloseEvent(ctx, "123", unknownID)
		wantError(t, err, InvalidInput, "")
		_, err = s.SetEventThread(ctx, g.GuildID, "not-a-uuid", fakeID())
		wantError(t, err, InvalidInput, "")
		_, err = s.SoftDeleteEvent(ctx, g.GuildID, "")
		wantError(t, err, InvalidInput, "")
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it: events
	t.Run("keeps the old row of each change", func(t *testing.T) {
		t.Parallel()
		event := newEvent(t, s, g, "History")
		_, err := s.SetEventOverviewMessage(ctx, g.GuildID, event.ID, fakeID())
		noError(t, err)
		_, err = s.CloseEvent(ctx, g.GuildID, event.ID)
		noError(t, err)
		got := query(t, b, `SELECT old_row->>'status' AS status, old_row->>'overview_message_id' AS overview
			FROM discord_bot.row_versions WHERE source_table = 'events' AND row_id = $1 ORDER BY id`, event.ID)
		if len(got) != 2 || got[0]["status"] != "active" || got[0]["overview"] != nil || got[1]["status"] != "active" || got[1]["overview"] == nil {
			t.Fatalf("history %v", got)
		}
	})
}

// A delete that was asked first checks, inside its own transaction, that the event and its
// tasks are what the officer was shown.
//
// ports: sites/discord-bot/test/db-concurrency/bot-writes.test.ts describe("a task and its event, from the bot alone"): a new task and the event's soft delete do not deadlock, and no task is left live under the deleted event
func TestSoftDeleteEventAsShown(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	liveTasks := func(eventID string) int {
		return int(query(t, b, `SELECT count(*)::int AS n FROM discord_bot.tasks WHERE event_id = $1 AND deleted_at IS NULL`, eventID)[0]["n"].(int32))
	}

	t.Run("deletes when the check says it is as shown, and sees the event and its tasks as they stand", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		insertTask(t, b, g, eventID)
		insertTask(t, b, g, eventID)
		var seen int
		deleted, err := s.SoftDeleteEventAsShown(ctx, g.GuildID, eventID, func(event DiscordBotEvent, tasks Capped[DiscordBotTask]) bool {
			seen = len(tasks.Rows)
			return event.ID == eventID && !tasks.Truncated
		})
		noError(t, err)
		if deleted != 2 || seen != 2 || liveTasks(eventID) != 0 || !eventRow(t, b, eventID)["deleted"].(bool) {
			t.Errorf("deleted %d, saw %d, live %d", deleted, seen, liveTasks(eventID))
		}
	})

	t.Run("deletes nothing when the check says it is not as shown", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		insertTask(t, b, g, eventID)
		_, err := s.SoftDeleteEventAsShown(ctx, g.GuildID, eventID, func(DiscordBotEvent, Capped[DiscordBotTask]) bool { return false })
		wantError(t, err, StaleVersion, "")
		if eventRow(t, b, eventID)["deleted"].(bool) || liveTasks(eventID) != 1 {
			t.Error("something was deleted")
		}
	})

	t.Run("does not ask about an event that is not live in this guild", func(t *testing.T) {
		t.Parallel()
		asked := false
		check := func(DiscordBotEvent, Capped[DiscordBotTask]) bool { asked = true; return true }
		_, err := s.SoftDeleteEventAsShown(ctx, g.GuildID, unknownID, check)
		wantError(t, err, NotFound, "")
		_, err = s.SoftDeleteEventAsShown(ctx, insertGuild(t, s).GuildID, insertEvent(t, b, g), check)
		wantError(t, err, NotFound, "")
		if asked {
			t.Error("the check ran for an event that is not there")
		}
	})

	t.Run("makes a task wait for the check, then refuses it under the deleted event", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, b, g)
		insertTask(t, b, g, eventID)
		inCheck, release := make(chan struct{}), make(chan struct{})
		type outcome struct {
			deleted int
			err     error
		}
		deleting := make(chan outcome, 1)
		go func() {
			deleted, err := s.SoftDeleteEventAsShown(ctx, g.GuildID, eventID, func(_ DiscordBotEvent, tasks Capped[DiscordBotTask]) bool {
				close(inCheck)
				<-release
				return len(tasks.Rows) == 1
			})
			deleting <- outcome{deleted, err}
		}()
		<-inCheck
		creating := make(chan error, 1)
		go func() {
			_, err := s.CreateTask(ctx, NewTask{
				GuildID: g.GuildID, EventID: eventID, AssigneeID: fakeID(), ActorID: fakeID(), Description: "Too late", DueDate: fixtureDueDate,
			})
			creating <- err
		}()
		// The new task cannot be added while the check holds the event, so nothing the
		// check did not see can be deleted with the event.
		select {
		case err := <-creating:
			t.Fatalf("a task was added while the delete held the event: %v", err)
		case <-time.After(500 * time.Millisecond):
		}
		close(release)
		got := <-deleting
		noError(t, got.err)
		if got.deleted != 1 {
			t.Errorf("deleted %d tasks, want the 1 that was checked", got.deleted)
		}
		wantError(t, <-creating, ParentUnavailable, "CF410")
		if liveTasks(eventID) != 0 {
			t.Error("a task is live under the deleted event")
		}
	})
}
