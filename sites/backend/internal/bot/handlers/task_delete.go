package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /task delete. The command only shows what would go, on a private message, and the
// Confirm click does the delete. The click is checked again from its own signed payload
// and its custom_id only names the row and the version shown, so a role lost in between
// counts, a Confirm in anyone else's hands does nothing for them, and a task edited since
// it was shown is not deleted unseen.
//
// A delete is soft: the row and its history stay, and only the bot stops seeing it.
//
// ports: sites/discord-bot/src/tasks/delete.ts.

var deleteChanged = lit("That task changed after this was shown, so it wasn't deleted. Check it and run /task delete again.")

func deleteSubcommand() CommandOption {
	return subcommand("delete", "Delete a task, after you confirm", taskOption())
}

// confirmDelete is the Confirm click: it loads the row, checks the clicker and the
// version, and deletes only if the task is still the one that was shown.
func confirmDelete(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
	task, err := authorizedTask(ctx, fc, lib.ActionTaskDelete, values.String(0))
	if err != nil {
		return discord.MessageInput{}, err
	}
	if task == nil {
		return reply(refusedText), nil
	}
	if versionFingerprint(task.UpdatedAt) != values.String(1) {
		return reply(deleteChanged), nil
	}
	event, err := openEventOf(ctx, fc, task)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(eventClosed), nil
	}
	_, err = fc.DB.SoftDeleteTaskIfUnchanged(ctx, fc.Actor.GuildID, task.ID, task.UpdatedAt, fc.Now())
	if category, ok := categoryOf(err); ok && category == bot.NotFound {
		return reply(deleteChanged), nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	return replyWithNotes(join(lit("Deleted: "), taskText(task.Description)), refreshAfterChange(ctx, fc, *event)), nil
}

func deleteRoutes() ([]*Route, []*AutocompleteRoute) {
	confirm := ComponentRoute(CustomIDInput{
		Prefix: "task.delete-yes", Fields: []FieldKind{FieldUUID, FieldFingerprint},
		Gate: TierOnly(lib.ActionTaskDelete), ChangesState: true, Finish: confirmDelete,
	})
	command := CommandRoute(CommandInput{
		Path: "task delete", Gate: TierOnly(lib.ActionTaskDelete),
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
			return showDelete(ctx, fc, confirm)
		},
	})
	return []*Route{command, confirm}, []*AutocompleteRoute{
		{Path: "task delete", Action: lib.ActionTaskDelete, Choices: deletableTaskChoices},
	}
}

func showDelete(ctx context.Context, fc *FinishContext, confirm *Route) (discord.MessageInput, error) {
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
	task, err := authorizedTask(ctx, fc, lib.ActionTaskDelete, taskID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if task == nil {
		return reply(refusedText), nil
	}
	event, err := openEventOf(ctx, fc, task)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(eventClosed), nil
	}
	id, err := confirm.ID(task.ID, versionFingerprint(task.UpdatedAt))
	if err != nil {
		return discord.MessageInput{}, err
	}
	button, err := discord.NewButton(discord.ButtonInput{CustomID: id, Label: safetext.PlainLit("Confirm"), Style: discord.ButtonDanger})
	if err != nil {
		return discord.MessageInput{}, err
	}
	row, err := discord.ActionRow(button)
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	content := join(lit("**Delete this task?**\n"), taskText(task.Description), lit("\nAssigned to "),
		r.userMention(task.AssigneeID), lit(", due "), shownDate(task.DueDate), lit("."))
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	// Nobody is pinged.
	return discord.MessageInput{Content: content, Components: []discord.Row{row}}, nil
}
