package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /task edit. The write names the `updated_at` that was just read, so if anyone changed
// the task since, it matches nothing and the edit is refused, not merged. Every field is
// written at once, so an edit of several either lands whole or not at all.
//
// ports: sites/discord-bot/src/tasks/edit.ts.

var (
	staleEdit    = lit("Someone else changed this task after you ran this, so nothing was saved. Check it and run /task edit again.")
	nothingToDo  = lit("That changes nothing, so nothing was saved.")
	taskIsDone   = lit("That task is done, so it can't be edited.")
	editRefusals = map[bot.Category]safetext.SafeText{
		bot.ActorTaskLimit:    lit("You've reached the limit for assigning and reassigning tasks, so nothing was saved. Please try again later."),
		bot.ParentUnavailable: eventClosed,
		bot.NotFound:          staleEdit,
	}
)

func editTask(ctx context.Context, fc *FinishContext) (discord.MessageInput, error) {
	raw, named := stringOption(fc.Payload, "task")
	taskID := ""
	if named {
		var err error
		if taskID, err = chosenTaskID(ctx, fc, raw, false); err != nil {
			return discord.MessageInput{}, err
		}
		if taskID == "" {
			return reply(pickFromList), nil
		}
	}
	task, err := authorizedTask(ctx, fc, lib.ActionTaskEdit, taskID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if task == nil {
		return reply(refusedText), nil
	}
	if task.Status == bot.DiscordBotTaskStatusDone {
		return reply(taskIsDone), nil
	}
	event, err := openEventOf(ctx, fc, task)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(eventClosed), nil
	}

	// An option left out keeps what the task has now.
	description := passed(task.Description)
	if raw, ok := stringOption(fc.Payload, "description"); ok {
		if description = checkDescription(raw, true); description.failed {
			return reply(description.problem), nil
		}
	}
	due := passed(task.DueDate)
	if raw, ok := stringOption(fc.Payload, "due"); ok {
		var err error
		if due, err = checkDueDate(fc, raw, true); err != nil {
			return discord.MessageInput{}, err
		}
		if due.failed {
			return reply(due.problem), nil
		}
	}
	person := passed(task.AssigneeID)
	if id, ok := personOption(fc.Payload, "person"); ok {
		if person = checkPerson(fc.Payload, id, true); person.failed {
			return reply(person.problem), nil
		}
	}

	dueChanged := due.value != task.DueDate
	personChanged := person.value != task.AssigneeID
	if !dueChanged && !personChanged && description.value == task.Description {
		return reply(nothingToDo), nil
	}

	saved, err := fc.DB.EditTask(ctx, bot.TaskEdit{
		GuildID: fc.Actor.GuildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
		Description: description.value, DueDate: due.value, AssigneeID: person.value, ActorID: fc.Actor.UserID,
	})
	// A new person counts against the officer's limit in the same write, so at the
	// limit nothing changes and nobody is pinged.
	if err != nil {
		if answer, ok := answerFor(err, editRefusals); ok {
			return answer, nil
		}
		return discord.MessageInput{}, err
	}

	var r renderer
	parts := []safetext.SafeText{join(lit("Saved task "), shownTaskID(saved.ID), lit("."))}
	if dueChanged {
		parts = append(parts, join(lit("It's now due "), shownDate(saved.DueDate),
			lit(". Moving the date starts its reminders again, so the assignee can get ones they've already had.")))
	}
	if personChanged {
		outcome, err := postNotice(ctx, fc, *event, saved, join(r.userMention(saved.AssigneeID), lit(", this task is now yours:")))
		if err != nil {
			return discord.MessageInput{}, err
		}
		summary, err := noticeSummary(outcome, saved.AssigneeID)
		if err != nil {
			return discord.MessageInput{}, err
		}
		parts = append(parts, summary)
		if warning := reachWarning(ctx, fc, *event, saved.AssigneeID); warning.ok {
			parts = append(parts, warning.text)
		}
	}
	if stale := refreshAfterChange(ctx, fc, *event); stale.ok {
		parts = append(parts, stale.text)
	}
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	text, _ := lines(parts)
	return reply(text), nil
}

func editSubcommand() CommandOption {
	return subcommand("edit", "Change a task's description, due date or person",
		taskOption(),
		CommandOption{
			Type: discord.OptionString, Name: "description", Description: "What needs doing. No server invites or masked links",
			MaxLength: bot.MaxTaskDescriptionLength,
		},
		CommandOption{
			Type: discord.OptionString, Name: "due", Description: "Due date, as YYYY-MM-DD or MM/DD. This restarts reminders",
			MaxLength: maxDateInputLength,
		},
		CommandOption{Type: discord.OptionUser, Name: "person", Description: "Who the task is for. They'll be mentioned in the post"},
	)
}

func editRoutes() ([]*Route, []*AutocompleteRoute) {
	return []*Route{CommandRoute(CommandInput{
		Path: "task edit", Gate: TierOnly(lib.ActionTaskEdit), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
			return editTask(ctx, fc)
		},
	})}, []*AutocompleteRoute{
		{Path: "task edit", Action: lib.ActionTaskEdit, Choices: taskChoices},
	}
}
