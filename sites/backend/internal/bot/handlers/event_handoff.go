package handlers

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The message that follows Budget Sheet, Engage post and Budget approved, once, in the
// event's post. A role pinged here comes only from the signed guild's config row, and an
// unset one is named instead. Budget approved is only a note, and pings nobody.
//
// The database hands out the right to send it to one caller ever (ClaimStepHandoff), so a
// failed send is not tried again and nobody is pinged twice. A claim is only made when the
// post can be reached, so a hand-off that could not be sent stays unclaimed for a later
// click, /event link, or /config adding the forum back.
//
// ports: sites/discord-bot/src/events/workflow.ts handoffMessage, toldText, handOff and
// retryHandoffs.

var (
	handoffForumWaits = lit("This event's forum is not one I manage right now, so nobody was told yet. Once it is added back with /config, they are told in the event's post.")
	handoffPostWaits  = lit("This event has no post I can use right now, so nobody was told yet. Once it has one again through /event link, they are told there.")
	handoffNotClaimed = lit("I couldn't tell anyone in the event's post.")
	handoffNotSent    = lit("I couldn't post in the event's post, so nobody was told. Let them know yourself.")
)

// chooseRoleToPingText is said in a message in place of pinging a role that has not been
// chosen.
func chooseRoleToPingText(role *ClubRole) safetext.SafeText {
	return join(lit("Run /setup to choose the "), role.Label, lit(" role, so the next one pings it."))
}

// handoffClubRole is the committee a finished step's hand-off pings, for the two steps
// that ping one.
func handoffClubRole(kind bot.DiscordBotEventStepKind) *ClubRole {
	if kind == bot.DiscordBotEventStepKindBudgetSheet {
		return treasuryRole
	}
	return marketingRole
}

// handoffRole is the role a finished step's hand-off pings, and false when none may be
// pinged.
func handoffRole(config *bot.GuildConfig, kind bot.DiscordBotEventStepKind) (string, bool) {
	return lib.UsableRoleID(config.GuildID, handoffClubRole(kind).bound(config))
}

// handoffMessage is the message that follows a finished step, for the event's post.
func handoffMessage(config *bot.GuildConfig, event bot.DiscordBotEvent, kind bot.DiscordBotEventStepKind) (discord.MessageInput, error) {
	title := events.EventTitle(event)
	if kind == bot.DiscordBotEventStepKindBudgetApproved {
		return reply(join(lit("The budget for **"), title, lit("** is approved."))), nil
	}
	done := join(lit("Engage post for **"), title, lit("** is up."))
	if kind == bot.DiscordBotEventStepKindBudgetSheet {
		done = join(lit("Budget Sheet for **"), title, lit("** is done."))
	}
	roleID, ok := handoffRole(config, kind)
	if !ok {
		return reply(join(done, lit(" "), chooseRoleToPingText(handoffClubRole(kind)))), nil
	}
	var r renderer
	return discord.MessageInput{
		Content:        join(r.roleMention(roleID), lit(" "), done),
		MentionRoleIDs: []string{roleID},
		RoleGuildID:    config.GuildID,
	}, r.err
}

// toldText is who was told, for the clicker's reply. It agrees with handoffMessage about
// whether a role was pinged.
func toldText(kind bot.DiscordBotEventStepKind, config *bot.GuildConfig) safetext.SafeText {
	_, pinged := handoffRole(config, kind)
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet:
		if !pinged {
			return lit("I said so in the event's post. No usable Treasury Committee role is set, so nobody was pinged.")
		}
		return lit("I let the Treasury Committee know in the event's post.")
	case bot.DiscordBotEventStepKindEngagePost:
		if !pinged {
			return lit("I said so in the event's post. No usable Marketing Committee role is set, so nobody was pinged.")
		}
		return lit("I let the Marketing Committee know in the event's post.")
	}
	return lit("I said so in the event's post.")
}

// postWait is what a hand-off that cannot be sent yet waits for.
type postWait int

const (
	waitNothing postWait = iota
	waitForPost
	waitForForum
)

// reachablePost is the event as it is now and its post, if the event is active, its post
// is active and its forum is still managed, read now rather than taken from the row a
// caller holds. Otherwise it says which of the post and the forum the hand-off waits for.
func reachablePost(ctx context.Context, fc *FinishContext, given bot.DiscordBotEvent) (event bot.DiscordBotEvent, threadID string, waits postWait) {
	current, err := fc.DB.GetEvent(ctx, given.GuildID, given.ID)
	if err != nil || current == nil || current.Status != bot.DiscordBotEventStatusActive ||
		current.ThreadStatus != bot.DiscordBotThreadStatusActive || current.ThreadID == nil {
		return bot.DiscordBotEvent{}, "", waitForPost
	}
	forum, err := fc.DB.GetManagedChannel(ctx, current.GuildID, current.ChannelID)
	if err != nil {
		return bot.DiscordBotEvent{}, "", waitForPost
	}
	if forum == nil || forum.Status != bot.DiscordBotManagedChannelStatusActive {
		return bot.DiscordBotEvent{}, "", waitForForum
	}
	return *current, *current.ThreadID, waitNothing
}

// budgetApproved is whether Budget approved is done, read now. A Budget Sheet hand-off
// sent late, after the budget was approved, would ask Treasury to look at a sheet already
// dealt with, so it is not sent. It stays unclaimed, and nothing is lost: Treasury has no
// more to do.
func budgetApproved(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) bool {
	workflow, err := fc.DB.GetEventWorkflow(ctx, event.GuildID, event.ID)
	if err != nil || workflow == nil {
		return false
	}
	for _, step := range workflow.Steps {
		if step.Kind == bot.DiscordBotEventStepKindBudgetApproved && step.Status == bot.DiscordBotTaskStatusDone {
			return true
		}
	}
	return false
}

// handOff sends the one message that follows a done step, if nobody has yet, and says
// what to tell the clicker. It is tried on every click of a done step, so a crash before
// the claim is made good later. Nothing to say is the zero optionalText. fresh is for the
// call that finished the step, which alone says when there is no post to tell. The error
// is for a message that cannot be built, which is found before the claim is made.
func handOff(ctx context.Context, fc *FinishContext, given bot.DiscordBotEvent, kind bot.DiscordBotEventStepKind, fresh bool) (optionalText, error) {
	config := fc.Config
	if config == nil {
		return optionalText{}, nil
	}
	event, threadID, waits := reachablePost(ctx, fc, given)
	if waits != waitNothing {
		switch {
		case !fresh:
			return optionalText{}, nil
		case waits == waitForForum:
			return some(handoffForumWaits), nil
		}
		return some(handoffPostWaits), nil
	}
	if !fresh && kind == bot.DiscordBotEventStepKindBudgetSheet && budgetApproved(ctx, fc, event) {
		return optionalText{}, nil
	}
	input, err := handoffMessage(config, event, kind)
	if err != nil {
		return optionalText{}, err
	}
	body, err := discord.NewChannelMessage(input)
	if err != nil {
		return optionalText{}, err
	}
	ref := bot.StepRef{GuildID: event.GuildID, EventID: event.ID, Kind: kind}
	claimed, err := fc.DB.ClaimStepHandoff(ctx, ref)
	if err != nil {
		logWorkflow(fc, "hand-off claim", err)
		return some(handoffNotClaimed), nil
	}
	if !claimed {
		return optionalText{}, nil
	}
	if _, err := fc.Discord.SendMessage(ctx, client.ThreadTarget{GuildID: event.GuildID, ThreadID: threadID}, body); err != nil {
		logWorkflow(fc, "hand-off", err)
		return some(handoffNotSent), nil
	}
	if _, err := fc.DB.MarkStepHandoffSent(ctx, ref); err != nil {
		logWorkflow(fc, "hand-off record", err)
	}
	return some(toldText(kind, config)), nil
}

// retryHandoffs sends the hand-offs an active event is owed: a done step's message that
// had no post to go to, or that failed. Each is claimed once, so this never pings twice.
func retryHandoffs(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) {
	workflow, err := fc.DB.GetEventWorkflow(ctx, event.GuildID, event.ID)
	if err != nil || workflow == nil {
		return
	}
	for _, step := range workflow.Steps {
		if !slices.Contains(handoffSteps, step.Kind) || step.Status != bot.DiscordBotTaskStatusDone || step.HandoffClaimedAt != nil {
			continue
		}
		if _, err := handOff(ctx, fc, event, step.Kind, false); err != nil {
			logWorkflow(fc, "hand-off", err)
		}
	}
}
