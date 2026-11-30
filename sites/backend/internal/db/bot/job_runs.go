package bot

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// JobName names a scheduled job. Its lock and its rows are by this name.
type JobName string

const (
	JobReminders   JobName = "reminders"
	JobHealthCheck JobName = "health_check"
)

// MaxEventIDsInResults keeps a run's row well inside the size its table allows.
const MaxEventIDsInResults = 25

const maxResultKeys = 100

var (
	resultKey     = regexp.MustCompile(`^[a-z_]{1,64}$`)
	errorCategory = regexp.MustCompile(`^[a-z_]{1,64}$`)
	errorCode     = regexp.MustCompile(`^[0-9A-Za-z_]{1,16}$`)
)

// JobResults are what a run stores: counts, plus lists of event IDs under names
// ending in _event_ids, so no message text or user input can end up in a run's
// results.
type JobResults struct {
	Counts   map[string]int
	EventIDs map[string][]string
}

// json is the object a run stores, or false if the results do not fit the rules.
func (r JobResults) json() ([]byte, bool) {
	object := make(map[string]any, len(r.Counts)+len(r.EventIDs))
	for key, count := range r.Counts {
		object[key] = count
	}
	for key, ids := range r.EventIDs {
		if _, taken := object[key]; taken || !strings.HasSuffix(key, "_event_ids") || len(ids) > MaxEventIDsInResults {
			return nil, false
		}
		for _, id := range ids {
			if !isUUID(id) {
				return nil, false
			}
		}
		object[key] = ids
	}
	if len(object) > maxResultKeys {
		return nil, false
	}
	for key := range maps.Keys(object) {
		if !resultKey.MatchString(key) {
			return nil, false
		}
	}
	encoded, err := json.Marshal(object)
	return encoded, err == nil
}

// RunFailure is a category and a code, the only form of failure a run may store.
// Discord failures use their own categories, so this is wider than Category, but
// it still has no room for message text. The zero Code is no code.
type RunFailure struct {
	Category string
	Code     string
}

func (f RunFailure) valid() bool {
	return errorCategory.MatchString(f.Category) && (f.Code == "" || errorCode.MatchString(f.Code))
}

// JobBegin is what BeginJobRun needs.
type JobBegin struct {
	JobName JobName
	// StaleAfterSeconds is how long a run may go without a heartbeat before it is
	// abandoned.
	StaleAfterSeconds int32
	// SlotStart is when the current schedule slot began: slotStart in the reminders plan.
	SlotStart time.Time
}

// BeginJobRun takes the job's lock and starts a run, the only way to start one. It
// returns the run's ID, or "" when the job is already running, or succeeded since
// SlotStart, so this invocation must do nothing.
func (s *Store) BeginJobRun(ctx context.Context, in JobBegin) (string, error) {
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (string, error) {
		if err := takeJobLock(ctx, tx, string(in.JobName)); err != nil {
			return "", err
		}
		// A run that stopped beating, or whose clock is ahead of the server's, is abandoned.
		if err := q.AbandonStaleJobRuns(ctx, AbandonStaleJobRunsParams{JobName: string(in.JobName), StaleAfterSeconds: in.StaleAfterSeconds}); err != nil {
			return "", err
		}
		if _, err := q.JobSucceededSince(ctx, JobSucceededSinceParams{JobName: string(in.JobName), SlotStart: in.SlotStart}); err == nil {
			return "", nil
		} else if !isNoRows(err) {
			return "", err
		}
		id, err := q.InsertJobRun(ctx, string(in.JobName))
		if isNoRows(err) {
			return "", nil
		}
		return id, err
	})
}

// JobFinish is what FinishJobRun needs.
type JobFinish struct {
	ID      string
	Now     time.Time
	Results JobResults
	// Failure is nil for a run that succeeded. Stored as a category and code, never as text.
	Failure *RunFailure
}

// FinishJobRun finishes a running job, under the same lock as BeginJobRun, so a
// start cannot miss a success that is committing. A run that has already finished
// fails as NotFound.
func (s *Store) FinishJobRun(ctx context.Context, in JobFinish) (JobRun, error) {
	results, ok := in.Results.json()
	if !ok || (in.Failure != nil && !in.Failure.valid()) {
		return JobRun{}, fail(InvalidInput, "")
	}
	status, summary := DiscordBotJobRunStatusSucceeded, pgtype.Text{}
	if in.Failure != nil {
		status, summary = DiscordBotJobRunStatusFailed, pgtype.Text{String: ErrorSummary(in.Failure.Category, in.Failure.Code), Valid: true}
	}
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (JobRun, error) {
		name, err := q.GetJobRunName(ctx, in.ID)
		if err != nil {
			return JobRun{}, err
		}
		if err := takeJobLock(ctx, tx, name); err != nil {
			return JobRun{}, err
		}
		return q.FinishJobRun(ctx, FinishJobRunParams{
			ID: in.ID, Status: status, FinishedAt: pgtype.Timestamptz{Time: in.Now, Valid: true}, Results: results, Error: summary,
		})
	})
}

// GetLatestJobRun is the job's newest run, or nil.
func (s *Store) GetLatestJobRun(ctx context.Context, name JobName) (*JobRun, error) {
	return read(ctx, s, func(ctx context.Context, q *Queries) (*JobRun, error) {
		return optional(q.GetLatestJobRun(ctx, string(name)))
	})
}

// GetLatestSucceededJobRun is the last run that finished without a failure, however
// long ago, or nil.
func (s *Store) GetLatestSucceededJobRun(ctx context.Context, name JobName) (*JobRun, error) {
	return read(ctx, s, func(ctx context.Context, q *Queries) (*JobRun, error) {
		return optional(q.GetLatestSucceededJobRun(ctx, string(name)))
	})
}
