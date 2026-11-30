package handlers

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /event: the commands that create, attach and look after an event's forum post, and
// the steps of its workflow. A guild and an actor only ever come from the signed payload,
// and an option is read by name, so extra options change nothing. Everything that changes
// state claims the interaction first, so a replayed create makes one row and one post.
//
// An event picker offers choices from autocomplete, but any value can be submitted, so a
// submitted value only ever names a row to load by ID and signed guild. A deleted event,
// another guild's event and a value that is no ID all get the one refusal.
//
// ports: sites/discord-bot/src/handlers/event.ts.

func eventHandler() Handler {
	manage, managePickers := manageRoutes()
	steps, stepPickers := workflowRoutes()
	return Handler{
		Commands: []CommandDefinition{{
			Name:        "event",
			Description: "Create and look after events and their forum posts",
			Options: slices.Concat(
				[]CommandOption{createSubcommand(), linkSubcommand()},
				manageSubcommands(),
				workflowSubcommands(),
			),
		}},
		Routes:        slices.Concat(manage, steps),
		Autocompletes: slices.Concat(managePickers, stepPickers),
	}
}

// eventOption is the `event` option of a subcommand that works on one event: a picker,
// which can be left empty inside the event's post.
func eventOption(description string) CommandOption {
	return CommandOption{Type: discord.OptionString, Name: "event", Description: description, Autocomplete: true}
}

// eventPickerChoice is one event as a picker offers it. Names can look alike, so each
// choice also shows what tells two events apart: the date and the short ID.
func eventPickerChoice(event bot.EventChoice) discord.AutocompleteChoice {
	closed := ""
	if event.Status == bot.DiscordBotEventStatusClosed {
		closed = " - closed"
	}
	suffix := " - " + event.EventDate + " - " + event.ID[:shortIDLength] + closed
	room := safetext.LimitAutocompleteChoiceName - safetext.TextLength(suffix)
	name := ""
	// By code point, so a character is never cut in half.
	for _, r := range event.Name {
		if safetext.TextLength(name+string(r)) > room {
			break
		}
		name += string(r)
	}
	label, err := safetext.PlainLabel(name+suffix, safetext.LimitAutocompleteChoiceName)
	if err != nil {
		// The suffix alone always makes one; a failure is the name's, not the suffix's.
		label, _ = safetext.PlainLabel(suffix, safetext.LimitAutocompleteChoiceName)
	}
	return discord.AutocompleteChoice{Name: label, Value: event.ID}
}

// eventPickerChoices reads at most 25 of this guild's live events. No writes, no Discord.
func eventPickerChoices(ctx context.Context, rc *RouteContext, _ lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error) {
	found, err := rc.DB.SearchEvents(ctx, rc.Actor.GuildID, typed)
	if err != nil {
		return nil, nil //nolint:nilerr // a failed read is no choices, not a failed keystroke.
	}
	choices := make([]discord.AutocompleteChoice, len(found))
	for i, event := range found {
		choices[i] = eventPickerChoice(event)
	}
	return choices, nil
}
