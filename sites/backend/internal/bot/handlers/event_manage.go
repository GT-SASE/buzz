package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /event status, list, close and delete. Status and list only read, and answer privately.
// Close and delete name an event by the event option or the post they run in.
//
// ports: sites/discord-bot/src/handlers/event.ts, the rest of it.

var (
	forumNotManaged    = lit("This event's forum is no longer managed, so nothing is posted there.")
	postNotTold        = lit(" I couldn't add a line to its post.")
	noReopen           = lit(" There is no command to reopen it, so if this was a mistake, ask the bot's maintainer, who can reopen it by hand.")
	overviewNotClosed  = lit(" I couldn't update its overview, so it may still say Active. Run /event close again to try once more.")
	eventDeleteChanged = lit("This event or its tasks changed after this was shown, so it wasn't deleted. Check it and run /event delete again.")
	eventGone          = lit("This event no longer exists.")
)

// onChosenEvent runs a command on the event it names, or else the post it runs in. The
// gate only checks the tier, so that one read comes before the acknowledgement. The row is
// loaded and authorized here, on the longer deadline, with the same refusal.
func onChosenEvent(action lib.Action, step func(context.Context, *FinishContext, bot.DiscordBotEvent) (discord.MessageInput, error)) FinishFunc {
	return func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
		picked, err := chooseEvent(ctx, fc, action, true)
		if err != nil {
			return discord.MessageInput{}, err
		}
		switch picked.kind {
		case chosenRefused, chosenTyped:
			return reply(refusedText), nil
		case chosenNone:
			return reply(noEvent), nil
		case chosenEvent:
		}
		return step(ctx, fc, picked.event)
	}
}

func postLine(r *renderer, event bot.DiscordBotEvent) safetext.SafeText {
	if event.ThreadID == nil {
		return lit("Post: none yet. Run the same /event create again, or /event delete.")
	}
	post := r.channelMention(*event.ThreadID)
	if event.ThreadStatus != bot.DiscordBotThreadStatusMissing {
		return join(lit("Post: "), post)
	}
	if event.Status == bot.DiscordBotEventStatusClosed {
		return join(lit("Post: "), post, lit(" can no longer be found."))
	}
	return join(lit("Post: "), post, lit(" can no longer be found, so reminders are off. To bring them back, run the same /event create again for a new post, or run /event link inside a replacement post and choose this event. The tasks are kept."))
}

func finishStatus(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	var r renderer
	list, err := fc.DB.ListEventTasks(ctx, event.GuildID, event.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	forum, err := fc.DB.GetManagedChannel(ctx, event.GuildID, event.ChannelID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	notes := []safetext.SafeText{
		join(lit("ID: "), r.escape(event.ID[:shortIDLength])),
		postLine(&r, event),
	}
	if forum == nil || forum.Status != bot.DiscordBotManagedChannelStatusActive {
		notes = append(notes, forumNotManaged)
	}
	workflow, err := fc.DB.GetEventWorkflow(ctx, event.GuildID, event.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	input, err := events.RenderOverview(event, events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}, notes, workflow)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	// Private to the officer, with no buttons: they are for the public overview.
	input.Components = []discord.Row{}
	return input, nil
}

func listLine(r *renderer, event bot.DiscordBotEvent, forums map[string]bot.ManagedChannelStatus) safetext.SafeText {
	var where safetext.SafeText
	switch {
	case event.ThreadID == nil:
		where = lit("no post yet")
	case event.ThreadStatus == bot.DiscordBotThreadStatusMissing && event.Status == bot.DiscordBotEventStatusClosed:
		where = lit("post missing")
	case event.ThreadStatus == bot.DiscordBotThreadStatusMissing:
		where = lit("post missing and reminders off, see /event status")
	default:
		where = r.channelMention(*event.ThreadID)
	}
	forum := lit("")
	if forums[event.ChannelID] != bot.DiscordBotManagedChannelStatusActive {
		forum = lit(" (forum no longer managed)")
	}
	return join(lit("**"), eventTitleOf(event.Name), lit("** "), r.escape(eventDay(event)), lit(", "), events.EventStatusText(event), lit(", "), where,
		lit(", ID "), r.escape(event.ID[:shortIDLength]), forum)
}

func finishList(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
	guild := fc.Actor.GuildID
	listed, err := fc.DB.ListEvents(ctx, guild)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if len(listed.Rows) == 0 {
		return reply(lit("There are no events yet.")), nil
	}
	managed, err := fc.DB.ListManagedChannels(ctx, guild)
	if err != nil {
		return discord.MessageInput{}, err
	}
	forums := make(map[string]bot.ManagedChannelStatus, len(managed.Rows))
	for _, row := range managed.Rows {
		forums[row.ChannelID] = row.Status
	}
	var r renderer
	items := make([]safetext.SafeText, len(listed.Rows))
	for i, event := range listed.Rows {
		items[i] = listLine(&r, event, forums)
	}
	// The list comes with active events first, so what a limit hides is the closed ones.
	content := events.FitLines([]safetext.SafeText{lit("**Events**")}, items, func(count int) (safetext.SafeText, bool) {
		if count == 0 && !listed.Truncated {
			return safetext.SafeText{}, false
		}
		shown := r.escape(strconv.Itoa(count))
		if listed.Truncated {
			return join(lit("…and more than "), shown, lit(" others not shown.")), true
		}
		return join(lit("…and "), shown, lit(" more not shown.")), true
	})
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	return reply(content), nil
}

// postReachable is whether the bot can post there at all. A failed read counts as yes, to
// say more.
func postReachable(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) bool {
	if event.ThreadStatus != bot.DiscordBotThreadStatusActive {
		return false
	}
	forum, err := fc.DB.GetManagedChannel(ctx, event.GuildID, event.ChannelID)
	return err != nil || forum != nil && forum.Status == bot.DiscordBotManagedChannelStatusActive
}

// repairClosed: a second /event close changes nothing in the database, so it is also how an
// overview left behind by the first gets put right, since closed events take no other
// changes that would redraw it. The one line is not sent again, as it may well have been
// sent the first time.
func repairClosed(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	current, err := fc.DB.GetEvent(ctx, fc.Actor.GuildID, event.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if current == nil {
		return reply(lit("This event no longer exists.")), nil
	}
	if !postReachable(ctx, fc, *current) {
		return reply(lit("This event is already closed.")), nil
	}
	if fc.Posts.RefreshOverview(ctx, fc, *current) {
		return reply(lit("This event is already closed, and its overview now shows that.")), nil
	}
	return reply(join(lit("This event is already closed."), overviewNotClosed)), nil
}

func finishClose(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	if event.ThreadStatus == bot.DiscordBotThreadStatusPending {
		return reply(lit("This event has no post yet, so there is nothing to close. Run the same /event create again, or /event delete.")), nil
	}
	closed, err := fc.DB.CloseEvent(ctx, fc.Actor.GuildID, event.ID)
	if category, ok := categoryOf(err); ok && category == bot.NotFound {
		return repairClosed(ctx, fc, event)
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	told := postInEvent(ctx, fc, closed, discord.MessageInput{
		Content: join(lit("This event was closed by "), r.userMention(fc.Actor.UserID), lit(". Its reminders have stopped.")),
	}) == noticePosted
	drawn := fc.Posts.RefreshOverview(ctx, fc, closed)
	// With no post to reach, the missing line says it all, and a retry would not help.
	stale := !drawn && postReachable(ctx, fc, closed)
	untold, notClosed := lit(""), lit("")
	if !told {
		untold = postNotTold
	}
	if stale {
		notClosed = overviewNotClosed
	}
	return withRendered(&r, reply(join(lit("Closed **"), eventTitleOf(closed.Name), lit("**. Its reminders have stopped."), untold, notClosed, noReopen)))
}

// deleteVersion names what a Confirm was shown. Adding a task does not touch the event's
// row, so the tasks count as well as the fields of the event that the prompt describes. The
// hash is of the same JSON the TypeScript made, so a button either backend drew is
// understood by the other.
func deleteVersion(event bot.DiscordBotEvent, tasks events.OverviewTasks) string {
	type taskVersion = [2]string
	versions := make([]taskVersion, len(tasks.Rows))
	for i, task := range tasks.Rows {
		versions[i] = taskVersion{task.ID, formatVersion(task.UpdatedAt)}
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// A fixed shape of strings, a bool and pairs of strings cannot fail to encode.
	_ = encoder.Encode([]any{event.Name, eventDay(event), string(event.Status), tasks.Truncated, versions})
	sum := sha256.Sum256(bytes.TrimSuffix(out.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])[:fingerprintLength]
}

func confirmEventDelete(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
	event, err := fc.DB.GetEvent(ctx, fc.Actor.GuildID, values.String(0))
	if isInvalid(err) {
		return reply(refusedText), nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	// Authorized again from this click's own payload, and the row loaded again.
	if event == nil || !eventAllows(fc, lib.ActionEventDelete, *event) {
		return reply(refusedText), nil
	}
	list, err := fc.DB.ListEventTasks(ctx, event.GuildID, event.ID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if deleteVersion(*event, events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}) != values.String(1) {
		return reply(eventDeleteChanged), nil
	}
	_, err = fc.DB.SoftDeleteEvent(ctx, fc.Actor.GuildID, event.ID)
	if category, ok := categoryOf(err); ok && category == bot.NotFound {
		return reply(eventGone), nil
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	hadPost := event.ThreadStatus == bot.DiscordBotThreadStatusActive
	told := postInEvent(ctx, fc, *event, discord.MessageInput{
		Content: join(lit("This event was deleted by "), r.userMention(fc.Actor.UserID), lit(". This post stays here, but the bot no longer tracks it.")),
	}) == noticePosted
	untold := lit("")
	if hadPost && !told {
		untold = postNotTold
	}
	return withRendered(&r, reply(join(lit("Deleted **"), eventTitleOf(event.Name), lit("** and its tasks. Its reminders have stopped."), untold)))
}

// showEventDelete only asks first, privately, with what would go. It is deferred though it is
// quick: an immediate reply would hand the event's name to anyone replaying the request,
// in the HTTP response.
func showEventDelete(confirm *Route) func(context.Context, *FinishContext, bot.DiscordBotEvent) (discord.MessageInput, error) {
	return func(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
		list, err := fc.DB.ListEventTasks(ctx, event.GuildID, event.ID)
		if err != nil {
			return discord.MessageInput{}, err
		}
		tasks := events.OverviewTasks{Rows: list.Rows, Truncated: list.Truncated}
		id, err := confirm.ID(event.ID, deleteVersion(event, tasks))
		if err != nil {
			return discord.MessageInput{}, err
		}
		button, err := discord.NewButton(discord.ButtonInput{CustomID: id, Label: safetext.PlainLit("Delete event"), Style: discord.ButtonDanger})
		if err != nil {
			return discord.MessageInput{}, err
		}
		row, err := discord.ActionRow(button)
		if err != nil {
			return discord.MessageInput{}, err
		}
		var r renderer
		more := lit("")
		if tasks.Truncated {
			more = lit(" or more")
		}
		content := join(lit("Delete **"), eventTitleOf(event.Name), lit("** for "), r.escape(eventDay(event)), lit(", with all its tasks ("),
			r.escape(strconv.Itoa(len(tasks.Rows))), more, lit(")? Its post stays in the forum, with one line saying it was deleted."))
		if r.err != nil {
			return discord.MessageInput{}, r.err
		}
		return discord.MessageInput{Content: content, Components: []discord.Row{row}}, nil
	}
}

func manageRoutes() ([]*Route, []*AutocompleteRoute) {
	confirm := ComponentRoute(CustomIDInput{
		Prefix: "event.delete.confirm", Fields: []FieldKind{FieldUUID, FieldFingerprint},
		// Authorized again from this click's own payload, and the row loaded again.
		Gate: TierOnly(lib.ActionEventDelete), ChangesState: true, Finish: confirmEventDelete,
	})
	routes := []*Route{
		CommandRoute(CommandInput{Path: "event create", Gate: NoRow(lib.ActionEventCreate), ChangesState: true, Finish: finishCreate}),
		CommandRoute(CommandInput{Path: "event link", Gate: NoRow(lib.ActionEventLink), ChangesState: true, Finish: finishLink}),
		CommandRoute(CommandInput{
			Path: "event status", Gate: TierOnly(lib.ActionEventStatus),
			Finish: onChosenEvent(lib.ActionEventStatus, finishStatus),
		}),
		CommandRoute(CommandInput{Path: "event list", Gate: NoRow(lib.ActionEventList), Finish: finishList}),
		CommandRoute(CommandInput{
			Path: "event close", Gate: TierOnly(lib.ActionEventClose), ChangesState: true,
			Finish: onChosenEvent(lib.ActionEventClose, finishClose),
		}),
		CommandRoute(CommandInput{
			Path: "event delete", Gate: TierOnly(lib.ActionEventDelete),
			Finish: onChosenEvent(lib.ActionEventDelete, showEventDelete(confirm)),
		}),
		confirm,
	}
	pickers := []*AutocompleteRoute{
		{Path: "event link", Action: lib.ActionEventLink, Choices: eventPickerChoices},
		{Path: "event status", Action: lib.ActionEventStatus, Choices: eventPickerChoices},
		{Path: "event close", Action: lib.ActionEventClose, Choices: eventPickerChoices},
		{Path: "event delete", Action: lib.ActionEventDelete, Choices: eventPickerChoices},
	}
	return routes, pickers
}

func manageSubcommands() []CommandOption {
	pick := eventOption("Which event. Leave empty inside the event's post")
	return []CommandOption{
		subcommand("status", "Show an event and its tasks, privately", pick),
		subcommand("list", "List the events in every managed forum, privately"),
		subcommand("close", "Close an event and stop its reminders", pick),
		subcommand("delete", "Delete an event and its tasks, after you confirm", pick),
	}
}
