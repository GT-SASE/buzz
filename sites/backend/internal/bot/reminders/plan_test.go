package reminders

import (
	"reflect"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ports: sites/discord-bot/src/reminders/plan.test.ts

const (
	newYork  = "America/New_York"
	today    = lib.DateOnly("2026-11-15")
	taskID   = "task-1"
	eventID  = "event-1"
	threadID = "thread-1"
)

var now = time.Date(2026, 11, 15, 14, 0, 0, 0, time.UTC)

func testEvent(change func(*PlanEvent)) PlanEvent {
	e := PlanEvent{ID: eventID, ThreadID: threadID, Active: true, ThreadStatus: "active", ForumManaged: true}
	if change != nil {
		change(&e)
	}
	return e
}

func testTask(due string, change func(*PlanTask)) PlanTask {
	t := PlanTask{ID: taskID, EventID: eventID, DueDate: lib.DateOnly(due), Open: true}
	if change != nil {
		change(&t)
	}
	return t
}

func row(due string, kind Kind, state State, claimedAt time.Time) LogRow {
	return LogRow{TaskID: taskID, DueDate: lib.DateOnly(due), Kind: kind, State: state, ClaimedAt: claimedAt}
}

var longAgo = time.Date(2026, 11, 1, 14, 0, 0, 0, time.UTC)

func ageAgo(d time.Duration) time.Time { return now.Add(-d) }

func planFor(t *testing.T, change func(*PlanInput)) Plan {
	t.Helper()
	in := PlanInput{Today: today, Now: now, RemindersEnabled: true, Events: []PlanEvent{testEvent(nil)}, Tasks: []PlanTask{testTask(string(today), nil)}}
	if change != nil {
		change(&in)
	}
	plan, err := PlanReminders(in)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// kindsSent are the sends of a single task, flattened.
func kindsSent(p Plan) []Kind {
	var out []Kind
	for _, g := range p.Events {
		for _, r := range g.Reminders {
			out = append(out, r.Kind)
		}
	}
	return out
}

func kindsSkipped(p Plan) []Kind {
	var out []Kind
	for _, r := range p.Skips {
		out = append(out, r.Kind)
	}
	return out
}

func TestReminderWindows(t *testing.T) {
	for _, tc := range []struct {
		name, due string
		sends     []Kind
		skips     []Kind
	}{
		{"4 days before", "2026-11-19", nil, nil},
		{"2 days before, after a missed run", "2026-11-17", []Kind{ThreeDays}, nil},
		{"the due day", "2026-11-15", []Kind{DueDay}, []Kind{ThreeDays, OneDay}},
		{"a year overdue", "2025-11-15", []Kind{Overdue}, []Kind{ThreeDays, OneDay, DueDay}},
	} {
		plan := planFor(t, func(in *PlanInput) { in.Tasks = []PlanTask{testTask(tc.due, nil)} })
		if got := kindsSent(plan); !reflect.DeepEqual(got, tc.sends) {
			t.Errorf("on a task with no history, %s: sent %v, want %v", tc.name, got, tc.sends)
		}
		if got := kindsSkipped(plan); !reflect.DeepEqual(got, tc.skips) {
			t.Errorf("on a task with no history, %s: skipped %v, want %v", tc.name, got, tc.skips)
		}
	}
}

func TestCatchUpAfterAMissedRun(t *testing.T) {
	for _, tc := range []struct {
		name, due string
		log       []LogRow
		sends     []Kind
		skips     []Kind
	}{
		{"one_day and due_day missed, now overdue", "2026-11-10", []LogRow{row("2026-11-10", ThreeDays, StateSent, longAgo)}, []Kind{Overdue}, []Kind{OneDay, DueDay}},
		{"a hole below a sent kind is filled in without sending it", "2026-11-14", []LogRow{row("2026-11-14", Overdue, StateSent, longAgo)}, nil, []Kind{ThreeDays, OneDay, DueDay}},
	} {
		plan := planFor(t, func(in *PlanInput) { in.Tasks, in.Log = []PlanTask{testTask(tc.due, nil)}, tc.log })
		if got := kindsSent(plan); !reflect.DeepEqual(got, tc.sends) {
			t.Errorf("%s: sent %v, want %v", tc.name, got, tc.sends)
		}
		if got := kindsSkipped(plan); !reflect.DeepEqual(got, tc.skips) {
			t.Errorf("%s: skipped %v, want %v", tc.name, got, tc.skips)
		}
	}
}

func TestNothingIsPlannedTwiceHoweverOldTheRow(t *testing.T) {
	due := map[Kind]string{ThreeDays: "2026-11-18", OneDay: "2026-11-16", DueDay: "2026-11-15", Overdue: "2026-11-14"}
	for _, kind := range Kinds {
		first := planFor(t, func(in *PlanInput) { in.Tasks = []PlanTask{testTask(due[kind], nil)} })
		var log []LogRow
		for _, k := range kindsSent(first) {
			log = append(log, row(due[kind], k, StateSent, ageAgo(StaleClaim*1000)))
		}
		for _, k := range kindsSkipped(first) {
			log = append(log, row(due[kind], k, StateSkipped, ageAgo(StaleClaim*1000)))
		}
		if got := kindsSent(first); !reflect.DeepEqual(got, []Kind{kind}) {
			t.Fatalf("%s: first plan sent %v", kind, got)
		}
		again := planFor(t, func(in *PlanInput) { in.Tasks, in.Log = []PlanTask{testTask(due[kind], nil)}, log })
		if !reflect.DeepEqual(again, Plan{}) {
			t.Errorf("%s: the second plan is %+v, want nothing", kind, again)
		}
	}
}

func TestAClaimIsRetriedOnlyOnceItIsStale(t *testing.T) {
	sentWith := func(claimedAt time.Time) []Kind {
		return kindsSent(planFor(t, func(in *PlanInput) { in.Log = []LogRow{row(string(today), DueDay, StateClaimed, claimedAt)} }))
	}
	for name, tc := range map[string]struct {
		claimedAt time.Time
		sends     []Kind
	}{
		"a minute old":           {ageAgo(time.Minute), nil},
		"exactly the limit":      {ageAgo(StaleClaim), nil},
		"dated in the future":    {ageAgo(-StaleClaim * 2), nil},
		"just past the limit":    {ageAgo(StaleClaim + time.Millisecond), []Kind{DueDay}},
		"a time that is no time": {time.Time{}, []Kind{DueDay}},
	} {
		if got := sentWith(tc.claimedAt); !reflect.DeepEqual(got, tc.sends) {
			t.Errorf("a claim %s: sent %v, want %v", name, got, tc.sends)
		}
	}

	plan := planFor(t, func(in *PlanInput) {
		in.Tasks = []PlanTask{testTask("2026-11-16", nil)}
		in.Log = []LogRow{row("2026-11-16", ThreeDays, StateClaimed, ageAgo(StaleClaim+time.Millisecond))}
	})
	if !reflect.DeepEqual(kindsSent(plan), []Kind{OneDay}) || !reflect.DeepEqual(kindsSkipped(plan), []Kind{ThreeDays}) {
		t.Errorf("a stale claim on a kind that was overtaken: sent %v, skipped %v", kindsSent(plan), kindsSkipped(plan))
	}
}

func TestAFreshClaimIsReportedForTheMostUrgentKindOnly(t *testing.T) {
	plan := planFor(t, func(in *PlanInput) {
		in.Tasks = []PlanTask{testTask("2026-11-16", nil)}
		in.Log = []LogRow{row("2026-11-16", OneDay, StateClaimed, ageAgo(time.Minute))}
	})
	want := []FreshClaim{{EventID: eventID, Ref: Ref{TaskID: taskID, DueDate: "2026-11-16", Kind: OneDay}}}
	if !reflect.DeepEqual(plan.FreshClaims, want) || len(plan.Events) != 0 {
		t.Errorf("plan = %+v, want a fresh claim and no send", plan)
	}
}

func TestMalformedDates(t *testing.T) {
	for _, bad := range []string{"2026-02-30", ""} {
		plan := planFor(t, func(in *PlanInput) {
			in.Tasks = []PlanTask{testTask(bad, func(t *PlanTask) { t.ID = "bad" }), testTask(string(today), func(t *PlanTask) { t.ID = "good" })}
		})
		if !reflect.DeepEqual(plan.InvalidTaskIDs, []string{"bad"}) {
			t.Errorf("%q: invalid = %v, want the bad task named", bad, plan.InvalidTaskIDs)
		}
		if want := []EventReminders{{EventID: eventID, ThreadID: threadID, Reminders: []Ref{{TaskID: "good", DueDate: today, Kind: DueDay}}}}; !reflect.DeepEqual(plan.Events, want) {
			t.Errorf("%q: events = %+v, want only the good task planned", bad, plan.Events)
		}
	}
	for name, change := range map[string]func(*PlanInput){
		"a malformed today": func(in *PlanInput) { in.Today = "garbage" },
		"an invalid now":    func(in *PlanInput) { in.Now = time.Time{} },
	} {
		in := PlanInput{Today: today, Now: now, RemindersEnabled: true, Events: []PlanEvent{testEvent(nil)}, Tasks: []PlanTask{testTask(string(today), nil)}}
		change(&in)
		if _, err := PlanReminders(in); err == nil {
			t.Errorf("%s: no error, though it affects every task", name)
		}
	}
}

func TestConditionsThatPlanNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*PlanInput)
	}{
		{"reminders are off", func(in *PlanInput) { in.RemindersEnabled = false }},
		{"the task is done", func(in *PlanInput) { in.Tasks[0].Open = false }},
		{"the task is deleted", func(in *PlanInput) { in.Tasks[0].Deleted = true }},
		{"the event is closed", func(in *PlanInput) { in.Events[0].Active = false }},
		{"the event's thread is not created yet", func(in *PlanInput) { in.Events[0].ThreadStatus, in.Events[0].ThreadID = "pending", "" }},
		{"the event's thread is missing", func(in *PlanInput) { in.Events[0].ThreadStatus = "missing" }},
		{"the forum is not managed", func(in *PlanInput) { in.Events[0].ForumManaged = false }},
		{"the task's event is not in the input", func(in *PlanInput) { in.Events = nil }},
	} {
		plan := planFor(t, func(in *PlanInput) {
			in.Tasks = []PlanTask{testTask("2026-11-14", nil)}
			in.Log = []LogRow{row("2026-11-14", Overdue, StateClaimed, ageAgo(StaleClaim+time.Millisecond))}
			tc.change(in)
		})
		plan.MissingThreadEventIDs = nil
		if !reflect.DeepEqual(plan, Plan{}) {
			t.Errorf("when %s: plan = %+v, want nothing", tc.name, plan)
		}
	}
}

func TestAnEventWhoseThreadIsGoneIsNamedOnceAReminderIsDue(t *testing.T) {
	missing := func(in *PlanInput) { in.Events[0].ThreadStatus = "missing" }
	plan := planFor(t, func(in *PlanInput) {
		missing(in)
		in.Tasks = []PlanTask{testTask(string(today), func(t *PlanTask) { t.ID = "first" }), testTask(string(today), func(t *PlanTask) { t.ID = "second" })}
	})
	if !reflect.DeepEqual(plan.MissingThreadEventIDs, []string{eventID}) {
		t.Errorf("missing = %v, want the event named once", plan.MissingThreadEventIDs)
	}
	far := planFor(t, func(in *PlanInput) { missing(in); in.Tasks = []PlanTask{testTask("2030-01-01", nil)} })
	if len(far.MissingThreadEventIDs) != 0 {
		t.Errorf("a task not yet due named %v", far.MissingThreadEventIDs)
	}
}

// simulate runs the planner at each instant, feeding what it decided back in as log
// rows the way the runner will, so a test can watch a task's whole life.
type dayResult struct {
	today         lib.DateOnly
	sent, skipped []Kind
}

func simulate(t *testing.T, due string, instants []string) []dayResult {
	t.Helper()
	var log []LogRow
	var out []dayResult
	for _, instant := range instants {
		at, err := time.Parse(time.RFC3339, instant)
		if err != nil {
			t.Fatal(err)
		}
		day, err := lib.TodayInZone(at, newYork)
		if err != nil {
			t.Fatal(err)
		}
		plan := planFor(t, func(in *PlanInput) {
			in.Today, in.Now, in.Tasks, in.Log = day, at, []PlanTask{testTask(due, nil)}, log
		})
		for _, g := range plan.Events {
			for _, ref := range g.Reminders {
				log = append(log, LogRow{TaskID: ref.TaskID, DueDate: ref.DueDate, Kind: ref.Kind, State: StateSent, ClaimedAt: at})
			}
		}
		for _, ref := range plan.Skips {
			log = append(log, LogRow{TaskID: ref.TaskID, DueDate: ref.DueDate, Kind: ref.Kind, State: StateSkipped, ClaimedAt: at})
		}
		out = append(out, dayResult{day, kindsSent(plan), kindsSkipped(plan)})
	}
	return out
}

func TestDSTChangesInNewYork(t *testing.T) {
	// A 14:00 UTC cron is 09:00 EST and 10:00 EDT.
	dailyAt1400 := func(from string, days int) []string {
		start, _ := time.Parse(time.RFC3339, from+"T14:00:00Z")
		out := make([]string, days)
		for i := range days {
			out[i] = start.AddDate(0, 0, i).Format(time.RFC3339)
		}
		return out
	}
	for _, tc := range []struct{ name, due, from string }{
		{"spring-forward", "2026-03-08", "2026-03-04"},
		{"fall-back", "2026-11-01", "2026-10-28"},
	} {
		var sent [][]Kind
		for _, d := range simulate(t, tc.due, dailyAt1400(tc.from, 7)) {
			sent = append(sent, d.sent)
		}
		want := [][]Kind{nil, {ThreeDays}, nil, {OneDay}, {DueDay}, {Overdue}, nil}
		if !reflect.DeepEqual(sent, want) {
			t.Errorf("one reminder per day when the deadline is the %s day: %v, want %v", tc.name, sent, want)
		}
	}

	var once [][]Kind
	for _, d := range simulate(t, "2026-11-01", []string{"2026-11-01T05:30:00Z", "2026-11-01T06:30:00Z", "2026-11-01T07:00:00Z"}) {
		once = append(once, d.sent)
	}
	if want := [][]Kind{{DueDay}, nil, nil}; !reflect.DeepEqual(once, want) {
		t.Errorf("runs in both copies of the repeated 1 AM hour: %v, want %v", once, want)
	}

	// 04:30 UTC is 23:30 EST on Mar 7, then 00:30 EDT on Mar 9, so Mar 8 has no run.
	if got, want := simulate(t, "2026-03-08", []string{"2026-03-08T04:30:00Z", "2026-03-09T04:30:00Z"}), []dayResult{
		{"2026-03-07", []Kind{OneDay}, []Kind{ThreeDays}},
		{"2026-03-09", []Kind{Overdue}, []Kind{DueDay}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("a fixed UTC cron that never lands on the short day: %+v, want %+v", got, want)
	}

	// 04:30 UTC is 00:30 EDT on Nov 1, then 23:30 EST on Nov 1.
	if got, want := simulate(t, "2026-11-01", []string{"2026-11-01T04:30:00Z", "2026-11-02T04:30:00Z"}), []dayResult{
		{"2026-11-01", []Kind{DueDay}, []Kind{ThreeDays, OneDay}},
		{"2026-11-01", nil, nil},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("a fixed UTC cron that lands twice on the long day: %+v, want %+v", got, want)
	}
}

func TestSlotToday(t *testing.T) {
	for _, tc := range []struct{ zone, instant, want string }{
		// Midnight in Singapore falls between the crons: 23:00 and then 01:00 there.
		{"Asia/Singapore", "2026-11-10T15:00:00Z", "2026-11-10"},
		{"Asia/Singapore", "2026-11-10T17:00:00Z", "2026-11-10"},
		{"Asia/Singapore", "2026-11-11T02:00:00Z", "2026-11-10"},
		// New York on both clock-change days, at 10:00 or 11:00 there.
		{"America/New_York", "2026-03-08T15:00:00Z", "2026-03-08"},
		{"America/New_York", "2026-11-01T17:00:00Z", "2026-11-01"},
		// In the repeated hour, before the day's slot begins.
		{"America/New_York", "2026-11-01T06:30:00Z", "2026-10-31"},
		{"Pacific/Auckland", "2026-11-04T17:00:00Z", "2026-11-05"},
	} {
		at, _ := time.Parse(time.RFC3339, tc.instant)
		got, err := SlotToday(at, tc.zone)
		if err != nil || string(got) != tc.want {
			t.Errorf("in %s at %s plans for %q (%v), want %s", tc.zone, tc.instant, got, err, tc.want)
		}
	}
	if _, err := SlotToday(now, "Nowhere/Land"); err == nil {
		t.Error("an unknown zone planned for a day")
	}
}

func TestEachSlotStartsAtTheFirstCronsHour(t *testing.T) {
	start := time.Date(2026, 11, 10, SlotStartHourUTC, 0, 0, 0, time.UTC)
	if got := SlotStart(start); !got.Equal(start) {
		t.Errorf("SlotStart at the start = %v", got)
	}
	if got := SlotStart(start.Add(-time.Second)); !got.Equal(start.AddDate(0, 0, -1)) {
		t.Errorf("SlotStart a second before = %v, want the day before", got)
	}
}

// The event countdown and Food pickup reminders.

const (
	day      = lib.DateOnly("2026-11-15")
	saturday = lib.DateOnly("2026-11-14")
)

var stepKinds = []string{"budget_sheet", "engage_post", "engage_picture", "budget_approved", "slides", "food_pickup"}

// candidate is an event in five days with every step open and nobody on any.
func candidate(change func(*bot.EventReminderCandidate)) bot.EventReminderCandidate {
	thread, director := threadID, "300000000000000003"
	e := bot.EventReminderCandidate{
		ID: eventID, GuildID: "300000000000000004", Name: "Spring social", EventDate: "2026-11-20", ThreadID: &thread,
		ThreadStatus: "active", CreatedBy: "300000000000000002", Timezone: newYork, EventsDirectorRoleID: director,
	}
	for _, kind := range stepKinds {
		e.Steps = append(e.Steps, bot.EventStep{Kind: kind, Status: "open"})
	}
	if change != nil {
		change(&e)
	}
	return e
}

func TestKindsDueTodayOnASaturday(t *testing.T) {
	for date, want := range map[string][]EventKind{
		"2026-11-14": {EventToday},
		"2026-11-15": {MarketingSaturday},
		"2026-11-20": {MarketingSaturday},
	} {
		got := KindsDueToday(candidate(func(e *bot.EventReminderCandidate) { e.EventDate = date }), saturday)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("for an event on %s: %v, want %v", date, got, want)
		}
	}
}

func TestTheEngagePicturePingGoesByTheGuildsZoneNotUTC(t *testing.T) {
	for _, tc := range []struct {
		label, today, doneAt string
		want                 []EventKind
	}{
		{"late at night", "2026-11-15", "2026-11-09T03:00:00Z", []EventKind{EngagePictureLate}},
		{"just before midnight, a day earlier", "2026-11-15", "2026-11-08T04:30:00Z", nil},
		{"the night daylight saving ends", "2026-11-08", "2026-11-02T04:30:00Z", []EventKind{EngagePictureLate}},
	} {
		done, _ := time.Parse(time.RFC3339, tc.doneAt)
		e := candidate(func(e *bot.EventReminderCandidate) {
			e.EventDate = "2026-12-31"
			for i := range e.Steps {
				if e.Steps[i].Kind == "engage_post" {
					e.Steps[i].Status, e.Steps[i].CompletedAt = "done", &done
				}
			}
		})
		if got := KindsDueToday(e, lib.DateOnly(tc.today)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("a post done %s: %v, want %v", tc.label, got, tc.want)
		}
	}
}

func TestPlanEventReminders(t *testing.T) {
	plan := func(events ...bot.EventReminderCandidate) EventPlan {
		p, err := PlanEventReminders(day, now, events)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	got := plan(candidate(func(e *bot.EventReminderCandidate) { e.EventDate = string(day) }))
	want := EventPlan{Sends: []PlannedEvent{{Ref: EventRef{EventID: eventID, Kind: EventToday, ReminderDate: day}, ThreadID: threadID}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("today's reminders: %+v, want %+v", got, want)
	}

	if p := plan(candidate(func(e *bot.EventReminderCandidate) {
		e.EventDate, e.ThreadStatus, e.ThreadID = string(day), "missing", nil
	})); !reflect.DeepEqual(p.MissingThreadEventIDs, []string{eventID}) {
		t.Errorf("a gone post with a reminder due: %v, want the event named", p.MissingThreadEventIDs)
	}
	if p := plan(candidate(func(e *bot.EventReminderCandidate) { e.ThreadStatus = "missing" })); len(p.MissingThreadEventIDs) != 0 {
		t.Errorf("a gone post with nothing due: %v", p.MissingThreadEventIDs)
	}
	pending := plan(candidate(func(e *bot.EventReminderCandidate) {
		e.EventDate, e.ThreadStatus, e.ThreadID = string(day), "pending", nil
	}))
	if len(pending.Sends) != 0 || len(pending.MissingThreadEventIDs) != 0 {
		t.Errorf("a post not made yet: %+v, want nothing", pending)
	}

	if _, err := PlanEventReminders("garbage", now, nil); err == nil {
		t.Error("a malformed today planned")
	}
}

func TestEventClaimsAreStaleOrFresh(t *testing.T) {
	claimed := func(at time.Time) EventPlan {
		p, err := PlanEventReminders(day, now, []bot.EventReminderCandidate{candidate(func(e *bot.EventReminderCandidate) {
			e.EventDate = string(day)
			e.Log = []bot.EventReminderLogRow{{Kind: string(EventToday), ReminderDate: string(day), State: "claimed", ClaimedAt: at}}
		})})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := claimed(ageAgo(time.Minute)); len(p.Sends) != 0 || len(p.FreshClaims) != 1 {
		t.Errorf("a fresh claim: %+v, want it reported and not sent", p)
	}
	if p := claimed(ageAgo(StaleClaim + time.Minute)); len(p.Sends) != 1 || len(p.FreshClaims) != 0 {
		t.Errorf("a stale claim: %+v, want it sent again", p)
	}
}
