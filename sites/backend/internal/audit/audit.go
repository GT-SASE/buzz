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

// SaveIDKey is the key in After of the id of the save that made a row. It tells
// a save sent again from a new one, and is never shown to anyone.
const SaveIDKey = "saveId"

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
