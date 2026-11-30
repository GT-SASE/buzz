package bot

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// The event writes and lists behind /event. Port of the writes in src/db/events.ts.
// Who may make a write is decided before calling it: these check only that the rows
// allow it. A write on an event that is unknown, in another guild or deleted fails as
// NotFound, which reads the same for all three.

const (
	// maxEventNameLength is Discord's limit for a forum post title, in UTF-16 code units.
	maxEventNameLength = 100
	// maxListedEvents is how many events /event list reads.
	maxListedEvents = 100
	// maxNamedEvents is how many events one name and date can find.
	maxNamedEvents = 25
)

// eventJSON is an event as a recorded update returns it: the row as to_jsonb makes it.
type eventJSON struct {
	ID                string                 `json:"id"`
	GuildID           string                 `json:"guild_id"`
	ChannelID         string                 `json:"channel_id"`
	Name              string                 `json:"name"`
	EventDate         string                 `json:"event_date"`
	ThreadID          *string                `json:"thread_id"`
	OverviewMessageID *string                `json:"overview_message_id"`
	Status            DiscordBotEventStatus  `json:"status"`
	ThreadStatus      DiscordBotThreadStatus `json:"thread_status"`
	CreatedBy         string                 `json:"created_by"`
	DeletedAt         *time.Time             `json:"deleted_at"`
	CreatedAt         time.Time              `json:"created_at"`
	UpdatedAt         time.Time              `json:"updated_at"`
	PostAttemptAt     *time.Time             `json:"post_attempt_at"`
	PickupTime        *string                `json:"pickup_time"`
}

// event is the row an eventJSON describes, with its date and time as the model holds them.
func (e eventJSON) event() (DiscordBotEvent, error) {
	date, ok := dbDate(e.EventDate)
	if !ok {
		return DiscordBotEvent{}, fail(Unexpected, "")
	}
	pickup := pgtype.Time{}
	if e.PickupTime != nil {
		t, err := time.Parse("15:04:05.999999", *e.PickupTime)
		if err != nil {
			return DiscordBotEvent{}, fail(Unexpected, "")
		}
		pickup = pgtype.Time{Microseconds: int64(t.Hour()*3600+t.Minute()*60+t.Second())*1_000_000 + int64(t.Nanosecond()/1000), Valid: true}
	}
	return DiscordBotEvent{
		ID: e.ID, GuildID: e.GuildID, ChannelID: e.ChannelID, Name: e.Name, EventDate: date,
		ThreadID: e.ThreadID, OverviewMessageID: e.OverviewMessageID, Status: e.Status, ThreadStatus: e.ThreadStatus,
		CreatedBy: e.CreatedBy, DeletedAt: e.DeletedAt, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
		PostAttemptAt: e.PostAttemptAt, PickupTime: pickup,
	}, nil
}

// changedEvent is the one event a recorded update changed. Nothing changed is NotFound,
// covering an event that is absent, in another guild, deleted, or no longer meets the
// write's conditions.
func changedEvent(rows []eventJSON, err error) (DiscordBotEvent, error) {
	if err != nil {
		return DiscordBotEvent{}, err
	}
	switch len(rows) {
	case 0:
		return DiscordBotEvent{}, fail(NotFound, "")
	case 1:
		return rows[0].event()
	}
	return DiscordBotEvent{}, fail(Unexpected, "")
}

// eventKeyValid is a guild and an event ID that can name an event, checked before any query.
func eventKeyValid(guildID, eventID string) bool { return isSnowflake(guildID) && isUUID(eventID) }

// liveEvent is the where clause naming one live event: $1 is its ID, $2 its guild.
const liveEvent = "id = $1 AND guild_id = $2 AND deleted_at IS NULL"

// changeEvent changes the live event the key names, if also holds, and returns it. also
// is SQL written in the code, whose $3.. are alsoArgs.
func (s *Store) changeEvent(ctx context.Context, guildID, eventID string, sets []assign, also sqlText, alsoArgs ...any) (DiscordBotEvent, error) {
	if !eventKeyValid(guildID, eventID) {
		return DiscordBotEvent{}, fail(InvalidInput, "")
	}
	where := sqlText(liveEvent)
	if also != "" {
		where += " AND (" + also + ")"
	}
	return transact(ctx, s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (DiscordBotEvent, error) {
		return changedEvent(updateRecorded[eventJSON](ctx, tx, tableEvents, sets, where, append([]any{eventID, guildID}, alsoArgs...)...))
	})
}

// NewEvent is an event to create. EventDate is YYYY-MM-DD.
type NewEvent struct {
	GuildID, ChannelID, ActorID, Name, EventDate string
}

// NewLinkedEvent is an event to create already attached to a post.
type NewLinkedEvent struct {
	NewEvent
	ThreadID string
}

func (e NewEvent) valid() (pgtype.Date, bool) {
	date, ok := dbDate(e.EventDate)
	return date, ok && isStoredText(e.Name, maxEventNameLength)
}

// requireLiveChannel runs before an event is inserted: its channel has not been removed.
// The channel is held FOR SHARE, so a removal waits for the insert, and an insert after
// the removal is refused as ParentUnavailable.
func requireLiveChannel(ctx context.Context, q *Queries, guildID, channelID string) error {
	status, err := q.LockChannelStatus(ctx, LockChannelStatusParams{GuildID: guildID, ChannelID: channelID})
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if status == DiscordBotManagedChannelStatusRemoved {
		return raise("CF410")
	}
	return nil
}

// CreateEvent makes a pending event, with a step of every kind, in one transaction. It
// fails as ParentUnavailable if the channel has been removed, and as Conflict if this
// officer already has the same event waiting for its post.
func (s *Store) CreateEvent(ctx context.Context, in NewEvent) (DiscordBotEvent, error) {
	date, ok := in.valid()
	if !ok {
		return DiscordBotEvent{}, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, _ pgx.Tx) (DiscordBotEvent, error) {
		if err := requireLiveChannel(ctx, q, in.GuildID, in.ChannelID); err != nil {
			return DiscordBotEvent{}, err
		}
		created, err := q.InsertPendingEvent(ctx, InsertPendingEventParams{
			GuildID: in.GuildID, ChannelID: in.ChannelID, Name: in.Name, EventDate: date, CreatedBy: in.ActorID,
		})
		if err != nil {
			return DiscordBotEvent{}, err
		}
		return created, q.InsertEventSteps(ctx, InsertEventStepsParams{EventID: created.ID, GuildID: created.GuildID})
	})
}

// CreateLinkedEvent makes an event that starts out attached to an existing post, in one
// write. It fails as Conflict if another live event already holds the thread, and as
// ParentUnavailable if the channel has been removed.
func (s *Store) CreateLinkedEvent(ctx context.Context, in NewLinkedEvent) (DiscordBotEvent, error) {
	date, ok := in.valid()
	if !ok {
		return DiscordBotEvent{}, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, _ pgx.Tx) (DiscordBotEvent, error) {
		if err := requireLiveChannel(ctx, q, in.GuildID, in.ChannelID); err != nil {
			return DiscordBotEvent{}, err
		}
		created, err := q.InsertLinkedEvent(ctx, InsertLinkedEventParams{
			GuildID: in.GuildID, ChannelID: in.ChannelID, Name: in.Name, EventDate: date, CreatedBy: in.ActorID,
			ThreadID: &in.ThreadID,
		})
		if err != nil {
			return DiscordBotEvent{}, err
		}
		return created, q.InsertEventSteps(ctx, InsertEventStepsParams{EventID: created.ID, GuildID: created.GuildID})
	})
}

// ListEventsNamed is the live events with exactly this name and date in one forum,
// oldest ID first.
func (s *Store) ListEventsNamed(ctx context.Context, in NewEvent) ([]DiscordBotEvent, error) {
	date, ok := in.valid()
	if !ok {
		return nil, fail(InvalidInput, "")
	}
	return read(ctx, s, func(ctx context.Context, q *Queries) ([]DiscordBotEvent, error) {
		return q.ListEventsNamed(ctx, ListEventsNamedParams{
			GuildID: in.GuildID, ChannelID: in.ChannelID, Name: in.Name, EventDate: date, RowLimit: maxNamedEvents,
		})
	})
}

// ListEvents is a guild's live events, active ones first, then the latest date. The list
// is capped, so this decides what is left out: never a live event in favour of a hundred
// finished ones.
func (s *Store) ListEvents(ctx context.Context, guildID string) (Capped[DiscordBotEvent], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]DiscordBotEvent, error) {
		return q.ListEvents(ctx, ListEventsParams{GuildID: guildID, RowLimit: maxListedEvents + 1})
	})
	return capped(rows, maxListedEvents), err
}

// SetEventThread links a post to an event that has none, or whose post has gone missing.
// It fails as Conflict if another live event already holds the post, and as NotFound if
// the event already has one.
func (s *Store) SetEventThread(ctx context.Context, guildID, eventID, threadID string) (DiscordBotEvent, error) {
	return s.changeEvent(ctx, guildID, eventID,
		[]assign{set("thread_id", threadID), set("thread_status", "active")}, "thread_status <> 'active'")
}

// AttachEventPost records a new post and its overview message on a pending event, in one
// write, so no reader sees a post without its overview. It fails as NotFound if the event
// is no longer pending, and as Conflict if another live event holds the post.
func (s *Store) AttachEventPost(ctx context.Context, guildID, eventID, threadID, overviewMessageID string) (DiscordBotEvent, error) {
	return s.changeEvent(ctx, guildID, eventID,
		[]assign{set("thread_id", threadID), set("overview_message_id", overviewMessageID), set("thread_status", "active")},
		"thread_status = 'pending'")
}

// SetEventOverviewMessage records the message that shows the event's overview.
func (s *Store) SetEventOverviewMessage(ctx context.Context, guildID, eventID, messageID string) (DiscordBotEvent, error) {
	return s.changeEvent(ctx, guildID, eventID, []assign{set("overview_message_id", messageID)}, "")
}

// CloseEvent closes an active event. A second close fails as NotFound.
func (s *Store) CloseEvent(ctx context.Context, guildID, eventID string) (DiscordBotEvent, error) {
	return s.changeEvent(ctx, guildID, eventID, []assign{set("status", "closed")}, "status = 'active'")
}

// ClaimEventPostAttempt reserves the right to create a pending event's post. False if it
// is no longer pending, or if an earlier attempt holds it: an attempt is only given back
// after Discord clearly refused the post.
func (s *Store) ClaimEventPostAttempt(ctx context.Context, guildID, eventID string) (bool, error) {
	_, err := s.changeEvent(ctx, guildID, eventID,
		[]assign{setExpr("post_attempt_at", "now()")}, "thread_status = 'pending' AND post_attempt_at IS NULL")
	return heldOrNothing(err)
}

// ReleaseEventPostAttempt gives the reservation back. Only after Discord clearly refused
// to make the post. False if the event is not pending.
func (s *Store) ReleaseEventPostAttempt(ctx context.Context, guildID, eventID string) (bool, error) {
	_, err := s.changeEvent(ctx, guildID, eventID,
		[]assign{setExpr("post_attempt_at", "NULL")}, "thread_status = 'pending'")
	return heldOrNothing(err)
}

// heldOrNothing is whether a write changed a row: nothing to change is not a failure.
func heldOrNothing(err error) (bool, error) {
	if failure := (*Error)(nil); errors.As(err, &failure) && failure.Category == NotFound {
		return false, nil
	}
	return err == nil, err
}

// SoftDeleteEvent deletes the event and its tasks, and returns how many tasks went. An
// event that is not live in this guild is NotFound.
func (s *Store) SoftDeleteEvent(ctx context.Context, guildID, eventID string) (int, error) {
	return s.softDeleteEvent(ctx, guildID, eventID, nil)
}

// SoftDeleteEventAsShown is SoftDeleteEvent for a delete that was asked first: it asks
// asShown, inside the transaction, once the event is locked and its tasks are locked, with
// the event and its tasks as they now stand, and deletes nothing, failing as StaleVersion,
// unless it says they are what was shown. A task added after the check cannot be deleted
// unseen, since adding one waits for the event's lock.
func (s *Store) SoftDeleteEventAsShown(ctx context.Context, guildID, eventID string, asShown func(DiscordBotEvent, Capped[DiscordBotTask]) bool) (int, error) {
	return s.softDeleteEvent(ctx, guildID, eventID, asShown)
}

func (s *Store) softDeleteEvent(ctx context.Context, guildID, eventID string, asShown func(DiscordBotEvent, Capped[DiscordBotTask]) bool) (int, error) {
	if !eventKeyValid(guildID, eventID) {
		return 0, fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (int, error) {
		// The event's tasks are locked first, in a fixed order, so two deletes of the same
		// event, or a delete and an edit, wait on each other and cannot deadlock.
		if err := q.LockEventTasks(ctx, LockEventTasksParams{EventID: eventID, GuildID: guildID}); err != nil {
			return 0, err
		}
		if asShown != nil {
			// Then the event, which a new task has to hold shared to be added, so after this
			// what is read is all there will be. What was added while this waited is read too.
			event, err := q.LockLiveEvent(ctx, LockLiveEventParams{ID: eventID, GuildID: guildID})
			if isNoRows(err) {
				return 0, fail(NotFound, "")
			}
			if err != nil {
				return 0, err
			}
			rows, err := q.ListEventTasks(ctx, ListEventTasksParams{GuildID: guildID, EventID: eventID, RowLimit: maxEventTasks + 1})
			if err != nil {
				return 0, err
			}
			if !asShown(event, capped(rows, maxEventTasks)) {
				return 0, fail(StaleVersion, "")
			}
		}
		deleted, err := updateRecorded[struct{}](ctx, tx, tableEvents, []assign{setExpr("deleted_at", "now()")}, liveEvent, eventID, guildID)
		if err != nil {
			return 0, err
		}
		if len(deleted) == 0 {
			return 0, fail(NotFound, "")
		}
		tasks, err := updateRecorded[struct{}](ctx, tx, tableTasks, []assign{setExpr("deleted_at", "now()")},
			"event_id = $1 AND deleted_at IS NULL", eventID)
		return len(tasks), err
	})
}
