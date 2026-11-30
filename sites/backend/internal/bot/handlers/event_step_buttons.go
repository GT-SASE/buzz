package handlers

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The overview's buttons: one for each step that is marked done by a click, and No slides
// needed. They sit on the public overview, so anyone can click them. The custom_id holds
// only an event ID, which names a row and grants nothing: the route's gate checks the tier
// alone, and the event and its step owners are loaded here, from the click's own signed
// payload. Budget Sheet, Engage post and Slides take an assignee of that step or an
// officer, Budget approved an officer or the Treasury role, Engage picture added an
// officer or the Marketing role, and No slides needed an officer. An event that is absent,
// deleted, another guild's or forbidden gets one refusal.
//
// A step is done by one call only, but every click on a done step tries the ping that
// follows, which the database hands out once. A double click, a replay or two people at
// once ping once, a crash before the claim is made good by the next click or /event link,
// and a crash between the claim and the send loses the ping rather than sending it twice.
//
// ports: sites/discord-bot/src/events/workflow.ts markStep and markSlidesNotNeeded.

// buttonSteps are the steps with a button, in the order the checklist shows them.
var buttonSteps = []bot.DiscordBotEventStepKind{
	bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost,
	bot.DiscordBotEventStepKindEngagePicture, bot.DiscordBotEventStepKindBudgetApproved,
	bot.DiscordBotEventStepKindSlides,
}

// clickedEvent is the event a button's custom_id names, in the signed guild, or nil.
func clickedEvent(ctx context.Context, fc *FinishContext, eventID string) (*bot.DiscordBotEvent, error) {
	event, err := fc.DB.GetEvent(ctx, fc.Actor.GuildID, eventID)
	if isInvalid(err) {
		return nil, nil //nolint:nilnil // an ID that is no ID names no event.
	}
	return event, err
}

// mayMark is whether the clicker may mark this step done on this event.
func mayMark(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, kind bot.DiscordBotEventStepKind) (bool, error) {
	switch kind {
	case bot.DiscordBotEventStepKindBudgetApproved:
		return eventAllows(fc, lib.ActionEventApproveBudget, event), nil
	case bot.DiscordBotEventStepKindEngagePicture:
		return eventAllows(fc, lib.ActionEventPictureDone, event), nil
	}
	workflow, err := fc.DB.GetEventWorkflow(ctx, fc.Actor.GuildID, event.ID)
	if err != nil || workflow == nil {
		return false, err
	}
	return lib.CanCompleteStep(fc.Actor, authConfig(fc.Config), events.StepOwnerIDs(workflow, kind)), nil
}

func markStep(ctx context.Context, fc *FinishContext, kind bot.DiscordBotEventStepKind, eventID string) (discord.MessageInput, error) {
	event, err := clickedEvent(ctx, fc, eventID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil {
		return reply(refusedText), nil
	}
	may, err := mayMark(ctx, fc, *event, kind)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !may {
		return reply(refusedText), nil
	}
	if event.Status != bot.DiscordBotEventStatusActive {
		return reply(eventStepsClosed), nil
	}
	title, name := events.EventTitle(*event), events.StepName(kind)
	fresh, err := fc.DB.CompleteEventStep(ctx, bot.StepRef{GuildID: fc.Actor.GuildID, EventID: event.ID, Kind: kind}, fc.Actor.UserID)
	if category, ok := categoryOf(err); ok && category == bot.StepNotReady {
		return reply(join(lit("Engage post for **"), title, lit("** isn't done yet, so the picture can't be marked added."))), nil
	}
	if err != nil {
		return stepRefusal(err)
	}

	// Done by this click or an earlier one, the step is owed its hand-off and a current
	// overview: the earlier click may have crashed, or drawn before this step was done.
	var told optionalText
	if slices.Contains(handoffSteps, kind) {
		if told, err = handOff(ctx, fc, *event, kind, fresh); err != nil {
			return discord.MessageInput{}, err
		}
	}
	var content safetext.SafeText
	switch {
	case !fresh:
		content = join(name, lit(" for **"), title, lit("** is already done, so nothing was changed."))
	case kind == bot.DiscordBotEventStepKindBudgetApproved:
		content = join(lit("Marked the budget for **"), title, lit("** approved."))
	case kind == bot.DiscordBotEventStepKindEngagePicture:
		content = join(lit("Marked the Engage picture added for **"), title, lit("**."))
	default:
		content = join(lit("Marked "), name, lit(" done for **"), title, lit("**."))
	}
	return replyWithNotes(content, told, redraw(ctx, fc, *event)), nil
}

// markSlidesNotNeeded is a click on No slides needed, which takes an officer.
func markSlidesNotNeeded(ctx context.Context, fc *FinishContext, eventID string) (discord.MessageInput, error) {
	event, err := clickedEvent(ctx, fc, eventID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if event == nil || !eventAllows(fc, lib.ActionEventSlidesOff, *event) {
		return reply(refusedText), nil
	}
	if event.Status != bot.DiscordBotEventStatusActive {
		return reply(eventStepsClosed), nil
	}
	changed, err := fc.DB.SetSlidesNotNeeded(ctx, fc.Actor.GuildID, event.ID, true, fc.Actor.UserID)
	if err != nil {
		return stepRefusal(err)
	}
	title := events.EventTitle(*event)
	content := join(lit("Slides for **"), title, lit("** is already done or not needed, so nothing was changed."))
	if changed {
		content = join(lit("Marked Slides not needed for **"), title, lit("**."))
	}
	return replyWithNotes(content, redraw(ctx, fc, *event)), nil
}

// stepButtonRoute is the click on one step's button. Budget approved and Engage picture
// added have a tier of their own to check, and the others only that the guild is set up.
func stepButtonRoute(kind bot.DiscordBotEventStepKind) *Route {
	prefix, _ := events.StepButtonPrefix(kind)
	gate := NoRow(lib.ActionEventStepDone)
	switch kind {
	case bot.DiscordBotEventStepKindBudgetApproved:
		gate = TierOnly(lib.ActionEventApproveBudget)
	case bot.DiscordBotEventStepKindEngagePicture:
		gate = TierOnly(lib.ActionEventPictureDone)
	}
	return ComponentRoute(CustomIDInput{
		Prefix: prefix, Fields: []FieldKind{FieldUUID}, OnPublicMessage: true, Gate: gate, ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return markStep(ctx, fc, kind, values.String(0))
		},
	})
}

// stepButtonRoutes are the five step buttons and No slides needed.
func stepButtonRoutes() []*Route {
	routes := make([]*Route, 0, len(buttonSteps)+1)
	for _, kind := range buttonSteps {
		routes = append(routes, stepButtonRoute(kind))
	}
	return append(routes, ComponentRoute(CustomIDInput{
		Prefix: events.SlidesOffPrefix, Fields: []FieldKind{FieldUUID}, OnPublicMessage: true,
		Gate: TierOnly(lib.ActionEventSlidesOff), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return markSlidesNotNeeded(ctx, fc, values.String(0))
		},
	}))
}
