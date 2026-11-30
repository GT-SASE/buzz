package reminders

import (
	"slices"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// EventKind is the kind of an event workflow reminder: a countdown ping before an
// event, or one of the two Food pickup reminders. Each is one message in the event's
// post, claimed under the guild's local date it is for.
type EventKind string

// The kinds. "daily_steps" is no longer sent, and stays for the rows logged under it.
const (
	PickupBefore      EventKind = "pickup_before"
	PickupDay         EventKind = "pickup_day"
	StepsUnassigned   EventKind = "steps_unassigned"
	BudgetDue         EventKind = "budget_due"
	EngageDue         EventKind = "engage_due"
	BudgetOverdue     EventKind = "budget_overdue"
	EngageOverdue     EventKind = "engage_overdue"
	EngagePictureLate EventKind = "engage_picture_late"
	MarketingWeek     EventKind = "marketing_week"
	SlidesUnassigned  EventKind = "slides_unassigned"
	PickupUnset       EventKind = "pickup_unset"
	MarketingSaturday EventKind = "marketing_saturday"
	SlidesDue         EventKind = "slides_due"
	SlidesTomorrow    EventKind = "slides_tomorrow"
	EventToday        EventKind = "event_today"
	DailySteps        EventKind = "daily_steps"
)

// The step kinds of an event.
const (
	StepBudgetSheet   = "budget_sheet"
	StepEngagePost    = "engage_post"
	StepEngagePicture = "engage_picture"
	StepSlides        = "slides"
	StepFoodPickup    = "food_pickup"
)

// EventRef names one event reminder.
type EventRef struct {
	EventID      string
	Kind         EventKind
	ReminderDate lib.DateOnly
}

// PlannedEvent is a reminder to claim and send, and the post to send it to.
type PlannedEvent struct {
	Ref      EventRef
	ThreadID string
}

// EventPlan is what the event reminder run does for one guild. Unlike task reminders,
// nothing here goes out late: each ping is only worth sending on its own day, so one
// whose day has passed is never sent, even for an event made after it.
type EventPlan struct {
	// Sends are the reminders to claim and send today, soonest event first.
	Sends []PlannedEvent
	// Skips are stale claims on reminders that will not go out, to be recorded as
	// skipped: an earlier day's, one whose condition no longer holds, or any on an event
	// with no post.
	Skips []EventRef
	// FreshClaims are reminders due today held by a claim too recent to take over.
	FreshClaims []EventRef
	// MissingThreadEventIDs are events with a reminder due whose post is known to be gone.
	MissingThreadEventIDs []string
}

func stepOf(e bot.EventReminderCandidate, kind string) *bot.EventStep {
	i := slices.IndexFunc(e.Steps, func(s bot.EventStep) bool { return s.Kind == kind })
	if i < 0 {
		return nil
	}
	return &e.Steps[i]
}

func stepDone(e bot.EventReminderCandidate, kind string) bool {
	s := stepOf(e, kind)
	return s != nil && s.Status == "done"
}

// assigneesOf are the distinct people on a step, in the order they were assigned.
func assigneesOf(e bot.EventReminderCandidate, kind string) []string {
	var out []string
	for _, a := range e.Assignees {
		if a.Kind == kind && !slices.Contains(out, a.UserID) {
			out = append(out, a.UserID)
		}
	}
	return out
}

// pickupPeople are the people on Food pickup, or nil if it is not set up.
func pickupPeople(e bot.EventReminderCandidate) []string {
	people := assigneesOf(e, StepFoodPickup)
	if stepDone(e, StepFoodPickup) && e.PickupTime != nil && len(people) > 0 {
		return people
	}
	return nil
}

// unassignedSteps are Budget Sheet and Engage post, where they are open and nobody is
// on them.
func unassignedSteps(e bot.EventReminderCandidate) []string {
	var out []string
	for _, kind := range []string{StepBudgetSheet, StepEngagePost} {
		if !stepDone(e, kind) && len(assigneesOf(e, kind)) == 0 {
			out = append(out, kind)
		}
	}
	return out
}

// slidesWanted is whether Slides still needs doing: open and not marked not needed.
func slidesWanted(e bot.EventReminderCandidate) bool {
	s := stepOf(e, StepSlides)
	return s != nil && s.Status != "done" && !s.NotNeeded
}

// daysAfterSaturday is the days from the Saturday before the event to the event: 1 for
// Sunday, 0 for Saturday.
func daysAfterSaturday(eventDate lib.DateOnly) int {
	t, _ := time.Parse(time.DateOnly, string(eventDate))
	return (int(t.Weekday()) + 1) % 7
}

// engagePictureLate is whether today is a week after Engage post was done, in the
// guild's zone, with no picture yet.
func engagePictureLate(e bot.EventReminderCandidate, today lib.DateOnly) bool {
	engage := stepOf(e, StepEngagePost)
	if engage == nil || engage.Status != "done" || engage.CompletedAt == nil || stepDone(e, StepEngagePicture) {
		return false
	}
	doneOn, err := lib.TodayInZone(*engage.CompletedAt, e.Timezone)
	return err == nil && lib.DaysBetween(doneOn, today) == 7
}

// pickupReminderDaysBefore is how many days before the event the first Food pickup
// reminder goes out.
const pickupReminderDaysBefore = 2

// KindsDueToday are the kinds that go out today for this event, before looking at the log.
func KindsDueToday(e bot.EventReminderCandidate, today lib.DateOnly) []EventKind {
	eventDate := lib.DateOnly(e.EventDate)
	daysLeft := lib.DaysBetween(today, eventDate)
	if daysLeft < 0 {
		// Dated a week after Engage post, which can fall after the event.
		if engagePictureLate(e, today) {
			return []EventKind{EngagePictureLate}
		}
		return nil
	}
	budgetOpen, engageOpen := !stepDone(e, StepBudgetSheet), !stepDone(e, StepEngagePost)
	budgetPeople, engagePeople := len(assigneesOf(e, StepBudgetSheet)), len(assigneesOf(e, StepEngagePost))
	slidesPeople := len(assigneesOf(e, StepSlides))
	saturday := daysAfterSaturday(eventDate)
	due := []struct {
		kind EventKind
		send bool
	}{
		{StepsUnassigned, daysLeft == 35 && len(unassignedSteps(e)) > 0},
		{BudgetDue, daysLeft == 28 && budgetOpen && budgetPeople > 0},
		{EngageDue, daysLeft == 28 && engageOpen && engagePeople > 0},
		{BudgetOverdue, daysLeft == 21 && budgetOpen},
		{EngageOverdue, daysLeft == 21 && engageOpen},
		{EngagePictureLate, engagePictureLate(e, today)},
		{MarketingWeek, daysLeft == 7},
		{SlidesUnassigned, daysLeft == 7 && slidesWanted(e) && slidesPeople == 0},
		{PickupUnset, daysLeft == 7 && (e.PickupTime == nil || len(assigneesOf(e, StepFoodPickup)) == 0)},
		{MarketingSaturday, saturday != 0 && daysLeft == saturday},
		{SlidesDue, daysLeft == 2 && slidesWanted(e) && slidesPeople > 0},
		{SlidesTomorrow, daysLeft == 1 && slidesWanted(e) && slidesPeople > 0},
		{PickupBefore, daysLeft == pickupReminderDaysBefore && pickupPeople(e) != nil},
		{PickupDay, daysLeft == 0 && pickupPeople(e) != nil},
		{EventToday, daysLeft == 0},
	}
	var kinds []EventKind
	for _, d := range due {
		if d.send {
			kinds = append(kinds, d.kind)
		}
	}
	return kinds
}

// PlanEventReminders decides what an event reminder run does for one guild. A reminder
// is open when it has no log row for today, or only a stale claim. Sent and skipped
// rows are left alone, and a fresh claim is reported so the run does not call itself
// complete.
func PlanEventReminders(today lib.DateOnly, now time.Time, events []bot.EventReminderCandidate) (EventPlan, error) {
	var plan EventPlan
	if _, ok := lib.ParseIsoDate(string(today)); !ok || now.IsZero() {
		return plan, ErrInvalidClock
	}
	isStale := func(claimedAt time.Time) bool { return now.Sub(claimedAt) > StaleClaim }

	for _, event := range events {
		due := KindsDueToday(event, today)
		threadID := ""
		if event.ThreadStatus == "active" && event.ThreadID != nil {
			threadID = *event.ThreadID
		}
		if threadID == "" {
			if event.ThreadStatus == "missing" && len(due) > 0 {
				plan.MissingThreadEventIDs = append(plan.MissingThreadEventIDs, event.ID)
			}
			// With no post, nothing claimed can go out, and none of these is sent late.
			for _, entry := range event.Log {
				if entry.State == "claimed" && isStale(entry.ClaimedAt) {
					plan.Skips = append(plan.Skips, EventRef{event.ID, EventKind(entry.Kind), lib.DateOnly(entry.ReminderDate)})
				}
			}
			continue
		}
		for _, kind := range due {
			ref := EventRef{event.ID, kind, today}
			i := slices.IndexFunc(event.Log, func(e bot.EventReminderLogRow) bool {
				return e.Kind == string(kind) && lib.DateOnly(e.ReminderDate) == today
			})
			switch {
			case i < 0:
				plan.Sends = append(plan.Sends, PlannedEvent{ref, threadID})
			case event.Log[i].State == "claimed" && isStale(event.Log[i].ClaimedAt):
				plan.Sends = append(plan.Sends, PlannedEvent{ref, threadID})
			case event.Log[i].State == "claimed":
				plan.FreshClaims = append(plan.FreshClaims, ref)
			}
		}
		// A stale claim on anything not going out today: an earlier day's, or today's for
		// a ping whose condition no longer holds.
		for _, entry := range event.Log {
			sending := lib.DateOnly(entry.ReminderDate) == today && slices.Contains(due, EventKind(entry.Kind))
			if entry.State == "claimed" && !sending && isStale(entry.ClaimedAt) {
				plan.Skips = append(plan.Skips, EventRef{event.ID, EventKind(entry.Kind), lib.DateOnly(entry.ReminderDate)})
			}
		}
	}
	return plan, nil
}
