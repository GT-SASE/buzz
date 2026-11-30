package events

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// How an event's workflow steps are shown: their names, the checklist in the overview,
// the pickup time, and the buttons that mark a step done.
//
// The buttons' custom IDs are built here rather than from their routes, so the overview
// does not depend on the handlers. The routes parse the same prefixes, and the router
// tests check that the two agree.

// The custom ID prefixes of the overview's buttons. Each is followed by ":" and the event
// ID.
const (
	StepButtonBudgetSheet    = "event.sheet-done"
	StepButtonEngagePost     = "event.engage-done"
	StepButtonEngagePicture  = "event.picture-done"
	StepButtonBudgetApproved = "event.budget-ok"
	StepButtonSlides         = "event.slides-done"
	// SlidesOffPrefix is the No slides needed button's, also followed by the event ID.
	SlidesOffPrefix = "event.slides-off"
)

// buttonKinds are the steps with a button, in the order the checklist shows them.
var buttonKinds = []bot.DiscordBotEventStepKind{
	bot.DiscordBotEventStepKindBudgetSheet,
	bot.DiscordBotEventStepKindEngagePost,
	bot.DiscordBotEventStepKindEngagePicture,
	bot.DiscordBotEventStepKindBudgetApproved,
	bot.DiscordBotEventStepKindSlides,
}

var (
	pickupTimePattern = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
	uuidPattern       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

	// errMissingStep is a workflow without a step of every kind, which the database
	// always makes.
	errMissingStep = errors.New("events: a workflow is missing a step")
	errNotAnEvent  = errors.New("events: a step button needs an event ID")
)

// StepButtonPrefix is the custom ID prefix of a step's button, and false for a step with
// none.
func StepButtonPrefix(kind bot.DiscordBotEventStepKind) (string, bool) {
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet:
		return StepButtonBudgetSheet, true
	case bot.DiscordBotEventStepKindEngagePost:
		return StepButtonEngagePost, true
	case bot.DiscordBotEventStepKindEngagePicture:
		return StepButtonEngagePicture, true
	case bot.DiscordBotEventStepKindBudgetApproved:
		return StepButtonBudgetApproved, true
	case bot.DiscordBotEventStepKindSlides:
		return StepButtonSlides, true
	case bot.DiscordBotEventStepKindFoodPickup:
		return "", false
	}
	return "", false
}

// StepName is the step's name as people know it, such as "Budget Sheet".
func StepName(kind bot.DiscordBotEventStepKind) safetext.SafeText {
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet:
		return lit("Budget Sheet")
	case bot.DiscordBotEventStepKindEngagePost:
		return lit("Engage post")
	case bot.DiscordBotEventStepKindEngagePicture:
		return lit("Engage picture added")
	case bot.DiscordBotEventStepKindBudgetApproved:
		return lit("Budget approved")
	case bot.DiscordBotEventStepKindSlides:
		return lit("Slides")
	case bot.DiscordBotEventStepKindFoodPickup:
		return lit("Food pickup")
	}
	return lit("Step")
}

func buttonLabel(kind bot.DiscordBotEventStepKind) safetext.PlainText {
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet:
		return plainLit("Budget Sheet done")
	case bot.DiscordBotEventStepKindEngagePost:
		return plainLit("Engage post done")
	case bot.DiscordBotEventStepKindEngagePicture:
		return plainLit("Engage picture added")
	case bot.DiscordBotEventStepKindBudgetApproved:
		return plainLit("Budget approved")
	case bot.DiscordBotEventStepKindSlides:
		return plainLit("Slides done")
	case bot.DiscordBotEventStepKindFoodPickup:
		return plainLit("Done")
	}
	return plainLit("Done")
}

// stepMark is a check for a done step, a minus for one not needed, and an empty box for
// an open one.
func stepMark(step bot.DiscordBotEventStep) safetext.SafeText {
	switch {
	case step.Status == bot.DiscordBotTaskStatusDone:
		return lit("✅")
	case step.NotNeededAt != nil:
		return lit("➖")
	}
	return lit("⬜")
}

// PickupTimeText is a stored pickup time, which is the guild's local time on the event's
// date, as a Discord timestamp that each reader sees in their own zone. The instant uses
// the offset in force on that date, so it is right across a daylight saving change.
// Without a zone this runtime knows it is a 12-hour time such as "5:30 PM", and a value
// that is not a time is shown escaped, so a bad value is visible rather than hidden.
func PickupTimeText(eventDate lib.DateOnly, clock, timeZone string) (safetext.SafeText, error) {
	if !pickupTimePattern.MatchString(clock) {
		return safetext.EscapeUserText(clock, 0)
	}
	hours, _ := strconv.Atoi(clock[:2])
	minutes, _ := strconv.Atoi(clock[3:])
	if lib.IsUsableTimeZone(timeZone) {
		instant, err := lib.InstantInZone(eventDate, hours, minutes, timeZone)
		if err != nil {
			return safetext.SafeText{}, err
		}
		return safetext.DiscordTimestamp(instant.UnixMilli(), safetext.StyleShortTime)
	}
	half := "AM"
	if hours >= 12 {
		half = "PM"
	}
	shown := hours % 12
	if shown == 0 {
		shown = 12
	}
	return safetext.EscapeUserText(fmt.Sprintf("%d:%02d %s", shown, minutes, half), 0)
}

// StepOwnerIDs is the live people on one step, oldest assignment first.
func StepOwnerIDs(workflow *bot.EventWorkflow, kind bot.DiscordBotEventStepKind) []string {
	var ids []string
	for _, assignee := range workflow.Assignees {
		if assignee.Kind == kind {
			ids = append(ids, assignee.UserID)
		}
	}
	return ids
}

// view is a workflow with its steps found by kind, which it checks are all there.
type view struct {
	*bot.EventWorkflow
	steps map[bot.DiscordBotEventStepKind]bot.DiscordBotEventStep
	r     renderer
}

func newView(workflow *bot.EventWorkflow) (*view, error) {
	v := &view{EventWorkflow: workflow, steps: make(map[bot.DiscordBotEventStepKind]bot.DiscordBotEventStep, len(workflow.Steps))}
	for _, step := range workflow.Steps {
		v.steps[step.Kind] = step
	}
	for _, kind := range []bot.DiscordBotEventStepKind{
		bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost, bot.DiscordBotEventStepKindEngagePicture,
		bot.DiscordBotEventStepKindBudgetApproved, bot.DiscordBotEventStepKindSlides, bot.DiscordBotEventStepKindFoodPickup,
	} {
		if _, ok := v.steps[kind]; !ok {
			return nil, errMissingStep
		}
	}
	return v, nil
}

func (v *view) isDone(kind bot.DiscordBotEventStepKind) bool {
	return v.steps[kind].Status == bot.DiscordBotTaskStatusDone
}

// isShown is whether the step is shown at all. Engage picture added waits for Engage
// post, so it is shown once that is done.
func (v *view) isShown(kind bot.DiscordBotEventStepKind) bool {
	return kind != bot.DiscordBotEventStepKindEngagePicture || v.isDone(bot.DiscordBotEventStepKindEngagePost)
}

// isOpen is whether the step is still to do: shown, not done, and for Slides not marked
// not needed. These are the steps that can be marked done.
func (v *view) isOpen(kind bot.DiscordBotEventStepKind) bool {
	return v.isShown(kind) && !v.isDone(kind) && v.steps[kind].NotNeededAt == nil
}

// ownersText is mentions that ping nobody unless the message names them, or "nobody
// assigned".
func (v *view) ownersText(kind bot.DiscordBotEventStepKind) safetext.SafeText {
	ids := StepOwnerIDs(v.EventWorkflow, kind)
	mentions := make([]safetext.SafeText, len(ids))
	for i, id := range ids {
		mentions[i] = v.r.userMention(id)
	}
	if list, ok := commaList(mentions); ok {
		return list
	}
	return lit("nobody assigned")
}

// pickupText is the pickup time and people, or what is still missing.
func (v *view) pickupText() safetext.SafeText {
	time := lit("time not set")
	if v.PickupTime != nil {
		shown, err := PickupTimeText(lib.DateOnly(v.EventDate), *v.PickupTime, v.Timezone)
		time = join(lit("at "), v.r.note(shown, err))
	}
	return join(time, lit(", "), v.ownersText(bot.DiscordBotEventStepKindFoodPickup))
}

func (v *view) line(kind bot.DiscordBotEventStepKind) safetext.SafeText {
	step := v.steps[kind]
	head := join(stepMark(step), lit(" "), StepName(kind))
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet, bot.DiscordBotEventStepKindEngagePost:
		return join(head, lit(": "), v.ownersText(kind))
	case bot.DiscordBotEventStepKindSlides:
		if step.NotNeededAt != nil {
			return join(head, lit(": not needed"))
		}
		return join(head, lit(": "), v.ownersText(kind))
	case bot.DiscordBotEventStepKindEngagePicture, bot.DiscordBotEventStepKindBudgetApproved:
		if step.Status == bot.DiscordBotTaskStatusDone && step.CompletedBy != nil {
			return join(head, lit(" by "), v.r.userMention(*step.CompletedBy))
		}
		return head
	case bot.DiscordBotEventStepKindFoodPickup:
		return join(head, lit(": "), v.pickupText())
	}
	return head
}

// StepLine is one checklist line for a step, with its mark and its owners.
func StepLine(workflow *bot.EventWorkflow, kind bot.DiscordBotEventStepKind) (safetext.SafeText, error) {
	v, err := newView(workflow)
	if err != nil {
		return safetext.SafeText{}, err
	}
	line := v.line(kind)
	return line, v.r.err
}

// ChecklistLines is the checklist section of an overview: a heading, then one line per
// step shown.
func ChecklistLines(workflow *bot.EventWorkflow) ([]safetext.SafeText, error) {
	v, err := newView(workflow)
	if err != nil {
		return nil, err
	}
	out := []safetext.SafeText{lit("**Checklist**")}
	for _, step := range v.Steps {
		if v.isShown(step.Kind) {
			out = append(out, v.line(step.Kind))
		}
	}
	return out, v.r.err
}

// stepButtonID is the custom ID of one of the overview's buttons. It fails if the ID is
// not an event ID.
func stepButtonID(prefix, eventID string) (string, error) {
	if !uuidPattern.MatchString(eventID) {
		return "", errNotAnEvent
	}
	return prefix + ":" + eventID, nil
}

// StepButtonRows is the buttons for the steps still open, with No slides needed while
// Slides is open, as one row, or no row when all are done. At most five are open at
// once, since Engage picture added waits for Engage post. Anyone can click them: each
// click is checked against the rows when it arrives.
func StepButtonRows(workflow *bot.EventWorkflow) ([]discord.Row, error) {
	v, err := newView(workflow)
	if err != nil {
		return nil, err
	}
	var open []bot.DiscordBotEventStepKind
	for _, kind := range buttonKinds {
		if v.isOpen(kind) {
			open = append(open, kind)
		}
	}
	if len(open) == 0 {
		return nil, nil
	}
	items := make([]discord.Item, 0, len(open)+1)
	for _, kind := range open {
		prefix, _ := StepButtonPrefix(kind)
		id, err := stepButtonID(prefix, workflow.EventID)
		if err != nil {
			return nil, err
		}
		style := discord.ButtonSuccess
		if kind == bot.DiscordBotEventStepKindBudgetApproved {
			style = discord.ButtonPrimary
		}
		button, err := discord.NewButton(discord.ButtonInput{CustomID: id, Label: buttonLabel(kind), Style: style})
		if err != nil {
			return nil, err
		}
		items = append(items, button)
	}
	if v.isOpen(bot.DiscordBotEventStepKindSlides) {
		id, err := stepButtonID(SlidesOffPrefix, workflow.EventID)
		if err != nil {
			return nil, err
		}
		button, err := discord.NewButton(discord.ButtonInput{CustomID: id, Label: plainLit("No slides needed")})
		if err != nil {
			return nil, err
		}
		items = append(items, button)
	}
	row, err := discord.ActionRow(items...)
	if err != nil {
		return nil, err
	}
	return []discord.Row{row}, nil
}
