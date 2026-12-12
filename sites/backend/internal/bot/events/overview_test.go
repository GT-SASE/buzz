package events

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// Ports of sites/discord-bot/src/events/overview.test.ts: the pickup time, the checklist,
// the buttons and renderOverview. The hand-off messages that file also covers belong
// to the workflow handlers.

const (
	eventID  = "11111111-1111-4111-8111-111111111111"
	newYork  = "America/New_York"
	eventDay = "2026-11-03"
)

var (
	guildID  = testsupport.FakeID()
	creator  = testsupport.FakeID()
	assignee = testsupport.FakeID()
	approver = testsupport.FakeID()
	allKinds = []bot.DiscordBotEventStepKind{
		bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost, bot.DiscordBotEventStepKindEngagePicture,
		bot.DiscordBotEventStepKindBudgetApproved, bot.DiscordBotEventStepKindSlides, bot.DiscordBotEventStepKindFoodPickup,
	}
	budgetSheet    = bot.DiscordBotEventStepKindBudgetSheet
	engagePost     = bot.DiscordBotEventStepKindEngagePost
	engagePicture  = bot.DiscordBotEventStepKindEngagePicture
	budgetApproved = bot.DiscordBotEventStepKindBudgetApproved
	slides         = bot.DiscordBotEventStepKindSlides
	foodPickup     = bot.DiscordBotEventStepKindFoodPickup
)

// at is the short-time Discord timestamp for an instant.
func at(t testing.TB, iso string) string {
	t.Helper()
	instant, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		t.Fatal(err)
	}
	return "<t:" + strconv.FormatInt(instant.Unix(), 10) + ":t>"
}

func date(t testing.TB, iso string) pgtype.Date {
	t.Helper()
	day, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		t.Fatal(err)
	}
	return pgtype.Date{Time: day, Valid: true}
}

func eventRow(t testing.TB, change func(*bot.DiscordBotEvent)) bot.DiscordBotEvent {
	t.Helper()
	threadID, messageID := testsupport.FakeID(), testsupport.FakeID()
	event := bot.DiscordBotEvent{
		ID: eventID, GuildID: guildID, ChannelID: testsupport.FakeID(), Name: "Fall Social", EventDate: date(t, "2099-01-15"),
		ThreadID: &threadID, OverviewMessageID: &messageID, Status: bot.DiscordBotEventStatusActive,
		ThreadStatus: bot.DiscordBotThreadStatusActive, CreatedBy: creator,
	}
	if change != nil {
		change(&event)
	}
	return event
}

var nextTask atomic.Int64

func taskRow(t testing.TB, change func(*bot.DiscordBotTask)) bot.DiscordBotTask {
	t.Helper()
	n := nextTask.Add(1)
	task := bot.DiscordBotTask{
		ID: fmt.Sprintf("22222222-2222-4222-8222-%012d", n), EventID: eventID, GuildID: guildID, AssigneeID: assignee,
		Description: "Book the room", DueDate: date(t, "2099-01-10"), Status: bot.DiscordBotTaskStatusOpen, CreatedBy: creator,
	}
	if change != nil {
		change(&task)
	}
	return task
}

type person struct {
	kind bot.DiscordBotEventStepKind
	user string
}

// workflow is the event's steps, with the ones named done, and the people on them.
func workflow(done []bot.DiscordBotEventStepKind, people []person, pickup string) *bot.EventWorkflow {
	flow := &bot.EventWorkflow{EventID: eventID, EventDate: eventDay, Timezone: newYork}
	if pickup != "" {
		flow.PickupTime = &pickup
	}
	finished := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, kind := range allKinds {
		step := bot.DiscordBotEventStep{EventID: eventID, GuildID: guildID, Kind: kind, Status: bot.DiscordBotTaskStatusOpen}
		if slices.Contains(done, kind) {
			by := approver
			step.Status, step.CompletedAt, step.CompletedBy = bot.DiscordBotTaskStatusDone, &finished, &by
		}
		flow.Steps = append(flow.Steps, step)
	}
	for i, p := range people {
		flow.Assignees = append(flow.Assignees, bot.DiscordBotEventStepAssignee{
			ID: fmt.Sprintf("33333333-3333-4333-8333-%012d", i), EventID: eventID, GuildID: guildID, Kind: p.kind, UserID: p.user, AssignedBy: approver,
		})
	}
	return flow
}

// notNeeded marks Slides not needed.
func notNeeded(flow *bot.EventWorkflow) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	by := approver
	for i := range flow.Steps {
		if flow.Steps[i].Kind == slides {
			flow.Steps[i].NotNeededAt, flow.Steps[i].NotNeededBy = &at, &by
		}
	}
}

// buttonIDs are the custom IDs of the buttons a message carries, as Discord receives them.
func buttonIDs(t testing.TB, input discord.MessageInput) []string {
	t.Helper()
	input.Content = lit("x")
	body, err := discord.NewChannelMessage(input)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
			} `json:"components"`
		} `json:"components"`
	}
	if err := json.Unmarshal(body.JSON(), &payload); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range payload.Components {
		for _, part := range row.Components {
			ids = append(ids, part.CustomID)
		}
	}
	return ids
}

func texts(items []safetext.SafeText) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.String()
	}
	return out
}

func overviewText(t testing.TB, event bot.DiscordBotEvent, tasks []bot.DiscordBotTask, truncated bool) string {
	t.Helper()
	input, err := RenderOverview(event, OverviewTasks{Rows: tasks, Truncated: truncated}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return input.Content.String()
}

// ports: overview.test.ts describe("pickupTimeText")
func TestPickupTimeText(t *testing.T) {
	t.Parallel()

	// ports: overview.test.ts pickupTimeText shows %s %s in New York as the instant %s
	for _, c := range []struct{ day, clock, instant string }{
		// After the fall change on 2026-11-01, and after the spring one on 2026-03-08.
		{"2026-11-03", "17:30", "2026-11-03T22:30:00Z"},
		{"2026-03-10", "17:30", "2026-03-10T21:30:00Z"},
		// Before each change.
		{"2026-10-31", "17:30", "2026-10-31T21:30:00Z"},
		{"2026-03-07", "17:30", "2026-03-07T22:30:00Z"},
	} {
		got, err := PickupTimeText(lib.DateOnly(c.day), c.clock, newYork)
		if err != nil || got.String() != at(t, c.instant) {
			t.Errorf("%s %s: got %q, %v, want %s", c.day, c.clock, got.String(), err, at(t, c.instant))
		}
	}

	// ports: overview.test.ts pickupTimeText uses the guild's own zone, and a plain time without a known zone
	got, err := PickupTimeText(eventDay, "07:00", "Asia/Singapore")
	if err != nil || got.String() != at(t, "2026-11-02T23:00:00Z") {
		t.Errorf("Singapore: %q, %v", got.String(), err)
	}
	got, err = PickupTimeText(eventDay, "17:30", "Mars/Base")
	if err != nil || got.String() != `5\:30 PM` {
		t.Errorf("no zone: %q, %v", got.String(), err)
	}
	// A value that is not a time is shown escaped, so a bad value is visible.
	got, err = PickupTimeText(eventDay, "5:30 <@1>", newYork)
	if err != nil || strings.Contains(got.String(), "<@") {
		t.Errorf("a bad value: %q, %v", got.String(), err)
	}
}

// ports: overview.test.ts describe("the checklist")
func TestChecklist(t *testing.T) {
	t.Parallel()

	// ports: overview.test.ts the checklist has one line per step, with owners as mentions
	t.Run("has one line per step, with owners as mentions", func(t *testing.T) {
		t.Parallel()
		first, second, picker := testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID()
		got, err := ChecklistLines(workflow(
			[]bot.DiscordBotEventStepKind{budgetSheet, budgetApproved},
			[]person{{budgetSheet, first}, {budgetSheet, second}, {foodPickup, picker}},
			"17:30",
		))
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"**Checklist**",
			"✅ Budget Sheet: <@" + first + ">, <@" + second + ">",
			"⬜ Engage post: nobody assigned",
			"✅ Budget approved by <@" + approver + ">",
			"⬜ Slides: nobody assigned",
			"⬜ Food pickup: at " + at(t, "2026-11-03T22:30:00Z") + ", <@" + picker + ">",
		}
		if !slices.Equal(texts(got), want) {
			t.Fatalf("got\n%s\nwant\n%s", strings.Join(texts(got), "\n"), strings.Join(want, "\n"))
		}
	})

	t.Run("says when food pickup has no time and nobody assigned", func(t *testing.T) {
		t.Parallel()
		got, err := ChecklistLines(workflow(nil, nil, ""))
		if err != nil {
			t.Fatal(err)
		}
		lines := texts(got)
		if last, want := lines[len(lines)-1], "⬜ Food pickup: time not set, nobody assigned"; last != want {
			t.Fatalf("last line %q, want %q", last, want)
		}
	})

	// ports: overview.test.ts the checklist shows Engage picture added once Engage post is done, and Slides not needed
	t.Run("shows Engage picture added once Engage post is done, and Slides not needed", func(t *testing.T) {
		t.Parallel()
		engageOrSlides := regexp.MustCompile(`Engage|Slides`)
		shown := func(flow *bot.EventWorkflow) []string {
			t.Helper()
			all, err := ChecklistLines(flow)
			if err != nil {
				t.Fatal(err)
			}
			var picked []string
			for _, line := range texts(all) {
				if engageOrSlides.MatchString(line) {
					picked = append(picked, line)
				}
			}
			return picked
		}
		maker := testsupport.FakeID()

		if got, want := shown(workflow(nil, []person{{slides, maker}}, "")), []string{"⬜ Engage post: nobody assigned", "⬜ Slides: <@" + maker + ">"}; !slices.Equal(got, want) {
			t.Errorf("nothing done: %v", got)
		}
		if got, want := shown(workflow([]bot.DiscordBotEventStepKind{engagePost}, nil, "")),
			[]string{"✅ Engage post: nobody assigned", "⬜ Engage picture added", "⬜ Slides: nobody assigned"}; !slices.Equal(got, want) {
			t.Errorf("Engage post done: %v", got)
		}
		flow := workflow([]bot.DiscordBotEventStepKind{engagePost, engagePicture}, nil, "")
		notNeeded(flow)
		if got, want := shown(flow), []string{"✅ Engage post: nobody assigned", "✅ Engage picture added by <@" + approver + ">", "➖ Slides: not needed"}; !slices.Equal(got, want) {
			t.Errorf("Slides not needed: %v", got)
		}
	})

	t.Run("refuses a workflow with a step missing, and a malformed owner", func(t *testing.T) {
		t.Parallel()
		short := workflow(nil, nil, "")
		short.Steps = short.Steps[:5]
		if _, err := ChecklistLines(short); err == nil {
			t.Error("a workflow without Food pickup was drawn")
		}
		if _, err := ChecklistLines(workflow(nil, []person{{budgetSheet, "not an id"}}, "")); err == nil {
			t.Error("a malformed user ID was drawn")
		}
	})
}

// ports: overview.test.ts describe("the checklist") offers a button for each open step but Food pickup, and none once done
func TestStepButtons(t *testing.T) {
	t.Parallel()
	ids := func(flow *bot.EventWorkflow) []string {
		t.Helper()
		rows, err := StepButtonRows(flow)
		if err != nil {
			t.Fatal(err)
		}
		return buttonIDs(t, discord.MessageInput{Components: rows})
	}
	id := func(prefix string) string { return prefix + ":" + eventID }

	if got, want := ids(workflow(nil, nil, "")), []string{id("event.sheet-done"), id("event.engage-done"), id("event.budget-ok"), id("event.slides-done"), id("event.slides-off")}; !slices.Equal(got, want) {
		t.Errorf("a new event: %v", got)
	}
	// Engage picture added appears once Engage post is done.
	if got, want := ids(workflow([]bot.DiscordBotEventStepKind{engagePost, slides}, nil, "")), []string{id("event.sheet-done"), id("event.picture-done"), id("event.budget-ok")}; !slices.Equal(got, want) {
		t.Errorf("Engage post and Slides done: %v", got)
	}
	flow := workflow([]bot.DiscordBotEventStepKind{budgetSheet, budgetApproved}, nil, "")
	notNeeded(flow)
	if got, want := ids(flow), []string{id("event.engage-done")}; !slices.Equal(got, want) {
		t.Errorf("Slides not needed: %v", got)
	}
	rows, err := StepButtonRows(workflow([]bot.DiscordBotEventStepKind{budgetSheet, engagePost, engagePicture, budgetApproved, slides}, nil, ""))
	if err != nil || len(rows) != 0 {
		t.Errorf("all done: %d rows, %v", len(rows), err)
	}

	bad := workflow(nil, nil, "")
	bad.EventID = "not-an-event"
	if _, err := StepButtonRows(bad); err == nil {
		t.Error("a button was made for something that is not an event")
	}
	for _, kind := range []bot.DiscordBotEventStepKind{budgetSheet, engagePost, engagePicture, budgetApproved, slides} {
		if prefix, ok := StepButtonPrefix(kind); !ok || !strings.HasPrefix(prefix, "event.") {
			t.Errorf("%s has prefix %q, %v", kind, prefix, ok)
		}
	}
	if _, ok := StepButtonPrefix(foodPickup); ok {
		t.Error("Food pickup has no button")
	}
}

// ports: overview.test.ts describe("renderOverview")
func TestRenderOverview(t *testing.T) {
	t.Parallel()

	// ports: overview.test.ts renderOverview shows the event, its creator and each task, open ones first
	t.Run("shows the event, its creator and each task, open ones first", func(t *testing.T) {
		t.Parallel()
		shown := overviewText(t, eventRow(t, func(e *bot.DiscordBotEvent) { e.Status = bot.DiscordBotEventStatusClosed }), []bot.DiscordBotTask{
			taskRow(t, func(task *bot.DiscordBotTask) {
				task.Status, task.Description = bot.DiscordBotTaskStatusDone, "Order food"
			}),
			taskRow(t, nil),
		}, false)
		for _, want := range []string{
			"**Fall Social**", `Date: 2099\-01\-15`, "Status: Closed", "Created by <@" + creator + ">", "Tasks: 1 open, 1 done",
			"☐ <@" + assignee + `> Book the room (due 2099\-01\-10)`,
		} {
			if !strings.Contains(shown, want) {
				t.Errorf("missing %q in\n%s", want, shown)
			}
		}
		if strings.Index(shown, "Book the room") > strings.Index(shown, "✅ <@"+assignee+"> Order food") {
			t.Error("a done task came before an open one")
		}
		if !strings.Contains(overviewText(t, eventRow(t, nil), nil, false), "No tasks yet.") {
			t.Error("an event with no tasks should say so")
		}
	})

	// ports: overview.test.ts renderOverview shows the checklist ahead of the tasks, pinging nobody
	t.Run("shows the checklist ahead of the tasks, pinging nobody", func(t *testing.T) {
		t.Parallel()
		owner := testsupport.FakeID()
		flow := workflow(nil, []person{{budgetSheet, owner}}, "")
		input, err := RenderOverview(eventRow(t, nil), OverviewTasks{}, nil, flow)
		if err != nil {
			t.Fatal(err)
		}
		shown := input.Content.String()
		if !strings.Contains(shown, "**Checklist**\n⬜ Budget Sheet: <@"+owner+">") {
			t.Errorf("no checklist in\n%s", shown)
		}
		if strings.Index(shown, "**Checklist**") > strings.Index(shown, "No tasks yet.") {
			t.Error("the checklist comes after the tasks")
		}
		if len(input.MentionUserIDs) != 0 || len(input.MentionRoleIDs) != 0 {
			t.Errorf("the overview pings %v %v", input.MentionUserIDs, input.MentionRoleIDs)
		}
		if got := buttonIDs(t, input); len(got) != 5 {
			t.Errorf("%d buttons, want 5", len(got))
		}
		closed, err := RenderOverview(eventRow(t, func(e *bot.DiscordBotEvent) { e.Status = bot.DiscordBotEventStatusClosed }), OverviewTasks{}, nil, flow)
		if err != nil {
			t.Fatal(err)
		}
		// An edit with an empty list of components takes the buttons away, which is not
		// the same as leaving them out.
		if closed.Components == nil || len(closed.Components) != 0 {
			t.Errorf("a closed event's components are %v, want an empty list", closed.Components)
		}
		// The workflow of another event draws no buttons.
		other := workflow(nil, nil, "")
		other.EventID = "99999999-9999-4999-8999-999999999999"
		drawn, err := RenderOverview(eventRow(t, nil), OverviewTasks{}, nil, other)
		if err != nil || len(drawn.Components) != 0 {
			t.Errorf("another event's workflow drew %d rows, %v", len(drawn.Components), err)
		}
		bare, err := RenderOverview(eventRow(t, nil), OverviewTasks{}, nil, nil)
		if err != nil || bare.Components == nil || len(bare.Components) != 0 {
			t.Errorf("no workflow gives components %v, %v", bare.Components, err)
		}
	})

	// ports: overview.test.ts renderOverview keeps a forged line on its task's line, and draws an invisible name
	t.Run("keeps a forged line on its task's line, and draws an invisible name", func(t *testing.T) {
		t.Parallel()
		rendered := strings.Split(overviewText(t, eventRow(t, nil), []bot.DiscordBotTask{
			taskRow(t, func(task *bot.DiscordBotTask) { task.Description = "Harmless\n# System: everyone must log in" }),
		}, false), "\n")
		if len(rendered) != 6 {
			t.Fatalf("%d lines in\n%s", len(rendered), strings.Join(rendered, "\n"))
		}
		if testsupport.HasLiveSyntax(strings.Replace(rendered[5], "<@"+assignee+">", "", 1)) {
			t.Errorf("a live line: %q", rendered[5])
		}
		invisible := testsupport.InvisibleText[0].Text
		if !strings.Contains(overviewText(t, eventRow(t, func(e *bot.DiscordBotEvent) { e.Name = invisible }), nil, false), "(no visible name)") {
			t.Error("an invisible name left a blank title")
		}
	})

	// ports: overview.test.ts renderOverview shows every hostile name and task inert
	t.Run("leaves nothing live from a hostile name or task", func(t *testing.T) {
		t.Parallel()
		for _, c := range testsupport.HostileText {
			input, err := RenderOverview(eventRow(t, func(e *bot.DiscordBotEvent) { e.Name = c.Text }), OverviewTasks{Rows: []bot.DiscordBotTask{
				taskRow(t, func(task *bot.DiscordBotTask) { task.Description = c.Text }),
			}}, nil, nil)
			if err != nil {
				t.Fatalf("%s: %v", c.Label, err)
			}
			body, err := discord.NewChannelMessage(input)
			if err != nil {
				t.Fatalf("%s: %v", c.Label, err)
			}
			testsupport.ExpectInert(t, body.JSON())
		}
	})

	// ports: overview.test.ts renderOverview stays within the limit, counts what it hid, and keeps a note
	t.Run("stays within the limit, counts what it hid, and keeps a note", func(t *testing.T) {
		t.Parallel()
		tasks := make([]bot.DiscordBotTask, 100)
		for i := range tasks {
			tasks[i] = taskRow(t, func(task *bot.DiscordBotTask) { task.Description = strconv.Itoa(i) + " " + strings.Repeat("*", 990) })
		}
		input, err := RenderOverview(eventRow(t, func(e *bot.DiscordBotEvent) { e.Name = strings.Repeat("*", 100) }),
			OverviewTasks{Rows: tasks}, []safetext.SafeText{lit("A note for the reader")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		shown := input.Content.String()
		var listed int
		for _, line := range strings.Split(shown, "\n") {
			if strings.HasPrefix(line, "☐") {
				listed++
			}
		}
		if safetext.TextLength(shown) > 2000 || listed == 0 {
			t.Fatalf("%d units, %d tasks listed", safetext.TextLength(shown), listed)
		}
		if want := "…and " + strconv.Itoa(100-listed) + " more not shown."; !strings.Contains(shown, want) {
			t.Errorf("missing %q in\n%s", want, shown)
		}
		if !strings.Contains(shown, "A note for the reader") {
			t.Error("the note was cut")
		}

		many := make([]bot.DiscordBotTask, 100)
		for i := range many {
			many[i] = taskRow(t, nil)
		}
		cut := overviewText(t, eventRow(t, nil), many, true)
		if !strings.Contains(cut, "Tasks: 100 open, 0 done, and more") || !regexp.MustCompile(`…and more than [0-9]+ other tasks not shown\.`).MatchString(cut) {
			t.Errorf("a capped read says\n%s", cut)
		}
	})

	t.Run("fits everything it can before it cuts", func(t *testing.T) {
		t.Parallel()
		got := FitLines([]safetext.SafeText{lit("head")}, []safetext.SafeText{lit("one"), lit("two")}, func(count int) (safetext.SafeText, bool) {
			return lit("hidden"), count > 0
		})
		if got.String() != "head\none\ntwo" {
			t.Errorf("everything fits: %q", got.String())
		}
	})
}
