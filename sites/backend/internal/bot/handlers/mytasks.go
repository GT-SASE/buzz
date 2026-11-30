package handlers

import (
	"context"
	"strconv"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /mytasks lists the caller's own open tasks, privately, in any channel, then the event
// steps they are on: open Budget Sheet and Engage post steps, and food pickups from
// today on. It has no options: the person is the signed member and can't be anyone
// else. The reply goes back through Discord with the interaction's token, so a
// replayed request gets nothing.
//
// ports: sites/discord-bot/src/handlers/mytasks.ts.

const (
	descriptionShown = 200
	eventNameShown   = 60
	// reserved is kept free for the headings and the lines saying how many are hidden.
	reserved = 240
)

// shownID is the first part of a task's ID, as the bot shows it.
func shownID(r *renderer, taskID string) safetext.SafeText {
	return r.escape(taskID[:min(len(taskID), 8)])
}

func taskLine(r *renderer, task bot.OpenTask) safetext.SafeText {
	return join(lit("- "), shownID(r, task.ID), lit(", due "), r.escape(task.DueDate), lit(", "),
		escapedName(task.EventName, eventNameShown), lit(": "), escapedName(task.Description, descriptionShown))
}

// stepLine is one line for a step. A step of an event already past says so, after the
// upcoming ones it is listed below.
func stepLine(r *renderer, step bot.UserStep, today lib.DateOnly, timeZone string) safetext.SafeText {
	event := join(lit("**"), escapedName(step.EventName, eventNameShown), lit("** on "), r.escape(step.EventDate))
	if step.Kind != bot.DiscordBotEventStepKindFoodPickup {
		if lib.DateOnly(step.EventDate) < today {
			return join(lit("- "), events.StepName(step.Kind), lit(" for "), event, lit(", still open though the event has passed"))
		}
		return join(lit("- "), events.StepName(step.Kind), lit(" for "), event)
	}
	when := lit("time not set yet")
	if step.PickupTime != nil {
		text, err := events.PickupTimeText(lib.DateOnly(step.EventDate), *step.PickupTime, timeZone)
		when = join(lit("at "), r.note(text, err))
	}
	return join(lit("- Food pickup for "), event, lit(", "), when)
}

// linesThatFit is as many whole lines as fit in what is left of one message.
func linesThatFit(items []safetext.SafeText, used int) ([]safetext.SafeText, int) {
	var shown []safetext.SafeText
	length := used
	for _, line := range items {
		next := length + safetext.TextLength(line.String()) + 1
		if next > safetext.LimitContent {
			break
		}
		length = next
		shown = append(shown, line)
	}
	return shown, length
}

func moreLine(r *renderer, hidden int, truncated bool) (safetext.SafeText, bool) {
	if hidden <= 0 && !truncated {
		return safetext.SafeText{}, false
	}
	count := r.escape(strconv.Itoa(hidden))
	if truncated {
		return join(lit("...and at least "), count, lit(" more.")), true
	}
	return join(lit("...and "), count, lit(" more.")), true
}

func mytasksHandler() Handler {
	return Handler{
		Commands: []CommandDefinition{{
			Name:        "mytasks",
			Description: "See your open tasks and event steps. Only you can see the answer",
		}},
		Routes: []*Route{CommandRoute(CommandInput{
			Path: "mytasks",
			Gate: NoRow(lib.ActionMyTasks),
			Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
				return myTasks(ctx, fc)
			},
		})},
	}
}

func myTasks(ctx context.Context, fc *FinishContext) (discord.MessageInput, error) {
	if fc.Config == nil {
		return discord.MessageInput{}, handlerFailure("config row gone")
	}
	guildID, userID := fc.Actor.GuildID, fc.Actor.UserID
	tasks, err := fc.DB.ListOpenTasksForAssignee(ctx, guildID, userID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	timeZone := fc.Config.Timezone
	today, err := lib.TodayInZone(fc.Now(), timeZone)
	if err != nil {
		return discord.MessageInput{}, err
	}
	steps, err := fc.DB.ListOpenStepsForUser(ctx, guildID, userID, string(today))
	if err != nil {
		return discord.MessageInput{}, err
	}
	none := discord.MessageInput{Content: lit("You have no open tasks.")}
	if len(tasks.Rows) == 0 && len(steps.Rows) == 0 && !tasks.Truncated && !steps.Truncated {
		return none, nil
	}

	var r renderer
	taskLines := make([]safetext.SafeText, len(tasks.Rows))
	for i, task := range tasks.Rows {
		taskLines[i] = taskLine(&r, task)
	}
	stepLines := make([]safetext.SafeText, len(steps.Rows))
	for i, step := range steps.Rows {
		stepLines[i] = stepLine(&r, step, today, timeZone)
	}
	shownTasks, used := linesThatFit(taskLines, reserved)
	shownSteps, _ := linesThatFit(stepLines, used)

	var sections []safetext.SafeText
	if len(tasks.Rows) > 0 || tasks.Truncated {
		sections = append(sections, lit("**Your open tasks, soonest first**"))
		sections = append(sections, shownTasks...)
		if more, ok := moreLine(&r, len(tasks.Rows)-len(shownTasks), tasks.Truncated); ok {
			sections = append(sections, more)
		}
	}
	if len(steps.Rows) > 0 || steps.Truncated {
		sections = append(sections, lit("**Your event steps, soonest first**"))
		sections = append(sections, shownSteps...)
		if more, ok := moreLine(&r, len(steps.Rows)-len(shownSteps), steps.Truncated); ok {
			sections = append(sections, more)
		}
	}
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	return discord.MessageInput{Content: linesOr(sections, none.Content)}, nil
}
