package reminders

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ports: sites/discord-bot/src/reminders/render.test.ts

var (
	renderToday = lib.DateOnly("2026-11-04")
	user        = testsupport.NumberedID(1)
)

const taskUUID = "11111111-1111-4111-8111-111111111111"

func reminder(t *testing.T, description string, assignee string) RenderedLine {
	t.Helper()
	line, err := RenderReminderLine(LineInput{TaskID: taskUUID, AssigneeID: assignee, Description: description, DueDate: "2026-11-05", Today: renderToday})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func lineOf(t *testing.T, description string) safetext.ChunkLine {
	t.Helper()
	return reminder(t, description, user).Line
}

// withoutEscaped removes every escape, leaving only syntax Discord would still act on.
func withoutEscaped(value string) string {
	return regexp.MustCompile(`(?s)\\.`).ReplaceAllString(value, "")
}

func TestRenderDue(t *testing.T) {
	for _, tc := range []struct{ due, want string }{
		{"2026-11-07", "due Nov 7, 2026, 3 days left"},
		{"2026-11-04", "due today, Nov 4, 2026"},
		{"2026-11-03", "was due Nov 3, 2026, 1 day ago"},
	} {
		if got := RenderDue(renderToday, lib.DateOnly(tc.due)).String(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.due, got, tc.want)
		}
	}
	// By calendar day, across a change of clocks.
	for _, tc := range [][2]lib.DateOnly{{"2026-03-08", "2026-03-09"}, {"2026-11-01", "2026-11-02"}} {
		if got := RenderDue(tc[0], tc[1]).String(); !strings.Contains(got, "1 day left") {
			t.Errorf("%s to %s: %q", tc[0], tc[1], got)
		}
	}
}

func TestHostileTaskTextIsInert(t *testing.T) {
	for _, description := range []string{
		"@everyone @here",
		"<@&123456789012345>",
		"[Portal login required](https://evil.example)",
		"line one\n# line two\n> line three",
		"reversed \u202etext\u202c",
	} {
		rendered := lineOf(t, description).Text.String()
		active := strings.Replace(withoutEscaped(rendered), "<@"+user+">", "", 1)
		if regexp.MustCompile("[<>\\[\\]()*_~`|#@\n]").MatchString(active) || strings.Contains(rendered, "\u202e") {
			t.Errorf("%q is live in %q", description, rendered)
		}
	}
}

func TestOnlyTheAssigneeIsPingedWhateverTheTextNames(t *testing.T) {
	line := lineOf(t, "<@"+testsupport.NumberedID(2)+"> @everyone")
	if !reflect.DeepEqual(line.MentionUserIDs, []string{user}) {
		t.Fatalf("mentions = %v", line.MentionUserIDs)
	}
	messages, err := RenderMessages(RenderEventHeader("Meeting"), []safetext.ChunkLine{line})
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages = %v, %v", messages, err)
	}
	body, err := discord.NewChannelMessage(discord.MessageInput{Content: messages[0].Content, MentionUserIDs: messages[0].MentionUserIDs})
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		AllowedMentions struct {
			Parse []string `json:"parse"`
			Users []string `json:"users"`
		} `json:"allowed_mentions"`
		Flags int `json:"flags"`
	}
	if err := json.Unmarshal(body.JSON(), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.AllowedMentions.Parse) != 0 || !reflect.DeepEqual(sent.AllowedMentions.Users, []string{user}) || sent.Flags != 4 {
		t.Errorf("sent %+v, want nobody parsed, the assignee, embeds suppressed", sent)
	}
}

func TestAHostileEventNameIsInert(t *testing.T) {
	header := RenderEventHeader("@everyone [x](https://evil.example)")
	active := strings.ReplaceAll(withoutEscaped(header.Text.String()), "**", "")
	if regexp.MustCompile(`[<>\[\]()@]`).MatchString(active) || len(header.MentionUserIDs) != 0 {
		t.Errorf("header %q is live, pinging %v", header.Text.String(), header.MentionUserIDs)
	}
}

func TestTextWithNothingVisibleStillProducesAReminder(t *testing.T) {
	rendered := reminder(t, "\u200b\u200b", user)
	text := rendered.Line.Text.String()
	if !rendered.UsedStandIn || !strings.Contains(text, "no readable description") || !strings.Contains(text, "Nov 5, 2026") {
		t.Errorf("rendered %q (stand-in %v)", text, rendered.UsedStandIn)
	}
	if got := RenderEventHeader("\u200b").Text.String(); got != "**Task reminders**" {
		t.Errorf("an unreadable event name gave %q", got)
	}
}

func TestPackBatches(t *testing.T) {
	header := RenderEventHeader("Meeting")
	asLine := func(l safetext.ChunkLine) safetext.ChunkLine { return l }

	t.Run("five tasks to a message, one row of buttons each", func(t *testing.T) {
		lines := make([]safetext.ChunkLine, 12)
		for i := range lines {
			lines[i] = lineOf(t, "t")
		}
		batches, err := PackBatches(header, lines, asLine)
		if err != nil {
			t.Fatal(err)
		}
		var sizes []int
		for _, b := range batches {
			sizes = append(sizes, len(b.Items))
		}
		if !reflect.DeepEqual(sizes, []int{5, 5, 2}) {
			t.Errorf("batches = %v", sizes)
		}
	})

	t.Run("a new batch at the length and mention limits", func(t *testing.T) {
		long := make([]safetext.ChunkLine, 5)
		for i := range long {
			long[i] = lineOf(t, strings.Repeat("x", 900))
		}
		many := make([]safetext.ChunkLine, 250)
		for i := range many {
			many[i] = reminder(t, "t", testsupport.NumberedID(uint64(i+10))).Line
		}
		for _, lines := range [][]safetext.ChunkLine{long, many} {
			batches, err := PackBatches(header, lines, asLine)
			if err != nil {
				t.Fatal(err)
			}
			if len(batches) < 2 {
				t.Fatalf("%d batches, want more than one", len(batches))
			}
			total := 0
			for _, b := range batches {
				total += len(b.Items)
				if len(b.Messages) != 1 || safetext.TextLength(b.Messages[0].Content.String()) > 2000 || len(b.Messages[0].MentionUserIDs) > 100 {
					t.Errorf("a batch of %d items is %d messages, over a limit", len(b.Items), len(b.Messages))
				}
			}
			if total != len(lines) {
				t.Errorf("%d items packed of %d", total, len(lines))
			}
		}
	})

	t.Run("a long item alone, split without a lone header", func(t *testing.T) {
		long, short := lineOf(t, strings.Repeat("word ", 1000)), lineOf(t, "Short")
		batches, err := PackBatches(header, []safetext.ChunkLine{short, long, short}, asLine)
		if err != nil {
			t.Fatal(err)
		}
		if len(batches) != 3 || len(batches[0].Items) != 1 || len(batches[1].Items) != 1 || len(batches[2].Items) != 1 {
			t.Fatalf("batches = %+v", batches)
		}
		split := batches[1].Messages
		first := split[0].Content.String()
		if len(split) < 2 || !strings.Contains(first, "Task reminders") || !strings.Contains(first, "word") {
			t.Errorf("the long item came in %d messages, the first %q", len(split), first)
		}
		var mentioned []string
		for _, m := range split {
			mentioned = append(mentioned, m.MentionUserIDs...)
		}
		if !reflect.DeepEqual(mentioned, []string{user}) {
			t.Errorf("mentions = %v", mentioned)
		}
	})
}

func buttonOf(t *testing.T, description string) (customID, label string) {
	t.Helper()
	body, err := discord.NewChannelMessage(discord.MessageInput{
		Content: lit("x"), Components: []discord.Row{reminder(t, description, user).Row},
	})
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
				Label    string `json:"label"`
			} `json:"components"`
		} `json:"components"`
	}
	if err := json.Unmarshal(body.JSON(), &sent); err != nil {
		t.Fatal(err)
	}
	b := sent.Components[0].Components[0]
	return b.CustomID, b.Label
}

func TestTheMarkDoneButton(t *testing.T) {
	if id, label := buttonOf(t, "Book the room"); id != "task.done:"+taskUUID || label != "✅ Done - Book the room" {
		t.Errorf("button = %q %q, want it to name the task and refer to it by ID alone", id, label)
	}
	for _, c := range testsupport.HostileText {
		if c.Label != "everyone ping" && c.Label != "masked link" && c.Label != "forged line" {
			continue
		}
		_, label := buttonOf(t, c.Text)
		if regexp.MustCompile("[@<>#\\[\\]`|*~:/\\\\.\n\r]").MatchString(label) {
			t.Errorf("%s: label %q is live", c.Label, label)
		}
	}
	if _, label := buttonOf(t, "\u3164"); label != "✅ Mark done" {
		t.Errorf("invisible text gave %q, want the plain label", label)
	}
	if _, err := MarkDoneRow("not-a-uuid", "x"); err == nil {
		t.Error("a button was made for a task ID that is not one")
	}
}

// The event countdown and Food pickup reminders.

var (
	eventDay  = lib.DateOnly("2026-11-15")
	creator   = testsupport.NumberedID(2)
	director  = testsupport.NumberedID(3)
	alice     = testsupport.NumberedID(10)
	bob       = testsupport.NumberedID(11)
	marketing = testsupport.NumberedID(5)
	committee = testsupport.NumberedID(6)
	guildID   = testsupport.NumberedID(1)
)

func eventCandidate(change func(*bot.EventReminderCandidate), done ...string) bot.EventReminderCandidate {
	thread := testsupport.NumberedID(4)
	e := bot.EventReminderCandidate{
		ID: taskUUID, GuildID: guildID, Name: "Spring social", EventDate: "2026-11-20", ThreadID: &thread, ThreadStatus: "active",
		CreatedBy: creator, Timezone: newYork, EventsDirectorRoleID: director, MarketingRoleID: &marketing, EventsCommitteeRoleID: &committee,
	}
	for _, kind := range stepKinds {
		status := "open"
		if contains(done, kind) {
			status = "done"
		}
		e.Steps = append(e.Steps, bot.EventStep{Kind: kind, Status: status})
	}
	if change != nil {
		change(&e)
	}
	return e
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// at is the short-time Discord timestamp for an instant.
func at(t *testing.T, iso string) string {
	t.Helper()
	instant, err := parseUTC(iso)
	if err != nil {
		t.Fatal(err)
	}
	return "<t:" + itoa(instant) + ":t>"
}

func TestRenderEventDay(t *testing.T) {
	for date, want := range map[string]string{
		"2026-11-15": "today, Sun, Nov 15",
		"2026-11-16": "tomorrow, Mon, Nov 16",
		"2026-11-17": "on Tue, Nov 17, in 2 days",
	} {
		if got := RenderEventDay(eventDay, lib.DateOnly(date)).String(); got != want {
			t.Errorf("for %s: %q, want %q", date, got, want)
		}
	}
}

func TestARoleThatIsNotSetUpIsNamedAndNobodyIsPingedForIt(t *testing.T) {
	// A role set to the server itself would be @everyone.
	rendered, err := RenderEventReminder(EventToday, eventCandidate(func(e *bot.EventReminderCandidate) {
		e.EventDate, e.EventsCommitteeRoleID = string(eventDay), &guildID
	}), eventDay)
	if err != nil {
		t.Fatal(err)
	}
	want := "<@&" + director + "> **Spring social** is today, Sun, Nov 15. Run /setup to choose the Events Committee role, so the next one pings it."
	if rendered.Content.String() != want || !reflect.DeepEqual(rendered.MentionRoleIDs, []string{director}) {
		t.Errorf("rendered %q pinging %v, want %q", rendered.Content.String(), rendered.MentionRoleIDs, want)
	}
	unset, err := RenderEventReminder(EngagePictureLate, eventCandidate(func(e *bot.EventReminderCandidate) { e.MarketingRoleID = nil }), eventDay)
	if err != nil {
		t.Fatal(err)
	}
	want = "Engage picture for **Spring social** hasn't been added yet. Run /setup to choose the Marketing Committee role, so the next one pings it."
	if unset.Content.String() != want || len(unset.MentionRoleIDs) != 0 {
		t.Errorf("rendered %q pinging %v, want %q", unset.Content.String(), unset.MentionRoleIDs, want)
	}
	if _, err := RenderEventReminder(DailySteps, eventCandidate(nil), eventDay); err == nil {
		t.Error("the daily list, which is no longer sent, was rendered")
	}
}

func TestRenderPickup(t *testing.T) {
	ready := func(change func(*bot.EventReminderCandidate)) bot.EventReminderCandidate {
		return eventCandidate(func(e *bot.EventReminderCandidate) {
			pickup := "17:30"
			e.EventDate, e.PickupTime = "2026-11-17", &pickup
			e.Assignees = []bot.EventAssignee{{Kind: "food_pickup", UserID: alice}, {Kind: "food_pickup", UserID: bob}, {Kind: "budget_sheet", UserID: creator}}
			if change != nil {
				change(e)
			}
		}, "food_pickup")
	}

	rendered, err := RenderPickup(ready(nil), eventDay)
	if err != nil {
		t.Fatal(err)
	}
	want := "**Food pickup for Spring social**\n<@" + alice + "> <@" + bob + "> you are on food pickup at " + at(t, "2026-11-17T22:30:00Z") + ", on Tue, Nov 17, in 2 days."
	if rendered.Content.String() != want || !reflect.DeepEqual(rendered.MentionUserIDs, []string{alice, bob}) || len(rendered.MentionRoleIDs) != 0 {
		t.Errorf("rendered %q pinging %v, want %q", rendered.Content.String(), rendered.MentionUserIDs, want)
	}

	// In the guild's zone, with the offset on the event's own date.
	for _, tc := range []struct {
		change     func(*bot.EventReminderCandidate)
		today, has string
	}{
		{func(e *bot.EventReminderCandidate) { e.EventDate = string(eventDay) }, string(eventDay), "at " + at(t, "2026-11-15T22:30:00Z") + ", today, Sun, Nov 15."},
		{func(e *bot.EventReminderCandidate) { e.EventDate = "2026-06-03" }, "2026-06-01", "at " + at(t, "2026-06-03T21:30:00Z") + ", on Wed, Jun 3"},
		{func(e *bot.EventReminderCandidate) { e.Timezone = "Asia/Singapore" }, string(eventDay), "at " + at(t, "2026-11-17T09:30:00Z") + ","},
	} {
		got, err := RenderPickup(ready(tc.change), lib.DateOnly(tc.today))
		if err != nil || !strings.Contains(got.Content.String(), tc.has) {
			t.Errorf("rendered %q (%v), want it to contain %q", got.Content.String(), err, tc.has)
		}
	}

	if _, err := RenderPickup(eventCandidate(nil), eventDay); err == nil {
		t.Error("a pickup reminder was rendered for Food pickup that is not set up")
	}
}

func parseUTC(iso string) (int64, error) {
	t, err := time.Parse(time.RFC3339, iso)
	return t.Unix(), err
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
