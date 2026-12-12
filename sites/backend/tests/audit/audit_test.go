package audit_test

import (
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// Record writes what recordAudit does: empty ids and labels and a nil before or
// after as NULL, text cut to 255 UTF-16 units, and the id and time from the
// column defaults.
func TestRecord(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email, role) VALUES ('ada', 'ada@gatech.edu', 'ADMIN')`); err != nil {
		t.Fatal(err)
	}
	q := buzz.New(pool)

	long := strings.Repeat("x", 300)
	for _, e := range []audit.Entry{
		{ActorID: "ada", Action: "export.roster", TargetType: "roster"},
		{ActorID: "ada", Action: "member.setRole", TargetType: "member", TargetID: long, TargetLabel: long,
			Before: map[string]any{"role": "MEMBER"}, After: map[string]any{"role": "ADMIN"}},
	} {
		if err := audit.Record(t.Context(), q, e); err != nil {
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
