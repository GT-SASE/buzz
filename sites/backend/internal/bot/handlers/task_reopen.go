package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /task reopen, an officer's undo for a task marked done. Its reminders follow the due
// date again, as for any open task. The event's post gets a line saying who reopened it,
// which pings nobody.
//
// ports: sites/discord-bot/src/tasks/reopen.ts.

var (
	notDone        = lit("That task isn't done, so there's nothing to reopen.")
	reopenNotNoted = lit("I couldn't note it in the event's post.")
)

func reopen(ctx context.Context, fc *FinishContext, taskID string) (discord.MessageInput, error) {
	task, err := authorizedTask(ctx, fc, lib.ActionTaskReopen, taskID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if task == nil {
		return reply(refusedText), nil
	}
	if task.Status != bot.DiscordBotTaskStatusDone {
		return reply(notDone), nil
	}
	event, err := openEventOf(ctx, fc, task)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(eventClosed), nil
	}
	reopened, err := fc.DB.ReopenTask(ctx, fc.Actor.GuildID, task.ID)
	switch category, ok := categoryOf(err); {
	case ok && category == bot.ParentUnavailable:
		return reply(eventClosed), nil
	case ok && category == bot.NotFound:
		// Reopened or deleted since it was read.
		return reply(notDone), nil
	case err != nil:
		return discord.MessageInput{}, err
	}

	var r renderer
	line := join(lit("Task "), shownTaskID(reopened.ID), lit(" reopened by "), r.userMention(fc.Actor.UserID), lit("."))
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	// A line in the post pings nobody.
	posted := postInEvent(ctx, fc, *event, reply(line))
	var noted optionalText
	if posted != noticePosted {
		noted = some(reopenNotNoted)
	}
	return replyWithNotes(join(lit("Reopened: "), taskText(reopened.Description)), noted, refreshAfterChange(ctx, fc, *event)), nil
}

func reopenSubcommand() CommandOption {
	return subcommand("reopen", "Reopen a task marked done", taskOption())
}

func reopenRoutes() ([]*Route, []*AutocompleteRoute) {
	return []*Route{CommandRoute(CommandInput{
		Path: "task reopen", Gate: TierOnly(lib.ActionTaskReopen), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
			raw, named := stringOption(fc.Payload, "task")
			taskID := ""
			if named {
				var err error
				if taskID, err = chosenTaskID(ctx, fc, raw, true); err != nil {
					return discord.MessageInput{}, err
				}
				if taskID == "" {
					return reply(pickFromList), nil
				}
			}
			return reopen(ctx, fc, taskID)
		},
	})}, []*AutocompleteRoute{
		{Path: "task reopen", Action: lib.ActionTaskReopen, Choices: deletableTaskChoices},
	}
}
