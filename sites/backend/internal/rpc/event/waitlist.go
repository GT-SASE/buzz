package event

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

// The waitlist, as an edit that makes seats moves it. One rule keeps every path
// race-safe: whatever adds or removes an RSVP, joins or leaves the waitlist, or
// changes the seat count takes the event row's lock first and does all of it in
// that one transaction. An edit has locked the rows it reaches (EventLockMany)
// before it gets here. The RSVP and the waitlist that members make are the next
// router's.

// promoteMax is how many members one promotion moves at most.
const promoteMax = 1000

// promoteWaitlist moves waitlisted members onto free seats, first in line first,
// and returns who it moved so the caller can tell them once the transaction has
// committed. Call it with the event row locked, after whatever freed a seat. It
// moves nobody for an archived event or one that has started: nobody can RSVP
// then, so a waiting member would be given a seat to an event that is over.
//
// The seat is given at now, to the millisecond. The TypeScript writes a JavaScript
// Date there, and a row stored with microseconds counts one short in its waitlist
// place (see the notes on the event reads).
func promoteWaitlist(ctx context.Context, q *buzz.Queries, e buzz.BuzzEvent, now time.Time) ([]notify.Recipient, error) {
	if e.ArchivedAt.Valid || e.StartsAt.UnixMilli() <= now.UnixMilli() {
		return nil, nil
	}
	// No cap: it was lifted, so everyone waiting gets in.
	free := int64(math.MaxInt64)
	if e.MaxCheckIns.Valid {
		taken, err := q.EventRsvpTotal(ctx, e.ID)
		if err != nil {
			return nil, err
		}
		free = int64(e.MaxCheckIns.Int32) - int64(taken)
	}
	if free <= 0 {
		return nil, nil
	}
	next, err := q.EventWaitlistHead(ctx, buzz.EventWaitlistHeadParams{EventID: e.ID, MaxRows: int32(min(free, promoteMax))})
	if err != nil || len(next) == 0 {
		return nil, err
	}
	ids := make([]string, len(next))
	moved := make([]notify.Recipient, len(next))
	for i, m := range next {
		ids[i], moved[i] = m.ID, notify.Recipient{ID: m.ID, Email: m.Email}
	}
	if err := q.EventWaitlistDrop(ctx, buzz.EventWaitlistDropParams{EventID: e.ID, UserIds: ids}); err != nil {
		return nil, err
	}
	if err := q.EventRsvpAdd(ctx, buzz.EventRsvpAddParams{
		EventID: e.ID,
		UserIds: ids,
		At:      pgtype.Timestamptz{Time: now.Truncate(time.Millisecond), Valid: true},
	}); err != nil {
		return nil, err
	}
	return moved, nil
}

// promoteInSavepoint is promoteWaitlist inside a savepoint of tx, which answers
// nobody when the waitlist table does not exist yet. A preview build runs against
// the production database before its migration has; without the savepoint, one
// missing table would abort the whole edit (Postgres refuses every later
// statement in a transaction that failed) and break it on every capped event
// there.
func (s *Service) promoteInSavepoint(ctx context.Context, tx pgx.Tx, e buzz.BuzzEvent, now time.Time) ([]notify.Recipient, error) {
	var moved []notify.Recipient
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) (err error) {
		moved, err = promoteWaitlist(ctx, s.q.WithTx(sp), e, now)
		return err
	})
	if db.IsUndefinedTable(err) {
		return nil, nil
	}
	return moved, err
}
