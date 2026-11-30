package event

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// Capacity and the waitlist, as the member lists show them. Seats are an
// event's maxCheckIns, the same number the door uses: an event limited to 40
// takes 40 RSVPs and then a waitlist.

// seat is where one member stands at one event.
type seat struct {
	// seats is the capacity, nil for an uncapped event.
	seats *int32
	// taken is the RSVPs so far. Counted for a capped event only.
	taken int32
	// waitlistPosition is the member's place in line, 1 is next. Nil when they
	// are not waiting.
	waitlistPosition *int32
}

// seatStates is the seat of each event asked about that exists, in the order
// the events query returned them: rsvpState lists its waiting and full events in
// that order.
type seatStates struct {
	order []string
	by    map[string]*seat
}

func (s seatStates) get(id string) *seat { return s.by[id] }

// seatView is what a member's event list needs to know about seats.
func seatView(st *seat, going bool) (left, position *int32, full bool) {
	if st == nil {
		return nil, nil, false
	}
	if st.seats != nil {
		n := max(*st.seats-st.taken, 0)
		left = &n
	}
	return left, st.waitlistPosition, !going && st.seats != nil && st.taken >= *st.seats
}

// seatStates says where userID stands at each of ids. It reads outside any
// transaction, for display only; an RSVP decides for itself. A deployment whose
// migration has not run has no waitlist, so nobody is on one.
func (s *Service) seatStates(ctx context.Context, userID string, ids []string) (seatStates, error) {
	states := seatStates{by: map[string]*seat{}}
	if len(ids) == 0 {
		return states, nil
	}
	rows, err := s.q.EventSeatRows(ctx, ids)
	if err != nil {
		return states, err
	}
	var capped []string
	for _, r := range rows {
		st := &seat{}
		if r.MaxCheckIns.Valid {
			n := r.MaxCheckIns.Int32
			st.seats = &n
			capped = append(capped, r.ID)
		}
		states.order = append(states.order, r.ID)
		states.by[r.ID] = st
	}
	if len(capped) == 0 {
		return states, nil
	}

	taken, err := s.q.EventSeatsTaken(ctx, capped)
	if err != nil {
		return states, err
	}
	for _, r := range taken {
		if st := states.by[r.EventId]; st != nil {
			st.taken = r.Taken
		}
	}

	waiting, err := s.q.EventMyWaitlist(ctx, buzz.EventMyWaitlistParams{UserId: userID, EventIds: capped})
	if db.IsUndefinedTable(err) {
		return states, nil
	}
	if err != nil {
		return states, err
	}
	for _, w := range waiting {
		place, err := waitlistPlace(ctx, s.q, w.EventId, w.CreatedAt)
		if db.IsUndefinedTable(err) {
			return states, nil
		}
		if err != nil {
			return states, err
		}
		if st := states.by[w.EventId]; st != nil {
			st.waitlistPosition = &place
		}
	}
	return states, nil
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
