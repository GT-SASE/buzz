package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /task assign. Guild and actor come only from the signed payload, and each option is
// read by name, so an extra option such as `p_actor_id` is never looked at. The event is
// the one named by the option, or else the post the command runs in.
//
// The router claims the interaction before this runs, so a replay adds no task and no
// ping. The database refuses a closed event and enforces the quotas when the row is
// inserted, so neither can be passed by two commands at once.
//
// ports: sites/discord-bot/src/tasks/assign.ts.

var (
	eventIsClosed = lit("That event is closed or deleted, so it can't take new tasks.")
	// assignRefusals are what the database's refusals of a new task mean.
	assignRefusals = map[bot.Category]safetext.SafeText{
		bot.ParentUnavailable: eventIsClosed,
		bot.EventTaskLimit:    lit("This event already has the most tasks one event can hold. Delete some before adding more."),
		bot.ActorTaskLimit:    lit("You've reached the limit for assigning and reassigning tasks. Please try again later."),
	}
)

func assignTask(ctx context.Context, fc *FinishContext) (discord.MessageInput, error) {
	picked, err := chooseEvent(ctx, fc, lib.ActionTaskAssign, false)
	if err != nil {
		return discord.MessageInput{}, err
	}
	switch picked.kind {
	case chosenRefused:
		return reply(refusedText), nil
	case chosenTyped:
		return reply(pickFromList), nil
	case chosenNone:
		return reply(noEvent), nil
	case chosenEvent:
	}
	event := picked.event
	if event.Status != bot.DiscordBotEventStatusActive {
		return reply(eventIsClosed), nil
	}

	personID, hasPerson := personOption(fc.Payload, "person")
	person := checkPerson(fc.Payload, personID, hasPerson)
	if person.failed {
		return reply(person.problem), nil
	}
	rawDescription, hasDescription := stringOption(fc.Payload, "description")
	description := checkDescription(rawDescription, hasDescription)
	if description.failed {
		return reply(description.problem), nil
	}
	rawDue, hasDue := stringOption(fc.Payload, "due")
	due, err := checkDueDate(fc, rawDue, hasDue)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if due.failed {
		return reply(due.problem), nil
	}

	// Literal arguments, from the signed payload and the checks above.
	task, err := fc.DB.CreateTask(ctx, bot.NewTask{
		GuildID: fc.Actor.GuildID, EventID: event.ID, AssigneeID: person.value, ActorID: fc.Actor.UserID,
		Description: description.value, DueDate: due.value,
	})
	if err != nil {
		if answer, ok := answerFor(err, assignRefusals); ok {
			return answer, nil
		}
		return discord.MessageInput{}, err
	}

	var r renderer
	outcome, err := postNotice(ctx, fc, event, task, join(r.userMention(task.AssigneeID), lit(", you have a new task:")))
	if err != nil {
		return discord.MessageInput{}, err
	}
	summary, err := noticeSummary(outcome, task.AssigneeID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	warning := reachWarning(ctx, fc, event, task.AssigneeID)
	stale := refreshAfterChange(ctx, fc, event)
	content := join(lit("Assigned task "), shownTaskID(task.ID), lit(" to "), r.userMention(task.AssigneeID),
		lit(", due "), shownDate(task.DueDate), lit(". "), summary)
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	return replyWithNotes(content, warning, stale), nil
}

func assignSubcommand() CommandOption {
	return subcommand("assign", "Give someone a task on an event",
		CommandOption{Type: discord.OptionUser, Name: "person", Description: "Who the task is for", Required: true},
		CommandOption{
			Type: discord.OptionString, Name: "description", Description: "What needs doing. No server invites or masked links",
			Required: true, MaxLength: bot.MaxTaskDescriptionLength,
		},
		CommandOption{
			Type: discord.OptionString, Name: "due", Description: "Due date, as YYYY-MM-DD or MM/DD",
			Required: true, MaxLength: maxDateInputLength,
		},
		CommandOption{
			Type: discord.OptionString, Name: "event", Description: "The event. Defaults to the post you're in",
			Autocomplete: true,
		},
	)
}

func assignRoutes() ([]*Route, []*AutocompleteRoute) {
	return []*Route{CommandRoute(CommandInput{
		Path: "task assign", Gate: TierOnly(lib.ActionTaskAssign), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
			return assignTask(ctx, fc)
		},
	})}, []*AutocompleteRoute{
		{Path: "task assign", Action: lib.ActionTaskAssign, Choices: eventChoices},
	}
}
