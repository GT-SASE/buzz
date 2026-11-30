package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The overview of an event: the one message in its post that shows its tasks and steps,
// and the one way to bring it up to date. Every stored string goes through the render
// boundary in internal/bot/events, so a name or task written long ago is as inert as one
// written today. No overview pings anybody.
//
// ports: sites/discord-bot/src/events/overview.ts, refreshOverview and what it draws.

// maxRedraws is how many times a refresh draws again because the event, its tasks or its
// workflow changed while it drew. Each change also redraws by itself, so this only covers
// the last one's race.
const maxRedraws = 3

// eventPosts is the Posts the bot runs with: it draws an event's overview, and sends the
// hand-offs a done step is owed.
type eventPosts struct{}

// RefreshOverview brings the event's overview up to date after a change. It never fails,
// because the change has already happened and a stale overview must not fail the user's
// action. It says whether the overview is now current. A removed forum, a missing thread
// or a deleted event gets no post at all.
func (eventPosts) RefreshOverview(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) bool {
	return refreshOverview(ctx, fc, event)
}

// RetryHandoffs sends the hand-offs an active event is owed.
func (eventPosts) RetryHandoffs(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) {
	retryHandoffs(ctx, fc, event)
}

func logOverview(fc *FinishContext, detail string) {
	fc.Log.Error("overview refresh failed", "detail", detail)
}

// isDiscordRefusal is whether err is Discord's refusal with this status and code.
func isDiscordRefusal(err error, status, code int) bool {
	var failure *client.Error
	if !errors.As(err, &failure) {
		return false
	}
	f := failure.Failure
	return (f.Kind == client.FailureAPI || f.Kind == client.FailureChannelUnavailable) &&
		f.Status == status && f.HasCode && f.Code == code
}

// workflowRead is the event's workflow for drawing, or that it could not be read.
type workflowRead struct {
	ok       bool
	workflow *bot.EventWorkflow
}

func readWorkflow(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) workflowRead {
	workflow, err := fc.DB.GetEventWorkflow(ctx, event.GuildID, event.ID)
	if err != nil {
		logOverview(fc, "workflow: "+failureDetail(err))
		return workflowRead{}
	}
	return workflowRead{ok: true, workflow: workflow}
}

// overviewWorkflow is the event's workflow for drawing its overview. A failed read is
// logged and gives nil, and the overview is then drawn without the checklist, to be put
// right by the next change.
func overviewWorkflow(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) *bot.EventWorkflow {
	return readWorkflow(ctx, fc, event).workflow
}

// shownBy is what a draw showed, to tell whether anything it shows changed since: the
// event's own fields, its tasks and its workflow. A task edited while the overview drew
// is caught as surely as a step.
func shownBy(event bot.DiscordBotEvent, tasks events.OverviewTasks, workflow workflowRead) string {
	type taskView struct{ ID, Status, Description, Due, Assignee string }
	taskViews := make([]taskView, len(tasks.Rows))
	for i, task := range tasks.Rows {
		taskViews[i] = taskView{task.ID, string(task.Status), task.Description, task.DueDate.Time.Format("2006-01-02"), task.AssigneeID}
	}
	slices.SortFunc(taskViews, func(a, b taskView) int {
		return compareStrings(fmt.Sprint(a), fmt.Sprint(b))
	})
	view := []any{
		[]any{event.Name, event.EventDate.Time.Format("2006-01-02"), string(event.Status), event.CreatedBy},
		tasks.Truncated,
		taskViews,
	}
	switch {
	case !workflow.ok:
		view = append(view, "unread")
	case workflow.workflow == nil:
		view = append(view, "none")
	default:
		steps := make([]string, len(workflow.workflow.Steps))
		for i, step := range workflow.workflow.Steps {
			by := ""
			if step.CompletedBy != nil {
				by = *step.CompletedBy
			}
			steps[i] = fmt.Sprint(step.Kind, step.Status, by, step.NotNeededAt != nil)
		}
		slices.Sort(steps)
		people := make([]string, len(workflow.workflow.Assignees))
		for i, assignee := range workflow.workflow.Assignees {
			people[i] = fmt.Sprint(assignee.Kind, assignee.UserID)
		}
		slices.Sort(people)
		pickup := ""
		if workflow.workflow.PickupTime != nil {
			pickup = *workflow.workflow.PickupTime
		}
		view = append(view, []any{pickup, steps, people})
	}
	raw, _ := json.Marshal(view) //nolint:errchkjson // plain values.
	return string(raw)
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// overviewInput is the overview to draw. An active event whose workflow could not be read
// keeps the buttons it has, since an edit with no components leaves them as they are:
// taking them away would leave open steps with no button until the next change. A closed
// event always gets none.
func overviewInput(event bot.DiscordBotEvent, tasks events.OverviewTasks, workflow workflowRead) (discord.MessageInput, error) {
	input, err := events.RenderOverview(event, tasks, nil, workflow.workflow)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !workflow.ok && event.Status == bot.DiscordBotEventStatusActive {
		input.Components = nil
	}
	return input, nil
}

// editOverview edits the overview. A post idle past the forum's timer is archived, and
// Discord refuses edits in it, so an edit has to ask for it to be reopened first, where a
// send would reopen it by itself.
func editOverview(ctx context.Context, fc *FinishContext, target client.ThreadTarget, messageID string, input discord.MessageInput) error {
	body, err := discord.NewMessageEdit(input)
	if err != nil {
		return err
	}
	_, err = fc.Discord.EditMessage(ctx, target, messageID, body)
	var failure *client.Error
	if !errors.As(err, &failure) || failure.Failure.Kind != client.FailureAPI || !failure.Failure.HasCode || failure.Failure.Code != client.CodeThreadArchived {
		return err
	}
	if err := fc.Discord.ReopenThread(ctx, target); err != nil {
		return err
	}
	_, err = fc.Discord.EditMessage(ctx, target, messageID, body)
	return err
}

// drawn is what a draw showed, or that nothing was drawn.
type drawn struct {
	ok    bool
	shown string
}

// draw draws this copy of the event in its post, if it has one.
func draw(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (drawn, error) {
	if event.ThreadID == nil || event.ThreadStatus != bot.DiscordBotThreadStatusActive {
		return drawn{}, nil
	}
	list, err := fc.DB.ListEventTasks(ctx, event.GuildID, event.ID)
	if err != nil {
		logOverview(fc, failureDetail(err))
		return drawn{}, nil
	}
	tasks := events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}
	workflow := readWorkflow(ctx, fc, event)
	showed := drawn{ok: true, shown: shownBy(event, tasks, workflow)}
	input, err := overviewInput(event, tasks, workflow)
	if err != nil {
		return drawn{}, err
	}
	target := client.ThreadTarget{GuildID: event.GuildID, ThreadID: *event.ThreadID}
	if event.OverviewMessageID != nil {
		err := editOverview(ctx, fc, target, *event.OverviewMessageID, input)
		if err == nil {
			return showed, nil
		}
		// Someone removed the message. Anything else is not fixed by posting again.
		if !isDiscordRefusal(err, 404, client.CodeUnknownMessage) {
			return drawn{}, err
		}
	}
	body, err := discord.NewChannelMessage(input)
	if err != nil {
		return drawn{}, err
	}
	sent, err := fc.Discord.SendMessage(ctx, target, body)
	if err != nil {
		return drawn{}, err
	}
	if _, err := fc.DB.SetEventOverviewMessage(ctx, event.GuildID, event.ID, sent.ID); err != nil {
		logOverview(fc, failureDetail(err))
		return drawn{}, nil
	}
	return showed, nil
}

func refresh(ctx context.Context, fc *FinishContext, given bot.DiscordBotEvent) (bool, error) {
	// Read again: the row a caller holds can be out of date, and the send targets come
	// only from what is stored for this guild.
	event, err := fc.DB.GetEvent(ctx, given.GuildID, given.ID)
	if err != nil {
		logOverview(fc, failureDetail(err))
		return false, nil
	}
	if event == nil {
		return false, nil
	}
	current := *event
	shown, err := draw(ctx, fc, current)
	if err != nil {
		return false, err
	}
	// Two changes at once can each draw, and the slower edit can land last with the
	// other's older state, such as a step still open with its button. Nothing later puts
	// that right, so each refresh reads again after its edit and draws again if what it
	// showed is no longer so. A close has to win the same way: a close that commits after
	// this read draws after this edit.
	for redraws := 0; shown.ok && current.Status != bot.DiscordBotEventStatusClosed && redraws < maxRedraws; redraws++ {
		latest, err := fc.DB.GetEvent(ctx, given.GuildID, given.ID)
		if err != nil {
			logOverview(fc, failureDetail(err))
			return true, nil
		}
		if latest == nil {
			return true, nil
		}
		if latest.Status != bot.DiscordBotEventStatusClosed {
			// A read that fails here says nothing new, and must not take the buttons away.
			list, tasksErr := fc.DB.ListEventTasks(ctx, given.GuildID, given.ID)
			workflow := readWorkflow(ctx, fc, *latest)
			if tasksErr != nil || !workflow.ok ||
				shownBy(*latest, events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}, workflow) == shown.shown {
				return true, nil
			}
		}
		current = *latest
		if shown, err = draw(ctx, fc, current); err != nil {
			return false, err
		}
	}
	return shown.ok, nil
}

// refreshOverview is refresh that never fails: the change has already happened.
func refreshOverview(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) bool {
	done, err := refresh(ctx, fc, event)
	if err == nil {
		return done
	}
	if isDiscordRefusal(err, 404, client.CodeUnknownChannel) {
		marked := fc.DB.MarkEventThreadMissing(ctx, event.GuildID, event.ID) == nil
		logOverview(fc, fmt.Sprintf("thread missing, marked: %t", marked))
		return false
	}
	logOverview(fc, failureDetail(err))
	return false
}
