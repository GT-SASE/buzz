package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Ports of the event workflow cases of test/db/access-layer.test.ts,
// test/db/event-workflow-commands.test.ts, test/db/history-and-rules.test.ts and the
// db-concurrency suites that reach the database. The overview and the buttons are drawn
// by the handlers, which test them.

const (
	budgetSheet    = DiscordBotEventStepKindBudgetSheet
	engagePost     = DiscordBotEventStepKindEngagePost
	engagePicture  = DiscordBotEventStepKindEngagePicture
	budgetApproved = DiscordBotEventStepKindBudgetApproved
	slides         = DiscordBotEventStepKindSlides
	foodPickup     = DiscordBotEventStepKindFoodPickup
)

// stepWorld is a store, its database and one guild, and the calls a test makes on them.
type stepWorld struct {
	t   *testing.T
	s   *Store
	b   *testdb.Bot
	g   guild
	ctx context.Context
}

func newStepWorld(t *testing.T) *stepWorld {
	t.Helper()
	s, b := newStore(t)
	return &stepWorld{t: t, s: s, b: b, g: insertGuild(t, s), ctx: context.Background()}
}

func (w *stepWorld) ref(eventID string, kind DiscordBotEventStepKind) StepRef {
	return StepRef{GuildID: w.g.GuildID, EventID: eventID, Kind: kind}
}

// assign puts a member on a step as the officer role, which is only an ID the row keeps.
func (w *stepWorld) assign(eventID string, kind DiscordBotEventStepKind, userID string) (AssignResult, error) {
	return w.s.AssignEventStep(w.ctx, w.ref(eventID, kind), userID, w.g.OfficerRoleID)
}

func (w *stepWorld) mustAssign(eventID string, kind DiscordBotEventStepKind, userID string) AssignResult {
	w.t.Helper()
	result, err := w.assign(eventID, kind, userID)
	noError(w.t, err)
	return result
}

func (w *stepWorld) complete(eventID string, kind DiscordBotEventStepKind, actorID string) (bool, error) {
	return w.s.CompleteEventStep(w.ctx, w.ref(eventID, kind), actorID)
}

func (w *stepWorld) mustComplete(eventID string, kind DiscordBotEventStepKind) bool {
	w.t.Helper()
	done, err := w.complete(eventID, kind, fakeID())
	noError(w.t, err)
	return done
}

func (w *stepWorld) workflow(eventID string) *EventWorkflow {
	w.t.Helper()
	got, err := w.s.GetEventWorkflow(w.ctx, w.g.GuildID, eventID)
	noError(w.t, err)
	if got == nil {
		w.t.Fatalf("no workflow for event %s", eventID)
	}
	return got
}

func (w *stepWorld) step(eventID string, kind DiscordBotEventStepKind) DiscordBotEventStep {
	w.t.Helper()
	for _, step := range w.workflow(eventID).Steps {
		if step.Kind == kind {
			return step
		}
	}
	w.t.Fatalf("no %s step", kind)
	return DiscordBotEventStep{}
}

func (w *stepWorld) close(eventID string) {
	w.t.Helper()
	_, err := w.s.CloseEvent(w.ctx, w.g.GuildID, eventID)
	noError(w.t, err)
}

// datedEvent is an event on a date of its own, with a step of every kind.
func datedEvent(t testing.TB, b *testdb.Bot, g guild, date string) string {
	t.Helper()
	id := query(t, b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
		VALUES ($1, $2, 'Workflow', $3, $4) RETURNING id::text AS id`, g.GuildID, g.ChannelID, date, fakeID())[0]["id"].(string)
	exec(t, b, `INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
		SELECT $1::uuid, $2::discord_bot.discord_id, kind FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind`, id, g.GuildID)
	return id
}

func wantCategory(t testing.TB, err error, category Category) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got.Category != category {
		t.Fatalf("got %v, want %s", err, category)
	}
}

// ports: test/db/access-layer.test.ts describe("the event workflow") describe("assignments")
func TestEventStepAssignments(t *testing.T) {
	t.Parallel()
	w := newStepWorld(t)

	// ports: test/db/access-layer.test.ts the event workflow assignments adds a person once, and takes them off again without losing the row
	t.Run("adds a person once, and takes them off again without losing the row", func(t *testing.T) {
		t.Parallel()
		eventID, user := insertEvent(t, w.b, w.g), fakeID()
		if got := w.mustAssign(eventID, budgetSheet, user); got != Added {
			t.Fatalf("first assign %s", got)
		}
		if got := w.mustAssign(eventID, budgetSheet, user); got != AlreadyOn {
			t.Fatalf("second assign %s", got)
		}
		remove := func() bool {
			removed, err := w.s.UnassignEventStep(w.ctx, w.ref(eventID, budgetSheet), user, w.g.AdminRoleID)
			noError(t, err)
			return removed
		}
		if !remove() || remove() {
			t.Fatal("a person is removed once")
		}
		if got := w.workflow(eventID).Assignees; len(got) != 0 {
			t.Fatalf("assignees %v", got)
		}
		rows := query(t, w.b, `SELECT removed_by, removed_at IS NOT NULL AS removed FROM discord_bot.event_step_assignees WHERE event_id = $1`, eventID)
		if len(rows) != 1 || rows[0]["removed_by"] != w.g.AdminRoleID || rows[0]["removed"] != true {
			t.Fatalf("assignment rows %v", rows)
		}
		// A removed person can be put back on.
		if got := w.mustAssign(eventID, budgetSheet, user); got != Added {
			t.Fatalf("assign again %s", got)
		}
	})

	// ports: test/db/access-layer.test.ts the event workflow assignments stops %s at %i people, leaving %s its own limit
	for _, c := range []struct {
		kind, other DiscordBotEventStepKind
		limit       int
	}{
		{budgetSheet, engagePost, MaxAssigneesPerStep},
		{foodPickup, budgetSheet, MaxFoodPickupAssignees},
	} {
		t.Run(fmt.Sprintf("stops %s at %d people, leaving %s its own limit", c.kind, c.limit, c.other), func(t *testing.T) {
			t.Parallel()
			eventID := insertEvent(t, w.b, w.g)
			for range c.limit {
				if got := w.mustAssign(eventID, c.kind, fakeID()); got != Added {
					t.Fatalf("assign %s", got)
				}
			}
			_, err := w.assign(eventID, c.kind, fakeID())
			wantError(t, err, StepAssigneeLimit, "CF431")
			if got := len(w.workflow(eventID).Assignees); got != c.limit {
				t.Fatalf("%d assignees, want %d", got, c.limit)
			}
			if got := w.mustAssign(eventID, c.other, fakeID()); got != Added {
				t.Fatalf("the other step: %s", got)
			}
		})
	}

	// ports: test/db/access-layer.test.ts the event workflow assignments refuses a closed event, and treats a deleted or foreign one as unknown
	t.Run("refuses a closed event, and treats a deleted or foreign one as unknown", func(t *testing.T) {
		t.Parallel()
		closed := insertEvent(t, w.b, w.g)
		w.close(closed)
		_, err := w.assign(closed, budgetSheet, fakeID())
		wantError(t, err, ParentUnavailable, "CF410")
		_, err = w.complete(closed, engagePost, fakeID())
		wantError(t, err, ParentUnavailable, "CF410")

		deleted := insertEvent(t, w.b, w.g)
		_, err = w.s.SoftDeleteEvent(w.ctx, w.g.GuildID, deleted)
		noError(t, err)
		foreign := insertEvent(t, w.b, insertGuild(t, w.s))
		for _, eventID := range []string{deleted, foreign, unknownID} {
			_, err := w.assign(eventID, budgetSheet, fakeID())
			wantError(t, err, NotFound, "")
		}
		_, err = w.complete(unknownID, engagePost, fakeID())
		wantError(t, err, NotFound, "")
	})

	// ports: test/db/event-workflow-commands.test.ts /event assign and unassign puts a member on Budget Sheet; the pings are the handler's
	t.Run("keeps who put a person on a step, and the history of taking them off", func(t *testing.T) {
		t.Parallel()
		eventID, user := insertEvent(t, w.b, w.g), fakeID()
		w.mustAssign(eventID, budgetSheet, user)
		assignmentID := query(t, w.b, "SELECT id::text AS id FROM discord_bot.event_step_assignees WHERE event_id = $1", eventID)[0]["id"].(string)
		if got := w.workflow(eventID).Assignees; len(got) != 1 || got[0].UserID != user || got[0].AssignedBy != w.g.OfficerRoleID || got[0].Kind != budgetSheet {
			t.Fatalf("assignees %+v", got)
		}
		_, err := w.s.UnassignEventStep(w.ctx, w.ref(eventID, budgetSheet), user, user)
		noError(t, err)
		// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it: event_step_assignees
		history := query(t, w.b, `SELECT old_row->>'removed_at' AS removed_at FROM discord_bot.row_versions
			WHERE source_table = 'event_step_assignees' AND row_id = $1`, assignmentID)
		if len(history) != 1 || history[0]["removed_at"] != nil {
			t.Fatalf("history %v", history)
		}
	})

	// ports: test/db/event-workflow-commands.test.ts the event workflow functions refuses to assign Budget approved, complete Food pickup, reopen Food pickup
	t.Run("refuses the writes a step has no use for: 22023", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		_, err := w.assign(eventID, budgetApproved, fakeID())
		wantError(t, err, Constraint, "22023")
		_, err = w.complete(eventID, foodPickup, fakeID())
		wantError(t, err, Constraint, "22023")
		_, err = w.s.ReopenEventStep(w.ctx, w.ref(eventID, foodPickup))
		wantError(t, err, Constraint, "22023")
		_, err = w.s.ClaimStepHandoff(w.ctx, w.ref(eventID, foodPickup))
		wantError(t, err, Constraint, "22023")
		// Engage picture added is marked by a role: the table refuses a person on it.
		_, err = w.assign(eventID, engagePicture, fakeID())
		wantError(t, err, Constraint, "23514")
		_, err = w.assign(eventID, "nonsense", fakeID())
		wantError(t, err, InvalidInput, "")
	})
}

// ports: test/db/access-layer.test.ts describe("the event workflow")
func TestEventStepWrites(t *testing.T) {
	t.Parallel()
	w := newStepWorld(t)

	// ports: test/db/access-layer.test.ts the event workflow completes a step once, and hands it off exactly once
	t.Run("completes a step once, and hands it off exactly once", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		ref := w.ref(eventID, budgetSheet)
		claim := func() bool {
			got, err := w.s.ClaimStepHandoff(w.ctx, ref)
			noError(t, err)
			return got
		}
		markSent := func() bool {
			got, err := w.s.MarkStepHandoffSent(w.ctx, ref)
			noError(t, err)
			return got
		}
		if claim() {
			t.Fatal("an open step has no hand-off")
		}
		actor := fakeID()
		for i, want := range []bool{true, false} {
			done, err := w.complete(eventID, budgetSheet, actor)
			noError(t, err)
			if done != want {
				t.Fatalf("complete %d: %v", i, done)
			}
		}
		if step := w.step(eventID, budgetSheet); step.Status != DiscordBotTaskStatusDone || step.CompletedBy == nil || *step.CompletedBy != actor {
			t.Fatalf("step %+v", step)
		}

		if markSent() {
			t.Fatal("an unclaimed hand-off cannot be recorded")
		}
		won := 0
		for _, r := range together(5, func(int) (bool, error) { return w.s.ClaimStepHandoff(w.ctx, ref) }) {
			noError(t, r.err)
			if r.value {
				won++
			}
		}
		if won != 1 {
			t.Fatalf("%d callers won the hand-off", won)
		}
		if !markSent() || markSent() || claim() {
			t.Fatal("the hand-off is recorded once and never claimed again")
		}
	})

	// ports: test/db/access-layer.test.ts the event workflow takes Engage picture added only after Engage post, and undoes both with the post
	t.Run("takes Engage picture added only after Engage post, and undoes both with the post", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		_, err := w.complete(eventID, engagePicture, fakeID())
		wantError(t, err, StepNotReady, "CF425")
		ref := w.ref(eventID, engagePost)
		if !w.mustComplete(eventID, engagePost) {
			t.Fatal("Engage post is done by this call")
		}
		if got, err := w.s.ClaimStepHandoff(w.ctx, ref); err != nil || !got {
			t.Fatalf("claim %v, %v", got, err)
		}
		if got, err := w.s.MarkStepHandoffSent(w.ctx, ref); err != nil || !got {
			t.Fatalf("sent %v, %v", got, err)
		}
		if !w.mustComplete(eventID, engagePicture) {
			t.Fatal("Engage picture added is done by this call")
		}

		for i, want := range []bool{true, false} {
			reopened, err := w.s.ReopenEventStep(w.ctx, ref)
			noError(t, err)
			if reopened != want {
				t.Fatalf("reopen %d: %v", i, reopened)
			}
		}
		for _, kind := range []DiscordBotEventStepKind{engagePost, engagePicture} {
			if step := w.step(eventID, kind); step.Status != DiscordBotTaskStatusOpen || step.CompletedAt != nil || step.CompletedBy != nil ||
				step.HandoffClaimedAt != nil || step.HandoffSentAt != nil {
				t.Fatalf("%s is not open again: %+v", kind, step)
			}
		}
		_, err = w.complete(eventID, engagePicture, fakeID())
		wantCategory(t, err, StepNotReady)

		// Done again, it is owed its message again.
		if !w.mustComplete(eventID, engagePost) {
			t.Fatal("Engage post is done again")
		}
		if got, err := w.s.ClaimStepHandoff(w.ctx, ref); err != nil || !got {
			t.Fatalf("claim again %v, %v", got, err)
		}
	})

	// ports: test/db/access-layer.test.ts the event workflow refuses an undo or Slides change on a closed event, and treats a foreign one as unknown
	t.Run("refuses an undo or Slides change on a closed event, and treats a foreign one as unknown", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		w.mustComplete(eventID, budgetSheet)
		w.close(eventID)
		_, err := w.s.ReopenEventStep(w.ctx, w.ref(eventID, budgetSheet))
		wantError(t, err, ParentUnavailable, "CF410")
		_, err = w.s.SetSlidesNotNeeded(w.ctx, w.g.GuildID, eventID, true, w.g.OfficerRoleID)
		wantError(t, err, ParentUnavailable, "CF410")
		if got := w.step(eventID, budgetSheet).Status; got != DiscordBotTaskStatusDone {
			t.Fatalf("a closed event's step is %s", got)
		}

		foreign := insertEvent(t, w.b, insertGuild(t, w.s))
		_, err = w.s.ReopenEventStep(w.ctx, w.ref(foreign, budgetSheet))
		wantError(t, err, NotFound, "")
		_, err = w.s.SetSlidesNotNeeded(w.ctx, w.g.GuildID, foreign, true, w.g.OfficerRoleID)
		wantError(t, err, NotFound, "")
	})

	// ports: test/db/history-and-rules.test.ts what the bot's calls refuse or count: refuses a step's hand-off on a closed event: CF410
	t.Run("refuses a step's hand-off on a closed event", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		w.mustComplete(eventID, budgetSheet)
		w.close(eventID)
		_, err := w.s.ClaimStepHandoff(w.ctx, w.ref(eventID, budgetSheet))
		wantError(t, err, ParentUnavailable, "CF410")
	})

	// ports: test/db/event-workflow-commands.test.ts /event undo undoes No slides needed; the overview's buttons Slides not needed, and assigning undoes it
	t.Run("marks Slides not needed, undoes that, and a person put on it undoes it too", func(t *testing.T) {
		t.Parallel()
		eventID, officer := insertEvent(t, w.b, w.g), fakeID()
		set := func(notNeeded bool) bool {
			t.Helper()
			changed, err := w.s.SetSlidesNotNeeded(w.ctx, w.g.GuildID, eventID, notNeeded, officer)
			noError(t, err)
			return changed
		}
		if set(false) {
			t.Fatal("undoing what was never done changes nothing")
		}
		if !set(true) || set(true) {
			t.Fatal("Slides is marked not needed once")
		}
		if step := w.step(eventID, slides); step.NotNeededAt == nil || step.NotNeededBy == nil || *step.NotNeededBy != officer || step.Status != DiscordBotTaskStatusOpen {
			t.Fatalf("slides %+v", step)
		}
		if !set(false) || set(false) {
			t.Fatal("not needed is undone once")
		}
		set(true)
		if got := w.mustAssign(eventID, slides, fakeID()); got != NeededAgain {
			t.Fatalf("assign on Slides marked not needed: %s", got)
		}
		if w.step(eventID, slides).NotNeededAt != nil {
			t.Fatal("Slides is still marked not needed")
		}
		// A step that is done is not marked not needed.
		w.mustComplete(eventID, slides)
		if set(true) {
			t.Fatal("a done Slides cannot be marked not needed")
		}
	})

	// ports: test/db/event-workflow-commands.test.ts the overview's buttons lets an officer finish Engage post with nobody assigned
	t.Run("completing Slides clears not needed", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		_, err := w.s.SetSlidesNotNeeded(w.ctx, w.g.GuildID, eventID, true, fakeID())
		noError(t, err)
		w.mustComplete(eventID, slides)
		if step := w.step(eventID, slides); step.Status != DiscordBotTaskStatusDone || step.NotNeededAt != nil || step.NotNeededBy != nil {
			t.Fatalf("slides %+v", step)
		}
	})

	// ports: test/db/access-layer.test.ts the event workflow marks Food pickup done once it has a time and a person, and reopens it with no one on it
	t.Run("marks Food pickup done once it has a time and a person, and reopens it with no one on it", func(t *testing.T) {
		t.Parallel()
		eventID, actor := insertEvent(t, w.b, w.g), fakeID()
		setTime := func(pickupTime string) bool {
			t.Helper()
			done, err := w.s.SetEventPickupTime(w.ctx, w.g.GuildID, eventID, pickupTime, actor)
			noError(t, err)
			return done
		}
		// The budget need not be approved first.
		if setTime("17:30") {
			t.Fatal("a time with nobody on it is not done")
		}
		user := fakeID()
		w.mustAssign(eventID, foodPickup, user)
		current := w.workflow(eventID)
		if current.PickupTime == nil || *current.PickupTime != "17:30" {
			t.Fatalf("pickup time %v", current.PickupTime)
		}
		step := w.step(eventID, foodPickup)
		if step.Status != DiscordBotTaskStatusDone || step.CompletedBy == nil || *step.CompletedBy != w.g.OfficerRoleID || step.CompletedAt == nil {
			t.Fatalf("Food pickup %+v", step)
		}

		// Done stays done, with the first person and instant who finished it.
		if !setTime("09:05") {
			t.Fatal("a new time with a person on it is done")
		}
		if again := w.step(eventID, foodPickup); again.CompletedBy == nil || *again.CompletedBy != w.g.OfficerRoleID || !again.CompletedAt.Equal(*step.CompletedAt) {
			t.Fatalf("the finisher changed: %+v", again)
		}
		_, err := w.s.UnassignEventStep(w.ctx, w.ref(eventID, foodPickup), user, actor)
		noError(t, err)
		current = w.workflow(eventID)
		if current.PickupTime == nil || *current.PickupTime != "09:05" {
			t.Fatalf("pickup time %v", current.PickupTime)
		}
		if reopened := w.step(eventID, foodPickup); reopened.Status != DiscordBotTaskStatusOpen || reopened.CompletedAt != nil || reopened.CompletedBy != nil {
			t.Fatalf("Food pickup %+v", reopened)
		}
	})

	// ports: test/db/event-workflow-commands.test.ts describe("/event pickup") refuses a time it can't read
	t.Run("refuses a pickup time it cannot read, before any query", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		for _, bad := range []string{"", "5pm", "24:00", "12:60", "1:30", "12:30:00", " 12:30"} {
			_, err := w.s.SetEventPickupTime(w.ctx, w.g.GuildID, eventID, bad, fakeID())
			wantError(t, err, InvalidInput, "")
		}
		if w.workflow(eventID).PickupTime != nil {
			t.Fatal("a refused time was stored")
		}
	})

	// ports: test/db/event-workflow-commands.test.ts the event workflow functions cannot be steered to another guild's event by its ID alone
	t.Run("cannot be steered to another guild's event by its ID alone", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		other := insertGuild(t, w.s)
		actor := fakeID()
		ref := StepRef{GuildID: other.GuildID, EventID: eventID, Kind: budgetSheet}
		_, err := w.s.AssignEventStep(w.ctx, ref, actor, actor)
		wantError(t, err, NotFound, "")
		_, err = w.s.CompleteEventStep(w.ctx, ref, actor)
		wantError(t, err, NotFound, "")
		_, err = w.s.SetEventPickupTime(w.ctx, other.GuildID, eventID, "12:00", actor)
		wantError(t, err, NotFound, "")
		claimed, err := w.s.ClaimStepHandoff(w.ctx, ref)
		noError(t, err)
		if claimed {
			t.Fatal("claimed a hand-off in another guild")
		}
		if got, err := w.s.GetEventWorkflow(w.ctx, other.GuildID, eventID); err != nil || got != nil {
			t.Fatalf("read another guild's workflow: %v, %v", got, err)
		}
	})

	// ports: test/db/history-and-rules.test.ts one history row for each change, whoever writes it: event_steps
	t.Run("keeps the old row of a step it completes", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		w.mustComplete(eventID, budgetSheet)
		history := query(t, w.b, `SELECT old_row->>'status' AS status, old_row->>'completed_by' AS completed_by FROM discord_bot.row_versions
			WHERE source_table = 'event_steps' AND row_id = $1`, eventID+":budget_sheet")
		if len(history) != 1 || history[0]["status"] != "open" || history[0]["completed_by"] != nil {
			t.Fatalf("history %v", history)
		}
	})
}

// ports: test/db/access-layer.test.ts describe("the event workflow"): lists a member's open steps and upcoming pickups for /mytasks
func TestListOpenStepsForUser(t *testing.T) {
	t.Parallel()
	w := newStepWorld(t)
	user := fakeID()
	upcoming := insertEvent(t, w.b, w.g)
	past := datedEvent(t, w.b, w.g, "2030-01-05")
	closed := insertEvent(t, w.b, w.g)
	w.mustAssign(upcoming, budgetSheet, user)
	w.mustAssign(upcoming, engagePost, user)
	if done, err := w.complete(upcoming, engagePost, user); err != nil || !done {
		t.Fatalf("complete %v, %v", done, err)
	}
	w.mustComplete(upcoming, budgetApproved)
	w.mustAssign(upcoming, foodPickup, user)
	w.mustComplete(past, budgetApproved)
	w.mustAssign(past, foodPickup, user)
	w.mustAssign(past, budgetSheet, user)
	w.mustAssign(closed, budgetSheet, user)
	w.close(closed)

	list, err := w.s.ListOpenStepsForUser(w.ctx, w.g.GuildID, user, "2030-01-10")
	noError(t, err)
	got := make([][3]string, len(list.Rows))
	for i, row := range list.Rows {
		got[i] = [3]string{row.EventID, string(row.Kind), string(row.StepStatus)}
	}
	want := [][3]string{{upcoming, "budget_sheet", "open"}, {upcoming, "food_pickup", "open"}, {past, "budget_sheet", "open"}}
	if !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if list.Rows[2].EventName != "Workflow" || list.Rows[2].EventDate != "2030-01-05" || list.Rows[2].AssignmentID == "" {
		t.Fatalf("past step %+v", list.Rows[2])
	}

	t.Run("leaves out Slides marked not needed", func(t *testing.T) {
		eventID, member := insertEvent(t, w.b, w.g), fakeID()
		w.mustAssign(eventID, slides, member)
		_, err := w.s.SetSlidesNotNeeded(w.ctx, w.g.GuildID, eventID, true, fakeID())
		noError(t, err)
		list, err := w.s.ListOpenStepsForUser(w.ctx, w.g.GuildID, member, "2030-01-10")
		noError(t, err)
		if len(list.Rows) != 0 {
			t.Fatalf("steps %+v", list.Rows)
		}
	})

	t.Run("shows the pickup time, and refuses a date it cannot read", func(t *testing.T) {
		eventID, member := insertEvent(t, w.b, w.g), fakeID()
		w.mustAssign(eventID, foodPickup, member)
		_, err := w.s.SetEventPickupTime(w.ctx, w.g.GuildID, eventID, "17:30", member)
		noError(t, err)
		list, err := w.s.ListOpenStepsForUser(w.ctx, w.g.GuildID, member, "2030-01-10")
		noError(t, err)
		if len(list.Rows) != 1 || list.Rows[0].PickupTime == nil || *list.Rows[0].PickupTime != "17:30" || list.Rows[0].StepStatus != DiscordBotTaskStatusDone {
			t.Fatalf("steps %+v", list.Rows)
		}
		_, err = w.s.ListOpenStepsForUser(w.ctx, w.g.GuildID, member, "soon")
		wantError(t, err, InvalidInput, "")
	})

	t.Run("keeps the events from today on when it is capped", func(t *testing.T) {
		member := fakeID()
		exec(t, w.b, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by)
			SELECT $1::text, $2::text, 'Old ' || n, date '2029-01-01' + n, $3::text FROM generate_series(1, 101) AS n`,
			w.g.GuildID, w.g.ChannelID, fakeID())
		exec(t, w.b, `INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
			SELECT e.id, e.guild_id, 'budget_sheet' FROM discord_bot.events e WHERE e.guild_id = $1 AND e.name LIKE 'Old %'`, w.g.GuildID)
		exec(t, w.b, `INSERT INTO discord_bot.event_step_assignees (event_id, guild_id, kind, user_id, assigned_by)
			SELECT e.id, e.guild_id, 'budget_sheet', $2::text, $3::text FROM discord_bot.events e WHERE e.guild_id = $1 AND e.name LIKE 'Old %'`,
			w.g.GuildID, member, fakeID())
		coming := insertEvent(t, w.b, w.g)
		w.mustAssign(coming, budgetSheet, member)
		list, err := w.s.ListOpenStepsForUser(w.ctx, w.g.GuildID, member, "2030-01-10")
		noError(t, err)
		if len(list.Rows) != 100 || !list.Truncated || list.Rows[0].EventID != coming {
			t.Fatalf("%d rows, truncated %v, first %+v", len(list.Rows), list.Truncated, list.Rows[0])
		}
		// The past ones follow the most recent first.
		if list.Rows[1].EventDate != "2029-04-12" || list.Rows[2].EventDate != "2029-04-11" {
			t.Fatalf("past steps %s, %s", list.Rows[1].EventDate, list.Rows[2].EventDate)
		}
	})
}

// ports: test/db/event-workflow-commands.test.ts describe("the event workflow functions")
func TestGetEventWorkflow(t *testing.T) {
	t.Parallel()
	w := newStepWorld(t)
	eventID := insertEvent(t, w.b, w.g)
	first, second := fakeID(), fakeID()
	w.mustAssign(eventID, foodPickup, first)
	w.mustAssign(eventID, budgetSheet, second)
	w.mustAssign(eventID, budgetSheet, first)
	_, err := w.s.UnassignEventStep(w.ctx, w.ref(eventID, budgetSheet), second, fakeID())
	noError(t, err)

	got := w.workflow(eventID)
	if got.EventID != eventID || got.EventDate != "2030-01-15" || got.PickupTime != nil || got.Timezone == "" {
		t.Fatalf("workflow %+v", got)
	}
	kinds := make([]DiscordBotEventStepKind, len(got.Steps))
	for i, step := range got.Steps {
		kinds[i] = step.Kind
	}
	if want := []DiscordBotEventStepKind{budgetSheet, engagePost, engagePicture, budgetApproved, slides, foodPickup}; !slices.Equal(kinds, want) {
		t.Fatalf("steps in the order %v, want %v", kinds, want)
	}
	// The live people, oldest first, and not the one taken off.
	if len(got.Assignees) != 2 || got.Assignees[0].UserID != first || got.Assignees[0].Kind != foodPickup ||
		got.Assignees[1].UserID != first || got.Assignees[1].Kind != budgetSheet {
		t.Fatalf("assignees %+v", got.Assignees)
	}

	if absent, err := w.s.GetEventWorkflow(w.ctx, w.g.GuildID, unknownID); err != nil || absent != nil {
		t.Fatalf("an unknown event: %v, %v", absent, err)
	}
	_, err = w.s.SoftDeleteEvent(w.ctx, w.g.GuildID, eventID)
	noError(t, err)
	if absent, err := w.s.GetEventWorkflow(w.ctx, w.g.GuildID, eventID); err != nil || absent != nil {
		t.Fatalf("a deleted event: %v, %v", absent, err)
	}
	_, err = w.s.GetEventWorkflow(w.ctx, "1", eventID)
	wantError(t, err, InvalidInput, "")
}

// ports: test/db-concurrency/bot-writes.test.ts describe("the same write from several instances at once"): a step is completed by exactly one of them; a step takes at most ten people
func TestEventStepRaces(t *testing.T) {
	t.Parallel()
	w := newStepWorld(t)

	t.Run("a step is completed by exactly one of them, and the rest are told it was done", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		completed := 0
		for _, r := range together(attempts, func(int) (bool, error) { return w.complete(eventID, budgetSheet, fakeID()) }) {
			noError(t, r.err)
			if r.value {
				completed++
			}
		}
		if completed != 1 {
			t.Fatalf("%d callers completed the step", completed)
		}
	})

	t.Run("a step takes at most ten people, whoever arrives together", func(t *testing.T) {
		t.Parallel()
		eventID := insertEvent(t, w.b, w.g)
		added := 0
		for _, r := range together(16, func(int) (AssignResult, error) {
			user := fakeID()
			return w.s.AssignEventStep(w.ctx, w.ref(eventID, budgetSheet), user, user)
		}) {
			if r.err == nil {
				added++
				continue
			}
			wantError(t, r.err, StepAssigneeLimit, "CF431")
		}
		if added != MaxAssigneesPerStep {
			t.Fatalf("%d people were added, want %d", added, MaxAssigneesPerStep)
		}
		if n := query(t, w.b, "SELECT count(*)::int AS n FROM discord_bot.event_step_assignees WHERE event_id = $1 AND removed_at IS NULL", eventID)[0]["n"]; n != int32(MaxAssigneesPerStep) {
			t.Fatalf("%v rows on the step", n)
		}
	})

	t.Run("a completion and a close do not deadlock, and a completion after the close is refused", func(t *testing.T) {
		t.Parallel()
		for range 10 {
			eventID := insertEvent(t, w.b, w.g)
			results := together(2, func(i int) (bool, error) {
				if i == 0 {
					_, err := w.s.CloseEvent(w.ctx, w.g.GuildID, eventID)
					return err == nil, err
				}
				return w.complete(eventID, budgetSheet, fakeID())
			})
			noError(t, results[0].err)
			if err := results[1].err; err != nil {
				wantError(t, err, ParentUnavailable, "CF410")
			}
			_, err := w.complete(eventID, engagePost, fakeID())
			wantError(t, err, ParentUnavailable, "CF410")
		}
	})
}
