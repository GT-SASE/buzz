package bot

import (
	"context"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// The per-event workflow: Budget Sheet, Engage post, Engage picture added, Budget
// approved, Slides and Food pickup, the people on each, the one-time ping that follows
// a finished step, the undo of one. Every write is a transaction that locks the step,
// checks the event and enforces the limits, so nothing here can be raced past: the step
// is locked before its event, always, so two writes on one step queue on it and cannot
// deadlock. Port of the writes in src/db/event-steps.ts.
//
// A write on an event that is unknown, in another guild or deleted fails as NotFound,
// and on a closed event as ParentUnavailable. Who may make a write is decided before
// calling it: these check only that the rows allow it.

const (
	// MaxAssigneesPerStep is enforced by AssignEventStep, under the step's row lock.
	MaxAssigneesPerStep = 10
	// MaxFoodPickupAssignees is enforced by AssignEventStep, for Food pickup alone.
	MaxFoodPickupAssignees = 15
	// maxUserSteps is how many steps /mytasks reads.
	maxUserSteps = 100
)

var pickupTimePattern = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)

// StepRef names one step of one event.
type StepRef struct {
	GuildID, EventID string
	Kind             DiscordBotEventStepKind
}

func (r StepRef) valid() bool {
	switch r.Kind {
	case DiscordBotEventStepKindBudgetSheet, DiscordBotEventStepKindEngagePost, DiscordBotEventStepKindEngagePicture,
		DiscordBotEventStepKindBudgetApproved, DiscordBotEventStepKindSlides, DiscordBotEventStepKindFoodPickup:
		return eventKeyValid(r.GuildID, r.EventID)
	}
	return false
}

// AssignResult is what putting a member on a step did.
type AssignResult string

const (
	// Added: this call put them on the step.
	Added AssignResult = "added"
	// NeededAgain: this call also undid No slides needed.
	NeededAgain AssignResult = "needed_again"
	// AlreadyOn: they were on it already.
	AlreadyOn AssignResult = "already_on"
)

// eventLock is how a step write holds its event.
type eventLock bool

const (
	// shareEvent holds the event FOR SHARE, for a write that leaves its row as it is.
	shareEvent eventLock = false
	// updateEvent holds the event FOR UPDATE, for a write that changes its own row.
	updateEvent eventLock = true
)

// lockStepOnLiveEvent locks a step, then reads its event under the lock asked for. Nil if
// the step is not there or its event is deleted, which the caller reports as NotFound.
// It fails as ParentUnavailable for a closed event.
func lockStepOnLiveEvent(ctx context.Context, q *Queries, ref StepRef, lock eventLock) (*DiscordBotEventStep, error) {
	step, err := optional(q.LockEventStep(ctx, LockEventStepParams{EventID: ref.EventID, GuildID: ref.GuildID, Kind: ref.Kind}))
	if err != nil || step == nil {
		return nil, err
	}
	var status DiscordBotEventStatus
	var deleted bool
	if lock == updateEvent {
		event, err := optional(q.GetEventForUpdate(ctx, GetEventForUpdateParams{ID: ref.EventID, GuildID: ref.GuildID}))
		if err != nil || event == nil {
			return nil, err
		}
		status, deleted = event.Status, event.DeletedAt != nil
	} else {
		event, err := optional(q.GetEventForShare(ctx, GetEventForShareParams{ID: ref.EventID, GuildID: ref.GuildID}))
		if err != nil || event == nil {
			return nil, err
		}
		status, deleted = event.Status, event.DeletedAt != nil
	}
	if deleted {
		return nil, nil //nolint:nilnil // a deleted event is an absent one.
	}
	if status == DiscordBotEventStatusClosed {
		return nil, raise("CF410")
	}
	return step, nil
}

// lockLiveStep is lockStepOnLiveEvent, with NotFound for a step that is not there.
func lockLiveStep(ctx context.Context, q *Queries, ref StepRef, lock eventLock) (*DiscordBotEventStep, error) {
	step, err := lockStepOnLiveEvent(ctx, q, ref, lock)
	if err == nil && step == nil {
		err = fail(NotFound, "")
	}
	return step, err
}

// syncFoodPickupStep makes Food pickup done once it has a time and at least one person,
// and open again when either goes. It keeps who finished it and when while it stays done.
// step is Food pickup as the caller locked it, so it cannot have changed. It returns
// whether the step is now done.
func syncFoodPickupStep(ctx context.Context, q *Queries, tx pgx.Tx, step *DiscordBotEventStep, actorID string) (bool, error) {
	pickup, err := q.GetEventPickupTime(ctx, step.EventID)
	if err != nil {
		return false, err
	}
	people, err := q.CountStepAssignees(ctx, CountStepAssigneesParams{EventID: step.EventID, Kind: DiscordBotEventStepKindFoodPickup})
	if err != nil {
		return false, err
	}
	ready := pickup.Valid && people > 0
	sets := []assign{set("status", "open"), setExpr("completed_at", "NULL"), setExpr("completed_by", "NULL")}
	if ready {
		sets = []assign{set("status", "done")}
		if step.Status != DiscordBotTaskStatusDone {
			sets = append(sets, setExpr("completed_at", "now()"), set("completed_by", actorID))
		}
	}
	_, err = updateRecorded[struct{}](ctx, tx, tableEventSteps, sets, "event_id = $1 AND kind = 'food_pickup'", step.EventID)
	return ready, err
}

// AssignEventStep puts a member on a step. It fails as StepAssigneeLimit once the step
// has MaxAssigneesPerStep people (MaxFoodPickupAssignees for Food pickup). Food pickup can
// be set up at any time: it does not wait for the budget.
func (s *Store) AssignEventStep(ctx context.Context, ref StepRef, userID, actorID string) (AssignResult, error) {
	if !ref.valid() {
		return "", fail(InvalidInput, "")
	}
	if ref.Kind == DiscordBotEventStepKindBudgetApproved {
		return "", raise("22023") // this step has no assignees
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (AssignResult, error) {
		step, err := lockLiveStep(ctx, q, ref, shareEvent)
		if err != nil {
			return "", err
		}
		already, err := optional(q.GetLiveStepAssignee(ctx, GetLiveStepAssigneeParams{EventID: ref.EventID, Kind: ref.Kind, UserID: userID}))
		if err != nil {
			return "", err
		}
		if already != nil {
			return AlreadyOn, nil
		}
		people, err := q.CountStepAssignees(ctx, CountStepAssigneesParams{EventID: ref.EventID, Kind: ref.Kind})
		if err != nil {
			return "", err
		}
		most := int32(MaxAssigneesPerStep)
		if ref.Kind == DiscordBotEventStepKindFoodPickup {
			most = MaxFoodPickupAssignees
		}
		if people >= most {
			return "", raise("CF431")
		}
		if err := q.InsertStepAssignee(ctx, InsertStepAssigneeParams{
			EventID: ref.EventID, GuildID: ref.GuildID, Kind: ref.Kind, UserID: userID, AssignedBy: actorID,
		}); err != nil {
			return "", err
		}
		if ref.Kind == DiscordBotEventStepKindFoodPickup {
			if _, err := syncFoodPickupStep(ctx, q, tx, step, actorID); err != nil {
				return "", err
			}
		}
		// Someone put on Slides means it is needed after all.
		if ref.Kind == DiscordBotEventStepKindSlides && step.NotNeededAt != nil {
			_, err := updateRecorded[struct{}](ctx, tx, tableEventSteps,
				[]assign{setExpr("not_needed_at", "NULL"), setExpr("not_needed_by", "NULL")},
				"event_id = $1 AND kind = 'slides' AND not_needed_at IS NOT NULL", ref.EventID)
			return NeededAgain, err
		}
		return Added, nil
	})
}

// UnassignEventStep takes a member off a step. The assignment is kept, marked removed.
// True if this call removed them, false if they were not on it. Taking the last person off
// Food pickup reopens it.
func (s *Store) UnassignEventStep(ctx context.Context, ref StepRef, userID, actorID string) (bool, error) {
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	if ref.Kind == DiscordBotEventStepKindBudgetApproved {
		return false, raise("22023") // this step has no assignees
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		step, err := lockLiveStep(ctx, q, ref, shareEvent)
		if err != nil {
			return false, err
		}
		removed, err := updateRecorded[struct{}](ctx, tx, tableEventAssignees,
			[]assign{setExpr("removed_at", "now()"), set("removed_by", actorID)},
			"event_id = $1 AND kind = $2 AND user_id = $3 AND removed_at IS NULL", ref.EventID, string(ref.Kind), userID)
		if err != nil {
			return false, err
		}
		if len(removed) > 0 && ref.Kind == DiscordBotEventStepKindFoodPickup {
			_, err = syncFoodPickupStep(ctx, q, tx, step, actorID)
		}
		return len(removed) > 0, err
	})
}

// CompleteEventStep marks a step done. True if this call did it, and only then should the
// caller go on to ClaimStepHandoff for a step that has one. False if it was done already.
// Engage picture added fails as StepNotReady while Engage post is open. Slides marked not
// needed stops being so.
func (s *Store) CompleteEventStep(ctx context.Context, ref StepRef, actorID string) (bool, error) {
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	if ref.Kind == DiscordBotEventStepKindFoodPickup {
		return false, raise("22023") // this step cannot be marked done
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		// Engage post is locked before the picture, in the order ReopenEventStep locks
		// them, so the two cannot deadlock, and it cannot be reopened until this commits.
		var postStatus DiscordBotTaskStatus
		if ref.Kind == DiscordBotEventStepKindEngagePicture {
			post, err := optional(q.GetStepStatusForShare(ctx, GetStepStatusForShareParams{
				EventID: ref.EventID, GuildID: ref.GuildID, Kind: DiscordBotEventStepKindEngagePost,
			}))
			if err != nil {
				return false, err
			}
			if post != nil {
				postStatus = *post
			}
		}
		step, err := lockLiveStep(ctx, q, ref, shareEvent)
		if err != nil {
			return false, err
		}
		if step.Status != DiscordBotTaskStatusOpen {
			return false, nil
		}
		if ref.Kind == DiscordBotEventStepKindEngagePicture && postStatus != DiscordBotTaskStatusDone {
			return false, raise("CF425")
		}
		_, err = updateRecorded[struct{}](ctx, tx, tableEventSteps, []assign{
			set("status", "done"), setExpr("completed_at", "now()"), set("completed_by", actorID),
			setExpr("not_needed_at", "NULL"), setExpr("not_needed_by", "NULL"),
		}, "event_id = $1 AND kind = $2", ref.EventID, string(ref.Kind))
		return err == nil, err
	})
}

// ClaimStepHandoff is the right to send the message that follows a finished step. True for
// exactly one caller per step, ever, so the role is pinged at most once. A caller that then
// fails to send leaves the ping unsent for good. False if the step is not done, the
// hand-off is taken, or the event is not live. It fails as ParentUnavailable for a closed
// event.
func (s *Store) ClaimStepHandoff(ctx context.Context, ref StepRef) (bool, error) {
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	if ref.Kind == DiscordBotEventStepKindFoodPickup {
		return false, raise("22023") // this step has no hand-off
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		// As every other step write: a closed event takes no more step changes.
		closed, err := optional(q.GetClosedLiveEvent(ctx, GetClosedLiveEventParams{ID: ref.EventID, GuildID: ref.GuildID}))
		if err != nil {
			return false, err
		}
		if closed != nil {
			return false, raise("CF410")
		}
		claimed, err := updateRecorded[struct{}](ctx, tx, tableEventSteps, []assign{setExpr("handoff_claimed_at", "now()")},
			`event_id = $1 AND guild_id = $2 AND kind = $3 AND status = 'done' AND handoff_claimed_at IS NULL
			 AND EXISTS (SELECT 1 FROM discord_bot.events e
			             WHERE e.id = $1 AND e.guild_id = $2 AND e.deleted_at IS NULL AND e.status = 'active')`,
			ref.EventID, ref.GuildID, string(ref.Kind))
		return len(claimed) > 0, err
	})
}

// MarkStepHandoffSent is for after the claimed hand-off went out. False if it was not
// claimed or is recorded.
func (s *Store) MarkStepHandoffSent(ctx context.Context, ref StepRef) (bool, error) {
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (bool, error) {
		marked, err := updateRecorded[struct{}](ctx, tx, tableEventSteps, []assign{setExpr("handoff_sent_at", "now()")},
			"event_id = $1 AND guild_id = $2 AND kind = $3 AND handoff_claimed_at IS NOT NULL AND handoff_sent_at IS NULL",
			ref.EventID, ref.GuildID, string(ref.Kind))
		return len(marked) > 0, err
	})
}

// ReopenEventStep undoes a done step: it is open again, and its hand-off can be claimed
// again, so doing it again pings as the first time did. Reopening Engage post also reopens
// Engage picture added. True if this call reopened it, false if it was open.
func (s *Store) ReopenEventStep(ctx context.Context, ref StepRef) (bool, error) {
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	if ref.Kind == DiscordBotEventStepKindFoodPickup {
		return false, raise("22023") // this step cannot be reopened
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		step, err := lockLiveStep(ctx, q, ref, shareEvent)
		if err != nil {
			return false, err
		}
		if step.Status != DiscordBotTaskStatusDone {
			return false, nil
		}
		where, args := sqlText("event_id = $1 AND kind = $2 AND status = 'done'"), []any{ref.EventID, string(ref.Kind)}
		if ref.Kind == DiscordBotEventStepKindEngagePost {
			where, args = "event_id = $1 AND kind IN ('engage_post', 'engage_picture') AND status = 'done'", args[:1]
		}
		_, err = updateRecorded[struct{}](ctx, tx, tableEventSteps, []assign{
			set("status", "open"), setExpr("completed_at", "NULL"), setExpr("completed_by", "NULL"),
			setExpr("handoff_claimed_at", "NULL"), setExpr("handoff_sent_at", "NULL"),
		}, where, args...)
		return err == nil, err
	})
}

// SetSlidesNotNeeded marks Slides not needed, or with notNeeded false undoes that. True if
// this call changed it, false if it was already so or Slides is done.
func (s *Store) SetSlidesNotNeeded(ctx context.Context, guildID, eventID string, notNeeded bool, actorID string) (bool, error) {
	ref := StepRef{GuildID: guildID, EventID: eventID, Kind: DiscordBotEventStepKindSlides}
	if !ref.valid() {
		return false, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		step, err := lockLiveStep(ctx, q, ref, shareEvent)
		if err != nil {
			return false, err
		}
		if step.Status != DiscordBotTaskStatusOpen || (step.NotNeededAt != nil) == notNeeded {
			return false, nil
		}
		sets := []assign{setExpr("not_needed_at", "NULL"), setExpr("not_needed_by", "NULL")}
		if notNeeded {
			sets = []assign{setExpr("not_needed_at", "now()"), set("not_needed_by", actorID)}
		}
		_, err = updateRecorded[struct{}](ctx, tx, tableEventSteps, sets, "event_id = $1 AND kind = 'slides'", eventID)
		return err == nil, err
	})
}

// SetEventPickupTime sets the pickup time, as HH:MM on a 24-hour clock, local to the guild
// on the event's date, at any time. It returns whether Food pickup is now done, which also
// needs at least one person on it.
func (s *Store) SetEventPickupTime(ctx context.Context, guildID, eventID, pickupTime, actorID string) (bool, error) {
	ref := StepRef{GuildID: guildID, EventID: eventID, Kind: DiscordBotEventStepKindFoodPickup}
	if !ref.valid() || !pickupTimePattern.MatchString(pickupTime) {
		return false, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		// The event is locked for update, not share, as its own row changes.
		step, err := lockLiveStep(ctx, q, ref, updateEvent)
		if err != nil {
			return false, err
		}
		if _, err := updateRecorded[struct{}](ctx, tx, tableEvents, []assign{set("pickup_time", pickupTime)}, "id = $1", eventID); err != nil {
			return false, err
		}
		return syncFoodPickupStep(ctx, q, tx, step, actorID)
	})
}

// EventWorkflow is one live event's steps and live assignments.
type EventWorkflow struct {
	EventID string
	// EventDate is YYYY-MM-DD.
	EventDate string
	// PickupTime is HH:MM in the guild's zone on the event's date, or nil if not set.
	PickupTime *string
	// Timezone is the guild's zone, which the pickup time is in.
	Timezone string
	// Steps is one per kind, in the order the checklist shows them.
	Steps []DiscordBotEventStep
	// Assignees is the people on the steps, oldest assignment first.
	Assignees []DiscordBotEventStepAssignee
}

// GetEventWorkflow is one live event's steps and live assignments, or nil if there is no
// such event in this guild.
func (s *Store) GetEventWorkflow(ctx context.Context, guildID, eventID string) (*EventWorkflow, error) {
	if !eventKeyValid(guildID, eventID) {
		return nil, fail(InvalidInput, "")
	}
	return read(ctx, s, func(ctx context.Context, q *Queries) (*EventWorkflow, error) {
		ids := []string{eventID}
		events, err := q.ListWorkflowEvents(ctx, ListWorkflowEventsParams{GuildID: guildID, EventIds: ids})
		if err != nil || len(events) == 0 {
			return nil, err
		}
		steps, err := q.ListWorkflowSteps(ctx, ListWorkflowStepsParams{GuildID: guildID, EventIds: ids})
		if err != nil {
			return nil, err
		}
		assignees, err := q.ListWorkflowAssignees(ctx, ListWorkflowAssigneesParams{GuildID: guildID, EventIds: ids})
		if err != nil {
			return nil, err
		}
		e := events[0]
		return &EventWorkflow{
			EventID: e.ID, EventDate: e.EventDate, PickupTime: hoursAndMinutes(e.PickupTime), Timezone: e.Timezone,
			Steps: steps, Assignees: assignees,
		}, nil
	})
}

// UserStep is one of a member's live assignments, for /mytasks.
type UserStep struct {
	AssignmentID, EventID, EventName string
	// EventDate is YYYY-MM-DD.
	EventDate  string
	Kind       DiscordBotEventStepKind
	StepStatus DiscordBotTaskStatus
	// PickupTime is HH:MM, or nil if not set.
	PickupTime *string
}

// ListOpenStepsForUser is a member's open Budget Sheet, Engage post and Slides steps,
// Slides only while it is needed, and their Food pickups from today on, on live active
// events in one guild. Events from today on come first, soonest first, then the open steps
// of events already past, most recent first. Done steps and past pickups are left out by
// the query, and the cap keeps the events from today on before any that are past, so a
// member with many old assignments still sees what is coming up.
func (s *Store) ListOpenStepsForUser(ctx context.Context, guildID, userID, today string) (Capped[UserStep], error) {
	date, ok := dbDate(today)
	if !ok {
		return Capped[UserStep]{}, fail(InvalidInput, "")
	}
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]UserStep, error) {
		found, err := q.ListOpenStepsForUser(ctx, ListOpenStepsForUserParams{
			GuildID: guildID, UserID: userID, Today: date, RowLimit: maxUserSteps + 1,
		})
		steps := make([]UserStep, len(found))
		for i, r := range found {
			steps[i] = UserStep{
				AssignmentID: r.AssignmentID, EventID: r.EventID, EventName: r.EventName, EventDate: r.EventDate,
				Kind: r.Kind, StepStatus: r.StepStatus, PickupTime: hoursAndMinutes(r.PickupTime),
			}
		}
		return steps, err
	})
	return capped(rows, maxUserSteps), err
}
