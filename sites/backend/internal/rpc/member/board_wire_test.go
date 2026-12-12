package member

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// wire records every statement a pool sends, in order.
type wire struct {
	mu  sync.Mutex
	sql []string
}

func (w *wire) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sql = append(w.sql, d.SQL)
	return ctx
}

func (w *wire) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// take is what was sent since the last take, as the name line of each statement.
func (w *wire) take() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, s := range w.sql {
		first, _, _ := strings.Cut(s, "\n")
		out = append(out, first)
	}
	w.sql = nil
	return out
}

// tracedBoard is a boardRig whose service reaches the database through a second
// pool that records what it sends. The rig's own pool seeds the rows unrecorded.
func tracedBoard(t *testing.T) (rig, *wire) {
	t.Helper()
	r := boardRig(t)
	cfg, err := pgxpool.ParseConfig(r.pool.Config().ConnConfig.ConnString())
	if err != nil {
		t.Fatal(err)
	}
	w := &wire{}
	cfg.ConnConfig.Tracer = w
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r.svc.pool = pool
	r.svc.q = buzz.New(pool)
	return r, w
}

// entries is a board's top rows as "rank name", with "-" for a name that was not
// sent and "*" after the viewer's own.
func entries(top []*buzzv1.LeaderboardEntry) []string {
	var out []string
	for _, e := range top {
		name := "-"
		if e.Name != nil {
			name = *e.Name
		}
		if e.IsYou {
			name += "*"
		}
		out = append(out, fmt.Sprintf("%d %s", e.Rank, name))
	}
	return out
}

func TestLeaderboardCosts(t *testing.T) {
	// Whoever asks, whichever period, the board and the names on it come from one
	// statement: no second trip for who hid their name.
	t.Run("asks the database once", func(t *testing.T) {
		r, w := tracedBoard(t)
		for _, id := range []string{"ada", "bob", "cy", "dee"} {
			r.user(t, id, ptr(id), "MEMBER")
		}
		r.user(t, "nobody", ptr("nobody"), "MEMBER")
		r.event(t, "e1", at("2031-10-01T18:00:00Z"), false)
		for i, id := range []string{"ada", "bob", "cy", "dee"} {
			r.ledger(t, id, "e1", "check_in", 400-100*i, at("2031-10-01T18:00:00Z"))
		}
		r.exec(t, `INSERT INTO buzz_leaderboard_preference ("userId", "hideName") VALUES ('ada', true), ('cy', false)`)
		w.take()

		for _, c := range []struct {
			name   string
			viewer string
			limit  int32
		}{
			{"a viewer in the top", "ada", 3},
			{"a viewer below the top", "dee", 2},
			{"a viewer who hid their name", "ada", 1},
			{"a viewer off the board", "nobody", 3},
		} {
			for _, period := range []buzzv1.LeaderboardPeriod{semester, schoolYr, allTime} {
				leaderboard(t, r.as(c.viewer, "MEMBER"), period, ptr(c.limit))
				if got := w.take(); len(got) != 1 {
					t.Errorf("%s, %v: %d statements %v, want 1", c.name, period, len(got), got)
				}
			}
		}
	})

	t.Run("asks the database once for an empty board", func(t *testing.T) {
		r, w := tracedBoard(t)
		w.take()
		if res := leaderboard(t, r.as("nobody", "MEMBER"), allTime, nil); len(res.Top) != 0 || res.You != nil {
			t.Fatalf("got %v, want an empty board", res)
		}
		if got := w.take(); len(got) != 1 {
			t.Errorf("%d statements %v, want 1", len(got), got)
		}
	})
}

// The names that stay home are read in the board's own statement, so the cut at
// the limit, the ties and the viewer's row must come out as they did when they
// were read after it.
func TestLeaderboardHidesNamesWhereverTheyFall(t *testing.T) {
	r := boardRig(t)
	for _, id := range []string{"ada", "bob", "cy", "dee", "eve", "fay"} {
		r.user(t, id, ptr(strings.ToUpper(id[:1])+id[1:]), "MEMBER")
	}
	r.event(t, "e1", at("2031-10-01T18:00:00Z"), false)
	// ada leads; bob, cy and dee tie on 500 and fall in id order; eve is next; fay
	// never checked in. ada and dee hid their names, bob chose to show his, cy
	// and eve never saved a choice.
	for id, points := range map[string]int{"ada": 900, "bob": 500, "cy": 500, "dee": 500, "eve": 100} {
		r.ledger(t, id, "e1", "check_in", points, at("2031-10-01T18:00:00Z"))
	}
	r.exec(t, `INSERT INTO buzz_leaderboard_preference ("userId", "hideName") VALUES ('ada', true), ('bob', false), ('dee', true)`)

	for _, c := range []struct {
		name   string
		viewer string
		limit  int32
		top    []string
		you    int32
	}{
		{"viewer shown, in the top", "bob", 4, []string{"1 -", "2 Bob*", "2 Cy", "2 -"}, 2},
		{"the top is cut inside the tie, viewer is a tied member below it", "dee", 3, []string{"1 -", "2 Bob", "2 Cy"}, 2},
		{"viewer hidden, in the top", "ada", 2, []string{"1 -*", "2 Bob"}, 1},
		{"viewer shown, below the top", "eve", 2, []string{"1 -", "2 Bob"}, 5},
	} {
		for _, period := range []buzzv1.LeaderboardPeriod{semester, schoolYr, allTime} {
			res := leaderboard(t, r.as(c.viewer, "MEMBER"), period, ptr(c.limit))
			if got := entries(res.Top); !slices.Equal(got, c.top) {
				t.Errorf("%s, %v: top = %v, want %v", c.name, period, got, c.top)
			}
			if res.You == nil || res.You.Rank != c.you {
				t.Errorf("%s, %v: you = %v, want rank %d", c.name, period, res.You, c.you)
			}
			for _, hidden := range []string{"Ada", "Dee"} {
				if strings.Contains(protojson.Format(res), hidden) {
					t.Errorf("%s, %v: the hidden name %q is in %v", c.name, period, hidden, res)
				}
			}
		}
	}
	if res := leaderboard(t, r.as("fay", "MEMBER"), allTime, nil); res.You != nil {
		t.Errorf("fay never checked in and is on the board: %v", res.You)
	}
}
