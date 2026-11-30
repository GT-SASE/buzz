package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// PLACEHOLDER: the event workflow, /event assign, unassign, pickup and undo, the people
// picked on /event create, and the overview's step buttons with the hand-offs that follow
// Budget Sheet, Engage post and Budget approved. This file is only the contract the rest
// of /event is built on, so that it compiles; it is replaced by the port of
// sites/discord-bot/src/events/workflow.ts.

// workflowSubcommands are the /event subcommands that change a step: assign, unassign,
// pickup and undo.
func workflowSubcommands() []CommandOption { return nil }

// startingOwnerOptions are the options of /event create that name the people to put on
// steps as the event is made.
func startingOwnerOptions() []CommandOption { return nil }

// workflowRoutes are the routes of those subcommands and of the overview's buttons, and
// the pickers of the subcommands' event option (eventPickerChoices).
func workflowRoutes() ([]*Route, []*AutocompleteRoute) { return nil, nil }

// startingOwners is who /event create was told to put on which step.
type startingOwners struct{}

// readStartingOwners reads them from the command's options. ok is false, with a problem
// to tell the officer, when an option names someone who can't be put on a step.
func readStartingOwners(payload discord.GuildInteraction) (owners startingOwners, problem safetext.SafeText, ok bool) {
	return startingOwners{}, safetext.SafeText{}, true
}

// startedOwners is who was put on a step as the event was made, and so is to be told in
// its post once it has one.
type startedOwners struct{}

// assignStartingOwners puts the people picked on /event create on their steps, before the
// post is drawn. It returns the lines to add to the officer's reply.
func assignStartingOwners(context.Context, *FinishContext, bot.DiscordBotEvent, startingOwners) (notes []safetext.SafeText, started startedOwners) {
	return nil, startedOwners{}
}

// tellStartingOwners pings those put on a step, in the event's post once it has one, and
// returns lines for the officer's reply for any it could not reach.
func tellStartingOwners(context.Context, *FinishContext, bot.DiscordBotEvent, startedOwners) []safetext.SafeText {
	return nil
}

// retryHandoffs sends the hand-offs an active event is owed: a done step's message that
// had no post to go to, or that failed.
func retryHandoffs(context.Context, *FinishContext, bot.DiscordBotEvent) {}
