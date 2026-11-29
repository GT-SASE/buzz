// Package audit writes buzz_audit_log. It ports packages/api/src/audit.ts.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// Entry is one row. Action and TargetType are the strings the TypeScript
// AuditAction and AuditTargetType unions hold.
type Entry struct {
	ActorID    string
	Action     string
	TargetType string
	// TargetID and TargetLabel are NULL when empty. The label is what the
	// target was called now (an email, an event title), kept as text so it
	// survives a rename or a deletion.
	TargetID    string
	TargetLabel string
	// Before and After are stored as jsonb, NULL when nil.
	Before map[string]any
	After  map[string]any
}

// labelMax is the longest text a column holds. Longer is cut, never refused: a
// log must not fail the action it records.
const labelMax = 255

// Record inserts the row through q. Pass the queries of the change's own
// transaction when there is one, so the row and the change commit or roll back
// together; pass the pool's for a read-only action such as an export.
func Record(ctx context.Context, q *buzz.Queries, e Entry) error {
	before, err := encode(e.Before)
	if err != nil {
		return err
	}
	after, err := encode(e.After)
	if err != nil {
		return err
	}
	return q.InsertAuditLog(ctx, buzz.InsertAuditLogParams{
		ActorId:     e.ActorID,
		Action:      e.Action,
		TargetType:  e.TargetType,
		TargetId:    clip(e.TargetID),
		TargetLabel: clip(e.TargetLabel),
		Before:      before,
		After:       after,
	})
}

// PointsEntry is one row of the points ledger. Source is one of the strings of
// the table's CHECK: check_in, manual_check_in, check_in_removed, kin_award,
// kin_group_award or opening_balance. EventID and ActedByUserID are NULL when
// empty.
type PointsEntry struct {
	UserID        string
	Delta         int32
	Reason        string
	Source        string
	EventID       string
	ActedByUserID string
}

// Points is recordPoints: one signed row per entry. The ledger is append-only, so
// a grant that is taken back is a row of its own. Pass the queries of the
// change's own transaction, so the rows and the change commit or roll back
// together.
func Points(ctx context.Context, q *buzz.Queries, entries ...PointsEntry) error {
	for _, e := range entries {
		eventID, actedBy := text(e.EventID), text(e.ActedByUserID)
		if err := q.InsertPointsLedger(ctx, buzz.InsertPointsLedgerParams{
			UserId:        e.UserID,
			Delta:         e.Delta,
			Reason:        jstext.Prefix(e.Reason, labelMax),
			Source:        e.Source,
			EventId:       eventID,
			ActedByUserId: actedBy,
		}); err != nil {
			return err
		}
	}
	return nil
}

func text(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func clip(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: jstext.Prefix(s, labelMax), Valid: true}
}

func encode(v map[string]any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("audit: encode: %w", err)
	}
	return b, nil
}
