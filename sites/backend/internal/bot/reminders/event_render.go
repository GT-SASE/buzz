package reminders

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The messages for the event workflow reminders. Stored text reaches a message only
// through SafeText, people and roles are shown only as mentions of their IDs, and the
// only roles ever pinged are the guild's own, from its config row. A role that is not
// set up is named in the message instead, and nobody is pinged for it.
//
// Each reminder is one message. Its size is bounded: an event name of at most 200
// characters, at most 15 people on one step and two roles, which is well inside a
// message.

var (
	errNoPickup = errors.New("reminders: Food pickup is not set up")
	errAllHave  = errors.New("reminders: every step has someone")
	errTooLong  = errors.New("reminders: a reminder is too long for one message")
	errNotSent  = errors.New("reminders: this kind is not sent for this event")
)

// clubRole is one of the roles /setup chooses, as a message names it.
type clubRole struct{ label safetext.SafeText }

var (
	eventsDirectorsRole = clubRole{lit("Events Directors")}
	eventsCommitteeRole = clubRole{lit("Events Committee")}
	marketingRole       = clubRole{lit("Marketing Committee")}
)

// chooseRoleToPingText is said in a message in place of pinging a role that has not
// been chosen.
func chooseRoleToPingText(role clubRole) safetext.SafeText {
	return safetext.Safe(lit("Run /setup to choose the "), role.label, lit(" role, so the next one pings it."))
}

// stepName is the step's name as people know it, such as "Budget Sheet".
func stepName(kind string) safetext.SafeText {
	switch kind {
	case StepBudgetSheet:
		return lit("Budget Sheet")
	case StepEngagePost:
		return lit("Engage post")
	case StepEngagePicture:
		return lit("Engage picture added")
	case "budget_approved":
		return lit("Budget approved")
	case StepSlides:
		return lit("Slides")
	}
	return lit("Food pickup")
}

var pickupTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

// pickupTimeText is a stored pickup time, which is the guild's local time on the
// event's date, as a Discord timestamp that each reader sees in their own zone. The
// instant uses the offset in force on that date, so it is right across a daylight
// saving change. Without a zone this runtime knows it is a 12-hour time such as
// "5:30 PM", and a value that is not a time is shown escaped, so a bad value is visible
// rather than hidden.
func pickupTimeText(eventDate lib.DateOnly, hhmm, timeZone string) safetext.SafeText {
	parts := pickupTime.FindStringSubmatch(hhmm)
	if parts == nil {
		return mustText(safetext.EscapeUserText(hhmm, 0))
	}
	hours, _ := strconv.Atoi(parts[1])
	minutes, _ := strconv.Atoi(parts[2])
	if at, err := lib.InstantInZone(eventDate, hours, minutes, timeZone); err == nil {
		if stamp, err := safetext.DiscordTimestamp(at.UnixMilli(), safetext.StyleShortTime); err == nil {
			return stamp
		}
	}
	half, shown := "AM", hours%12
	if hours >= 12 {
		half = "PM"
	}
	if shown == 0 {
		shown = 12
	}
	return mustText(safetext.EscapeUserText(fmt.Sprintf("%d:%02d %s", shown, minutes, half), 0))
}

// RenderedEvent is an event reminder's message and who it may ping.
type RenderedEvent struct {
	Content        safetext.SafeText
	MentionUserIDs []string
	// MentionRoleIDs are only ever roles from the guild's config row.
	MentionRoleIDs []string
}

func eventName(name string) safetext.SafeText {
	text, err := safetext.TruncateUserText(name, maxEventName)
	if err != nil {
		return lit("(an event with no readable name)")
	}
	return text
}

// RenderEventDay is the event's day relative to today, worked out from the dates and
// never from a kind.
func RenderEventDay(today, eventDate lib.DateOnly) safetext.SafeText {
	days := lib.DaysBetween(today, eventDate)
	t, _ := time.Parse(time.DateOnly, string(eventDate))
	date := mustText(safetext.EscapeUserText(t.Format("Mon, Jan 2"), 0))
	switch days {
	case 0:
		return safetext.Safe(lit("today, "), date)
	case 1:
		return safetext.Safe(lit("tomorrow, "), date)
	}
	return safetext.Safe(lit("on "), date, lit(", in "), number(days), lit(" days"))
}

func mentions(userIDs []string) (safetext.SafeText, error) {
	text := lit("")
	for i, id := range userIDs {
		mention, err := safetext.UserMention(id)
		if err != nil {
			return text, err
		}
		if i == 0 {
			text = mention
		} else {
			text = safetext.Safe(text, lit(" "), mention)
		}
	}
	return text, nil
}

func checked(r RenderedEvent) (RenderedEvent, error) {
	if !safetext.IsWithinLimit(r.Content.String(), safetext.LimitContent) {
		return RenderedEvent{}, errTooLong
	}
	return r, nil
}

// RenderPickup is a Food pickup reminder. It fails if Food pickup is not set up.
func RenderPickup(e bot.EventReminderCandidate, today lib.DateOnly) (RenderedEvent, error) {
	people := pickupPeople(e)
	if people == nil || e.PickupTime == nil {
		return RenderedEvent{}, errNoPickup
	}
	when := pickupTimeText(lib.DateOnly(e.EventDate), *e.PickupTime, e.Timezone)
	who, err := mentions(people)
	if err != nil {
		return RenderedEvent{}, err
	}
	return checked(RenderedEvent{
		Content: safetext.Safe(lit("**Food pickup for "), eventName(e.Name), lit("**\n"), who,
			lit(" you are on food pickup at "), when, lit(", "), RenderEventDay(today, lib.DateOnly(e.EventDate)), lit(".")),
		MentionUserIDs: people,
	})
}

// pinged is a role to ping, with its ID from the guild's config row.
type pinged struct {
	role  clubRole
	bound *string
}

// ping is the text, after a mention of each person and role it pings.
func ping(e bot.EventReminderCandidate, text safetext.SafeText, userIDs []string, roles ...pinged) (RenderedEvent, error) {
	var roleIDs []string
	content := text
	for _, p := range roles {
		if id, ok := lib.UsableRoleID(e.GuildID, p.bound); ok {
			roleIDs = append(roleIDs, id)
		} else {
			content = safetext.Safe(content, lit(" "), chooseRoleToPingText(p.role))
		}
	}
	var who []safetext.SafeText
	for _, id := range userIDs {
		mention, err := safetext.UserMention(id)
		if err != nil {
			return RenderedEvent{}, err
		}
		who = append(who, mention)
	}
	for _, id := range roleIDs {
		mention, err := safetext.RoleMention(id)
		if err != nil {
			return RenderedEvent{}, err
		}
		who = append(who, mention)
	}
	for i := len(who) - 1; i >= 0; i-- {
		content = safetext.Safe(who[i], lit(" "), content)
	}
	return checked(RenderedEvent{Content: content, MentionUserIDs: userIDs, MentionRoleIDs: roleIDs})
}

// pickupGap is what is missing from Food pickup.
func pickupGap(e bot.EventReminderCandidate) safetext.SafeText {
	nobody, noTime := len(assigneesOf(e, StepFoodPickup)) == 0, e.PickupTime == nil
	switch {
	case nobody && noTime:
		return lit("nobody is on it and no time is set")
	case nobody:
		return lit("nobody is on it")
	}
	return lit("no time is set")
}

// RenderEventReminder is the message of a kind for an event. It fails for a kind that
// is not set to go out for this event.
func RenderEventReminder(kind EventKind, e bot.EventReminderCandidate, today lib.DateOnly) (RenderedEvent, error) {
	name := eventName(e.Name)
	when := RenderEventDay(today, lib.DateOnly(e.EventDate))
	directors := pinged{eventsDirectorsRole, &e.EventsDirectorRoleID}
	marketing := pinged{marketingRole, e.MarketingRoleID}
	switch kind {
	case PickupBefore, PickupDay:
		return RenderPickup(e, today)
	case StepsUnassigned:
		steps := unassignedSteps(e)
		if len(steps) == 0 {
			return RenderedEvent{}, errAllHave
		}
		list := stepName(steps[0])
		for _, step := range steps[1:] {
			list = safetext.Safe(list, lit(" or "), stepName(step))
		}
		return ping(e, safetext.Safe(lit("Nobody is on "), list, lit(" for **"), name, lit("**.")), nil, directors)
	case BudgetDue:
		return ping(e, safetext.Safe(lit("Budget Sheet for **"), name, lit("** is due.")), assigneesOf(e, StepBudgetSheet))
	case EngageDue:
		return ping(e, safetext.Safe(lit("Engage post for **"), name, lit("** is due.")), assigneesOf(e, StepEngagePost))
	case BudgetOverdue:
		return ping(e, safetext.Safe(lit("Budget Sheet for **"), name, lit("** is overdue.")), assigneesOf(e, StepBudgetSheet), directors)
	case EngageOverdue:
		return ping(e, safetext.Safe(lit("Engage post for **"), name, lit("** is overdue.")), assigneesOf(e, StepEngagePost), directors)
	case EngagePictureLate:
		return ping(e, safetext.Safe(lit("Engage picture for **"), name, lit("** hasn't been added yet.")), nil, marketing)
	case MarketingWeek, MarketingSaturday:
		return ping(e, safetext.Safe(lit("**"), name, lit("** is "), when, lit(".")), nil, marketing)
	case SlidesUnassigned:
		return ping(e, safetext.Safe(lit("Nobody is on Slides for **"), name, lit("**.")), nil, directors)
	case PickupUnset:
		return ping(e, safetext.Safe(lit("Food pickup for **"), name, lit("** isn't set up: "), pickupGap(e), lit(".")), nil, directors)
	case SlidesDue, SlidesTomorrow:
		return ping(e, safetext.Safe(lit("Slides for **"), name, lit("** are needed for the event "), when, lit(".")), assigneesOf(e, StepSlides))
	case EventToday:
		return ping(e, safetext.Safe(lit("**"), name, lit("** is "), when, lit(".")), nil, directors, pinged{eventsCommitteeRole, e.EventsCommitteeRoleID})
	}
	return RenderedEvent{}, errNotSent
}
