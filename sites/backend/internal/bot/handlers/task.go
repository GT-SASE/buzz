package handlers

import (
	"errors"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /task, whose subcommands each live in a file of their own: assign, edit, delete,
// done and reopen. The Mark done button on a message is done's too.
//
// ports: sites/discord-bot/src/handlers/task.ts.

func taskHandler() Handler {
	assign, assignChoices := assignRoutes()
	edit, editChoices := editRoutes()
	remove, removeChoices := deleteRoutes()
	done, doneChoices := doneRoutes()
	reopen, reopenChoices := reopenRoutes()
	return Handler{
		Commands: []CommandDefinition{{
			Name:        "task",
			Description: "Assign and manage tasks on events",
			Options: []CommandOption{
				assignSubcommand(), editSubcommand(), deleteSubcommand(), doneSubcommand(), reopenSubcommand(),
			},
		}},
		Routes:        slices.Concat(assign, edit, remove, done, reopen),
		Autocompletes: slices.Concat(assignChoices, editChoices, removeChoices, doneChoices, reopenChoices),
	}
}

// subcommand is a /task subcommand with a task or an event to pick.
func subcommand(name, description string, options ...CommandOption) CommandOption {
	return CommandOption{Type: discord.OptionSubcommand, Name: name, Description: description, Options: options}
}

// taskOption is the `task` option every subcommand but assign has.
func taskOption() CommandOption {
	return CommandOption{Type: discord.OptionString, Name: "task", Description: "The task", Required: true, Autocomplete: true}
}

// categoryOf is the category of a database refusal, and false for any other error.
func categoryOf(err error) (bot.Category, bool) {
	var failure *bot.Error
	if errors.As(err, &failure) {
		return failure.Category, true
	}
	return "", false
}

// answerFor is the reply for a database refusal that the command words itself, and
// false for any other error, which the router shows as a failure.
func answerFor(err error, answers map[bot.Category]safetext.SafeText) (discord.MessageInput, bool) {
	category, ok := categoryOf(err)
	if !ok {
		return discord.MessageInput{}, false
	}
	text, ok := answers[category]
	if !ok {
		return discord.MessageInput{}, false
	}
	return reply(text), true
}
