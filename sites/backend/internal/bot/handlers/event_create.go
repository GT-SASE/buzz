package handlers

import (
	"context"
	"errors"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /event create: a row, then a post, then a write joining them, and Discord or the
// database can fail between any two.
//
//   - No post was made: the row stays pending. The same /event create tries again.
//   - Discord did not confirm the post: the post may exist. The row keeps its post attempt,
//     so /event create never posts for it again, and the reply says to run /event link
//     inside the post, or to make the post by hand and link that.
//   - Two runs at once: each takes the row's post attempt first, and the other is told the
//     post may already exist. A clear refusal gives the attempt back.
//   - The post exists but could not be saved: the reply names the post, the log holds both
//     IDs, and /event link inside it attaches it.
//
// A post can also be deleted after all this, which marks the row missing and stops its
// reminders. The tasks are on that row and cannot be moved, so nothing here makes a second
// event beside it: /event link in a replacement post, or the same /event create, gives the
// row a post again and its tasks and reminders carry on.
//
// ports: sites/discord-bot/src/handlers/event.ts, the create half.

var (
	badEventName       = lit("That name can't be used. Give it some letters or numbers, up to 100 characters.")
	noForums           = lit("No forums are managed yet. An admin can add one with /config.")
	pickForum          = lit("More than one forum is managed, so choose one with the forum option.")
	notManaged         = lit("That forum isn't managed by this bot, so nothing was created.")
	pendingHelp        = lit("The event is saved without a post. Run the same /event create again to try once more, or /event delete to drop it.")
	rewordHelp         = lit("The event is saved without a post. Use /event delete to drop it, then create it again under different wording.")
	linkInName         = lit("An event's name can't hold a server invite or a masked link, because the bot shows it in pings and reminders. Choose a name without one. Nothing was created.")
	manyLost           = lit("More than one event with this name and date has lost its post, so nothing was changed. Run /event link inside a replacement post and choose one in the event option.")
	lostAndClosed      = lit("An event with this name and date exists, but it is closed and its post has gone, so nothing was changed.")
	tasksKept          = lit("Its tasks are kept and its reminders start again.")
	overviewUnsaved    = lit("I couldn't record its overview, so the next change to this event may post a second one. A moderator can remove the older one.")
	overviewBehindText = lit("I couldn't bring its overview up to date just now, so it will catch up with the next change to this event.")
)

// Discord's codes for refusing a post, beyond those the client itself has to tell apart.
const (
	noUsableTags  = 40066
	tooManyPosts  = 160006
	titleBlocked  = 200001
	linkBlocked   = 240000
	forumPostName = "post"
)

// postTarget is what a message about a post says of the event.
type postTarget struct{ name, channelID string }

func targetOf(event bot.DiscordBotEvent) postTarget {
	return postTarget{name: event.Name, channelID: event.ChannelID}
}

func logEvent(fc *FinishContext, what, detail string) {
	fc.Log.Error("event "+what+" failed", "detail", detail)
}

// eventTitleOf is an event's name for a reply, escaped.
func eventTitleOf(name string) safetext.SafeText { return escapedName(name, 200) }

func inProgress(r *renderer, target postTarget) safetext.SafeText {
	return join(lit("A post for **"), eventTitleOf(target.name), lit("** may already exist in "), r.channelMention(target.channelID),
		lit(". Run /event link inside it and choose this event. If there is none, make the post yourself and run /event link there."))
}

// unconfirmedHelp is what to do when Discord may have made the post without saying so.
func unconfirmedHelp(r *renderer, target postTarget) safetext.SafeText {
	forum := r.channelMention(target.channelID)
	return join(lit("If **"), eventTitleOf(target.name), lit("** is in "), forum, lit(", run /event link inside it and choose this event. If it isn't, make the post yourself in "),
		forum, lit(" and run /event link inside it."))
}

// forumChoice is the forum a create goes to, or why there is none.
type forumChoice struct {
	id      string
	problem safetext.SafeText
	failed  bool
}

func chooseForum(ctx context.Context, fc *FinishContext) (forumChoice, error) {
	managed, err := fc.DB.ListManagedChannels(ctx, fc.Actor.GuildID)
	if err != nil {
		return forumChoice{}, err
	}
	var active []bot.ManagedChannel
	for _, row := range managed.Rows {
		if row.Status == bot.DiscordBotManagedChannelStatusActive {
			active = append(active, row)
		}
	}
	if requested, ok := discord.CommandOptionValue(fc.Payload.Raw(), "forum", discord.OptionChannel).(string); ok {
		for _, row := range active {
			if row.ChannelID == requested {
				return forumChoice{id: row.ChannelID}, nil
			}
		}
		return forumChoice{failed: true, problem: notManaged}, nil
	}
	switch len(active) {
	case 0:
		return forumChoice{failed: true, problem: noForums}, nil
	case 1:
		return forumChoice{id: active[0].ChannelID}, nil
	}
	return forumChoice{failed: true, problem: pickForum}, nil
}

// wordingBlocked is whether Discord blames the words, so running the same command again
// would fail the same way.
func wordingBlocked(f client.Failure) bool {
	return f.Kind == client.FailureAPI && f.HasCode &&
		(f.Code == client.CodeAutoModBlocked || f.Code == titleBlocked || f.Code == linkBlocked)
}

func postProblem(f client.Failure) safetext.SafeText {
	switch f.Kind {
	case client.FailureUnmanagedTarget:
		return lit("That forum is no longer managed, so nothing was posted.")
	case client.FailureNotForum:
		return lit("That channel isn't a forum, so nothing was posted.")
	case client.FailureChannelUnavailable:
		if f.HasCode && f.Code == client.CodeMissingPermissions {
			return lit("I'm not allowed to post in that forum. Check that I can send messages there.")
		}
		return lit("I can't see that forum. Check that it still exists and that I can view it.")
	case client.FailureRateLimited:
		return lit("Discord is limiting how fast I can post.")
	case client.FailureAPI:
		switch {
		case f.HasCode && f.Code == client.CodeForumTagRequired:
			return lit("That forum requires a tag on every post, and I can't choose one. Turn the requirement off, or make the post yourself and run /event link inside it.")
		case f.HasCode && f.Code == noUsableTags:
			return lit("That forum requires a tag on every post, and only moderators can set its tags. Turn the requirement off, or make the post yourself and run /event link inside it.")
		case f.HasCode && f.Code == tooManyPosts:
			return lit("This server has reached Discord's limit on active posts, so an old one has to be archived first.")
		case wordingBlocked(f):
			return lit("This server's AutoMod blocked the post, so try different wording.")
		}
		return lit("Discord refused to create the post.")
	}
	return lit("Discord couldn't create the post just now.")
}

// discordFailureOf is the Discord failure inside err, if it is one. Anything else is a
// fault of the bot's own, which the router shows as a failure.
func discordFailureOf(err error) (client.Failure, bool) {
	var failure *client.Error
	if errors.As(err, &failure) {
		return failure.Failure, true
	}
	return client.Failure{}, false
}

// saveOverviewID records which message is the overview, or logs what is needed to find
// it. The bot can't search a post for its own overview, since reading history is not
// among its permissions.
func saveOverviewID(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, messageID string) (bot.DiscordBotEvent, error) {
	saved, err := fc.DB.SetEventOverviewMessage(ctx, event.GuildID, event.ID, messageID)
	if err != nil {
		logEvent(fc, "overview save", "event "+event.ID+", message "+messageID+": "+failureDetail(err))
	}
	return saved, err
}

func createdReply(r *renderer, event bot.DiscordBotEvent, threadID string, cleaned bool) discord.MessageInput {
	note := lit("")
	if cleaned {
		note = lit(" Its name was tidied to fit a post title.")
	}
	return reply(join(lit("Created **"), eventTitleOf(event.Name), lit("** for "), r.escape(eventDay(event)), lit(" in "), r.channelMention(threadID), lit("."), note))
}

// unsavedPost says a post was made but not saved, and keeps its ID in the log in case the
// reply is lost.
func unsavedPost(fc *FinishContext, r *renderer, event bot.DiscordBotEvent, threadID string, err error) discord.MessageInput {
	logEvent(fc, "post save", "event "+event.ID+", post "+threadID+": "+failureDetail(err))
	return reply(join(r.channelMention(threadID), lit(" was posted, but it could not be saved to the event. Run /event link "), r.escape(eventDay(event)),
		lit(" inside that post to attach it.")))
}

// attachPost joins a post that exists to its event, or says plainly that it could not.
func attachPost(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, threadID, messageID string, cleaned bool) (discord.MessageInput, error) {
	var r renderer
	saved, err := fc.DB.AttachEventPost(ctx, event.GuildID, event.ID, threadID, messageID)
	if category, ok := categoryOf(err); ok && category == bot.NotFound {
		// Another run may have attached this same post first, which is success.
		current, readErr := fc.DB.GetEvent(ctx, event.GuildID, event.ID)
		if readErr == nil && current != nil && current.ThreadID != nil && *current.ThreadID == threadID {
			return withRendered(&r, createdReply(&r, *current, threadID, cleaned))
		}
	}
	if err != nil {
		return withRendered(&r, unsavedPost(fc, &r, event, threadID, err))
	}
	return withRendered(&r, createdReply(&r, saved, threadID, cleaned))
}

// withRendered is a reply, or the failure to build its text from a malformed ID.
func withRendered(r *renderer, input discord.MessageInput) (discord.MessageInput, error) {
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	return input, nil
}

// threadFor is the new forum post: its title and the overview as its first message.
func threadFor(name events.EventName, overview discord.MessageInput) (discord.Body[discord.ThreadCreate], error) {
	return discord.NewThreadCreate(discord.ThreadInput{MessageInput: overview, Name: name.Title})
}

func makePost(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, name events.EventName, cleaned bool) (discord.MessageInput, error) {
	var r renderer
	claimed, err := fc.DB.ClaimEventPostAttempt(ctx, event.GuildID, event.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !claimed {
		return withRendered(&r, reply(inProgress(&r, targetOf(event))))
	}
	overview, err := events.RenderOverview(event, events.OverviewTasks{}, nil, overviewWorkflow(ctx, fc, event))
	if err != nil {
		return discord.MessageInput{}, err
	}
	body, err := threadFor(name, overview)
	if err != nil {
		return discord.MessageInput{}, err
	}
	created, err := fc.Discord.CreateThread(ctx, client.ChannelTarget{GuildID: event.GuildID, ChannelID: event.ChannelID}, body)
	if err == nil {
		return attachPost(ctx, fc, event, created.ID, created.FirstMessageID, cleaned)
	}
	failure, isDiscord := discordFailureOf(err)
	if !isDiscord {
		return discord.MessageInput{}, err
	}
	logEvent(fc, forumPostName, string(failure.Kind))
	if !client.MayHaveLanded(failure) {
		// No post exists, so a retry need not wait. If this fails, it just has to wait.
		_, _ = fc.DB.ReleaseEventPostAttempt(ctx, event.GuildID, event.ID)
		help := pendingHelp
		if wordingBlocked(failure) {
			help = rewordHelp
		}
		return reply(join(postProblem(failure), lit(" "), help)), nil
	}
	// The attempt stays taken, so no later /event create can make a second post.
	return withRendered(&r, reply(join(lit("Discord didn't confirm the post, so it may have been made. "), unconfirmedHelp(&r, targetOf(event)))))
}

// resume takes up a row left pending.
func resume(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, name events.EventName, cleaned bool) (discord.MessageInput, error) {
	input, err := makePost(ctx, fc, event, name, cleaned)
	// Tasks may have been added while it was pending.
	fc.Posts.RefreshOverview(ctx, fc, event)
	return input, err
}

// postReplacement makes the post that replaces a deleted one, drawn with the tasks the
// event still has. It says why not when it can't.
func postReplacement(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, name events.EventName) (client.ForumPost, safetext.SafeText, bool, error) {
	var r renderer
	list, err := fc.DB.ListEventTasks(ctx, event.GuildID, event.ID)
	if err != nil {
		return client.ForumPost{}, safetext.SafeText{}, false, err
	}
	overview, err := events.RenderOverview(event, events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}, nil, overviewWorkflow(ctx, fc, event))
	if err != nil {
		return client.ForumPost{}, safetext.SafeText{}, false, err
	}
	body, err := threadFor(name, overview)
	if err != nil {
		return client.ForumPost{}, safetext.SafeText{}, false, err
	}
	created, err := fc.Discord.CreateThread(ctx, client.ChannelTarget{GuildID: event.GuildID, ChannelID: event.ChannelID}, body)
	if err == nil {
		return created, safetext.SafeText{}, true, nil
	}
	failure, isDiscord := discordFailureOf(err)
	if !isDiscord {
		return client.ForumPost{}, safetext.SafeText{}, false, err
	}
	logEvent(fc, forumPostName, string(failure.Kind))
	if !client.MayHaveLanded(failure) {
		if wordingBlocked(failure) {
			return client.ForumPost{}, join(postProblem(failure), lit(" The event and its tasks are kept. Make a post yourself under different wording, then run /event link inside it and choose this event.")), false, nil
		}
		return client.ForumPost{}, join(postProblem(failure), lit(" The event and its tasks are kept. Run the same /event create again when that is sorted out.")), false, nil
	}
	problem := join(lit("Discord didn't confirm the post, so it may have been made. The event and its tasks are kept. "), unconfirmedHelp(&r, targetOf(event)))
	return client.ForumPost{}, problem, false, r.err
}

// replacePost gives an event whose post was deleted a new one, keeping the row and so its
// tasks. Unlike a pending row there is no post attempt to take, so two of these at once can
// each make a post. Only one is joined to the event, and the other is named so that it can
// be removed.
func replacePost(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, name events.EventName) (discord.MessageInput, error) {
	var r renderer
	post, problem, ok, err := postReplacement(ctx, fc, event, name)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !ok {
		return reply(problem), nil
	}
	saved, err := fc.DB.SetEventThread(ctx, event.GuildID, event.ID, post.ID)
	if err != nil {
		current, readErr := fc.DB.GetEvent(ctx, event.GuildID, event.ID)
		if readErr == nil && current != nil && current.ThreadStatus == bot.DiscordBotThreadStatusActive &&
			current.ThreadID != nil && *current.ThreadID != post.ID {
			return withRendered(&r, reply(join(lit("Another request gave this event a post in "), r.channelMention(*current.ThreadID),
				lit(" at the same moment. "), r.channelMention(post.ID), lit(" is spare, and a moderator can remove it."))))
		}
		return withRendered(&r, unsavedPost(fc, &r, event, post.ID, err))
	}
	told := join(lit("**"), eventTitleOf(event.Name), lit("** for "), r.escape(eventDay(event)), lit(" had lost its post, and now lives in "),
		r.channelMention(post.ID), lit(". "), tasksKept)
	overview, err := saveOverviewID(ctx, fc, saved, post.FirstMessageID)
	if err != nil {
		return withRendered(&r, reply(join(told, lit(" "), overviewUnsaved)))
	}
	if fc.Posts.RefreshOverview(ctx, fc, overview) {
		return withRendered(&r, reply(told))
	}
	return withRendered(&r, reply(join(told, lit(" "), overviewBehindText)))
}

// withOwners puts the people picked on /event create on their steps before the post is
// drawn, pings them in it once it is, and adds what happened to the reply.
func withOwners(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, owners startingOwners, next func() (discord.MessageInput, error)) (discord.MessageInput, error) {
	notes, started := assignStartingOwners(ctx, fc, event, owners)
	input, err := next()
	if err != nil {
		return discord.MessageInput{}, err
	}
	notes = slices.Concat(notes, tellStartingOwners(ctx, fc, event, started))
	if len(notes) == 0 {
		return input, nil
	}
	content, _ := lines(slices.Concat([]safetext.SafeText{input.Content}, notes))
	input.Content = content
	return input, nil
}

func finishCreate(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
	if fc.Config == nil {
		return reply(notReadyText), nil
	}
	rawName, _ := stringOption(fc.Payload, "name")
	if events.HasInviteOrMaskedLink(rawName) {
		return reply(linkInName), nil
	}
	name, ok := events.NormaliseEventName(rawName)
	if !ok {
		return reply(badEventName), nil
	}
	rawDate, _ := stringOption(fc.Payload, "date")
	date, err := events.ParseEventDate(rawDate, fc.Config.Timezone, fc.Now())
	if err != nil {
		return discord.MessageInput{}, err
	}
	if !date.OK {
		return reply(date.Problem), nil
	}
	owners, problem, ok := readStartingOwners(fc.Payload)
	if !ok {
		return reply(problem), nil
	}
	forum, err := chooseForum(ctx, fc)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if forum.failed {
		return reply(forum.problem), nil
	}
	identity := bot.NewEvent{GuildID: fc.Actor.GuildID, ChannelID: forum.id, Name: name.Name, EventDate: string(date.Date)}
	named, err := fc.DB.ListEventsNamed(ctx, identity)
	if err != nil {
		return discord.MessageInput{}, err
	}
	cleaned := rawName != name.Name

	var r renderer
	if i := slices.IndexFunc(named, func(e bot.DiscordBotEvent) bool { return e.ThreadStatus == bot.DiscordBotThreadStatusPending }); i >= 0 {
		pending := named[i]
		return withOwners(ctx, fc, pending, owners, func() (discord.MessageInput, error) { return resume(ctx, fc, pending, name, cleaned) })
	}
	var withPost []bot.DiscordBotEvent
	for _, row := range named {
		if row.ThreadStatus == bot.DiscordBotThreadStatusActive {
			withPost = append(withPost, row)
		}
	}
	if len(withPost) > 0 {
		existing := withPost[0]
		if i := slices.IndexFunc(withPost, func(e bot.DiscordBotEvent) bool { return e.Status == bot.DiscordBotEventStatusActive }); i >= 0 {
			existing = withPost[i]
		}
		if existing.ThreadID != nil {
			where := r.channelMention(*existing.ThreadID)
			if existing.Status == bot.DiscordBotEventStatusClosed {
				return withRendered(&r, reply(join(lit("That event already exists in "), where, lit(" and is closed, so nothing was created."))))
			}
			return withRendered(&r, reply(join(lit("That event already exists in "), where, lit(", so nothing was created."))))
		}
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
	if len(reusable) > 1 {
		return reply(manyLost), nil
	}
	if len(reusable) == 1 {
		only := reusable[0]
		return withOwners(ctx, fc, only, owners, func() (discord.MessageInput, error) { return replacePost(ctx, fc, only, name) })
	}
	if len(lost) > 0 {
		return reply(lostAndClosed), nil
	}
	identity.ActorID = fc.Actor.UserID
	inserted, err := fc.DB.CreateEvent(ctx, identity)
	if category, ok := categoryOf(err); ok {
		switch category {
		case bot.ParentUnavailable:
			return reply(notManaged), nil
		case bot.Conflict:
			// An earlier try of this create committed after the bot gave up on it.
			return withRendered(&r, reply(inProgress(&r, postTarget{name: identity.Name, channelID: identity.ChannelID})))
		}
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	return withOwners(ctx, fc, inserted, owners, func() (discord.MessageInput, error) { return makePost(ctx, fc, inserted, name, cleaned) })
}

func createSubcommand() CommandOption {
	return subcommand("create", "Create an event and its forum post",
		slices.Concat([]CommandOption{
			{Type: discord.OptionString, Name: "name", Description: "The event's name, which also titles its post", Required: true, MaxLength: safetext.LimitThreadName},
			dateOption("The date, as YYYY-MM-DD or MM/DD", true),
			{
				Type: discord.OptionChannel, Name: "forum", Description: "Where to post, if more than one forum is managed",
				ChannelTypes: []int{discord.ChannelGuildForum},
			},
		}, startingOwnerOptions())...)
}

// dateOption is the date option of a subcommand.
func dateOption(description string, required bool) CommandOption {
	return CommandOption{Type: discord.OptionString, Name: "date", Description: description, Required: required, MaxLength: events.MaxDateInputLength}
}
