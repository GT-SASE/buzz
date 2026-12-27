package handlers

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The people picked on /event create, who are put on their steps before the post is
// drawn, so it shows them, and pinged in it once it exists. A failure here leaves the
// event made, so it is a line telling the officer to use /event assign rather than a
// failed command.
//
// ports: sites/discord-bot/src/events/workflow.ts startingOwners, assignStartingOwners and
// tellStartingOwners.

// startingOwnerOptions are the options of /event create that name the people to put on
// steps as the event is made.
func startingOwnerOptions() []CommandOption {
	return []CommandOption{
		{Type: discord.OptionUser, Name: "budget", Description: "Who does the Budget Sheet, if you know already"},
		{Type: discord.OptionUser, Name: "engage", Description: "Who does the Engage post, if you know already"},
	}
}

// startingOwners is who /event create was told to put on which step, as a person's ID or
// "" for no one.
type startingOwners struct{ budget, engage string }

// readStartingOwners reads them from the command's options, before anything is created.
// ok is false, with a problem to tell the officer, when an option names someone who can't
// be put on a step.
func readStartingOwners(payload discord.GuildInteraction) (owners startingOwners, problem safetext.SafeText, ok bool) {
	budget, hasBudget := pickedPerson(payload, "budget")
	engage, hasEngage := pickedPerson(payload, "engage")
	for _, picked := range []struct {
		person checked[string]
		named  bool
	}{{budget, hasBudget}, {engage, hasEngage}} {
		if picked.named && picked.person.failed {
			return startingOwners{}, picked.person.problem, false
		}
	}
	return startingOwners{budget: budget.value, engage: engage.value}, safetext.SafeText{}, true
}

// startedOwners is who was put on a step as the event was made, and so is to be told in
// its post once it has one.
type startedOwners []startedOwner

type startedOwner struct {
	kind   bot.DiscordBotEventStepKind
	userID string
}

// assignStartingOwners puts the people picked on /event create on their steps, before the
// post is drawn. It returns the lines to add to the officer's reply, and who is newly on a
// step.
func assignStartingOwners(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, owners startingOwners) (notes []safetext.SafeText, started startedOwners) {
	for _, pick := range []startedOwner{
		{bot.DiscordBotEventStepKindBudgetSheet, owners.budget},
		{bot.DiscordBotEventStepKindEngagePost, owners.engage},
	} {
		if pick.userID == "" {
			continue
		}
		var r renderer
		person := r.userMention(pick.userID)
		if r.err != nil {
			// Not reachable: the person was read from the payload as a Discord ID.
			logWorkflow(fc, "starting owner", r.err)
			continue
		}
		ref := bot.StepRef{GuildID: event.GuildID, EventID: event.ID, Kind: pick.kind}
		result, err := fc.DB.AssignEventStep(ctx, ref, pick.userID, fc.Actor.UserID)
		if err != nil {
			logWorkflow(fc, "starting owner", err)
			notes = append(notes, join(lit("I couldn't put "), person, lit(" on "), events.StepName(pick.kind), lit(". Use /event assign to try again.")))
			continue
		}
		notes = append(notes, join(events.StepName(pick.kind), lit(": "), person, lit(".")))
		// With no post yet, someone put on by an earlier try has not been told.
		if result != bot.AlreadyOn || event.ThreadStatus == bot.DiscordBotThreadStatusPending {
			started = append(started, pick)
		}
	}
	return notes, started
}

// tellStartingOwners pings those put on a step, in the event's post once it has one, and
// returns lines for the officer's reply for any it could not reach. The event is read
// again for its post.
func tellStartingOwners(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, started startedOwners) []safetext.SafeText {
	if len(started) == 0 {
		return nil
	}
	current := event
	if read, err := fc.DB.GetEvent(ctx, event.GuildID, event.ID); err == nil && read != nil {
		current = *read
	}
	var notes []safetext.SafeText
	for _, owner := range started {
		note, err := tellAssignee(ctx, fc, current, owner.kind, owner.userID)
		if err != nil {
			logWorkflow(fc, "starting owner", err)
			continue
		}
		if note.ok {
			notes = append(notes, note.text)
		}
	}
	return notes
}
