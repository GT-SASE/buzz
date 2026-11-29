package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Pure unit tests of failureOf, which takes the place of failureFromError in
// sites/discord-bot/src/db/foundation.test.ts. They need no database. Not ported:
//   - describe("client"), the deadline abandonment and "never sends a statement
//     twice": the concurrency suite covers both against a real server.
//   - "an HTTP error" and "a value that is not an error" under "reports %s with no
//     code or text": they are cases of Neon's HTTP driver and of untyped JavaScript.

// driverText stands for what a driver puts in its message, detail and hint: it can quote
// the failing row, so it must never show in a failure.
const driverText = "row text"

// summaryShape is all Error() may say: a category, and a SQLSTATE after a colon.
var summaryShape = regexp.MustCompile(`^[a-z_]+(:[0-9A-Z]{5})?$`)

// wantFailure fails unless err is the bot's error with this category and code, and says
// nothing of the driver.
func wantFailure(t testing.TB, err error, category Category, code string) {
	t.Helper()
	wantError(t, err, category, code)
	if text := err.Error(); strings.Contains(text, driverText) || !summaryShape.MatchString(text) {
		t.Errorf("Error() = %q, want only a category and a code", text)
	}
}

// connectError is what pgx returns when it cannot reach the server, made without a network.
func connectError(t testing.TB) error {
	t.Helper()
	config, err := pgconn.ParseConfig("postgres://u:p@db.invalid/x?sslmode=disable")
	noError(t, err)
	config.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	config.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("dial: " + driverText)
	}
	_, err = pgconn.ConnectConfig(t.Context(), config)
	if connect := (*pgconn.ConnectError)(nil); !errors.As(err, &connect) {
		t.Fatalf("got %T, want a *pgconn.ConnectError", err)
	}
	return err
}

// closedPoolError is what a pool returns for a call made after Close, made without a server.
func closedPoolError(t testing.TB) error {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), "postgres://u:p@127.0.0.1:1/x")
	noError(t, err)
	pool.Close()
	_, err = pool.Exec(t.Context(), "SELECT 1")
	if err == nil {
		t.Fatal("a closed pool ran a statement")
	}
	return err
}

// ports: src/db/foundation.test.ts describe("errors from the driver")
func TestErrorsFromTheDriver(t *testing.T) {
	t.Parallel()

	// ports: src/db/foundation.test.ts errors from the driver keeps only a category and the SQLSTATE of a server error
	t.Run("keeps only a category and the SQLSTATE of a server error", func(t *testing.T) {
		t.Parallel()
		err := failureOf(&pgconn.PgError{
			Severity: "ERROR", Code: "23514", Message: "failing row contains " + driverText,
			Detail: driverText, Hint: driverText, Where: driverText,
		})
		wantFailure(t, err, Constraint, "23514")
		if got := err.Error(); got != "constraint:23514" {
			t.Errorf("Error() = %q, want %q", got, "constraint:23514")
		}
		if errors.As(err, new(*pgconn.PgError)) {
			t.Error("the driver's error is still reachable under the failure")
		}
	})

	// ports: src/db/foundation.test.ts errors from the driver maps %s to %s
	t.Run("maps a code to its category", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			code     string
			category Category
		}{
			{"CF409", StaleVersion},
			{"CF429", EventTaskLimit},
			{"23505", Conflict},
			{"42501", Forbidden},
			{"57014", Unavailable},
			{"42601", Unexpected},
		} {
			t.Run(c.code+" to "+string(c.category), func(t *testing.T) {
				t.Parallel()
				wantFailure(t, failureOf(&pgconn.PgError{Severity: "ERROR", Code: c.code, Message: driverText}), c.category, c.code)
			})
		}
	})

	// A statement's error comes up with the call's own text in front of it.
	// ports: src/db/foundation.test.ts errors from the driver reads the SQLSTATE under the wrapper Drizzle puts on a failed statement
	t.Run("reads the SQLSTATE under the wrapper Drizzle puts on a failed statement", func(t *testing.T) {
		t.Parallel()
		server := &pgconn.PgError{Severity: "ERROR", Code: "CF409", Message: driverText}
		wrapped := fmt.Errorf("failed query: insert into x: %w", server)
		wantFailure(t, failureOf(wrapped), StaleVersion, "CF409")
		wantFailure(t, failureOf(fmt.Errorf("commit: %w", wrapped)), StaleVersion, "CF409")
	})

	// ports: src/db/foundation.test.ts errors from the driver reports %s with no code or text
	t.Run("reports a failure that is not the server's with no code or text", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			name     string
			err      error
			category Category
		}{
			{"a pool that lost its connection", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), Unavailable},
			{"a connection the server closed", io.EOF, Unavailable},
			{"a call on a closed pool", closedPoolError(t), Unavailable},
			// What pgx says of a connection the server ended before the pool noticed: the
			// text is all there is to match (the TestConcurrencyClient case makes a real one).
			{"a connection pgx found closed", errors.New("conn closed"), Unavailable},
			{"a deadline", fmt.Errorf("begin: %w", context.DeadlineExceeded), Unavailable},
			{"a cancelled call", context.Canceled, Unavailable},
			{"a refused connection under a wrapper", fmt.Errorf("failed query: select 1: %w",
				&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused: " + driverText)}), Unavailable},
			{"a network failure", connectError(t), Unavailable},
			{"no row", pgx.ErrNoRows, NotFound},
			{"an error of the code's own", fmt.Errorf("decode: %s", driverText), Unexpected},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				wantFailure(t, failureOf(c.err), c.category, "")
			})
		}
	})

	// The bot's own refusals come out of a transaction as they went in.
	t.Run("passes the bot's own error through, wrapped or not, and nil stays nil", func(t *testing.T) {
		t.Parallel()
		own := fail(StaleVersion, "CF409")
		if got := failureOf(own); !errors.Is(got, own) {
			t.Errorf("failureOf(own) = %v, want the same error", got)
		}
		wantFailure(t, failureOf(fmt.Errorf("work: %w", own)), StaleVersion, "CF409")
		if got := failureOf(nil); got != nil {
			t.Errorf("failureOf(nil) = %v, want nil", got)
		}
	})
}
