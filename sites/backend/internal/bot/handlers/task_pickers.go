package handlers

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// Autocomplete for the task and event options. A keystroke is one request, so these read
// capped, indexed queries and never write or call Discord. A list here is only a
// suggestion: whatever is finally submitted is loaded and authorized again.
//
// The bot shows rows by a short ID, so text that could be the start of one also finds the
// row with that ID. Those matches come first, as they are the more exact.
//
// ports: sites/discord-bot/src/tasks/pickers.ts.

// merged is the rows found by ID, then the rest found by text, with none twice.
func merged[T any](byID, byText []T, id func(T) string) []T {
	out := slices.Clone(byID)
	seen := make(map[string]struct{}, len(byID))
	for _, row := range byID {
		seen[id(row)] = struct{}{}
	}
	for _, row := range byText {
		if _, dup := seen[id(row)]; !dup {
			out = append(out, row)
		}
	}
	return out[:min(len(out), safetext.LimitAutocompleteChoices)]
}

func taskRowID(row bot.TaskChoice) string   { return row.ID }
func eventRowID(row bot.EventChoice) string { return row.ID }

// idPrefixOf is the typed text, if it could be the start of a short ID.
func idPrefixOf(typed string) (string, bool) {
	return typed, idPrefix.MatchString(typed)
}

func taskChoicesOf(rows []bot.TaskChoice) []discord.AutocompleteChoice {
	choices := make([]discord.AutocompleteChoice, len(rows))
	for i, row := range rows {
		choices[i] = taskChoice(row)
	}
	return choices
}

// taskChoices uses the scope, not the actor, so a member is limited to what the scope
// allows.
func taskChoices(ctx context.Context, rc *RouteContext, scope lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error) {
	var byID, byText []bot.TaskChoice
	var err error
	prefix, isPrefix := idPrefixOf(typed)
	if scope.AssigneeID == nil {
		if isPrefix {
			if byID, err = rc.DB.SearchOpenTasksByIDPrefix(ctx, scope.GuildID, prefix); err != nil {
				return nil, err
			}
		}
		if byText, err = rc.DB.SearchOpenTasks(ctx, scope.GuildID, typed); err != nil {
			return nil, err
		}
		return taskChoicesOf(merged(byID, byText, taskRowID)), nil
	}
	if isPrefix {
		if byID, err = rc.DB.SearchOwnOpenTasksByIDPrefix(ctx, scope.GuildID, *scope.AssigneeID, prefix); err != nil {
			return nil, err
		}
	}
	if byText, err = rc.DB.SearchOwnOpenTasks(ctx, scope.GuildID, *scope.AssigneeID, typed); err != nil {
		return nil, err
	}
	return taskChoicesOf(merged(byID, byText, taskRowID)), nil
}

// deletableTaskChoices is for /task delete and /task reopen, where done tasks can be
// picked too. Only officers can reach it.
func deletableTaskChoices(ctx context.Context, rc *RouteContext, scope lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error) {
	if scope.AssigneeID != nil {
		return taskChoices(ctx, rc, scope, typed)
	}
	var byID []bot.TaskChoice
	var err error
	if prefix, ok := idPrefixOf(typed); ok {
		if byID, err = rc.DB.SearchLiveTasksByIDPrefix(ctx, scope.GuildID, prefix); err != nil {
			return nil, err
		}
	}
	byText, err := rc.DB.SearchLiveTasks(ctx, scope.GuildID, typed)
	if err != nil {
		return nil, err
	}
	return taskChoicesOf(merged(byID, byText, taskRowID)), nil
}

// eventChoices tidies the typed text as an event's name is when the event is made.
func eventChoices(ctx context.Context, rc *RouteContext, scope lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error) {
	name := typed
	if tidy, err := safetext.PlainLabel(typed, 0); err == nil {
		name = tidy.String()
	}
	var byID []bot.EventChoice
	var err error
	if prefix, ok := idPrefixOf(typed); ok {
		if byID, err = rc.DB.SearchOpenEventsByIDPrefix(ctx, scope.GuildID, prefix); err != nil {
			return nil, err
		}
	}
	byText, err := rc.DB.SearchOpenEvents(ctx, scope.GuildID, name)
	if err != nil {
		return nil, err
	}
	rows := merged(byID, byText, eventRowID)
	choices := make([]discord.AutocompleteChoice, len(rows))
	for i, row := range rows {
		choices[i] = eventChoice(row)
	}
	return choices, nil
}
