package bot

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// statements is every statement the pool has sent, in order (sqlLog is in concurrency_test.go).
func (l *sqlLog) statements() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.sql)
}

func (l *sqlLog) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sql = nil
}

// A write is a transaction under the deadline's limits, which the server enforces: a
// bare statement on the pool would have only the role's 10 s, and a claim cancelled by
// the caller's deadline could still land and make a Discord retry skip the interaction.
// A read is not a transaction.
func TestWritesRunUnderTheDeadlinesOnTheServer(t *testing.T) {
	t.Parallel()
	_, b := newStore(t)
	cfg, err := pgxpool.ParseConfig(b.BotURL)
	noError(t, err)
	log := &sqlLog{}
	cfg.ConnConfig.Tracer = log
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	noError(t, err)
	t.Cleanup(pool.Close)
	s := NewStore(pool).WithDeadline(3 * time.Second)
	ctx := context.Background()

	// indexOf is where the first statement with this text sits among the ones sent.
	indexOf := func(sent []string, text string) int {
		return slices.IndexFunc(sent, func(sql string) bool { return strings.Contains(sql, text) })
	}
	for name, call := range map[string]func() error{
		"ClaimInteraction":        func() error { _, err := s.ClaimInteraction(ctx, fakeID()); return err },
		"ExpireInteractionClaims": func() error { _, err := s.ExpireInteractionClaims(ctx); return err },
	} {
		log.forget()
		noError(t, call())
		sent := log.statements()
		begin, limits, statement, commit := indexOf(sent, "begin"), indexOf(sent, "SET LOCAL statement_timeout = 3000"), indexOf(sent, "interaction_claims"), indexOf(sent, "commit")
		if begin < 0 || begin >= limits || limits >= statement || statement >= commit {
			t.Errorf("%s sent %q: want begin, the limits, the statement and commit in that order", name, sent)
		}
		if !strings.Contains(sent[limits], "idle_in_transaction_session_timeout = 3000") {
			t.Errorf("%s sent no idle-in-transaction limit: %q", name, sent[limits])
		}
	}

	log.forget()
	_, err = s.GetGuildConfig(ctx, fakeID())
	noError(t, err)
	if sent := log.statements(); indexOf(sent, "begin") >= 0 {
		t.Errorf("a read began a transaction: %q", sent)
	}
}

// transaction_timeout exists from Postgres 17 and is set only there.
func TestTransactionTimeoutIsSetOnlyWhereTheServerHasIt(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]int{"17.5": 17, "18.6": 18, "16.9 (Ubuntu 16.9-1)": 16, "17beta1": 17, "": 0, "unknown": 0} {
		if got := majorOf(version); got != want {
			t.Errorf("majorOf(%q) = %d, want %d", version, got, want)
		}
	}
	_, b := newStore(t)
	conn, err := b.Pool.Acquire(t.Context())
	noError(t, err)
	defer conn.Release()
	if major := serverMajor(conn.Conn()); major < 17 {
		t.Fatalf("the test server is Postgres %d; the suite needs 17 or later", major)
	}
	// On such a server a transaction carries all three limits.
	s := NewStore(b.Pool).WithDeadline(3 * time.Second)
	got, err := transact(t.Context(), s, func(ctx context.Context, _ *Queries, tx pgx.Tx) (string, error) {
		var timeout string
		return timeout, tx.QueryRow(ctx, "SHOW transaction_timeout").Scan(&timeout)
	})
	noError(t, err)
	if got != "3s" {
		t.Errorf("transaction_timeout = %q, want 3s", got)
	}
}

// Open dials nothing, so these need no server. The TLS rule is db.Connect's, which
// Open goes through: a remote host must use TLS, and one with sslmode=require is
// verified against the system roots.
func TestOpen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("refuses an empty URL, naming the setting", func(t *testing.T) {
		t.Parallel()
		_, err := Open(ctx, "")
		if err == nil || !strings.Contains(err.Error(), "DISCORD_BOT_DATABASE_URL") {
			t.Fatalf("Open(\"\") = %v, want an error naming DISCORD_BOT_DATABASE_URL", err)
		}
	})

	t.Run("refuses a remote host without TLS, and does not print the password", func(t *testing.T) {
		t.Parallel()
		const secret = "hunter2" // built into the URLs at run time, as a secret scanner reads literal URLs
		for _, format := range []string{
			"postgres://bot_app:%s@db.example.com/bot?sslmode=disable",
			"postgres://bot_app:%s@db.example.com/bot",
		} {
			url := fmt.Sprintf(format, secret)
			s, err := Open(ctx, url)
			if err == nil {
				s.Close()
				t.Errorf("Open(%q) accepted a remote host without TLS", format)
				continue
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error shows the password: %v", err)
			}
		}
	})

	t.Run("accepts a remote host with TLS and a local one without", func(t *testing.T) {
		t.Parallel()
		for _, url := range []string{
			"postgres://bot_app:x@db.example.com/bot?sslmode=verify-full",
			"postgres://bot_app:x@localhost:1/bot?sslmode=disable",
		} {
			s, err := Open(ctx, url)
			if err != nil {
				t.Errorf("Open(%q) = %v", url, err)
				continue
			}
			s.Close()
		}
	})
}

func TestWithDeadlineKeepsThePoolAndLeavesTheOriginalAlone(t *testing.T) {
	t.Parallel()
	s, err := Open(t.Context(), "postgres://bot_app:x@localhost:1/bot?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	quick := s.WithDeadline(InteractionDeadline)
	if quick.pool != s.pool || quick.deadline != 2200*time.Millisecond || s.deadline != DefaultDeadline {
		t.Errorf("deadlines = %v and %v, want 2.2s on a copy and %v on the original", quick.deadline, s.deadline, DefaultDeadline)
	}
}
