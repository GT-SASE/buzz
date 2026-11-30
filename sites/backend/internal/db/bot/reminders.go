package bot

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// The statements of the task reminder run and of the event reminder run, ports of
// src/db/reminders.ts and the reminder parts of src/db/event-steps.ts. Dates are
// YYYY-MM-DD text, as the run plans in them, and kinds are the names of the enum.

const (
	reminderPageSize = 500
	reminderMaxPages = 20
	maxStaleClaims   = 500
	// maxReminderEvents is how many events one run reads.
	maxReminderEvents = 500
	// firstTaskID sorts before every row of a page.
	firstTaskID = "00000000-0000-0000-0000-000000000000"
)

// dbDate is a date as the tables hold it: a real date from 2000-01-01 to 9999-12-31.
func dbDate(value string) (pgtype.Date, bool) {
	t, err := time.Parse(time.DateOnly, value)
	if err != nil || t.Format(time.DateOnly) != value || t.Year() < 2000 {
		return pgtype.Date{}, false
	}
	return pgtype.Date{Time: t, Valid: true}, true
}

func instant(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// ReminderKey names one task reminder: the task, which of the four kinds, and the
// due date it was for, so moving a deadline re-arms its reminders.
type ReminderKey struct{ TaskID, Kind, DueDate string }

// valid is the key's date and ID, checked before any query.
func (k ReminderKey) valid() (pgtype.Date, bool) {
	date, ok := dbDate(k.DueDate)
	return date, ok && isUUID(k.TaskID)
}

// TaskAsRead is the task as a caller read it. A claim that names this fails as
// TaskChanged if the task has since been reassigned or edited, because what the
// caller rendered is out of date.
type TaskAsRead struct {
	AssigneeID string
	UpdatedAt  time.Time
}

// ReminderLogRow is one row of a task's reminder log.
type ReminderLogRow struct {
	Kind, DueDate, State string
	ClaimedAt            time.Time
}

// ReminderCandidate is one task the reminder run may act on, with the event it is
// in and its whole log.
type ReminderCandidate struct {
	TaskID, EventID, GuildID, AssigneeID, Description, DueDate, Status string
	// UpdatedAt is the version this read saw, for a claim to compare with.
	UpdatedAt                           time.Time
	EventName                           string
	ThreadID                            *string
	EventStatus, ThreadStatus, Timezone string
	Log                                 []ReminderLogRow
}

// ListReminderCandidates is the open tasks due up to lastDueDate, across all guilds,
// with every condition that can stop a send: the task, its event, its channel and the
// guild's reminder switch. Each carries its whole log, whatever the due date, and the
// planner decides what has gone out. Pages follow (due date, id), so a row changed
// during the read cannot shift a later page. Truncated means rows remain unread: the
// latest due, which the next run reaches once earlier tasks have left this list.
func (s *Store) ListReminderCandidates(ctx context.Context, lastDueDate string) (Capped[ReminderCandidate], error) {
	last, ok := dbDate(lastDueDate)
	if !ok {
		return Capped[ReminderCandidate]{}, fail(InvalidInput, "")
	}
	var rows []ReminderCandidate
	afterDate, afterID := pgtype.Date{Time: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), Valid: true}, firstTaskID
	for range reminderMaxPages {
		page, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ReminderCandidate, error) {
			tasks, err := q.ListReminderCandidates(ctx, ListReminderCandidatesParams{
				LastDueDate: last, AfterDate: afterDate, AfterID: afterID, PageSize: reminderPageSize,
			})
			if err != nil || len(tasks) == 0 {
				return nil, err
			}
			ids := make([]string, len(tasks))
			for i, t := range tasks {
				ids[i] = t.ID
			}
			logs, err := q.ListReminderLogs(ctx, ids)
			if err != nil {
				return nil, err
			}
			byTask := make(map[string][]ReminderLogRow, len(tasks))
			for _, l := range logs {
				byTask[l.TaskID] = append(byTask[l.TaskID], ReminderLogRow{Kind: string(l.Kind), DueDate: l.DueDate, State: string(l.State), ClaimedAt: l.ClaimedAt})
			}
			out := make([]ReminderCandidate, len(tasks))
			for i, t := range tasks {
				out[i] = ReminderCandidate{
					TaskID: t.ID, EventID: t.EventID, GuildID: t.GuildID, AssigneeID: t.AssigneeID, Description: t.Description,
					DueDate: t.DueDate, Status: string(t.Status), UpdatedAt: t.UpdatedAt, EventName: t.EventName, ThreadID: t.ThreadID,
					EventStatus: string(t.EventStatus), ThreadStatus: string(t.ThreadStatus), Timezone: t.Timezone, Log: byTask[t.ID],
				}
			}
			return out, nil
		})
		if err != nil {
			return Capped[ReminderCandidate]{}, err
		}
		rows = append(rows, page...)
		if len(page) < reminderPageSize {
			return Capped[ReminderCandidate]{Rows: rows}, nil
		}
		end := page[len(page)-1]
		date, _ := dbDate(end.DueDate)
		afterDate, afterID = date, end.TaskID
	}
	return Capped[ReminderCandidate]{Rows: rows, Truncated: true}, nil
}

// StaleClaim is a claim left unfinished by a run the platform has since stopped.
type StaleClaim struct {
	TaskID, Kind, DueDate, ClaimToken string
	Attempts                          int32
	// RefusedAttempts are the attempts known not to have reached anyone.
	RefusedAttempts int32
	ClaimedAt       time.Time
}

// ListStaleClaims is the claims left unfinished since before the cutoff, oldest first.
func (s *Store) ListStaleClaims(ctx context.Context, claimedBefore time.Time) (Capped[StaleClaim], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ListStaleClaimsRow, error) {
		return q.ListStaleClaims(ctx, ListStaleClaimsParams{ClaimedBefore: instant(claimedBefore), RowLimit: maxStaleClaims + 1})
	})
	out := make([]StaleClaim, len(rows))
	for i, r := range rows {
		out[i] = StaleClaim{TaskID: r.TaskID, Kind: string(r.Kind), DueDate: r.DueDate, ClaimToken: r.ClaimToken, Attempts: r.Attempts, RefusedAttempts: r.RefusedAttempts, ClaimedAt: r.ClaimedAt}
	}
	return capped(out, maxStaleClaims), err
}

// refuseIfTaskChanged raises TaskChanged if the task is the one the caller read, due
// that day and open, but no longer has the assignee and version it read. A caller
// that read nothing has nothing to be out of date.
func refuseIfTaskChanged(ctx context.Context, q *Queries, key ReminderKey, due pgtype.Date, asRead *TaskAsRead) error {
	if asRead == nil {
		return nil
	}
	changed, err := q.TaskChangedSinceRead(ctx, TaskChangedSinceReadParams{
		TaskID: key.TaskID, DueDate: due, AssigneeID: asRead.AssigneeID, UpdatedAt: instant(asRead.UpdatedAt),
	})
	if err != nil {
		return err
	}
	if changed {
		return raise("CF412")
	}
	return nil
}

// ClaimReminder is the claim token, or "" if someone else holds the reminder, the task
// has moved on, or its event, channel or guild no longer allow reminders.
func (s *Store) ClaimReminder(ctx context.Context, key ReminderKey, asRead *TaskAsRead) (string, error) {
	due, ok := key.valid()
	if !ok {
		return "", fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, _ pgx.Tx) (string, error) {
		if err := refuseIfTaskChanged(ctx, q, key, due, asRead); err != nil {
			return "", err
		}
		token, err := q.ClaimReminder(ctx, ClaimReminderParams{Kind: DiscordBotReminderKind(key.Kind), TaskID: key.TaskID, DueDate: due})
		if isNoRows(err) {
			return "", nil
		}
		return token, err
	})
}

// reclaim takes over a stale claim given its last token. "" if that is no longer possible.
func (s *Store) reclaim(ctx context.Context, key ReminderKey, claimToken string, staleAfter time.Duration, asRead *TaskAsRead) (string, error) {
	due, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return "", fail(InvalidInput, "")
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, _ pgx.Tx) (string, error) {
		if err := refuseIfTaskChanged(ctx, q, key, due, asRead); err != nil {
			return "", err
		}
		token, err := q.ReclaimReminder(ctx, ReclaimReminderParams{
			TaskID: key.TaskID, Kind: DiscordBotReminderKind(key.Kind), DueDate: due, ClaimToken: claimToken, StaleSeconds: int32(staleAfter.Seconds()), //nolint:gosec // G115: a few minutes.
		})
		if isNoRows(err) {
			return "", nil
		}
		return token, err
	})
}

// What became of a stale claim.
const (
	// StaleReclaimed: taken over. Send the reminder and mark it with the new token.
	StaleReclaimed = "reclaimed"
	// StaleClosed: the task is done, deleted or moved, or its event is closed or deleted,
	// its forum no longer managed or its post gone, so the claim was recorded as skipped.
	StaleClosed = "closed"
	// StaleLeft: left alone, and may come back: fresh, reminders paused, or someone
	// else's now.
	StaleLeft = "left"
)

// StaleOutcome is what ResolveStaleClaim did. ClaimToken is set for StaleReclaimed.
type StaleOutcome struct{ Outcome, ClaimToken string }

// ResolveStaleClaim deals with one claim from ListStaleClaims. Without it a claim on a
// finished task would stay listed forever, since a reclaim refuses it. A claim is
// closed when its task is finished or can no longer be reminded where it is, not when
// reminders are merely paused, because a closed claim would not go out if they were
// turned back on.
func (s *Store) ResolveStaleClaim(ctx context.Context, key ReminderKey, claimToken string, staleAfter time.Duration, asRead *TaskAsRead) (StaleOutcome, error) {
	token, err := s.reclaim(ctx, key, claimToken, staleAfter, asRead)
	if err != nil {
		return StaleOutcome{}, err
	}
	if token != "" {
		return StaleOutcome{StaleReclaimed, token}, nil
	}
	outcome, err := s.CloseStaleClaim(ctx, key, claimToken)
	return StaleOutcome{Outcome: outcome}, err
}

// CloseStaleClaim closes a stale claim if its task is finished, deleted or moved to
// another date, or its event is closed or deleted, its forum is no longer managed or
// its post is gone, and otherwise leaves it exactly as it is, with no takeover and no
// rise in attempts. The answer is StaleClosed or StaleLeft.
func (s *Store) CloseStaleClaim(ctx context.Context, key ReminderKey, claimToken string) (string, error) {
	due, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return "", fail(InvalidInput, "")
	}
	closed, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.CloseStaleClaim(ctx, CloseStaleClaimParams{TaskID: key.TaskID, Kind: DiscordBotReminderKind(key.Kind), DueDate: due, ClaimToken: claimToken})
	})
	if err != nil {
		return "", err
	}
	if closed > 0 {
		return StaleClosed, nil
	}
	return StaleLeft, nil
}

// MarkReminderSent is false if the token no longer holds the claim.
func (s *Store) MarkReminderSent(ctx context.Context, key ReminderKey, claimToken, messageID string) (bool, error) {
	due, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return false, fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.MarkReminderSent(ctx, MarkReminderSentParams{MessageID: &messageID, TaskID: key.TaskID, Kind: DiscordBotReminderKind(key.Kind), DueDate: due, ClaimToken: claimToken})
	})
	return n > 0, err
}

// MarkReminderSkipped is false if the token no longer holds the claim.
func (s *Store) MarkReminderSkipped(ctx context.Context, key ReminderKey, claimToken string) (bool, error) {
	due, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return false, fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.MarkReminderSkipped(ctx, MarkReminderSkippedParams{TaskID: key.TaskID, Kind: DiscordBotReminderKind(key.Kind), DueDate: due, ClaimToken: claimToken})
	})
	return n > 0, err
}

// RecordReminderRefused records that this claim's send is known not to have reached
// anyone, so it does not count as a message someone may have been notified by. False
// if the token no longer holds the claim, or this attempt has been recorded already.
func (s *Store) RecordReminderRefused(ctx context.Context, key ReminderKey, claimToken string) (bool, error) {
	due, ok := key.valid()
	if !ok || !isUUID(claimToken) {
		return false, fail(InvalidInput, "")
	}
	n, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.RecordReminderRefused(ctx, RecordReminderRefusedParams{TaskID: key.TaskID, Kind: DiscordBotReminderKind(key.Kind), DueDate: due, ClaimToken: claimToken})
	})
	return n > 0, err
}

// CanonicalTimezone is how the database spells a zone name given in any case (the spelling
// it checked a guild's setting against when it was saved), or "" if it does not know the
// zone. It reads the list of zones, which is not cheap: ask it only for a name the
// runtime does not know as written.
func (s *Store) CanonicalTimezone(ctx context.Context, name string) (string, error) {
	if !isStoredText(name, maxTimezoneLength) {
		return "", fail(InvalidInput, "")
	}
	spelled, err := read(ctx, s, func(ctx context.Context, q *Queries) (string, error) {
		var spelled string
		err := q.db.QueryRow(ctx, "SELECT name FROM pg_timezone_names WHERE lower(name) = lower($1) ORDER BY name = $1 DESC, name LIMIT 1", name).Scan(&spelled)
		return spelled, err
	})
	if failure := (*Error)(nil); errors.As(err, &failure) && failure.Category == NotFound {
		return "", nil
	}
	return spelled, err
}

// GetEventChannel is the forum a live event of the guild is in, and false if there is
// no such event.
func (s *Store) GetEventChannel(ctx context.Context, guildID, eventID string) (string, bool, error) {
	if !isUUID(eventID) {
		return "", false, fail(InvalidInput, "")
	}
	channel, err := read(ctx, s, func(ctx context.Context, q *Queries) (string, error) {
		return q.GetEventChannel(ctx, GetEventChannelParams{ID: eventID, GuildID: guildID})
	})
	if failure := (*Error)(nil); errors.As(err, &failure) && failure.Category == NotFound {
		return "", false, nil
	}
	return channel, err == nil, err
}

// MarkEventThreadMissing records that the post of a live event with an active post is
// gone, as the run found when Discord said so. NotFound if nothing changed.
func (s *Store) MarkEventThreadMissing(ctx context.Context, guildID, eventID string) error {
	if !isUUID(eventID) {
		return fail(InvalidInput, "")
	}
	_, err := transact(ctx, s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (struct{}, error) {
		changed, err := updateRecorded[struct{}](ctx, tx, tableEvents, []assign{set("thread_status", "missing")},
			"id = $1 AND guild_id = $2 AND deleted_at IS NULL AND thread_status = 'active'", eventID, guildID)
		if err == nil && len(changed) == 0 {
			err = fail(NotFound, "")
		}
		return struct{}{}, err
	})
	return err
}
