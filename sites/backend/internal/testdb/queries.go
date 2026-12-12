package testdb

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// QueryLog records what a pool sends to the server, as pgx's QueryTracer: one
// entry per statement, so one per round trip, named as sqlc names it (the
// "-- name: Query :kind" line every generated statement starts with).
type QueryLog struct {
	mu    sync.Mutex
	names []string
}

func (l *QueryLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	name, _, _ := strings.Cut(strings.TrimPrefix(d.SQL, "-- name: "), " ")
	l.mu.Lock()
	l.names = append(l.names, name)
	l.mu.Unlock()
	return ctx
}

func (*QueryLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Take returns the statements sent since the last call.
func (l *QueryLog) Take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.names
	l.names = nil
	return out
}

// Counted is a second pool on the same database as pool that logs every
// statement it sends. It is closed when the test ends.
func Counted(t testing.TB, pool *pgxpool.Pool) (*pgxpool.Pool, *QueryLog) {
	t.Helper()
	log := &QueryLog{}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = log
	counted, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(counted.Close)
	return counted, log
}
