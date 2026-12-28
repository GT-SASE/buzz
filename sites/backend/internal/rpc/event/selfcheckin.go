package event

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The door, from the member's side: CheckIn is event.checkIn, which admits the
// caller, and only the caller, to one event once.

// codeRefused is what a code that admits to nothing is told, whatever is wrong
// with it, so a guess learns nothing.
const codeRefused = "That code is not valid or has expired. Scan the QR code on the screen again."

func alreadyCheckedIn() error {
	return rpc.Refuse(connect.CodeAlreadyExists, "You are already checked in to this event.")
}

// codeProblem is z.string().min(4).max(32). zod 4 counts code points, so an
// emoji is one.
func codeProblem(code string) error {
	switch n := jstext.ZodLen(code); {
	case n < 4:
		return rpc.Invalid(rpc.Violation{Field: "code", Message: "Too small: expected string to have >=4 characters"})
	case n > 32:
		return rpc.Invalid(rpc.Violation{Field: "code", Message: "Too big: expected string to have <=32 characters"})
	}
	return nil
}

// assertCheckInWindow is the door's hours: two hours before the start to a day
// after it.
func assertCheckInWindow(startsAt, now time.Time) error {
	if checkInNotYetOpen(startsAt, now) {
		return badRequest("Check-in has not opened yet.")
	}
	if checkInClosed(startsAt, now) {
		return badRequest("Check-in for this event has closed.")
	}
	return nil
}

// CheckIn is the door. The guards run in the TypeScript's order, and every one
// that can change is read again once the event row is locked: the code was found
// without a lock, and an officer can close the door or archive the event between
// that lookup and the lock. The caller is the only member it writes for.
func (s *Service) CheckIn(ctx context.Context, req *connect.Request[buzzv1.EventServiceCheckInRequest]) (*connect.Response[buzzv1.EventServiceCheckInResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := codeProblem(req.Msg.Code); err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "check-in:"+c.ID, ratelimit.CheckIn); err != nil {
		return nil, err
	}

	// The code index settles "no such event" without taking a row lock.
	found, ok, err := s.eventForCode(ctx, req.Msg.Code)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, rpc.Refuse(connect.CodeNotFound, codeRefused)
	}

	title, points, err := s.admit(ctx, found.ID, c.ID)
	// The unique key is the arbiter of a double tap, not a read that came before it,
	// and the loser reads as the same conflict a sequential retry gets.
	if uniqueViolation(err) {
		return nil, alreadyCheckedIn()
	}
	if err != nil {
		return nil, err
	}

	// Totals are read after the write commits, never inside it: the aggregate
	// would make every other scanner wait on one member's arithmetic.
	t, err := s.q.EventTotalsFor(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceCheckInResponse{
		EventTitle: title, PointsEarned: points, TotalPoints: t.TotalPoints, TotalEvents: t.TotalEvents,
	}), nil
}

// admit writes one member's check-in and the ledger row in one transaction, and
// returns the event's title and points. The event row is locked FOR SHARE, so a
// crowd at the door is admitted side by side. The guards that can change are read
// off the locked row: an officer can close the door, archive the event or
// re-price it between the code's lookup and the lock.
func (s *Service) admit(ctx context.Context, eventID, userID string) (title string, points int32, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, there, err := sharedEvent(ctx, q, eventID)
		if err != nil {
			return err
		}
		if !there || locked.ArchivedAt.Valid || !locked.CheckInEnabled {
			return badRequest("Check-in is closed for this event.")
		}
		if err := assertCheckInWindow(locked.StartsAt, s.now()); err != nil {
			return err
		}
		title, points = locked.Title, locked.PointsValue

		// The points are the event's now and are never recomputed, so re-pricing it
		// later moves nobody's total.
		if err := q.EventAddCodeCheckIn(ctx, buzz.EventAddCodeCheckInParams{EventID: locked.ID, UserID: userID, PointsEarned: points}); err != nil {
			return err
		}
		// The same transaction, so the ledger and the attendance row cannot disagree
		// about whether this scan happened.
		return audit.RecordPoints(ctx, q, audit.PointsEntry{
			Delta: points, Reason: "Checked in: " + locked.Title, Source: "check_in", EventID: locked.ID,
		}, userID)
	})
	return title, points, err
}
