package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// EventReminderKey names one event reminder: the event, the kind, and the local date
// the message is for. The claim refuses a date after the event (Engage picture late
// excepted), or other than today or yesterday in the guild's zone.
type EventReminderKey struct{ EventID, Kind, ReminderDate string }

func (k EventReminderKey) valid() (pgtype.Date, bool) {
	date, ok := dbDate(k.ReminderDate)
	return date, ok && isUUID(k.EventID)
}

// EventStep is what the reminders read of one step of an event.
type EventStep struct {
	Kind, Status string
	// CompletedAt is when it was done, such as Engage post for the picture reminder.
	CompletedAt *time.Time
	// NotNeeded is for Slides alone: whether it is marked not needed.
	NotNeeded bool
}

// EventAssignee is a live assignment to a step.
type EventAssignee struct{ Kind, UserID string }

// EventReminderLogRow is one row of an event's reminder log.
type EventReminderLogRow struct {
	Kind, ReminderDate, State string
	ClaimedAt                 time.Time
}

// EventReminderCandidate is a live, active event on an active channel in a guild with
// reminders on, dated on or after the date asked for, with what the event reminder
// run needs to plan its messages.
type EventReminderCandidate struct {
	ID, GuildID, Name, EventDate string
	ThreadID                     *string
	ThreadStatus                 string
	CreatedBy                    string
	// PickupTime is HH:MM, or nil if not set.
	PickupTime *string
	Timezone   string
	// EventsDirectorRoleID is the Events Directors role, pinged for a step nobody is on.
	EventsDirectorRoleID string
	// MarketingRoleID and EventsCommitteeRoleID are nil until /setup sets them.
	MarketingRoleID, EventsCommitteeRoleID *string
	Steps                                  []EventStep
	Assignees                              []EventAssignee
	Log                                    []EventReminderLogRow
}

// hoursAndMinutes is a time of day as HH:MM.
func hoursAndMinutes(t pgtype.Time) *string {
	if !t.Valid {
		return nil
	}
	minutes := t.Microseconds / 60_000_000
	text := fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
	return &text
}

// ListEventReminderCandidates is every live active event dated fromDate or later, or
// whose Engage picture ping may still be due after the event, across all guilds,
// whose channel is active and whose guild has reminders on, with its steps, live
// assignments and the log rows dated fromDate or later. Pass a date early enough for
// every zone, such as yesterday in UTC, and decide per guild which events are due.
// Soonest first.
func (s *Store) ListEventReminderCandidates(ctx context.Context, fromDate string) (Capped[EventReminderCandidate], error) {
	from, ok := dbDate(fromDate)
	if !ok {
		return Capped[EventReminderCandidate]{}, fail(InvalidInput, "")
	}
	events, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]EventReminderCandidate, error) {
		page, err := q.ListEventReminderEvents(ctx, ListEventReminderEventsParams{FromDate: from, RowLimit: maxReminderEvents + 1})
		if err != nil || len(page) == 0 {
			return nil, err
		}
		ids := make([]string, len(page))
		out := make([]EventReminderCandidate, len(page))
		index := make(map[string]int, len(page))
		for i, e := range page {
			ids[i], index[e.ID] = e.ID, i
			out[i] = EventReminderCandidate{
				ID: e.ID, GuildID: e.GuildID, Name: e.Name, EventDate: e.EventDate, ThreadID: e.ThreadID, ThreadStatus: string(e.ThreadStatus),
				CreatedBy: e.CreatedBy, PickupTime: hoursAndMinutes(e.PickupTime), Timezone: e.Timezone,
				EventsDirectorRoleID: e.EventsDirectorRoleID, MarketingRoleID: e.MarketingRoleID, EventsCommitteeRoleID: e.EventsCommitteeRoleID,
			}
		}
		steps, err := q.ListEventReminderSteps(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, step := range steps {
			e := &out[index[step.EventID]]
			e.Steps = append(e.Steps, EventStep{Kind: string(step.Kind), Status: string(step.Status), CompletedAt: step.CompletedAt, NotNeeded: step.NotNeeded})
		}
		assignees, err := q.ListEventReminderAssignees(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, a := range assignees {
			e := &out[index[a.EventID]]
			e.Assignees = append(e.Assignees, EventAssignee{Kind: string(a.Kind), UserID: a.UserID})
		}
		logs, err := q.ListEventReminderLogs(ctx, ListEventReminderLogsParams{EventIds: ids, FromDate: from})
		if err != nil {
			return nil, err
		}
		for _, l := range logs {
			e := &out[index[l.EventID]]
			e.Log = append(e.Log, EventReminderLogRow{Kind: string(l.Kind), ReminderDate: l.ReminderDate, State: string(l.State), ClaimedAt: l.ClaimedAt})
		}
		return out, nil
	})
	return capped(events, maxReminderEvents), err
}

// EventReminderStaleClaim is an event reminder claim left unfinished.
type EventReminderStaleClaim struct {
	EventID, Kind, ReminderDate, ClaimToken string
	Attempts                                int32
	ClaimedAt                               time.Time
}

// ListStaleEventReminderClaims is the claims left unfinished since before the cutoff,
// oldest first.
func (s *Store) ListStaleEventReminderClaims(ctx context.Context, claimedBefore time.Time) (Capped[EventReminderStaleClaim], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ListStaleEventReminderClaimsRow, error) {
		return q.ListStaleEventReminderClaims(ctx, ListStaleEventReminderClaimsParams{ClaimedBefore: instant(claimedBefore), RowLimit: maxStaleClaims + 1})
	})
	out := make([]EventReminderStaleClaim, len(rows))
	for i, r := range rows {
		out[i] = EventReminderStaleClaim{EventID: r.EventID, Kind: string(r.Kind), ReminderDate: r.ReminderDate, ClaimToken: r.ClaimToken, Attempts: r.Attempts, ClaimedAt: r.ClaimedAt}
	}
	return capped(out, maxStaleClaims), err
}

// ClaimEventReminder is the claim token, or "" if someone else holds the reminder, or
// it is not due: the event is not live and active, its channel or the guild's
// reminders are off, the date does not suit the kind, or a pickup reminder's Food
// pickup is not set up.
func (s *Store) ClaimEventReminder(ctx context.Context, key EventReminderKey) (string, error) {
	date, ok := key.valid()
	if !ok {
		return "", fail(InvalidInput, "")
	}
	token, err := write(ctx, s, func(ctx context.Context, q *Queries) (string, error) {
		token, err := q.ClaimEventReminder(ctx, ClaimEventReminderParams{Kind: DiscordBotEventReminderKind(key.Kind), ReminderDate: date, EventID: key.EventID})
		if isNoRows(err) {
			return "", nil
		}
		return token, err
	})
	return token, err
}

// ReclaimEventReminder takes over a stale claim given its last token. "" if that is
// not possible.
func (s *Store) ReclaimEventReminder(ctx context.Context, key EventReminderKey, claimToken string, staleAfter time.Duration) (string, error) {
	date, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return "", fail(InvalidInput, "")
	}
	return write(ctx, s, func(ctx context.Context, q *Queries) (string, error) {
		token, err := q.ReclaimEventReminder(ctx, ReclaimEventReminderParams{
			EventID: key.EventID, Kind: DiscordBotEventReminderKind(key.Kind), ReminderDate: date, ClaimToken: claimToken, StaleSeconds: int32(staleAfter.Seconds()), //nolint:gosec // G115: a few minutes.
		})
		if isNoRows(err) {
			return "", nil
		}
		return token, err
	})
}

// MarkEventReminderSent is false if the token no longer holds the claim.
func (s *Store) MarkEventReminderSent(ctx context.Context, key EventReminderKey, claimToken, messageID string) (bool, error) {
	date, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return false, fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.MarkEventReminderSent(ctx, MarkEventReminderSentParams{MessageID: &messageID, EventID: key.EventID, Kind: DiscordBotEventReminderKind(key.Kind), ReminderDate: date, ClaimToken: claimToken})
	})
	return n > 0, err
}

// MarkEventReminderSkipped is for a claimed reminder deliberately not sent. False if
// the token no longer holds the claim.
func (s *Store) MarkEventReminderSkipped(ctx context.Context, key EventReminderKey, claimToken string) (bool, error) {
	date, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return false, fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.MarkEventReminderSkipped(ctx, MarkEventReminderSkippedParams{EventID: key.EventID, Kind: DiscordBotEventReminderKind(key.Kind), ReminderDate: date, ClaimToken: claimToken})
	})
	return n > 0, err
}

// CloseStaleEventClaim closes a stale event reminder claim that no plan named, once
// its event is read again and shows it can never go out: the event is gone, deleted
// or closed, its post is gone, or it was dated before beforeDate, a day already past
// in every guild. A kind that may go out after its event, Engage picture late, is
// judged by its own day instead. Anything else is left as it is, with no takeover and
// no rise in attempts: a guild with reminders off, whatever its events, and a live
// event the candidate read left out, such as one in a forum no longer managed, which
// may be added back. StaleClosed only when this call recorded it skipped.
func (s *Store) CloseStaleEventClaim(ctx context.Context, key EventReminderKey, claimToken, beforeDate string) (string, error) {
	date, ok := key.valid()
	before, beforeOK := dbDate(beforeDate)
	if !ok || !beforeOK || !isUUID(claimToken) {
		return "", fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.CloseStaleEventClaim(ctx, CloseStaleEventClaimParams{
			EventID: key.EventID, Kind: DiscordBotEventReminderKind(key.Kind), ReminderDate: date, ClaimToken: claimToken, BeforeDate: before,
		})
	})
	if err != nil {
		return "", err
	}
	if n > 0 {
		return StaleClosed, nil
	}
	return StaleLeft, nil
}
