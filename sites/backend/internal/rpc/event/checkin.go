package event

import (
	"context"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The check-ins an officer makes and undoes. A check-in is a row of the door
// list, a row of the points ledger and a row of the audit log, which stand or fall
// together, and the counter of an event that has seats.

// lockEvent is the event row, locked FOR UPDATE: the lock the capacity path takes,
// so a concurrent archive or re-price cannot race the insert, and in the order
// every check-in writer takes them, the event row first and then the attendance
// row. Taking them the other way deadlocks under load.
func lockEvent(ctx context.Context, q *buzz.Queries, id string) (buzz.BuzzEvent, error) {
	e, ok, err := lockedEvent(ctx, q, id)
	if err == nil && !ok {
		err = notFound()
	}
	return e, err
}

// lockedEvent is lockEvent for a caller that has its own answer for no event:
// the row, locked FOR UPDATE, and false when there is none. The row holds the
// stored check-in key, which no handler copies out of it.
func lockedEvent(ctx context.Context, q *buzz.Queries, id string) (e buzz.BuzzEvent, ok bool, err error) {
	rows, err := q.EventLockMany(ctx, []string{id})
	if err != nil || len(rows) == 0 {
		return e, false, err
	}
	return rows[0], true, nil
}

// sharedEvent is lockedEvent for a check-in at an event with no seats: the row,
// locked FOR SHARE, so scans do not queue behind each other (see EventLockShared).
func sharedEvent(ctx context.Context, q *buzz.Queries, id string) (e buzz.BuzzEvent, ok bool, err error) {
	e, err = q.EventLockShared(ctx, id)
	if noRows(err) {
		return e, false, nil
	}
	return e, err == nil, err
}

// ManualCheckIn is for the member whose phone died. Same snapshot rule as the
// code path: the points are what the event is worth now.
func (s *Service) ManualCheckIn(ctx context.Context, req *connect.Request[buzzv1.EventServiceManualCheckInRequest]) (*connect.Response[buzzv1.EventServiceManualCheckInResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	email, problems := parseEmail(req.Msg.Email)
	if len(problems) > 0 {
		return nil, rpc.Invalid(problems...)
	}
	if err := s.limit.Assert(ctx, "manual-check-in:"+caller.ID, ratelimit.ManualCheckIn); err != nil {
		return nil, err
	}

	member, err := s.q.EventUserByEmail(ctx, email)
	if noRows(err) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Nobody has signed in with that email yet.")
	}
	if err != nil {
		return nil, err
	}
	// Officers scan like everyone else; this path is for someone else's phone.
	if member.ID == caller.ID {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Scan the QR to check yourself in.")
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Re-read under the same lock the capacity path uses so a concurrent
		// archive or re-price cannot race the insert.
		locked, err := lockEvent(ctx, q, req.Msg.EventId)
		if err != nil {
			return err
		}
		if locked.ArchivedAt.Valid {
			return badRequest("Restore this event before adding check-ins.")
		}
		if err := q.EventAddManualCheckIn(ctx, buzz.EventAddManualCheckInParams{
			EventID: locked.ID, UserID: member.ID, PointsEarned: locked.PointsValue,
			ActedByUserID: pgtype.Text{String: caller.ID, Valid: true},
		}); err != nil {
			return err
		}
		if err := audit.RecordPoints(ctx, q, audit.PointsEntry{
			Delta: locked.PointsValue, Reason: "Checked in by an officer: " + locked.Title,
			Source: "manual_check_in", EventID: locked.ID, ActedByUserID: caller.ID,
		}, member.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "event.manual_check_in", TargetType: "member", TargetID: member.ID, TargetLabel: member.Email,
			After: map[string]any{"eventId": locked.ID, "event": locked.Title, "points": locked.PointsValue},
		}); err != nil {
			return err
		}
		// Officers may exceed capacity, and a capped event's counter still tracks
		// every body in the room. An uncapped event has no counter to keep: the
		// code path skips it, so this one does too.
		if locked.MaxCheckIns.Valid {
			return q.EventSetCurrent(ctx, buzz.EventSetCurrentParams{ID: locked.ID, CurrentCheckIns: locked.CurrentCheckIns + 1})
		}
		return nil
	})
	if uniqueViolation(err) {
		who := member.Email
		if member.Name.Valid {
			who = member.Name.String
		}
		return nil, rpc.Refuse(connect.CodeAlreadyExists, who+" is already checked in.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceManualCheckInResponse{Name: textOf(member.Name), Email: member.Email}), nil
}

// RemoveCheckIn undoes one: mis-scans happen, and without this an officer cannot
// undo one. Removing what is not there changes nothing, so it can be repeated.
func (s *Service) RemoveCheckIn(ctx context.Context, req *connect.Request[buzzv1.EventServiceRemoveCheckInRequest]) (*connect.Response[buzzv1.EventServiceRemoveCheckInResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	eventID, userID := req.Msg.EventId, req.Msg.UserId
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := lockEvent(ctx, q, eventID)
		if err != nil {
			return err
		}
		gone, err := q.EventDropCheckIn(ctx, buzz.EventDropCheckInParams{EventID: eventID, UserID: userID})
		if noRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		email, err := q.EventUserEmail(ctx, userID)
		if err != nil && !noRows(err) {
			return err
		}

		// The ledger takes the grant back with a row of its own: it is
		// append-only, so the earlier grant stays and the pair nets to zero.
		if err := audit.RecordPoints(ctx, q, audit.PointsEntry{
			Delta: -gone.PointsEarned, Reason: "Check-in removed: " + locked.Title,
			Source: "check_in_removed", EventID: locked.ID, ActedByUserID: caller.ID,
		}, userID); err != nil {
			return err
		}
		if err := audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "event.remove_check_in", TargetType: "member", TargetID: userID, TargetLabel: email,
			Before: map[string]any{"eventId": locked.ID, "event": locked.Title, "method": gone.Method, "points": gone.PointsEarned},
		}); err != nil {
			return err
		}

		// Only a capped event keeps a counter (see ManualCheckIn).
		if !locked.MaxCheckIns.Valid {
			return nil
		}
		return q.EventSetCurrent(ctx, buzz.EventSetCurrentParams{ID: locked.ID, CurrentCheckIns: max(locked.CurrentCheckIns-1, 0)})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceRemoveCheckInResponse{Success: true}), nil
}
