package handlers

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /event link: makes the post the officer is in the home of an event. It matches on the
// post's title and the date, or takes the event it is told to, whatever the title.
//
// ports: sites/discord-bot/src/handlers/event.ts, the link half.

var (
	notAPost         = lit("Run this inside a post in a forum this bot manages. Nothing was changed.")
	notConfirmed     = lit("Discord could not confirm what this channel is, so nothing was changed. Please try again in a moment.")
	alreadyLinked    = lit("This post already belongs to an event, so nothing was changed.")
	badPostName      = lit("This post's title has no letters or numbers to name an event with. Rename the post, then try again.")
	linkInPostName   = lit("This post's title holds a server invite or a masked link, so it can't name an event. Rename the post, then try again. Nothing was changed.")
	noDate           = lit("Give the date for a new event, or choose an existing event in the event option. Nothing was changed.")
	changedMeanwhile = lit("That event changed just now, so nothing more was done. Check it with /event status, then try again if you still need to.")
)

// channelRead is what Discord says a channel is, or why that could not be learned.
type channelRead struct {
	summary     client.ChannelSummary
	unavailable bool
	unknown     bool
}

// readChannel is what Discord says the channel is. A failure that is Discord's is one of
// two answers, and any other failure is the bot's own.
func readChannel(ctx context.Context, fc *FinishContext, channelID string) (channelRead, error) {
	summary, err := fc.Discord.DescribeChannel(ctx, channelID)
	if err == nil {
		return channelRead{summary: summary}, nil
	}
	failure, isDiscord := discordFailureOf(err)
	if !isDiscord {
		return channelRead{}, err
	}
	logEvent(fc, "link", string(failure.Kind))
	if failure.Kind == client.FailureChannelUnavailable || failure.Kind == client.FailureInvalidTarget {
		return channelRead{unavailable: true}, nil
	}
	return channelRead{unknown: true}, nil
}

// linkable is the post the command runs in and its forum, or why it can't be linked.
type linkable struct {
	thread   client.ChannelSummary
	parentID string
	problem  safetext.SafeText
	failed   bool
}

func problemOf(text safetext.SafeText) linkable { return linkable{failed: true, problem: text} }

func linkableThread(ctx context.Context, fc *FinishContext) (linkable, error) {
	thread, err := readChannel(ctx, fc, fc.Verified.ChannelID())
	if err != nil {
		return linkable{}, err
	}
	switch {
	case thread.unavailable:
		return problemOf(notAPost), nil
	case thread.unknown:
		return problemOf(notConfirmed), nil
	}
	parentID := thread.summary.ParentID
	if thread.summary.GuildID != fc.Actor.GuildID || !discord.IsThreadChannelType(thread.summary.Type) || parentID == "" {
		return problemOf(notAPost), nil
	}
	managed, err := fc.DB.GetManagedChannel(ctx, fc.Actor.GuildID, parentID)
	if err != nil {
		return linkable{}, err
	}
	if managed == nil || managed.Status != bot.DiscordBotManagedChannelStatusActive {
		return problemOf(notAPost), nil
	}
	parent, err := readChannel(ctx, fc, parentID)
	if err != nil {
		return linkable{}, err
	}
	if parent.unknown {
		return problemOf(notConfirmed), nil
	}
	if parent.unavailable || parent.summary.GuildID != fc.Actor.GuildID || !discord.IsForumChannelType(parent.summary.Type) {
		return problemOf(notAPost), nil
	}
	return linkable{thread: thread.summary, parentID: parentID}, nil
}

// linkedRow is what linkRow did, or why it did not.
type linkedRow struct {
	row         bot.DiscordBotEvent
	rowErr      error
	adopted     bool
	recovered   bool
	duplicateOf string
	problem     safetext.SafeText
	refused     bool
}

// linkRow attaches the post to a row left pending for this name, or to one whose post was
// deleted, so its tasks come along. Only if there is neither does it make a new row.
func linkRow(ctx context.Context, fc *FinishContext, threadID, parentID, name string, date string) (linkedRow, error) {
	identity := bot.NewEvent{GuildID: fc.Actor.GuildID, ChannelID: parentID, Name: name, EventDate: date}
	named, err := fc.DB.ListEventsNamed(ctx, identity)
	if err != nil {
		return linkedRow{}, err
	}
	pendingAt := slices.IndexFunc(named, func(e bot.DiscordBotEvent) bool { return e.ThreadStatus == bot.DiscordBotThreadStatusPending })
	liveAt := slices.IndexFunc(named, func(e bot.DiscordBotEvent) bool { return e.ThreadStatus == bot.DiscordBotThreadStatusActive })
	if pendingAt < 0 && liveAt >= 0 && named[liveAt].ThreadID != nil {
		return linkedRow{duplicateOf: *named[liveAt].ThreadID}, nil
	}
	var lost, reusable []bot.DiscordBotEvent
	for _, row := range named {
		if row.ThreadStatus == bot.DiscordBotThreadStatusMissing {
			lost = append(lost, row)
			if row.Status == bot.DiscordBotEventStatusActive {
				reusable = append(reusable, row)
			}
		}
	}
	if pendingAt < 0 && len(reusable) > 1 {
		return linkedRow{refused: true, problem: manyLost}, nil
	}
	var adoptable *bot.DiscordBotEvent
	switch {
	case pendingAt >= 0:
		adoptable = &named[pendingAt]
	case len(reusable) > 0:
		adoptable = &reusable[0]
	}
	if adoptable == nil && len(lost) > 0 {
		return linkedRow{refused: true, problem: lostAndClosed}, nil
	}
	if adoptable == nil {
		identity.ActorID = fc.Actor.UserID
		row, rowErr := fc.DB.CreateLinkedEvent(ctx, bot.NewLinkedEvent{NewEvent: identity, ThreadID: threadID})
		return linkedRow{row: row, rowErr: rowErr}, nil
	}
	row, rowErr := fc.DB.SetEventThread(ctx, fc.Actor.GuildID, adoptable.ID, threadID)
	return linkedRow{row: row, rowErr: rowErr, adopted: true, recovered: adoptable.ThreadStatus == bot.DiscordBotThreadStatusMissing}, nil
}

func linkedText(r *renderer, event bot.DiscordBotEvent, recovered bool) safetext.SafeText {
	linked := join(lit("Linked this post to **"), eventTitleOf(event.Name), lit("** for "), r.escape(eventDay(event)), lit("."))
	if recovered {
		return join(linked, lit(" "), tasksKept)
	}
	return linked
}

// postOverview is a new overview for a post that has none of the bot's. An adopted event
// may already have tasks, so once the overview's ID is saved it is redrawn with them.
func postOverview(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, threadID string, adopted, recovered bool) (discord.MessageInput, error) {
	var r renderer
	linked := linkedText(&r, event, recovered)
	overview, err := events.RenderOverview(event, events.OverviewTasks{}, nil, overviewWorkflow(ctx, fc, event))
	if err != nil {
		return discord.MessageInput{}, err
	}
	body, err := discord.NewChannelMessage(overview)
	if err != nil {
		return discord.MessageInput{}, err
	}
	sent, err := fc.Discord.SendMessage(ctx, client.ThreadTarget{GuildID: event.GuildID, ThreadID: threadID}, body)
	if err != nil {
		failure, isDiscord := discordFailureOf(err)
		if !isDiscord {
			return discord.MessageInput{}, err
		}
		logEvent(fc, "overview", string(failure.Kind))
		return withRendered(&r, reply(join(linked, lit(" I couldn't post its overview just now, so it will appear with the next change to this event."))))
	}
	saved, err := saveOverviewID(ctx, fc, event, sent.ID)
	if err != nil {
		return withRendered(&r, reply(join(linked, lit(" "), overviewUnsaved)))
	}
	if adopted && !fc.Posts.RefreshOverview(ctx, fc, saved) {
		return withRendered(&r, reply(join(linked, lit(" "), overviewBehindText)))
	}
	return withRendered(&r, reply(linked))
}

// relinkOwnPost is for when the row's own post turned out to exist after all, since the
// command ran inside it. Its overview is still there, so it is only redrawn, and a second
// one is never posted.
func relinkOwnPost(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, threadID string) (discord.MessageInput, error) {
	var r renderer
	row, err := fc.DB.SetEventThread(ctx, event.GuildID, event.ID, threadID)
	if category, ok := categoryOf(err); ok && category == bot.NotFound {
		return reply(changedMeanwhile), nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	linked := linkedText(&r, row, true)
	current := fc.Posts.RefreshOverview(ctx, fc, row)
	fc.Posts.RetryHandoffs(ctx, fc, row)
	if current {
		return withRendered(&r, reply(linked))
	}
	return withRendered(&r, reply(join(linked, lit(" "), overviewBehindText)))
}

// linkChosen is /event link with the event named, for a replacement post with another
// title. The value is only a row reference, and nothing about the row comes from the post.
func linkChosen(ctx context.Context, fc *FinishContext, eventID string) (discord.MessageInput, error) {
	var r renderer
	event, err := fc.DB.GetEvent(ctx, fc.Actor.GuildID, eventID)
	if isInvalid(err) || err == nil && event == nil {
		return reply(refusedText), nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	title := eventTitleOf(event.Name)
	if event.Status == bot.DiscordBotEventStatusClosed {
		return reply(join(lit("**"), title, lit("** is closed, so it can't take a new post. Nothing was changed."))), nil
	}
	if event.ThreadStatus == bot.DiscordBotThreadStatusActive && event.ThreadID != nil {
		return withRendered(&r, reply(join(lit("**"), title, lit("** already has its post in "), r.channelMention(*event.ThreadID), lit(", so nothing was changed."))))
	}
	target, err := linkableThread(ctx, fc)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if target.failed {
		return reply(target.problem), nil
	}
	// Reminders and the forum checks go by the event's forum, which a link never changes.
	if target.parentID != event.ChannelID {
		return withRendered(&r, reply(join(lit("**"), title, lit("** belongs to "), r.channelMention(event.ChannelID), lit(", so its post has to be there. Nothing was changed."))))
	}
	held, err := fc.DB.FindEventByThread(ctx, fc.Actor.GuildID, target.thread.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if held != nil && held.ID == event.ID {
		return relinkOwnPost(ctx, fc, *event, target.thread.ID)
	}
	if held != nil {
		return reply(alreadyLinked), nil
	}
	row, err := fc.DB.SetEventThread(ctx, fc.Actor.GuildID, event.ID, target.thread.ID)
	if category, ok := categoryOf(err); ok {
		switch category {
		case bot.Conflict:
			return reply(alreadyLinked), nil
		case bot.NotFound:
			return reply(changedMeanwhile), nil
		}
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	return settleOverview(ctx, fc, row, target.thread, event.ThreadStatus == bot.DiscordBotThreadStatusMissing, true)
}

// settleOverview: the post is now the event's. What is left is an overview for it, and any
// hand-off a done step is still owed because it had no post to go to.
func settleOverview(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, thread client.ChannelSummary, recovered, adopted bool) (discord.MessageInput, error) {
	input, err := settleOverviewOnly(ctx, fc, event, thread, recovered, adopted)
	if err != nil {
		return discord.MessageInput{}, err
	}
	fc.Posts.RetryHandoffs(ctx, fc, event)
	return input, nil
}

func settleOverviewOnly(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, thread client.ChannelSummary, recovered, adopted bool) (discord.MessageInput, error) {
	var r renderer
	appID, _ := fc.Payload.Raw()["application_id"].(string)
	// A post of the bot's own already opens with this event's overview.
	if adopted && thread.OwnerID == appID && appID != "" {
		linked := linkedText(&r, event, recovered)
		saved, err := saveOverviewID(ctx, fc, event, thread.ID)
		if err != nil {
			return withRendered(&r, reply(join(linked, lit(" "), overviewUnsaved)))
		}
		if fc.Posts.RefreshOverview(ctx, fc, saved) {
			return withRendered(&r, reply(linked))
		}
		return withRendered(&r, reply(join(linked, lit(" "), overviewBehindText)))
	}
	return postOverview(ctx, fc, event, thread.ID, adopted, recovered)
}

func finishLink(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
	if fc.Config == nil {
		return reply(notReadyText), nil
	}
	if chosen, named := stringOption(fc.Payload, "event"); named {
		eventID, err := chosenEventID(ctx, fc, chosen, true)
		if err != nil {
			return discord.MessageInput{}, err
		}
		if eventID == "" {
			return reply(refusedText), nil
		}
		return linkChosen(ctx, fc, eventID)
	}
	rawDate, named := stringOption(fc.Payload, "date")
	if !named {
		return reply(noDate), nil
	}
	date, err := events.ParseEventDate(rawDate, fc.Config.Timezone, fc.Now())
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !date.OK {
		return reply(date.Problem), nil
	}
	target, err := linkableThread(ctx, fc)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if target.failed {
		return reply(target.problem), nil
	}
	held, err := fc.DB.FindEventByThread(ctx, fc.Actor.GuildID, target.thread.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if held != nil && held.ThreadStatus == bot.DiscordBotThreadStatusMissing && held.Status == bot.DiscordBotEventStatusActive {
		return relinkOwnPost(ctx, fc, *held, target.thread.ID)
	}
	if held != nil {
		return reply(alreadyLinked), nil
	}
	if events.HasInviteOrMaskedLink(target.thread.Name) {
		return reply(linkInPostName), nil
	}
	name, ok := events.NormaliseEventName(target.thread.Name)
	if !ok {
		return reply(badPostName), nil
	}
	linked, err := linkRow(ctx, fc, target.thread.ID, target.parentID, name.Name, string(date.Date))
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	switch {
	case linked.duplicateOf != "":
		return withRendered(&r, reply(join(lit("An event with this post's title and that date already exists in "), r.channelMention(linked.duplicateOf),
			lit(", so nothing was changed."))))
	case linked.refused:
		return reply(linked.problem), nil
	}
	if category, isCategory := categoryOf(linked.rowErr); isCategory {
		switch {
		case category == bot.Conflict:
			return reply(alreadyLinked), nil
		case category == bot.ParentUnavailable:
			return reply(notAPost), nil
		case linked.adopted && category == bot.NotFound:
			return reply(changedMeanwhile), nil
		}
	}
	if linked.rowErr != nil {
		return discord.MessageInput{}, linked.rowErr
	}
	return settleOverview(ctx, fc, linked.row, target.thread, linked.recovered, linked.adopted)
}

func linkSubcommand() CommandOption {
	return subcommand("link", "Make the post you are in the home of an event",
		dateOption("A new event's date. Leave empty if you choose one", false),
		eventOption("An event that lost its post, if any"),
	)
}
