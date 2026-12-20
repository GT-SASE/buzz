package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// ports: test/db/access-layer.test.ts describe("another guild's rows")
// it.each listOpenStepsForUser, searchOpenTasks, listManagedChannels and
// listRecentConfigChanges "finds the guild's own rows and none of another's".
func TestAnotherGuildsRows(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()
	own, other := insertGuild(t, s), insertGuild(t, s)
	// The guild has an event, a task and a person on a step, made by the bot's writes.
	event, err := s.CreateEvent(ctx, NewEvent{GuildID: own.GuildID, ChannelID: own.ChannelID, ActorID: fakeID(), Name: "Social", EventDate: eventDue})
	noError(t, err)
	assignee := fakeID()
	task, err := s.CreateTask(ctx, NewTask{
		GuildID: own.GuildID, EventID: event.ID, AssigneeID: assignee, ActorID: fakeID(),
		Description: "Book the room", DueDate: fixtureDueDate,
	})
	noError(t, err)
	_, err = s.AssignEventStep(ctx, StepRef{GuildID: own.GuildID, EventID: event.ID, Kind: budgetSheet}, assignee, fakeID())
	noError(t, err)
	ownIDs := []string{own.GuildID, own.ChannelID, own.OfficerRoleID, event.ID, task.ID}

	read := map[string]func(guildID string) (any, error){
		"ListOpenStepsForUser":    func(id string) (any, error) { return s.ListOpenStepsForUser(ctx, id, assignee, "2029-12-01") },
		"SearchOpenTasks":         func(id string) (any, error) { return s.SearchOpenTasks(ctx, id, "Book") },
		"ListManagedChannels":     func(id string) (any, error) { return s.ListManagedChannels(ctx, id) },
		"ListRecentConfigChanges": func(id string) (any, error) { return s.ListRecentConfigChanges(ctx, id) },
	}
	for name, call := range read {
		t.Run(name+" finds the guild's own rows and none of another's", func(t *testing.T) {
			t.Parallel()
			text := func(guildID string) string {
				t.Helper()
				rows, err := call(guildID)
				noError(t, err)
				encoded, err := json.Marshal(rows)
				noError(t, err)
				return string(encoded)
			}
			mine, theirs := text(own.GuildID), text(other.GuildID)
			found := false
			for _, id := range ownIDs {
				found = found || strings.Contains(mine, id)
				if strings.Contains(theirs, id) {
					t.Errorf("another guild's rows hold %s", id)
				}
			}
			if !found {
				t.Errorf("the guild's own rows hold none of its IDs: %s", mine)
			}
		})
	}
}

// Go tests of the managed channel readers; the TypeScript ones were reached through the
// config and health check commands, which have their own tests in internal/bot/handlers
// and internal/bot/reminders.
func TestManagedChannels(t *testing.T) {
	t.Parallel()
	s, b := newStore(t)
	ctx := context.Background()

	t.Run("gets one channel, or nil", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		got, err := s.GetManagedChannel(ctx, g.GuildID, g.ChannelID)
		noError(t, err)
		if got == nil || got.GuildID != g.GuildID || got.ChannelID != g.ChannelID || got.Status != DiscordBotManagedChannelStatusActive {
			t.Errorf("channel = %+v", got)
		}
		absent, err := s.GetManagedChannel(ctx, g.GuildID, fakeID())
		noError(t, err)
		if absent != nil {
			t.Errorf("absent channel = %+v, want nil", absent)
		}
	})

	t.Run("lists active channels of every guild, and only active ones", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		gone := fakeID()
		_, err := s.ApplyConfigChange(ctx, ConfigChangeInput{
			GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 2, AddChannelIDs: []string{gone},
		})
		noError(t, err)
		_, err = s.ApplyConfigChange(ctx, ConfigChangeInput{
			GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 3, RemoveChannelIDs: []string{gone},
		})
		noError(t, err)

		all, err := s.ListActiveManagedChannels(ctx)
		noError(t, err)
		seen := map[string]bool{}
		for _, ch := range all.Rows {
			if ch.Status != DiscordBotManagedChannelStatusActive {
				t.Errorf("channel %s is %s", ch.ChannelID, ch.Status)
			}
			seen[ch.ChannelID] = true
		}
		if all.Truncated {
			return // another test's channels fill the cap, so this guild's may be cut off
		}
		if !seen[g.ChannelID] || seen[gone] {
			t.Errorf("active channels hold %s = %v and the removed %s = %v", g.ChannelID, seen[g.ChannelID], gone, seen[gone])
		}
	})

	t.Run("caps a guild's list at 500 and says there are more", func(t *testing.T) {
		t.Parallel()
		g := insertGuild(t, s)
		exec(t, b, `INSERT INTO discord_bot.managed_channels (guild_id, channel_id)
			SELECT $1, (900000000000000000 + n)::text FROM generate_series(1, 500) AS n`, g.GuildID)
		list, err := s.ListManagedChannels(ctx, g.GuildID)
		noError(t, err)
		if len(list.Rows) != 500 || !list.Truncated {
			t.Errorf("rows = %d truncated = %v, want 500 and true", len(list.Rows), list.Truncated)
		}
	})
}
