package audit

import (
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Record writes what recordAudit does: empty ids and labels and a nil before or
// after as NULL, text cut to 255 UTF-16 units, and the id and time from the
// column defaults.
func TestRecord(t *testing.T) {
	pool, _ := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email, role) VALUES ('ada', 'ada@gatech.edu', 'ADMIN')`); err != nil {
		t.Fatal(err)
	}
	q := buzz.New(pool)

	long := strings.Repeat("x", 300)
	for _, e := range []Entry{
		{ActorID: "ada", Action: "export.roster", TargetType: "roster"},
		{ActorID: "ada", Action: "member.setRole", TargetType: "member", TargetID: long, TargetLabel: long,
			Before: map[string]any{"role": "MEMBER"}, After: map[string]any{"role": "ADMIN"}},
	} {
		if err := Record(t.Context(), q, e); err != nil {
			t.Fatal(err)
		}
	}

	type row struct {
		id, targetID, targetLabel, before, after *string
		hasAt                                    bool
	}
	read := func(action string) row {
		var r row
		err := pool.QueryRow(t.Context(), `
			SELECT id, "targetId", "targetLabel", before::text, after::text, at <= now()
			FROM buzz_audit_log WHERE action = $1`, action).
			Scan(&r.id, &r.targetID, &r.targetLabel, &r.before, &r.after, &r.hasAt)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	bare := read("export.roster")
	if bare.targetID != nil || bare.targetLabel != nil || bare.before != nil || bare.after != nil {
		t.Errorf("a bare entry wrote %+v, want NULL targets and no before or after", bare)
	}
	if bare.id == nil || *bare.id == "" || !bare.hasAt {
		t.Errorf("id = %v, at <= now() = %v, want the column defaults", bare.id, bare.hasAt)
	}

	full := read("member.setRole")
	if full.targetID == nil || *full.targetID != long[:255] || full.targetLabel == nil || *full.targetLabel != long[:255] {
		t.Errorf("target text was not cut to 255: %v", full)
	}
	if full.before == nil || *full.before != `{"role": "MEMBER"}` || full.after == nil || *full.after != `{"role": "ADMIN"}` {
		t.Errorf("before = %v, after = %v", full.before, full.after)
	}
}

// Points writes what recordPoints does: one signed row for each entry, an empty
// event or officer as NULL, the reason cut to 255 UTF-16 units, and the id and
// time from the column defaults. Nothing at all writes nothing.
func TestPoints(t *testing.T) {
	pool, _ := testdb.New(t)
	for _, id := range []string{"ada", "bob"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, id, id+"@gatech.edu"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById") VALUES ('gbm', 'GBM', now(), 'GBM12345', 'bob')`); err != nil {
		t.Fatal(err)
	}
	q := buzz.New(pool)

	if err := Points(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("r", 300)
	if err := Points(t.Context(), q,
		PointsEntry{UserID: "ada", Delta: 10, Reason: "Checked in", Source: "manual_check_in", EventID: "gbm", ActedByUserID: "bob"},
		PointsEntry{UserID: "ada", Delta: -10, Reason: long, Source: "check_in_removed"},
	); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(t.Context(), `
		SELECT delta, reason, source, "eventId", "actedByUserId", at <= now()
		FROM buzz_points_ledger WHERE "userId" = 'ada' ORDER BY delta DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		delta            int
		reason, source   string
		eventID, actedBy *string
		hasAt            bool
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.delta, &r.reason, &r.source, &r.eventID, &r.actedBy, &r.hasAt); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 2 {
		t.Fatalf("%d rows, want 2", len(got))
	}
	if g := got[0]; g.delta != 10 || g.reason != "Checked in" || g.source != "manual_check_in" || g.eventID == nil || *g.eventID != "gbm" || g.actedBy == nil || *g.actedBy != "bob" || !g.hasAt {
		t.Errorf("first row = %+v", g)
	}
	if g := got[1]; g.delta != -10 || g.reason != long[:255] || g.eventID != nil || g.actedBy != nil {
		t.Errorf("second row = %+v: want the reason cut to 255 and no event or officer", g)
	}
}
