package headshot

import (
	"context"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// Seated reports whether userID holds a seat on the current board. The public
// photo route asks it before it serves a photo, so an upload of someone who is
// not on the board is not reachable by guessing an id. An error, including a
// database that has no election tables yet, is returned and not read as an empty
// board: the route answers an unreadable board as it answers a failed query.
func Seated(ctx context.Context, q *buzz.Queries, userID string) (bool, error) {
	seats, err := boardFromResults(ctx, q)
	if err != nil {
		return false, err
	}
	// An open seat has no holder, so an empty id matches nothing but it.
	return userID != "" && slices.ContainsFunc(seats, func(s seat) bool { return s.userID == userID }), nil
}
