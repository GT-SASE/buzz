package handlers

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// There is no TypeScript test of the /mytasks handler: its reads are in
// test/db/access-layer.test.ts, ported with internal/db/bot (reads_test.go). These cases
// check what the handler makes of them.

// workflowEvent puts an active event in the guild's managed channel, with its steps.
func (w *world) workflowEvent(channelID, name, date string) string {
	w.t.Helper()
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING id::text`, guildID, channelID, name, date, testsupport.FakeID()).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	w.exec(`INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
		SELECT $1::uuid, $2::discord_bot.discord_id, kind FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind`, id, guildID)
	return id
}

func (w *world) assignStep(eventID, kind, userID string) {
	w.t.Helper()
	w.exec(`INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by)
		VALUES ($1, $2, $3::discord_bot.event_step_kind, $4, $4)`, eventID, guildID, kind, userID)
}

func (w *world) task(eventID, assignee, description, due string) {
	w.t.Helper()
	w.exec(`INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		VALUES ($1, $2, $3, $4, $5, $3)`, eventID, guildID, assignee, description, due)
}

func newMyTasksWorld(t *testing.T) *configWorld {
	t.Helper()
	w := newConfigWorld(t, configured(), defaultForums(), fakeData{})
	w.deps.Now = func() time.Time { return time.Date(2030, time.January, 10, 12, 0, 0, 0, time.UTC) }
	return w
}

func TestMyTasks(t *testing.T) {
	mine := func() obj { return commandPayload("mytasks", obj{"member": plainMember}, nil) }

	t.Run("defers privately, and says so when there is nothing open", func(t *testing.T) {
		w := newMyTasksWorld(t)

		got := w.run(w.router, mine())

		requireEqual(t, got.reply, obj{
			"type": float64(discord.ResponseDeferredChannelMessageWithSource),
			"data": obj{"flags": float64(discord.MessageFlagEphemeral)},
		})
		if edit := w.discord.last(); edit.Content != "You have no open tasks." {
			t.Fatalf("edit = %+v", edit)
		}
	})

	t.Run("lists the caller's open tasks soonest first, then the steps they are on, upcoming before past", func(t *testing.T) {
		w := newMyTasksWorld(t)
		meeting := w.workflowEvent(theForum, "General meeting", "2030-03-01")
		upcoming := w.workflowEvent(theForum, "Workflow", "2030-02-01")
		past := w.workflowEvent(theForum, "Old workflow", "2030-01-05")
		w.task(meeting, memberID, "Book the room", "2030-02-20")
		w.task(meeting, memberID, "Bring snacks", "2030-02-10")
		w.task(meeting, testsupport.FakeID(), "Someone else's task", "2030-02-01")
		w.assignStep(upcoming, "budget_sheet", memberID)
		w.assignStep(upcoming, "food_pickup", memberID)
		w.assignStep(past, "budget_sheet", memberID)
		w.exec(`UPDATE discord_bot.events SET pickup_time = '17:30' WHERE id = $1`, upcoming)

		w.run(w.router, mine())

		pickup := time.Date(2030, time.February, 1, 22, 30, 0, 0, time.UTC).Unix() // 17:30 in New York
		content := w.discord.last().Content
		wantLines := []string{
			`\*\*Your open tasks, soonest first\*\*`,
			`- [0-9a-f]{8}, due 2030\\-02\\-10, General meeting: Bring snacks`,
			`- [0-9a-f]{8}, due 2030\\-02\\-20, General meeting: Book the room`,
			`\*\*Your event steps, soonest first\*\*`,
			`- Budget Sheet for \*\*Workflow\*\* on 2030\\-02\\-01`,
			fmt.Sprintf(`- Food pickup for \*\*Workflow\*\* on 2030\\-02\\-01, at <t:%d:t>`, pickup),
			`- Budget Sheet for \*\*Old workflow\*\* on 2030\\-01\\-05, still open though the event has passed`,
		}
		got := strings.Split(content, "\n")
		if len(got) != len(wantLines) {
			t.Fatalf("content = %q", content)
		}
		for i, want := range wantLines {
			if got[i] != want && !regexp.MustCompile("^"+want+"$").MatchString(got[i]) {
				t.Errorf("line %d = %q, want %q", i, got[i], want)
			}
		}
		if strings.Contains(content, "Someone else") {
			t.Error("another member's task is listed")
		}
	})

	t.Run("says a pickup has no time yet", func(t *testing.T) {
		w := newMyTasksWorld(t)
		event := w.workflowEvent(theForum, "Workflow", "2030-02-01")
		w.assignStep(event, "food_pickup", memberID)

		w.run(w.router, mine())

		if got := w.discord.last().Content; !strings.Contains(got, ", time not set yet") {
			t.Fatalf("content = %q", got)
		}
	})

	t.Run("shows only what fits one message, and says how many are left out", func(t *testing.T) {
		w := newMyTasksWorld(t)
		event := w.workflowEvent(theForum, "General meeting", "2030-03-01")
		w.exec(`INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
			SELECT $1::uuid, $2, $3, repeat('x', 200), '2030-02-10', $3 FROM generate_series(1, 120)`, event, guildID, memberID)

		w.run(w.router, mine())

		content := w.discord.last().Content
		if units := len(content); units > 2000 || !regexp.MustCompile(`\.\.\.and at least \d+ more\.`).MatchString(content) {
			t.Fatalf("content has %d bytes: %.300q", units, content)
		}
	})

	t.Run("lists each member's own, so nobody reads another's", func(t *testing.T) {
		w := newMyTasksWorld(t)
		event := w.workflowEvent(theForum, "General meeting", "2030-03-01")
		other := testsupport.FakeID()
		w.task(event, other, "A private task", "2030-02-10")

		w.run(w.router, commandPayload("mytasks", obj{"member": member(memberID, nil, "0")}, nil))

		if got := w.discord.last().Content; strings.Contains(got, "private") {
			t.Fatalf("content = %q", got)
		}
	})
}
