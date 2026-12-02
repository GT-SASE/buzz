// Package reminders is the bot's daily job: the reminders for open tasks, the event
// workflow reminders and the health check, behind the cron route. It ports
// sites/discord-bot/src/reminders (deleted in P34).
//
// Nothing here decides what to do about a failure from its text. job_runs stores
// whole-number counts and a category:code, and log lines hold fixed text and IDs, so
// task text cannot reach either.
package reminders

import (
	"errors"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Kind is a task reminder's kind, least urgent first: the later a kind appears, the
// more urgent it is.
type Kind string

// The four kinds, in order.
const (
	ThreeDays Kind = "three_days"
	OneDay    Kind = "one_day"
	DueDay    Kind = "due_day"
	Overdue   Kind = "overdue"
)

// Kinds is every kind, least urgent first.
var Kinds = []Kind{ThreeDays, OneDay, DueDay, Overdue}

// State is where a reminder's log row stands.
type State string

// The states of a log row.
const (
	StateClaimed State = "claimed"
	StateSent    State = "sent"
	StateSkipped State = "skipped"
)

const (
	// FunctionMax mirrors the 60 s maxDuration of the function that runs the cron.
	FunctionMax = 60 * time.Second
	// StaleClaim is how old a claim is before the run it belonged to is known to be over.
	StaleClaim = 2 * FunctionMax
	// MaxAttemptsWithPing: a reminder goes out without notifying anyone once this many
	// sends, counting the one about to start, may have reached Discord. A send known to
	// have been refused does not count.
	MaxAttemptsWithPing = 3
	// SlotStartHourUTC is when a schedule slot starts: the first discord-reminders cron
	// in the root vercel.toml, which a test checks. BeginJobRun is given the slot's start.
	SlotStartHourUTC = 15
)

// OpensAtDaysBefore is the number of days before the due date at which each kind
// becomes due.
var OpensAtDaysBefore = map[Kind]int{ThreeDays: 3, OneDay: 1, DueDay: 0, Overdue: -1}

// ErrInvalidClock is a plan asked for with a today or a now that is not real.
var ErrInvalidClock = errors.New("reminders: today and now must be valid")

// SlotStart is the start of the schedule slot this instant falls in.
func SlotStart(now time.Time) time.Time {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), SlotStartHourUTC, 0, 0, 0, time.UTC)
	if today.After(now) {
		return today.AddDate(0, 0, -1)
	}
	return today
}

// SlotToday is the guild's local date that a run plans for: the date in its zone when
// the run's slot began, not when the run itself started. The 15:00 UTC run and the
// 17:00 UTC recovery run of one slot then plan the same day everywhere. Taking each
// run's own date would put the recovery run on the next local day in zones where
// midnight falls between the two, such as Asia/Singapore, and lose that slot's
// reminders. It fails with lib.ErrRange for a zone the runtime does not know.
func SlotToday(now time.Time, timeZone string) (lib.DateOnly, error) {
	return lib.TodayInZone(SlotStart(now), timeZone)
}

// PlanTask is a task as the planner sees it. Dates must come from lib.ParseIsoDate at
// the database read, with any row it refuses left out and logged.
type PlanTask struct {
	ID, EventID string
	DueDate     lib.DateOnly
	Open        bool
	Deleted     bool
}

// PlanEvent is an event as the planner sees it.
type PlanEvent struct {
	ID       string
	ThreadID string // empty when there is none
	Active   bool
	// ThreadStatus is "pending", "active" or "missing".
	ThreadStatus string
	Deleted      bool
	// ForumManaged is false when the event's forum is removed from the managed list or
	// is gone.
	ForumManaged bool
}

// LogRow is one row of a task's reminder log, keyed by task, due date and kind, so
// moving a deadline re-arms its reminders while moving it back finds the history it
// had. A ClaimedAt that is not a real time counts as stale: a duplicate beats a missed
// deadline.
type LogRow struct {
	TaskID    string
	DueDate   lib.DateOnly
	Kind      Kind
	State     State
	ClaimedAt time.Time
}

// PlanInput is what the planner needs of one guild.
type PlanInput struct {
	// Today is today in the guild's zone.
	Today lib.DateOnly
	// Now is the instant claim ages are measured from.
	Now              time.Time
	RemindersEnabled bool
	Events           []PlanEvent
	Tasks            []PlanTask
	Log              []LogRow
}

// Ref is one reminder to send. A kind can go out late after a missed run or a moved
// deadline, so a message states the real due date and days left, worked out from
// DueDate, and never infers them from the kind's name.
type Ref struct {
	TaskID  string
	DueDate lib.DateOnly
	Kind    Kind
}

// EventReminders is the reminders for one event's post.
type EventReminders struct {
	EventID, ThreadID string
	Reminders         []Ref
}

// FreshClaim is a reminder that would go out but for a claim too recent to take over.
type FreshClaim struct {
	EventID string
	Ref     Ref
}

// Plan is what a reminder run should do for one guild.
type Plan struct {
	// Events are the reminders to claim and send, grouped per event.
	Events []EventReminders
	// Skips are kinds a later reminder has replaced, to be recorded as skipped.
	Skips []Ref
	// FreshClaims are reminders that would go out now but for a claim too recent to
	// take over. A run's lock keeps other runs out, so that claim was left by a run that
	// has ended: the reminder has not been dealt with, and the run should not report
	// that all went out.
	FreshClaims []FreshClaim
	// MissingThreadEventIDs are events with a reminder due whose post is known to be
	// gone. Nothing is sent for these until someone links a new post.
	MissingThreadEventIDs []string
	// InvalidTaskIDs are remindable tasks left out because their due date is not a real
	// date, so one bad row cannot stop the run.
	InvalidTaskIDs []string
}

func threadIfRemindable(e PlanEvent) string {
	if e.ForumManaged && !e.Deleted && e.Active && e.ThreadStatus == "active" {
		return e.ThreadID
	}
	return ""
}

func threadMissing(e PlanEvent) bool {
	return e.ForumManaged && !e.Deleted && e.Active && e.ThreadStatus == "missing"
}

type logKey struct {
	task    string
	dueDate lib.DateOnly
	kind    Kind
}

// PlanReminders decides what a reminder run should do. A task only ever sends the
// most urgent kind whose day has arrived, and any earlier kind still open is skipped,
// so a missed run produces one reminder rather than a burst of out-of-date ones.
//
// A kind is open when it has no log row for the task's current due date, or only a
// stale claim. Sent, skipped and freshly claimed kinds are left as they are, and rows
// for any other due date are ignored.
//
// Tasks that cannot be reminded about produce no rows at all. Nothing is used up while
// a forum is unmanaged, so re-adding it resumes under these same rules.
func PlanReminders(in PlanInput) (Plan, error) {
	var plan Plan
	if !in.RemindersEnabled {
		return plan, nil
	}
	// These affect every task, and without them the run would quietly send nothing.
	if _, ok := lib.ParseIsoDate(string(in.Today)); !ok || in.Now.IsZero() {
		return plan, ErrInvalidClock
	}

	events := make(map[string]PlanEvent, len(in.Events))
	for _, e := range in.Events {
		events[e.ID] = e
	}
	log := make(map[logKey]LogRow, len(in.Log))
	for _, row := range in.Log {
		log[logKey{row.TaskID, row.DueDate, row.Kind}] = row
	}
	groups := map[string]*EventReminders{}
	order := []string{}
	missing := map[string]bool{}

	const (
		open       = "open"
		freshClaim = "fresh_claim"
		closed     = "closed"
	)
	claimState := func(task PlanTask, kind Kind) string {
		row, ok := log[logKey{task.ID, task.DueDate, kind}]
		switch {
		case !ok:
			return open
		case row.State != StateClaimed:
			return closed
		case in.Now.Sub(row.ClaimedAt) > StaleClaim:
			return open
		}
		return freshClaim
	}

	for _, task := range in.Tasks {
		event, ok := events[task.EventID]
		if !ok || !task.Open || task.Deleted {
			continue
		}
		threadID := threadIfRemindable(event)
		if threadID == "" && !threadMissing(event) {
			continue
		}
		if _, ok := lib.ParseIsoDate(string(task.DueDate)); !ok {
			if threadID != "" {
				plan.InvalidTaskIDs = append(plan.InvalidTaskIDs, task.ID)
			}
			continue
		}

		daysLeft := lib.DaysBetween(in.Today, task.DueDate)
		var reached []Kind
		for _, kind := range Kinds {
			if daysLeft <= OpensAtDaysBefore[kind] {
				reached = append(reached, kind)
			}
		}
		var mostUrgent Kind
		if len(reached) > 0 {
			mostUrgent = reached[len(reached)-1]
		}

		if threadID == "" {
			if mostUrgent != "" && !missing[event.ID] {
				missing[event.ID] = true
				plan.MissingThreadEventIDs = append(plan.MissingThreadEventIDs, event.ID)
			}
			continue
		}

		for _, kind := range reached {
			state := claimState(task, kind)
			if state == closed {
				continue
			}
			ref := Ref{TaskID: task.ID, DueDate: task.DueDate, Kind: kind}
			if state == freshClaim {
				if kind == mostUrgent {
					plan.FreshClaims = append(plan.FreshClaims, FreshClaim{EventID: event.ID, Ref: ref})
				}
				continue
			}
			if kind != mostUrgent {
				plan.Skips = append(plan.Skips, ref)
				continue
			}
			group, ok := groups[event.ID]
			if !ok {
				group = &EventReminders{EventID: event.ID, ThreadID: threadID}
				groups[event.ID] = group
				order = append(order, event.ID)
			}
			group.Reminders = append(group.Reminders, ref)
		}
	}
	for _, id := range order {
		plan.Events = append(plan.Events, *groups[id])
	}
	return plan, nil
}
