package bot

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The rules the triggers around a task's insert used to enforce, stated where the
// insert is made: the task's event is open, then the event and the officer are
// locked, then the event is under its limit and the officer under theirs. Every
// check runs in the transaction of the write it guards, in the order the triggers
// ran them, so the lock order is the same. Port of src/db/rules.ts, admitTask and
// admitReassignment.
const (
	// maxTasksPerEvent is the most live tasks one event holds.
	maxTasksPerEvent = 100
	// maxActionsPerDay is the most tasks plus reassignments one officer makes in a day.
	maxActionsPerDay = 50
)

// requireReadCommitted fails unless the transaction is at the isolation the quotas
// need: they count rows other writers may be adding, which only read committed sees.
func requireReadCommitted(ctx context.Context, q *Queries) error {
	level, err := q.TransactionIsolation(ctx)
	if err != nil {
		return err
	}
	if level != "read committed" {
		return raise("0A000")
	}
	return nil
}

// lockKey holds a lock until the transaction ends, so two writes counting the same
// rows take turns. It is the advisory lock a job takes, under a name of its own.
func lockKey(ctx context.Context, q *Queries, key string) error { return q.LockJob(ctx, key) }

func actorKey(guildID, actorID string) string { return "task-quota-actor:" + guildID + ":" + actorID }

// admitTask runs before a task is inserted. It fails as ParentUnavailable if the
// event is closed or deleted, as EventTaskLimit if the event is full, and as
// ActorTaskLimit if the officer has made as many as they may in a day.
func admitTask(ctx context.Context, tx pgx.Tx, eventID, guildID, actorID string) error {
	q := New(tx)
	if err := requireOpenEvent(ctx, tx, eventID, guildID); err != nil {
		return err
	}
	if err := requireReadCommitted(ctx, q); err != nil {
		return err
	}
	if err := lockKey(ctx, q, "task-quota-event:"+eventID); err != nil {
		return err
	}
	if err := lockKey(ctx, q, actorKey(guildID, actorID)); err != nil {
		return err
	}
	held, err := q.CountEventTasks(ctx, eventID)
	if err != nil {
		return err
	}
	if held >= maxTasksPerEvent {
		return raise("CF429")
	}
	return requireUnderDailyLimit(ctx, q, guildID, actorID)
}

// admitReassignment runs before a change of a task's person is recorded: the
// officer is locked and under their limit.
func admitReassignment(ctx context.Context, tx pgx.Tx, guildID, actorID string) error {
	q := New(tx)
	if err := requireReadCommitted(ctx, q); err != nil {
		return err
	}
	if err := lockKey(ctx, q, actorKey(guildID, actorID)); err != nil {
		return err
	}
	return requireUnderDailyLimit(ctx, q, guildID, actorID)
}

func requireUnderDailyLimit(ctx context.Context, q *Queries, guildID, actorID string) error {
	made, err := q.CountActorActionsToday(ctx, CountActorActionsTodayParams{GuildID: guildID, ActorID: actorID})
	if err != nil {
		return err
	}
	if made >= maxActionsPerDay {
		return raise("CF430")
	}
	return nil
}
