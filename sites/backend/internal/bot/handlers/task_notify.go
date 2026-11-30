package handlers

import (
	"context"
	"errors"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// Messages in the event's post, such as telling an assignee about a task. The send
// goes through the client's checked path, and only the users a message names can be
// pinged, whatever the text says.
//
// The task is saved before this runs, so a failed send loses nothing. It only changes
// what the officer is told, because the assignee has not heard and someone must tell
// them.
//
// ports: sites/discord-bot/src/tasks/notify.ts.

// noticeOutcome is what became of a message in an event's post.
type noticeOutcome int

const (
	noticePosted noticeOutcome = iota
	noticeNoPost
	noticeFailed
	// noticeUnknown: Discord gave no clear answer, so the message may have landed.
	noticeUnknown
)

// postInEvent posts a message in the event's post, pinging only whom it names.
func postInEvent(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, input discord.MessageInput) noticeOutcome {
	if event.ThreadID == nil || event.ThreadStatus != bot.DiscordBotThreadStatusActive {
		return noticeNoPost
	}
	body, err := discord.NewChannelMessage(input)
	if err == nil {
		_, err = fc.Discord.SendMessage(ctx, client.ThreadTarget{GuildID: event.GuildID, ThreadID: *event.ThreadID}, body)
	}
	if err == nil {
		return noticePosted
	}
	fc.Log.Error("event post message failed", "detail", failureDetail(err))
	var failure *client.Error
	if errors.As(err, &failure) && client.MayHaveLanded(failure.Failure) {
		return noticeUnknown
	}
	return noticeFailed
}

// postNotice tells an assignee about a task, with the button that marks it done.
func postNotice(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, task bot.Task, opening safetext.SafeText) (noticeOutcome, error) {
	var r renderer
	content := join(opening, lit("\n"), taskText(task.Description), lit("\nDue "), shownDate(task.DueDate),
		lit(". Task "), shownTaskID(task.ID), lit(", given by "), r.userMention(fc.Actor.UserID), lit("."))
	if r.err != nil {
		return noticeFailed, r.err
	}
	row, err := markDoneRow(task.ID, "")
	if err != nil {
		return noticeFailed, err
	}
	return postInEvent(ctx, fc, event, discord.MessageInput{
		Content: content, MentionUserIDs: []string{task.AssigneeID}, Components: []discord.Row{row},
	}), nil
}

// noticeSummary is what the officer is told, naming the person without pinging them.
// It says mentioned, because the bot only knows that the post went out, not that anyone
// was notified.
func noticeSummary(outcome noticeOutcome, assigneeID string) (safetext.SafeText, error) {
	var r renderer
	person := r.userMention(assigneeID)
	var text safetext.SafeText
	switch outcome {
	case noticePosted:
		text = join(person, lit(" was mentioned in the event's post."))
	case noticeNoPost:
		text = join(lit("This event has no post right now, so "), person, lit(" was not mentioned. Please tell them yourself."))
	case noticeUnknown:
		text = join(lit("The task is saved, but Discord gave no clear answer, so "), person, lit(" may not have been mentioned. Please check the event's post."))
	default:
		text = join(lit("The task is saved, but posting in the event's post failed, so "), person, lit(" was not mentioned. Please tell them yourself."))
	}
	return text, r.err
}

// canViewForum is whether the person can view the event's forum, from its roles and
// overwrites. The second answer is false when Discord's data does not settle it. The
// server owner passes every check in Discord and that is not visible here, so an owner
// shut out on paper gets a needless warning.
func canViewForum(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, assigneeID string) (viewable, known bool, err error) {
	guildID := event.GuildID
	roles, err := fc.Discord.GetGuildRoles(ctx, guildID)
	if err != nil {
		return false, false, err
	}
	channel, err := fc.Discord.GetGuildChannel(ctx, guildID, event.ChannelID)
	if err != nil {
		return false, false, err
	}
	memberRoleIDs, err := fc.Discord.GetGuildMemberRoleIDs(ctx, guildID, assigneeID)
	if err != nil {
		return false, false, err
	}
	permissions := discord.ChannelPermissions(discord.ChannelAccessInput{
		GuildID: guildID, Roles: roles, Channel: channel, MemberRoleIDs: memberRoleIDs, MemberID: assigneeID,
	})
	if permissions == nil {
		return false, false, nil
	}
	return lib.HasPermission(permissions, lib.Perm(discord.BitViewChannel)), true, nil
}

// reachWarning is a warning for the officer when the reminders for this task won't
// reach the person. The assignment stays either way, and a check that can't finish stays
// silent: it is advice, and must not turn a saved change into a failed reply.
func reachWarning(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, assigneeID string) optionalText {
	var r renderer
	person := r.userMention(assigneeID)
	if r.err != nil {
		return optionalText{}
	}
	forum, err := fc.DB.GetManagedChannel(ctx, event.GuildID, event.ChannelID)
	if err == nil && (forum == nil || forum.Status != bot.DiscordBotManagedChannelStatusActive) {
		return some(lit("This event's forum is no longer managed, so reminders for this task are off until an admin adds the forum back with /config."))
	}
	viewable, known, err := canViewForum(ctx, fc, event, assigneeID)
	if err != nil {
		fc.Log.Error("assignee access check failed", "detail", failureDetail(err))
		return optionalText{}
	}
	if known && !viewable {
		return some(join(person, lit(" can't view this event's forum, going by its permissions, so they can't open the post, its reminders or its Mark done button. They can still see the task in /mytasks. Give them access, or assign someone who has it.")))
	}
	return optionalText{}
}
