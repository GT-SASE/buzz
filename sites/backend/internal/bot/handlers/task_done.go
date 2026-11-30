package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// Marking a task done, by /task done or by the button on a message.
//
// The button can sit on a message everyone sees, so anyone can click it. Its custom_id
// holds only a task ID, which names a row and grants nothing: the row is loaded and the
// clicker checked from the click's own signed payload, with a private refusal unless
// they are the assignee or an officer. The write then repeats the check in its filters,
// because the task can be reassigned between that read and the write.
//
// ports: sites/discord-bot/src/tasks/done.ts.

const (
	doneButtonPrefix = "task.done"
	// buttonTextLength leaves room for the words before it within Discord's limit of 80.
	buttonTextLength = 60
)

var (
	alreadyDone = lit("That task is already done, so there's nothing more to do.")
	taskChanged = lit("That task was reassigned or deleted just now, so it wasn't marked done.")

	errNotATaskID = errors.New("a Mark done button needs a task ID")
)

// buttonLabel names the task on its button, because a message with several tasks has
// several buttons. A label is shown literally, so it keeps only harmless characters, and
// text with nothing usable in it gets the plain label.
func buttonLabel(description string) safetext.PlainText {
	fallback := safetext.PlainLit("✅ Mark done")
	if description == "" {
		return fallback
	}
	// By code point, so a character is never cut in half.
	var shown strings.Builder
	for _, character := range description {
		if safetext.TextLength(shown.String()+string(character)) > buttonTextLength {
			break
		}
		shown.WriteRune(character)
	}
	text, err := safetext.PlainLabel(shown.String(), 0)
	if err != nil {
		return fallback
	}
	label, err := safetext.PlainLabel("✅ Done - "+text.String(), safetext.LimitButtonLabel)
	if err != nil {
		return fallback
	}
	return label
}

// markDoneRow is the button for a task's messages. It fails if the ID is not a task ID.
func markDoneRow(taskID, description string) (discord.Row, error) {
	if !uuidPattern.MatchString(taskID) {
		return discord.Row{}, errNotATaskID
	}
	button, err := discord.NewButton(discord.ButtonInput{
		CustomID: doneButtonPrefix + separator + taskID, Label: buttonLabel(description), Style: discord.ButtonSuccess,
	})
	if err != nil {
		return discord.Row{}, err
	}
	return discord.ActionRow(button)
}

func markDone(ctx context.Context, fc *FinishContext, taskID string) (discord.MessageInput, error) {
	task, err := authorizedTask(ctx, fc, lib.ActionTaskDone, taskID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if task == nil {
		return reply(refusedText), nil
	}
	if task.Status == bot.DiscordBotTaskStatusDone {
		return reply(alreadyDone), nil
	}
	event, err := openEventOf(ctx, fc, task)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(eventClosed), nil
	}

	guildID, userID, now := fc.Actor.GuildID, fc.Actor.UserID, fc.Now()
	var done bot.Task
	if isOfficer(fc) {
		done, err = fc.DB.MarkTaskDoneAsOfficer(ctx, guildID, task.ID, now)
	} else {
		done, err = fc.DB.MarkOwnTaskDone(ctx, guildID, task.ID, userID, now)
	}
	switch category, ok := categoryOf(err); {
	case ok && category == bot.ParentUnavailable:
		return reply(eventClosed), nil
	case ok && category == bot.NotFound:
		// The row changed after it was read, and the write's filters caught that.
		current, err := fc.DB.GetTask(ctx, guildID, task.ID)
		if err != nil {
			return discord.MessageInput{}, err
		}
		if current != nil && current.Status == bot.DiscordBotTaskStatusDone {
			return reply(alreadyDone), nil
		}
		return reply(taskChanged), nil
	case err != nil:
		return discord.MessageInput{}, err
	}
	return replyWithNotes(join(lit("Marked done: "), taskText(done.Description)), refreshAfterChange(ctx, fc, *event)), nil
}

func doneSubcommand() CommandOption {
	return subcommand("done", "Mark a task done, if it's yours or you're an officer", taskOption())
}

func doneRoutes() ([]*Route, []*AutocompleteRoute) {
	command := CommandRoute(CommandInput{
		Path: "task done", Gate: TierOnly(lib.ActionTaskDone), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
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
			return markDone(ctx, fc, taskID)
		},
	})
	button := ComponentRoute(CustomIDInput{
		Prefix: doneButtonPrefix, Fields: []FieldKind{FieldUUID}, OnPublicMessage: true,
		Gate: TierOnly(lib.ActionTaskDone), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return markDone(ctx, fc, values.String(0))
		},
	})
	return []*Route{command, button}, []*AutocompleteRoute{
		{Path: "task done", Action: lib.ActionTaskDone, Choices: taskChoices},
	}
}
