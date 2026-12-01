package bot

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The tests in this package run against a database built from the bot's migrations,
// as the owner builds it, and talk to it as bot_app, which is how the bot does.
// Each test file gets its own database from testdb.NewBot, which skips without
// TEST_DATABASE_URL. Ports of the TypeScript suites under sites/discord-bot/test:
// each test names the case it ports with a `// ports:` line.

// idCounter starts at a random point under 3e17 so runs against a long-lived server
// do not reuse IDs, as test/support/ids.ts does. A Discord ID has 17 to 20 digits.
var idCounter = func() *atomic.Uint64 {
	var seed [4]byte
	_, _ = rand.Read(seed[:])
	var n atomic.Uint64
	n.Store(3e17 + uint64(binary.BigEndian.Uint32(seed[:]))*1000)
	return &n
}()

// fakeID is a new placeholder Discord ID.
func fakeID() string { return strconv.FormatUint(idCounter.Add(1), 10) }

// newStore is a bot database and the bot's store on it.
func newStore(t *testing.T) (*Store, *testdb.Bot) {
	t.Helper()
	b := testdb.NewBot(t)
	return NewStore(b.Pool), b
}

// noError fails the test unless the call succeeded.
func noError(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
}

// wantError fails the test unless err is the bot's error with this category and code.
func wantError(t testing.TB, err error, category Category, code string) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) {
		t.Fatalf("got %v, want %s:%q", err, category, code)
	}
	if got.Category != category || got.Code != code {
		t.Fatalf("got %s:%q, want %s:%q", got.Category, got.Code, category, code)
	}
}

// sqlstate is the Postgres error code of err, or "".
func sqlstate(err error) string {
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// guild is a guild set up the way the bot does it: all six roles bound and one managed channel.
type guild struct {
	GuildID, OfficerRoleID, AdminRoleID, EboardRoleID, EventsCommitteeRoleID string
	TreasuryRoleID, MarketingRoleID, ChannelID                               string
}

// insertGuild sets up a guild through the bot's own writes, which leaves it at config
// version 2 with two audit rows.
func insertGuild(t testing.TB, s *Store) guild {
	t.Helper()
	g := guild{
		GuildID: fakeID(), OfficerRoleID: fakeID(), AdminRoleID: fakeID(), EboardRoleID: fakeID(),
		EventsCommitteeRoleID: fakeID(), TreasuryRoleID: fakeID(), MarketingRoleID: fakeID(), ChannelID: fakeID(),
	}
	ctx := context.Background()
	_, err := s.ApplyRoleBindings(ctx, RoleBindings{
		GuildID: g.GuildID, ActorID: fakeID(), OfficerRoleID: g.OfficerRoleID, AdminRoleID: g.AdminRoleID,
		EboardRoleID: &g.EboardRoleID, EventsCommitteeRoleID: &g.EventsCommitteeRoleID,
		TreasuryRoleID: &g.TreasuryRoleID, MarketingRoleID: &g.MarketingRoleID,
	})
	noError(t, err)
	_, err = s.ApplyConfigChange(ctx, ConfigChangeInput{
		GuildID: g.GuildID, ActorID: fakeID(), ExpectedVersion: 1, AddChannelIDs: []string{g.ChannelID},
	})
	noError(t, err)
	return g
}

// exec runs setup SQL as the superuser, for rows bot_app cannot write.
func exec(t testing.TB, b *testdb.Bot, sql string, args ...any) {
	t.Helper()
	if _, err := b.Admin.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// query runs SQL as the superuser and returns the rows by column name.
func query(t testing.TB, b *testdb.Bot, sql string, args ...any) []map[string]any {
	t.Helper()
	rows, err := b.Admin.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

// queryAs runs one statement as a role, as the superuser SETs ROLE to it for the
// transaction, and returns its rows by column name. A failing statement returns its
// error unchanged for sqlstate to read.
func queryAs(ctx context.Context, b *testdb.Bot, role, sql string, args ...any) ([]map[string]any, error) {
	tx, err := b.Admin.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{role}.Sanitize()); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}
