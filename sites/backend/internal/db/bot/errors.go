package bot

import (
	"context"
	"errors"
	"io"
	"net"
	"regexp"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Category is how a database failure reads to a caller. It is fixed text and a
// SQLSTATE, never the driver's message, detail or hint: those can quote the
// failing row or the statement, so they stay out of callers, logs and
// job_runs. Port of src/db/errors.ts.
type Category string

const (
	// InvalidInput: refused before any query, because an input failed validation.
	InvalidInput Category = "invalid_input"
	// NotFound: no row matched. Absent and forbidden look the same on purpose.
	NotFound Category = "not_found"
	// StaleVersion: a version check failed, of a config or of what a delete was shown.
	// Reload and try again.
	StaleVersion Category = "stale_version"
	// ParentUnavailable: the channel was removed, or the event closed or deleted.
	ParentUnavailable Category = "parent_unavailable"
	// TaskChanged: the task changed after the caller read it.
	TaskChanged Category = "task_changed"
	// EventTaskLimit: the event already holds as many tasks as it may.
	EventTaskLimit Category = "event_task_limit"
	// ActorTaskLimit: this officer has created as many tasks as they may for now.
	ActorTaskLimit Category = "actor_task_limit"
	// StepAssigneeLimit: the step already has as many people as it may.
	StepAssigneeLimit Category = "step_assignee_limit" //nolint:gosec // G101: a category name, not a credential.
	// StepNotReady: the step waits on another, Engage picture added on Engage post.
	StepNotReady Category = "step_not_ready"
	Conflict     Category = "conflict"
	Constraint   Category = "constraint"
	Forbidden    Category = "forbidden"
	Unavailable  Category = "unavailable"
	Unexpected   Category = "unexpected"
)

// Error is a failure of the bot's database layer: a category and the SQLSTATE
// behind it, empty when there is none. Every function in this package returns
// nothing else, so callers read it with errors.As.
type Error struct {
	Category Category
	Code     string
}

// Error is the one form of a failure that may be stored in job_runs.error or
// logged: the category, then ":" and the code when there is one.
func (e *Error) Error() string { return ErrorSummary(string(e.Category), e.Code) }

// ErrorSummary is the text job_runs.error holds for a failure.
func ErrorSummary(category, code string) string {
	if code == "" {
		return category
	}
	return category + ":" + code
}

func fail(category Category, code string) *Error { return &Error{category, code} }

// categoryByCode names the SQLSTATEs the bot's own checks raise (CF4xx) and the
// ones its statements are expected to meet.
var categoryByCode = map[string]Category{
	"CF409": StaleVersion,
	"CF410": ParentUnavailable,
	"CF412": TaskChanged,
	"CF429": EventTaskLimit,
	"CF430": ActorTaskLimit,
	"CF425": StepNotReady,
	"CF431": StepAssigneeLimit,
	"23505": Conflict,
	"23502": Constraint,
	"23503": Constraint,
	"23514": Constraint,
	"22023": Constraint,
	"22P02": Constraint,
	"22P05": Constraint,
	"22007": Constraint,
	"22008": Constraint,
	"42501": Forbidden,
	// Lost a lock or was cancelled: nothing was wrong with the request, so try later.
	"40001": Unavailable,
	"40P01": Unavailable,
	"55P03": Unavailable,
	"57014": Unavailable,
	// The server ended a transaction that sat idle or ran past its limit (see transact).
	"25P03": Unavailable,
	"25P04": Unavailable,
}

// SQLSTATE classes that say the server could not do the work now, not that it
// was wrong: connection, resources, operator intervention, system.
var unavailableClasses = map[string]bool{"08": true, "53": true, "57": true, "58": true, "XX": true}

// A refused login or role looks like any other refusal.
var forbiddenClasses = map[string]bool{"28": true}

var sqlstatePattern = regexp.MustCompile(`^[0-9A-Z]{5}$`)

func fromCode(code string) *Error {
	if !sqlstatePattern.MatchString(code) {
		return fail(Unavailable, "")
	}
	if category, ok := categoryByCode[code]; ok {
		return fail(category, code)
	}
	switch class := code[:2]; {
	case forbiddenClasses[class]:
		return fail(Forbidden, code)
	case unavailableClasses[class]:
		return fail(Unavailable, code)
	}
	return fail(Unexpected, code)
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// raise is what the bot's own checks return inside a transaction, as a
// database error would be: it rolls the transaction back and reads the same.
func raise(code string) error { return fromCode(code) }

// failureOf reads only the SQLSTATE of what a statement returned, never its
// message. An error the server raised is read by its code. Context expiry, a
// connection that could not be made or was lost, and a closed pool mean the
// server could not do the work now: Unavailable. Anything else is a fault in
// the code and is Unexpected, so it is not retried as an outage. A nil error is
// nil.
func failureOf(err error) error {
	if err == nil {
		return nil
	}
	if own := (*Error)(nil); errors.As(err, &own) {
		return own
	}
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) {
		return fromCode(pgErr.Code)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fail(NotFound, "")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE),
		pgconn.Timeout(err):
		return fail(Unavailable, "")
	}
	var connect *pgconn.ConnectError
	var network net.Error
	// The pool's own "closed pool" (puddle.ErrClosedPool) and pgx's "conn closed", for a
	// connection the server ended that the pool had not noticed, by their text: neither
	// is an error value this module can name.
	text := err.Error()
	if errors.As(err, &connect) || errors.As(err, &network) || strings.Contains(text, "closed pool") || strings.Contains(text, "conn closed") {
		return fail(Unavailable, "")
	}
	return fail(Unexpected, "")
}
