package audit

import (
	"context"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// PointsEntry is what one points change writes to buzz_points_ledger for each
// member it names. Source is one of the strings the table's CHECK allows
// ("kin_award", "check_in", ...).
type PointsEntry struct {
	Delta         int32
	Reason        string
	Source        string
	EventID       string // empty for none
	ActedByUserID string // empty for none
}

// RecordPoints is recordPoints in audit.ts for one entry and any number of
// members: one signed row each, in one statement, and nothing for no members.
// Like Record it takes the queries of the change's own transaction, so the rows
// and the change commit together. A reason longer than a column holds is cut,
// never refused.
func RecordPoints(ctx context.Context, q *buzz.Queries, e PointsEntry, userIDs ...string) error {
	if len(userIDs) == 0 {
		return nil
	}
	return q.InsertPointsLedger(ctx, buzz.InsertPointsLedgerParams{
		UserIds: userIDs,
		Delta:   e.Delta,
		Reason:  jstext.Prefix(e.Reason, labelMax),
		Source:  e.Source,
		EventID: clip(e.EventID),
		ActedBy: clip(e.ActedByUserID),
	})
}
