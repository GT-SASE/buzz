package event

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// Capacity and the waitlist, as the member lists show them. Seats are an
// event's maxCheckIns, the same number the door uses: an event limited to 40
// takes 40 RSVPs and then a waitlist. The reads that show them (EventUpcomingFor
// for the member's lists, EventSeatStates for the public pages) count the seats
// taken and the place in line in the same query that lists the events, outside
// any transaction, for display only; an RSVP decides for itself.

// seatView is what a member's event list needs to know about seats. maxCheckIns
// is the capacity, NULL for an uncapped event. taken is the RSVPs so far, which
// the queries count for a capped event only. place is the member's place in
// line, 1 is next, and 0 when they are not waiting. going is whether they hold
// a seat. left is nil for an uncapped event, and position for a member who is
// not waiting.
func seatView(maxCheckIns pgtype.Int4, taken, place int32, going bool) (left, position *int32, full bool) {
	if place > 0 {
		position = &place
	}
	if !maxCheckIns.Valid {
		return nil, position, false
	}
	n := max(maxCheckIns.Int32-taken, 0)
	return &n, position, !going && taken >= maxCheckIns.Int32
}

// waitlistPlace is 1 for next in line: how many joined at or before joinedAt,
// the member counting themselves. The TypeScript holds the join time as a Date,
// to the millisecond, and a row it wrote has no finer time, so for every row
// that exists the two number a line alike. A writer that stored microseconds
// would make the TypeScript miscount (its Date is cut below the row it asks
// for), so the writes of P19 must store milliseconds until that code is gone.
func waitlistPlace(ctx context.Context, q *buzz.Queries, eventID string, joinedAt time.Time) (int32, error) {
	n, err := q.EventWaitlistAhead(ctx, buzz.EventWaitlistAheadParams{
		EventId:  eventID,
		JoinedAt: pgtype.Timestamptz{Time: joinedAt, Valid: true},
	})
	return max(n, 1), err
}
