// Package bot is the Discord bot's database layer: every statement the bot sends
// to the discord_bot schema, as the bot_app role. It ports sites/discord-bot/src/db.
// Nothing else imports the sqlc output or names a discord_bot table; depguard
// holds that line (.golangci.yml).
//
// Failures are *Error values: a category and a SQLSTATE, never the driver's
// message (errors.go).
//
// # Lock order
//
// The database has no triggers, so each write takes its own locks, parent
// before child and in key order, which is what keeps two writers over the same
// rows from deadlocking:
//
//  1. a job's advisory lock, taken first and alone, with a 3 s lock_timeout;
//  2. guild_config, FOR UPDATE;
//  3. managed_channels, FOR NO KEY UPDATE, ordered by key;
//  4. the event, FOR SHARE (requireOpenEvent), then the quota advisory locks, the
//     event's and then the officer's;
//  5. the row itself (tasks, event_steps, event_step_assignees), FOR NO KEY UPDATE,
//     ordered by key. updateRecorded does this for every tracked table.
//
// A write that holds a lock on a lower number never asks for one on a higher. One
// family takes number 5 before 4, on purpose: a write on an event's step locks the
// step FOR UPDATE, then its event (FOR SHARE, or FOR UPDATE for the pickup time), so two
// writes on one step queue on it. Nothing locks an event's existing steps while it holds
// the event, so the two orders never meet (event_step_writes.go).
package bot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
)

// DefaultDeadline bounds a handler's work that Discord is not waiting on.
const DefaultDeadline = 8 * time.Second

// InteractionDeadline is for a request Discord is waiting on. Discord allows 3
// seconds for the first reply. The read has to fit a cold function and a Neon
// compute waking from suspend, and still leave time for a fixed reply if it
// fails. An interaction handler makes one such read and defers anything more.
const InteractionDeadline = 2200 * time.Millisecond

// Store runs the bot's statements on a pool, each bounded by a deadline.
type Store struct {
	pool     *pgxpool.Pool
	deadline time.Duration
}

// NewStore wraps a pool opened by Open, or by testdb.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, deadline: DefaultDeadline}
}

// Open connects the bot_app role from DISCORD_BOT_DATABASE_URL's value. Like
// db.Connect it dials nothing until the first statement.
func Open(ctx context.Context, rawURL string) (*Store, error) {
	if rawURL == "" {
		return nil, errors.New("bot: DISCORD_BOT_DATABASE_URL is not set")
	}
	pool, err := db.Connect(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("bot: %w", err)
	}
	return NewStore(pool), nil
}

// WithDeadline is the same store with another limit on each call. One over the
// limit is abandoned and fails as Unavailable.
func (s *Store) WithDeadline(deadline time.Duration) *Store {
	return &Store{pool: s.pool, deadline: deadline}
}

// Deadline is the limit on each call, for a handler that shares it among several.
func (s *Store) Deadline() time.Duration { return s.deadline }

// Close closes the pool.
func (s *Store) Close() { s.pool.Close() }

// read runs one statement, or a few reads that need no lock, on the pool. A write
// is not a read: it goes through write or transact.
func read[T any](ctx context.Context, s *Store, work func(ctx context.Context, q *Queries) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()
	value, err := work(ctx, New(s.pool))
	if err != nil {
		var zero T
		return zero, failureOf(err)
	}
	return value, nil
}

// transact runs work in a transaction: it takes its row locks, checks what it
// read and writes, all or nothing. Return raise(...) to refuse. The quota
// checks need the default isolation, read committed, so none is set here.
//
// The call is abandoned at the store's deadline, as a lost request is, and the
// server is told the same limit: SET LOCAL statement_timeout cancels a statement
// that outlives it, idle_in_transaction_session_timeout ends a transaction the
// caller left idle, and transaction_timeout (Postgres 17 and later) bounds the whole
// of it, so its locks go and nothing can commit after the caller was told it failed. A
// COMMIT already sent is not abandoned: it gets up to two seconds more, so the
// caller is told what the server did. Nothing is ever sent twice. A caller told
// Unavailable may still have had a single statement land, as with any lost reply.
func transact[T any](ctx context.Context, s *Store, work func(ctx context.Context, q *Queries, tx pgx.Tx) (T, error)) (T, error) {
	var zero T
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return zero, failureOf(err)
	}
	// The deadline is a whole number of milliseconds, which is all SET LOCAL takes
	// and cannot carry anything but digits.
	ms := max(s.deadline.Milliseconds(), 1)
	value, err := func() (T, error) {
		limits := fmt.Sprintf("SET LOCAL statement_timeout = %[1]d; SET LOCAL idle_in_transaction_session_timeout = %[1]d", ms)
		if serverMajor(tx.Conn()) >= 17 {
			limits += fmt.Sprintf("; SET LOCAL transaction_timeout = %d", ms)
		}
		if _, err := tx.Exec(ctx, limits); err != nil {
			return zero, err
		}
		return work(ctx, New(tx), tx)
	}()
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		// The context may be spent, so the rollback gets its own short one.
		rollback, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		_ = tx.Rollback(rollback)
		return zero, failureOf(err)
	}
	commit, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer stop()
	if err := tx.Commit(commit); err != nil {
		return zero, failureOf(err)
	}
	return value, nil
}

// write runs one write statement, or a few, with no lock or check of its own. Like
// every write it runs in a transaction with the deadline's limits, so the server can
// cancel it and nothing it started outlives the call; a bare statement on the pool
// would have only the role's 10 s limit.
func write[T any](ctx context.Context, s *Store, work func(ctx context.Context, q *Queries) (T, error)) (T, error) {
	return transact(ctx, s, func(ctx context.Context, q *Queries, _ pgx.Tx) (T, error) { return work(ctx, q) })
}

// serverMajor is the major version of the server on this connection, from the
// server_version it reported when the connection opened (so it costs no round trip),
// or 0 when it did not say. transaction_timeout exists from Postgres 17.
func serverMajor(conn *pgx.Conn) int { return majorOf(conn.PgConn().ParameterStatus("server_version")) }

// majorOf is the leading number of a server_version such as "17.5" or "16.9 (Ubuntu)".
func majorOf(version string) int {
	end := 0
	for end < len(version) && version[end] >= '0' && version[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(version[:end]) // no digits is 0
	return n
}

// takeJobLock takes the job's lock until the transaction ends, so a finish and a
// start cannot pass each other. It gives up after three seconds rather than
// queue behind a stuck one.
func takeJobLock(ctx context.Context, tx pgx.Tx, jobName string) error {
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '3s'"); err != nil {
		return err
	}
	return New(tx).LockJob(ctx, "job_runs:"+jobName)
}
