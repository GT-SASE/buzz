package audit_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// RecordPoints writes what recordPoints does: one signed row for each member, in
// one statement, nothing for no members, a reason cut to 255 units, and NULL for
// an event or an officer left out.
func TestRecordPoints(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	for _, id := range []string{"ada", "bea", "boss"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email, role) VALUES ($1::text, $1::text || '@gatech.edu', 'MEMBER')`, id); err != nil {
			t.Fatal(err)
		}
	}
	q := buzz.New(pool)

	if err := audit.RecordPoints(t.Context(), q, audit.PointsEntry{Delta: 5, Reason: "none", Source: "kin_award"}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM buzz_points_ledger`); n != 0 {
		t.Fatalf("no members wrote %d rows", n)
	}

	long := strings.Repeat("x", 300)
	if err := audit.RecordPoints(t.Context(), q, audit.PointsEntry{Delta: 3, Reason: long, Source: "kin_group_award", ActedByUserID: "boss"}, "ada", "bea"); err != nil {
		t.Fatal(err)
	}
	if err := audit.RecordPoints(t.Context(), q, audit.PointsEntry{Delta: -2, Reason: "removed", Source: "check_in_removed"}, "ada"); err != nil {
		t.Fatal(err)
	}

	type row struct {
		user, reason, source string
		delta                int
		actedBy, eventID     *string
		hasAt                bool
	}
	read := func(where string) []row {
		rows, err := pool.Query(t.Context(), `SELECT "userId", delta, reason, source, "actedByUserId", "eventId", at <= now() FROM buzz_points_ledger WHERE `+where+` ORDER BY "userId"`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.user, &r.delta, &r.reason, &r.source, &r.actedBy, &r.eventID, &r.hasAt); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}

	group := read(`source = 'kin_group_award'`)
	if len(group) != 2 || group[0].user != "ada" || group[1].user != "bea" {
		t.Fatalf("group award rows %+v, want one for ada and one for bea", group)
	}
	for _, r := range group {
		if r.delta != 3 || r.reason != long[:255] || r.actedBy == nil || *r.actedBy != "boss" || r.eventID != nil || !r.hasAt {
			t.Errorf("row %+v, want 3 points, the reason cut to 255, acted by boss, no event", r)
		}
	}
	// The sign is the caller's: a removal is a negative row.
	if removed := read(`source = 'check_in_removed'`); len(removed) != 1 || removed[0].delta != -2 || removed[0].actedBy != nil {
		t.Errorf("removal rows %+v, want one of -2 with no officer", removed)
	}

	// The table's CHECK holds the source to its list, so a typo is refused whole.
	if err := audit.RecordPoints(t.Context(), q, audit.PointsEntry{Delta: 1, Reason: "x", Source: "bonus"}, "ada"); err == nil {
		t.Error("a source outside the table's list was written")
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
