package bot

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// What the pickers and the commands read about tasks and events. Ports of the
// autocomplete cases of test/db/task-done.test.ts, test/db/task-manage.test.ts and
// test/db/task-notices.test.ts that the database answers; how a choice is labelled is
// tested with the handlers.

// idsOf is the IDs of the choices, in order.
func taskIDs(choices []TaskChoice) []string {
	ids := make([]string, len(choices))
	for i, c := range choices {
		ids[i] = c.ID
	}
	return ids
}

func eventIDs(choices []EventChoice) []string {
	ids := make([]string, len(choices))
	for i, c := range choices {
		ids[i] = c.ID
	}
	return ids
}

// taskWith puts a task on the event with the given fields, as the superuser, and
// returns its ID. id is the task's UUID, or "" for a fresh one.
func taskWith(t testing.TB, b *testdb.Bot, g guild, eventID, id, assignee, description, due string) string {
	t.Helper()
	if id == "" {
		id = query(t, b, "SELECT gen_random_uuid()::text AS id")[0]["id"].(string)
	}
	exec(t, b, `INSERT INTO discord_bot.tasks (id, event_id, guild_id, assignee_id, description, due_date, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, eventID, g.GuildID, assignee, description, due, fakeID())
	return id
}

// ports: test/db/task-done.test.ts describe("autocomplete")
func TestSearchTasks(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	eventID := insertEvent(t, b, g)
	mine, theirs := fakeID(), fakeID()
	late := taskWith(t, b, g, eventID, "", mine, "Print the posters", "2030-03-01")
	soon := taskWith(t, b, g, eventID, "", theirs, "Print the badges", "2030-01-05")
	soonToo := taskWith(t, b, g, eventID, "", mine, "Book the room", "2030-01-05")
	done := taskWith(t, b, g, eventID, "", mine, "Print the tickets", "2030-02-01")
	exec(t, b, "UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1", done)

	// ports: test/db/task-done.test.ts autocomplete limits task.done to a member's own tasks, and shows an officer all
	t.Run("offers an officer every open task and a member their own, soonest first, then by ID", func(t *testing.T) {
		all, err := s.SearchOpenTasks(ctx, g.GuildID, "print")
		noError(t, err)
		if want := []string{soon, late}; !slices.Equal(taskIDs(all), want) {
			t.Errorf("officer's choices = %v, want %v", taskIDs(all), want)
		}
		own, err := s.SearchOwnOpenTasks(ctx, g.GuildID, mine, "print")
		noError(t, err)
		if want := []string{late}; !slices.Equal(taskIDs(own), want) {
			t.Errorf("member's choices = %v, want %v", taskIDs(own), want)
		}
		both, err := s.SearchOpenTasks(ctx, g.GuildID, "")
		noError(t, err)
		first, second := min(soon, soonToo), max(soon, soonToo)
		if want := []string{first, second, late}; !slices.Equal(taskIDs(both), want) {
			t.Errorf("every open task = %v, want %v", taskIDs(both), want)
		}
		if both[0].DueDate != "2030-01-05" || both[0].Status != DiscordBotTaskStatusOpen {
			t.Errorf("first choice = %+v", both[0])
		}
	})

	// ports: test/db/task-notices.test.ts deleting a done task offers it in the picker, marked done and after open ones
	t.Run("offers done tasks to /task delete after open ones", func(t *testing.T) {
		live, err := s.SearchLiveTasks(ctx, g.GuildID, "print")
		noError(t, err)
		if want := []string{soon, late, done}; !slices.Equal(taskIDs(live), want) {
			t.Errorf("live choices = %v, want %v", taskIDs(live), want)
		}
		if live[2].Status != DiscordBotTaskStatusDone {
			t.Errorf("last choice %+v, want it marked done", live[2])
		}
	})

	t.Run("keeps out tasks that are deleted, on a closed event, or in another guild", func(t *testing.T) {
		other := insertGuild(t, s)
		otherEvent := insertEvent(t, b, other)
		taskWith(t, b, other, otherEvent, "", mine, "Print in another guild", "2030-01-01")
		closed := insertEvent(t, b, g)
		taskWith(t, b, g, closed, "", mine, "Print on a closed event", "2030-01-01")
		closeEvent(t, b, closed)
		gone := taskWith(t, b, g, eventID, "", mine, "Print what was deleted", "2030-01-01")
		exec(t, b, "UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1", gone)

		for name, search := range map[string]func() ([]TaskChoice, error){
			"open":  func() ([]TaskChoice, error) { return s.SearchOpenTasks(ctx, g.GuildID, "print") },
			"own":   func() ([]TaskChoice, error) { return s.SearchOwnOpenTasks(ctx, g.GuildID, mine, "print") },
			"live":  func() ([]TaskChoice, error) { return s.SearchLiveTasks(ctx, g.GuildID, "print") },
			"short": func() ([]TaskChoice, error) { return s.SearchLiveTasksByIDPrefix(ctx, g.GuildID, gone[:8]) },
		} {
			got, err := search()
			noError(t, err)
			for _, c := range got {
				if strings.Contains(c.Description, "another guild") || strings.Contains(c.Description, "closed event") || strings.Contains(c.Description, "deleted") {
					t.Errorf("%s search offered %q", name, c.Description)
				}
			}
		}
	})

	t.Run("matches the text literally, ignoring case, and cuts a long term", func(t *testing.T) {
		eventID := insertEvent(t, b, g)
		percent := taskWith(t, b, g, eventID, "", mine, "Raise 100% of the budget", "2030-05-01")
		under := taskWith(t, b, g, eventID, "", mine, "Name_tag sheets", "2030-05-02")
		slash := taskWith(t, b, g, eventID, "", mine, `Fix C:\Users path`, "2030-05-03")
		taskWith(t, b, g, eventID, "", mine, "Raise 1000 and nothing else", "2030-05-04")
		taskWith(t, b, g, eventID, "", mine, "NameXtag sheets", "2030-05-05")
		for _, c := range []struct{ term, want string }{
			{"100%", percent}, {"name_tag", under}, {`c:\users`, slash}, {"RAISE 100%", percent},
		} {
			got, err := s.SearchOpenTasks(ctx, g.GuildID, c.term)
			noError(t, err)
			if !slices.Equal(taskIDs(got), []string{c.want}) {
				t.Errorf("term %q found %v, want only %s", c.term, taskIDs(got), c.want)
			}
		}
		// A term longer than 100 code points is cut to 100, so the cut text still matches.
		long := taskWith(t, b, g, eventID, "", mine, strings.Repeat("a", 100)+"tail", "2030-06-01")
		got, err := s.SearchOpenTasks(ctx, g.GuildID, strings.Repeat("a", 100)+"nothing like the tail")
		noError(t, err)
		if !slices.Contains(taskIDs(got), long) {
			t.Errorf("a long term found %v, want it to include %s", taskIDs(got), long)
		}
	})

	t.Run("refuses a term the database would refuse", func(t *testing.T) {
		for _, term := range []string{"a\x00b", "a\xffb"} {
			_, err := s.SearchOpenTasks(ctx, g.GuildID, term)
			wantError(t, err, InvalidInput, "")
		}
	})

	t.Run("offers at most 25 choices", func(t *testing.T) {
		busy := insertEvent(t, b, g)
		for i := range 30 {
			taskWith(t, b, g, busy, "", fakeID(), fmt.Sprintf("Many things %02d", i), "2031-01-01")
		}
		got, err := s.SearchOpenTasks(ctx, g.GuildID, "many things")
		noError(t, err)
		if len(got) != 25 {
			t.Errorf("%d choices, want 25", len(got))
		}
	})

	// ports: test/db/task-done.test.ts autocomplete finds a task by its short ID, first, and only within the caller's rows
	// ports: test/db/task-notices.test.ts text typed instead of a picker choice takes an assignee's whole short ID for their own task
	t.Run("finds a task by the start of its ID, within the rows the caller may see", func(t *testing.T) {
		busy := insertEvent(t, b, g)
		// Their own assignee, so no task made above can start with the same digits.
		mine := fakeID()
		mineID := taskWith(t, b, g, busy, "abcd1234-0000-4000-8000-000000000001", mine, "Ours", "2030-01-01")
		theirID := taskWith(t, b, g, busy, "abcd1234-0000-4000-8000-000000000002", theirs, "Theirs", "2030-01-01")
		taskWith(t, b, g, busy, "abce0000-0000-4000-8000-000000000003", mine, "Next door", "2030-01-01")
		exec(t, b, "UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1", "abcd1234-0000-4000-8000-000000000002")

		openAll, err := s.SearchOpenTasksByIDPrefix(ctx, g.GuildID, "abcd1234")
		noError(t, err)
		if !slices.Equal(taskIDs(openAll), []string{mineID}) {
			t.Errorf("open tasks by prefix = %v, want only the open one", taskIDs(openAll))
		}
		// Seven digits: a task made above with a random ID can start with four.
		liveAll, err := s.SearchLiveTasksByIDPrefix(ctx, g.GuildID, "abcd123")
		noError(t, err)
		if !slices.Equal(taskIDs(liveAll), []string{mineID, theirID}) {
			t.Errorf("live tasks by prefix = %v, want both, by ID", taskIDs(liveAll))
		}
		ownOnly, err := s.SearchOwnOpenTasksByIDPrefix(ctx, g.GuildID, theirs, "abcd1234")
		noError(t, err)
		if len(ownOnly) != 0 {
			t.Errorf("a member found %v by the ID of a task that is done and not theirs", taskIDs(ownOnly))
		}
		mineOnly, err := s.SearchOwnOpenTasksByIDPrefix(ctx, g.GuildID, mine, "a")
		noError(t, err)
		if want := []string{mineID, "abce0000-0000-4000-8000-000000000003"}; !slices.Equal(taskIDs(mineOnly), want) {
			t.Errorf("a one-digit prefix found %v, want %v", taskIDs(mineOnly), want)
		}
	})

	// ports: test/db/task-notices.test.ts text typed instead of a picker choice won't guess between two tasks sharing a short ID
	t.Run("returns every task that shares a short ID, so the caller can refuse to guess", func(t *testing.T) {
		busy := insertEvent(t, b, g)
		one := taskWith(t, b, g, busy, "feedbeef-0000-4000-8000-00000000000a", mine, "One", "2030-01-01")
		two := taskWith(t, b, g, busy, "feedbeef-1111-4000-8000-00000000000b", mine, "Two", "2030-01-01")
		got, err := s.SearchOwnOpenTasksByIDPrefix(ctx, g.GuildID, mine, "feedbeef")
		noError(t, err)
		if !slices.Equal(taskIDs(got), []string{one, two}) {
			t.Errorf("found %v, want both", taskIDs(got))
		}
	})

	t.Run("refuses a prefix that is not 1 to 8 lowercase hex digits", func(t *testing.T) {
		for _, prefix := range []string{"", "ABCD", "abcdefg1", "abcd12345", "ab-cd", "'; --"} {
			_, err := s.SearchOpenTasksByIDPrefix(ctx, g.GuildID, prefix)
			if err == nil {
				t.Errorf("prefix %q was accepted", prefix)
				continue
			}
			wantError(t, err, InvalidInput, "")
		}
	})
}

// ports: test/db/task-manage.test.ts it("offers an officer tasks to edit and delete, and open events to assign to")
func TestSearchEvents(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	g := insertGuild(t, s)
	event := func(id, name, date string) string {
		exec(t, b, `INSERT INTO discord_bot.events (id, guild_id, channel_id, name, event_date, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, g.GuildID, g.ChannelID, name, date, fakeID())
		return id
	}
	older := event("11111111-0000-4000-8000-000000000001", "General meeting", "2030-01-10")
	newer := event("11111111-0000-4000-8000-000000000002", "General social", "2030-03-10")
	closed := event("22222222-0000-4000-8000-000000000003", "General wrap-up", "2030-02-10")
	closeEvent(t, b, closed)
	gone := event("33333333-0000-4000-8000-000000000004", "General cancelled", "2030-04-10")
	exec(t, b, "UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1", gone)

	t.Run("offers the events a task can still go to, latest date first", func(t *testing.T) {
		got, err := s.SearchOpenEvents(ctx, g.GuildID, "general")
		noError(t, err)
		if want := []string{newer, older}; !slices.Equal(eventIDs(got), want) {
			t.Errorf("choices = %v, want %v", eventIDs(got), want)
		}
		if got[0].Name != "General social" || got[0].EventDate != "2030-03-10" || got[0].Status != DiscordBotEventStatusActive {
			t.Errorf("first choice = %+v", got[0])
		}
	})

	t.Run("finds an event by the start of its ID, among open ones or among every live one", func(t *testing.T) {
		open, err := s.SearchOpenEventsByIDPrefix(ctx, g.GuildID, "2222")
		noError(t, err)
		if len(open) != 0 {
			t.Errorf("open events by prefix = %v, want none: that one is closed", eventIDs(open))
		}
		live, err := s.SearchEventsByIDPrefix(ctx, g.GuildID, "2222")
		noError(t, err)
		if !slices.Equal(eventIDs(live), []string{closed}) || live[0].Status != DiscordBotEventStatusClosed {
			t.Errorf("live events by prefix = %+v, want the closed one", live)
		}
		none, err := s.SearchEventsByIDPrefix(ctx, g.GuildID, "3333")
		noError(t, err)
		if len(none) != 0 {
			t.Errorf("a deleted event was offered: %v", eventIDs(none))
		}
		both, err := s.SearchEventsByIDPrefix(ctx, g.GuildID, "1111")
		noError(t, err)
		if !slices.Equal(eventIDs(both), []string{older, newer}) {
			t.Errorf("events by prefix = %v, want both, by ID", eventIDs(both))
		}
	})

	t.Run("matches a name literally and refuses a term the database would refuse", func(t *testing.T) {
		percent := event("44444444-0000-4000-8000-000000000005", "100% night", "2030-05-10")
		event("44444444-0000-4000-8000-000000000006", "1000 night", "2030-05-11")
		got, err := s.SearchOpenEvents(ctx, g.GuildID, "100%")
		noError(t, err)
		if !slices.Equal(eventIDs(got), []string{percent}) {
			t.Errorf("found %v, want only the event named with a percent sign", eventIDs(got))
		}
		_, err = s.SearchOpenEvents(ctx, g.GuildID, "a\x00")
		wantError(t, err, InvalidInput, "")
		_, err = s.SearchOpenEventsByIDPrefix(ctx, g.GuildID, "XYZ")
		wantError(t, err, InvalidInput, "")
	})

	t.Run("finds the event a thread belongs to, open or closed, and another guild's thread nowhere", func(t *testing.T) {
		thread := fakeID()
		exec(t, b, "UPDATE discord_bot.events SET thread_id = $2, thread_status = 'active' WHERE id = $1", closed, thread)
		got, err := s.FindEventByThread(ctx, g.GuildID, thread)
		noError(t, err)
		if got == nil || got.ID != closed || got.Status != DiscordBotEventStatusClosed {
			t.Errorf("thread found %+v, want the closed event", got)
		}
		other := insertGuild(t, s)
		if got, err := s.FindEventByThread(ctx, other.GuildID, thread); err != nil || got != nil {
			t.Errorf("another guild found %+v, %v, want nothing", got, err)
		}
		exec(t, b, "UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1", closed)
		if got, err := s.FindEventByThread(ctx, g.GuildID, thread); err != nil || got != nil {
			t.Errorf("a deleted event's thread found %+v, %v, want nothing", got, err)
		}
	})

	t.Run("reads a live event in this guild only", func(t *testing.T) {
		got, err := s.GetEvent(ctx, g.GuildID, older)
		noError(t, err)
		if got == nil || got.ID != older || got.Name != "General meeting" {
			t.Errorf("event = %+v", got)
		}
		other := insertGuild(t, s)
		if got, err := s.GetEvent(ctx, other.GuildID, older); err != nil || got != nil {
			t.Errorf("another guild read %+v, %v, want nothing", got, err)
		}
		if got, err := s.GetEvent(ctx, g.GuildID, gone); err != nil || got != nil {
			t.Errorf("a deleted event read %+v, %v, want nothing", got, err)
		}
		_, err = s.GetEvent(ctx, g.GuildID, "nope")
		wantError(t, err, InvalidInput, "")
	})
}

func TestSearchEventsByName(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()
	names := func(choices []EventChoice) []string {
		out := make([]string, len(choices))
		for i, c := range choices {
			out[i] = c.Name
		}
		return out
	}

	t.Run("lists active events first at the cap, then the latest dates", func(t *testing.T) {
		// ports: access-layer "lists active events first at the cap, then the latest dates"
		g := insertGuild(t, s)
		exec(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, status)
			SELECT $1, $2, 'Old ' || n, date '2030-01-15', $3, 'closed' FROM generate_series(1, 101) AS n`,
			g.GuildID, g.ChannelID, fakeID())
		exec(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
			VALUES ($1, $2, 'Live', '2020-01-01', $3)`, g.GuildID, g.ChannelID, fakeID())
		exec(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, status)
			VALUES ($1, $2, 'Newer', '2031-01-01', $3, 'closed')`, g.GuildID, g.ChannelID, fakeID())

		got, err := s.SearchEvents(ctx, g.GuildID, "")
		noError(t, err)
		if len(got) != autocompleteChoices || got[0].Name != "Live" || got[1].Name != "Newer" {
			t.Errorf("found %d choices led by %v, want %d led by the active event, then the latest closed one", len(got), names(got[:2]), autocompleteChoices)
		}
	})

	t.Run("finds a term as plain text, ignoring case, in this guild's live events only", func(t *testing.T) {
		// ports: access-layer describe("autocomplete") it.each
		g := insertGuild(t, s)
		other := insertGuild(t, s)
		add := func(g guild, name string) {
			exec(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
				VALUES ($1, $2, $3, '2030-01-01', $4)`, g.GuildID, g.ChannelID, name, fakeID())
		}
		add(g, "Spring social")
		add(g, "Budget 100%")
		add(g, "Spring cancelled")
		exec(t, b, "UPDATE discord_bot.events SET deleted_at = now() WHERE name = 'Spring cancelled'")
		add(other, "Spring social elsewhere")

		for _, tc := range []struct {
			term string
			want []string
		}{
			{"SPRING", []string{"Spring social"}},
			{"%", []string{"Budget 100%"}},
			{"x,deleted_at.not.is.null", []string{}},
		} {
			got, err := s.SearchEvents(ctx, g.GuildID, tc.term)
			noError(t, err)
			if !slices.Equal(names(got), tc.want) {
				t.Errorf("term %q found %v, want %v", tc.term, names(got), tc.want)
			}
		}
		_, err := s.SearchEvents(ctx, g.GuildID, "a\x00")
		wantError(t, err, InvalidInput, "")
	})
}
