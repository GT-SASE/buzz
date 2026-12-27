package handlers

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The event workflow's commands: /event assign, unassign, pickup and undo. Putting
// someone on a step pings them in the event's post, and nothing else here pings a person.
// The people picked on /event create are in event_owners.go, the overview's buttons in
// event_step_buttons.go and the message that follows a finished step in event_handoff.go.
//
// Every value from a payload only names a row, which is loaded by ID and the signed guild,
// and the actor is checked against what was loaded. The router claims each interaction
// first, so a replay changes nothing.
//
// ports: sites/discord-bot/src/events/workflow.ts.

var (
	eventStepsClosed    = lit("That event is closed, so its steps can't change.")
	overviewBehind      = lit("The change is saved, but I couldn't update the event's overview, so it's out of date until the next change.")
	pickStep            = lit("Choose Budget Sheet, Engage post, Slides or Food pickup from the step option's list.")
	pickUndoStep        = lit("Choose a step from the step option's list.")
	chooseWhoToAssign   = lit("Choose who to assign.")
	chooseWhoToUnassign = lit("Choose who to unassign.")
	noStepsForBots      = lit("Steps can't be given to bots.")

	// stepRefusals are what the database's refusals of a step change mean, which every
	// step write can meet.
	stepRefusals = map[bot.Category]safetext.SafeText{
		bot.ParentUnavailable: eventStepsClosed,
		bot.NotFound:          refusedText,
	}
)

// The steps a person can be put on, the steps marked done by hand and reopened by an undo
// (Food pickup is done once it has a time and people), and the steps followed by a message
// in the event's post once done.
var (
	assignableSteps = []bot.DiscordBotEventStepKind{
		bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost,
		bot.DiscordBotEventStepKindSlides, bot.DiscordBotEventStepKindFoodPickup,
	}
	completableSteps = []bot.DiscordBotEventStepKind{
		bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost,
		bot.DiscordBotEventStepKindEngagePicture, bot.DiscordBotEventStepKindBudgetApproved,
		bot.DiscordBotEventStepKindSlides,
	}
	handoffSteps = []bot.DiscordBotEventStepKind{
		bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost,
		bot.DiscordBotEventStepKindBudgetApproved,
	}
)

// eventDay is the event's date as YYYY-MM-DD.
func eventDay(event bot.DiscordBotEvent) string { return event.EventDate.Time.Format(time.DateOnly) }

// eventAllows is whether this actor may do the action to the event, as a row loaded now.
func eventAllows(fc *FinishContext, action lib.Action, event bot.DiscordBotEvent) bool {
	resource := &lib.EventResource{GuildID: event.GuildID, Live: event.DeletedAt == nil}
	return lib.Authorize(action, fc.Actor, authConfig(fc.Config), resource).Allowed()
}

// resolvedUser is who a user option names, member or not, and whether the command had
// the option. It is for taking someone off a step, who may have left the server.
func resolvedUser(payload discord.GuildInteraction, name string) (picked checked[string], named bool) {
	raw := discord.CommandOptionValue(payload.Raw(), name, discord.OptionUser)
	if raw == nil {
		return checked[string]{}, false
	}
	id, _ := raw.(string)
	person, found := discord.ResolvedPersonOf(payload.Raw(), id)
	if !found || !lib.IsSnowflake(id) {
		return refused[string](notAMember), true
	}
	return passed(person.ID), true
}

// pickedPerson is who a user option names, and whether the command had the option. The
// person comes from `resolved`, never from anything the actor typed. An ID that is not a
// Discord ID is no member, so a mention built from the result cannot fail.
func pickedPerson(payload discord.GuildInteraction, name string) (picked checked[string], named bool) {
	raw := discord.CommandOptionValue(payload.Raw(), name, discord.OptionUser)
	if raw == nil {
		return checked[string]{}, false
	}
	id, _ := raw.(string)
	person, found := discord.ResolvedPersonOf(payload.Raw(), id)
	switch {
	case !found || !person.IsMember || !lib.IsSnowflake(id):
		return refused[string](notAMember), true
	case person.IsBot:
		return refused[string](noStepsForBots), true
	}
	return passed(person.ID), true
}

// redraw redraws the event's overview after a change and says, as a reply line, when it
// is out of date. The change is already saved, so a failed redraw only adds a line.
func redraw(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) optionalText {
	if refreshAfterChange(ctx, fc, event).ok {
		return some(overviewBehind)
	}
	return optionalText{}
}

// logWorkflow records a failure the workflow survives, as the action and the error's type.
func logWorkflow(fc *FinishContext, what string, err error) {
	fc.Log.Error("event workflow "+what+" failed", "detail", failureDetail(err))
}

// stepRefusal is the reply for a refusal every step write can meet, and the error itself
// for any other failure, which the router shows as one.
func stepRefusal(err error) (discord.MessageInput, error) {
	if answer, ok := answerFor(err, stepRefusals); ok {
		return answer, nil
	}
	return discord.MessageInput{}, err
}

// onEvent runs a step command on the event it names, or else the post it runs in. A typed
// value that is no ID, and a row that is absent, deleted, another guild's or forbidden,
// all get a fixed reply that says nothing about which.
func onEvent(action lib.Action, step func(context.Context, *FinishContext, bot.DiscordBotEvent) (discord.MessageInput, error)) FinishFunc {
	return func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
		picked, err := chooseEvent(ctx, fc, action, false)
		if err != nil {
			return discord.MessageInput{}, err
		}
		switch picked.kind {
		case chosenNone:
			return reply(noEvent), nil
		case chosenTyped:
			return reply(pickFromList), nil
		case chosenRefused:
			return reply(refusedText), nil
		case chosenEvent:
		}
		if picked.event.Status != bot.DiscordBotEventStatusActive {
			return reply(eventStepsClosed), nil
		}
		return step(ctx, fc, picked.event)
	}
}

// stepOption is the step the option names, from its fixed choices. Discord can submit
// other text, which names no step.
func stepOption(fc *FinishContext) (bot.DiscordBotEventStepKind, bool) {
	value, _ := stringOption(fc.Payload, "step")
	kind := bot.DiscordBotEventStepKind(value)
	return kind, slices.Contains(assignableSteps, kind)
}

func capOf(kind bot.DiscordBotEventStepKind) int {
	if kind == bot.DiscordBotEventStepKindFoodPickup {
		return bot.MaxFoodPickupAssignees
	}
	return bot.MaxAssigneesPerStep
}

func capText(kind bot.DiscordBotEventStepKind) (safetext.SafeText, error) {
	var r renderer
	text := join(events.StepName(kind), lit(" already has "), r.escape(strconv.Itoa(capOf(kind))),
		lit(" people, the most it can have. Unassign someone first. Nothing was changed."))
	return text, r.err
}

// slidesNeededLine is the line in the event's post when No slides needed is undone, which
// pings nobody.
func slidesNeededLine(by safetext.SafeText) safetext.SafeText {
	return join(lit("No slides needed undone by "), by, lit("."))
}

func assignStep(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	kind, ok := stepOption(fc)
	if !ok {
		return reply(pickStep), nil
	}
	who, named := pickedPerson(fc.Payload, "user")
	switch {
	case !named:
		return reply(chooseWhoToAssign), nil
	case who.failed:
		return reply(who.problem), nil
	}
	ref := bot.StepRef{GuildID: fc.Actor.GuildID, EventID: event.ID, Kind: kind}
	result, err := fc.DB.AssignEventStep(ctx, ref, who.value, fc.Actor.UserID)
	if category, isCategory := categoryOf(err); isCategory && category == bot.StepAssigneeLimit {
		text, textErr := capText(kind)
		if textErr != nil {
			return discord.MessageInput{}, textErr
		}
		return reply(text), nil
	}
	if err != nil {
		return stepRefusal(err)
	}

	var r renderer
	person := r.userMention(who.value)
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	title, name := events.EventTitle(event), events.StepName(kind)
	if result == bot.AlreadyOn {
		return reply(join(person, lit(" is already on "), name, lit(" for **"), title, lit("**, so nothing was changed."))), nil
	}
	content := join(lit("Put "), person, lit(" on "), name, lit(" for **"), title, lit("**."))
	told, err := tellAssignee(ctx, fc, event, kind, who.value)
	if err != nil {
		return discord.MessageInput{}, err
	}
	if result == bot.NeededAgain {
		by := r.userMention(fc.Actor.UserID)
		if r.err != nil {
			return discord.MessageInput{}, r.err
		}
		postInEvent(ctx, fc, event, reply(slidesNeededLine(by)))
	}
	var hint optionalText
	if kind == bot.DiscordBotEventStepKindFoodPickup {
		hint = pickupHint(ctx, fc, event)
	}
	return replyWithNotes(content, told, hint, stepReachWarning(ctx, fc, event, who.value), redraw(ctx, fc, event)), nil
}

// tellAssignee pings the person in the event's post, and no one else. It says when that
// failed, so the officer can tell them.
func tellAssignee(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, kind bot.DiscordBotEventStepKind, userID string) (optionalText, error) {
	var r renderer
	person := r.userMention(userID)
	if r.err != nil {
		return optionalText{}, r.err
	}
	told := postInEvent(ctx, fc, event, discord.MessageInput{
		Content:        join(person, lit(" you're on "), events.StepName(kind), lit(" for **"), events.EventTitle(event), lit("**.")),
		MentionUserIDs: []string{userID},
	})
	if told == noticePosted {
		return optionalText{}, nil
	}
	return some(join(lit("I couldn't tell "), person, lit(" in the event's post, so let them know yourself."))), nil
}

// pickupHint says, after a person is put on Food pickup, if the time is still missing. It is
// advice after a change that is saved, so a read that fails says nothing and does not turn
// the reply into a failure.
func pickupHint(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) optionalText {
	workflow, err := fc.DB.GetEventWorkflow(ctx, event.GuildID, event.ID)
	if err != nil {
		logWorkflow(fc, "pickup hint", err)
		return optionalText{}
	}
	if workflow == nil || workflow.PickupTime != nil {
		return optionalText{}
	}
	return some(lit("Set the pickup time with /event pickup."))
}

// stepReachWarning is a warning for the officer when the reminders for this step won't
// reach the person. The change stays either way, and a check that can't finish stays
// silent: it is advice, and must not turn a saved change into a failed reply.
func stepReachWarning(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent, assigneeID string) optionalText {
	var r renderer
	person := r.userMention(assigneeID)
	if r.err != nil {
		return optionalText{}
	}
	forum, err := fc.DB.GetManagedChannel(ctx, event.GuildID, event.ChannelID)
	if err == nil && (forum == nil || forum.Status != bot.DiscordBotManagedChannelStatusActive) {
		return some(lit("This event's forum is no longer managed, so reminders for this step are off until an admin adds the forum back with /config."))
	}
	viewable, known, err := canViewForum(ctx, fc, event, assigneeID)
	if err != nil {
		fc.Log.Error("assignee access check failed", "detail", failureDetail(err))
		return optionalText{}
	}
	if known && !viewable {
		return some(join(person, lit(" can't view this event's forum, going by its permissions, so they can't open the post, its reminders or its buttons. They can still see the step in /mytasks. Give them access, or assign someone who has it.")))
	}
	return optionalText{}
}

func unassignStep(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	kind, ok := stepOption(fc)
	if !ok {
		return reply(pickStep), nil
	}
	who, named := resolvedUser(fc.Payload, "user")
	switch {
	case !named:
		return reply(chooseWhoToUnassign), nil
	case who.failed:
		return reply(who.problem), nil
	}
	ref := bot.StepRef{GuildID: fc.Actor.GuildID, EventID: event.ID, Kind: kind}
	removed, err := fc.DB.UnassignEventStep(ctx, ref, who.value, fc.Actor.UserID)
	if err != nil {
		return stepRefusal(err)
	}
	var r renderer
	person := r.userMention(who.value)
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	title, name := events.EventTitle(event), events.StepName(kind)
	if !removed {
		return reply(join(person, lit(" isn't on "), name, lit(" for **"), title, lit("**, so nothing was changed."))), nil
	}
	return replyWithNotes(join(lit("Took "), person, lit(" off "), name, lit(" for **"), title, lit("**.")), redraw(ctx, fc, event)), nil
}

func setPickup(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	raw, _ := stringOption(fc.Payload, "time")
	parsed := events.ParsePickupTime(raw)
	if !parsed.OK {
		return reply(parsed.Problem), nil
	}
	done, err := fc.DB.SetEventPickupTime(ctx, fc.Actor.GuildID, event.ID, parsed.Time, fc.Actor.UserID)
	if err != nil {
		return stepRefusal(err)
	}
	timeZone := ""
	if fc.Config != nil {
		timeZone = fc.Config.Timezone
	}
	var r renderer
	at := r.note(events.PickupTimeText(lib.DateOnly(eventDay(event)), parsed.Time, timeZone))
	on := r.note(events.DateText(eventDay(event)))
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	var missing optionalText
	if !done {
		missing = some(lit("Add the people picking up with /event assign step:Food pickup."))
	}
	content := join(lit("Food pickup for **"), events.EventTitle(event), lit("** is at "), at, lit(" on "), on, lit("."))
	return replyWithNotes(content, missing, redraw(ctx, fc, event)), nil
}

// slidesNeeded is the /event undo choice that turns No slides needed off.
const slidesNeeded = "slides_needed"

// pictureAdded is whether Engage picture added is done, which undoing Engage post
// reopens too.
func pictureAdded(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (bool, error) {
	workflow, err := fc.DB.GetEventWorkflow(ctx, fc.Actor.GuildID, event.ID)
	if err != nil || workflow == nil {
		return false, err
	}
	return slices.ContainsFunc(workflow.Steps, func(step bot.DiscordBotEventStep) bool {
		return step.Kind == bot.DiscordBotEventStepKindEngagePicture && step.Status == bot.DiscordBotTaskStatusDone
	}), nil
}

// undoStep reopens a done step, or turns No slides needed off. Everything then follows the
// usual rules again, so marking the step done again sends its ping again. The post gets a
// line saying who did it, which pings nobody.
func undoStep(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) (discord.MessageInput, error) {
	choice, _ := stringOption(fc.Payload, "step")
	kind := bot.DiscordBotEventStepKind(choice)
	ref := bot.StepRef{GuildID: fc.Actor.GuildID, EventID: event.ID, Kind: kind}
	var r renderer
	by := r.userMention(fc.Actor.UserID)
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	title := events.EventTitle(event)
	var (
		changed             bool
		err                 error
		line, done, notDone safetext.SafeText
	)
	switch {
	case choice == slidesNeeded:
		changed, err = fc.DB.SetSlidesNotNeeded(ctx, fc.Actor.GuildID, event.ID, false, fc.Actor.UserID)
		line = slidesNeededLine(by)
		done = join(lit("Slides for **"), title, lit("** is needed again."))
		notDone = join(lit("Slides for **"), title, lit("** isn't marked not needed, so there's nothing to undo."))
	case slices.Contains(completableSteps, kind):
		pictureToo := false
		if kind == bot.DiscordBotEventStepKindEngagePost {
			if pictureToo, err = pictureAdded(ctx, fc, event); err != nil {
				return discord.MessageInput{}, err
			}
		}
		changed, err = fc.DB.ReopenEventStep(ctx, ref)
		line = join(events.StepName(kind), lit(" reopened by "), by, lit("."))
		if pictureToo {
			line = join(lit("Engage post reopened by "), by, lit(". This also reopened Engage picture added."))
		}
		done = join(lit("Reopened "), events.StepName(kind), lit(" for **"), title, lit("**."))
		notDone = join(events.StepName(kind), lit(" for **"), title, lit("** isn't done, so there's nothing to undo."))
	default:
		return reply(pickUndoStep), nil
	}
	if err != nil {
		return stepRefusal(err)
	}
	if !changed {
		return reply(notDone), nil
	}
	var noted optionalText
	if postInEvent(ctx, fc, event, reply(line)) != noticePosted {
		noted = some(lit("I couldn't note it in the event's post."))
	}
	return replyWithNotes(done, noted, redraw(ctx, fc, event)), nil
}

// stepChoices are the steps a person can be put on, as the step option lists them.
var stepChoices = []CommandChoice{
	{Name: "Budget Sheet", Value: string(bot.DiscordBotEventStepKindBudgetSheet)},
	{Name: "Engage post", Value: string(bot.DiscordBotEventStepKindEngagePost)},
	{Name: "Slides", Value: string(bot.DiscordBotEventStepKindSlides)},
	{Name: "Food pickup", Value: string(bot.DiscordBotEventStepKindFoodPickup)},
}

// undoChoices are the steps that can be undone, which are those done by hand and No
// slides needed.
var undoChoices = []CommandChoice{
	{Name: "Budget Sheet", Value: string(bot.DiscordBotEventStepKindBudgetSheet)},
	{Name: "Engage post", Value: string(bot.DiscordBotEventStepKindEngagePost)},
	{Name: "Engage picture added", Value: string(bot.DiscordBotEventStepKindEngagePicture)},
	{Name: "Budget approved", Value: string(bot.DiscordBotEventStepKindBudgetApproved)},
	{Name: "Slides", Value: string(bot.DiscordBotEventStepKindSlides)},
	{Name: "No slides needed", Value: slidesNeeded},
}

func stepPersonOptions() []CommandOption {
	return []CommandOption{
		{Type: discord.OptionString, Name: "step", Description: "Which step", Required: true, Choices: stepChoices},
		{Type: discord.OptionUser, Name: "user", Description: "Who", Required: true},
		eventOption("The event. Defaults to the post you're in"),
	}
}

// workflowSubcommands are the /event subcommands that change a step: assign, unassign,
// pickup and undo.
func workflowSubcommands() []CommandOption {
	return []CommandOption{
		subcommand("assign", "Put someone on an event's Budget Sheet, Engage post, Slides or Food pickup", stepPersonOptions()...),
		subcommand("unassign", "Take someone off one of an event's steps", stepPersonOptions()...),
		subcommand("pickup", "Set the food pickup time on the event's day",
			CommandOption{
				Type: discord.OptionString, Name: "time", Description: "Like 5:30 PM or 17:30, in the server's time zone",
				Required: true, MaxLength: events.MaxPickupInputLength,
			},
			eventOption("The event. Defaults to the post you're in"),
		),
		subcommand("undo", "Reopen a done step, or undo No slides needed",
			CommandOption{Type: discord.OptionString, Name: "step", Description: "Which step", Required: true, Choices: undoChoices},
			eventOption("The event. Defaults to the post you're in"),
		),
	}
}

// workflowRoutes are the routes of those subcommands and of the overview's buttons, and
// the pickers of the subcommands' event option (eventPickerChoices).
func workflowRoutes() ([]*Route, []*AutocompleteRoute) {
	type command struct {
		path   string
		action lib.Action
		step   func(context.Context, *FinishContext, bot.DiscordBotEvent) (discord.MessageInput, error)
	}
	var routes []*Route
	var pickers []*AutocompleteRoute
	for _, c := range []command{
		{"event assign", lib.ActionEventAssign, assignStep},
		{"event unassign", lib.ActionEventUnassign, unassignStep},
		{"event pickup", lib.ActionEventPickup, setPickup},
		{"event undo", lib.ActionEventUndo, undoStep},
	} {
		routes = append(routes, CommandRoute(CommandInput{
			Path: c.path, Gate: TierOnly(c.action), ChangesState: true, Finish: onEvent(c.action, c.step),
		}))
		pickers = append(pickers, &AutocompleteRoute{Path: c.path, Action: c.action, Choices: eventPickerChoices})
	}
	return append(routes, stepButtonRoutes()...), pickers
}
