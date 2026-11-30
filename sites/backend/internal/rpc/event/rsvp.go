package event

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The seats, from the member's side: Rsvp and CancelRsvp are event.rsvp and
// event.cancelRsvp. Both take the event row's lock first (lockedEvent) and do all
// of their work in that one transaction, which is the rule of waitlist.go and the
// order the TypeScript takes: the event row, then the RSVP rows, then the
// waitlist. So a cancel and an RSVP, two cancels, and an officer's change of the
// seats queue behind each other, whichever backend each came through, and a seat
// is never given to two members or left empty with someone waiting.

// joinWaitlist puts the member in line and says their place, counted at the
// millisecond they were stored, when the event is full or other members are
// already waiting: a seat can be free while members wait (an event cancelled and
// restored, or moved to a later time, after seats were freed), and a newcomer does
// not take it ahead of them. Otherwise it answers nil and the caller seats the
// member. It runs in a savepoint and answers nil too when the waitlist table does
// not exist yet (a preview ahead of its migration), so the member is seated as
// before the feature.
func (s *Service) joinWaitlist(ctx context.Context, tx pgx.Tx, e buzz.BuzzEvent, userID string, full bool, now time.Time) (*int32, error) {
	var place *int32
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		q := s.q.WithTx(sp)
		if !full {
			others, err := q.EventWaitlistOthers(ctx, buzz.EventWaitlistOthersParams{EventId: e.ID, UserId: userID})
			if err != nil || others == 0 {
				return err
			}
		}
		if err := q.EventWaitlistJoin(ctx, buzz.EventWaitlistJoinParams{EventID: e.ID, UserID: userID, At: now}); err != nil {
			return err
		}
		joinedAt, err := q.EventWaitlistJoinedAt(ctx, buzz.EventWaitlistJoinedAtParams{EventId: e.ID, UserId: userID})
		if noRows(err) {
			joinedAt, err = now, nil
		}
		if err != nil {
			return err
		}
		n, err := waitlistPlace(ctx, q, e.ID, joinedAt)
		place = &n
		return err
	})
	if db.IsUndefinedTable(err) {
		return nil, nil
	}
	return place, err
}

// Rsvp says the caller plans to come, before the event starts. Repeats are
// no-ops. An event with seats takes RSVPs until they are gone and then a
// waitlist, and the count, the insert and the choice between the two happen under
// the event row's lock, so two members taking the last seat cannot both get it.
func (s *Service) Rsvp(ctx context.Context, req *connect.Request[buzzv1.EventServiceRsvpRequest]) (*connect.Response[buzzv1.EventServiceRsvpResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "rsvp:"+c.ID, ratelimit.RSVP); err != nil {
		return nil, err
	}

	var (
		event    buzz.BuzzEvent
		added    bool
		position *int32 // set when the member was put in line instead of seated
	)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var ok bool
		var err error
		if event, ok, err = lockedEvent(ctx, q, req.Msg.EventId); err != nil {
			return err
		}
		if !ok || event.ArchivedAt.Valid {
			return notFound()
		}
		// Read once the lock is held, as the TypeScript's Date.now() is. The RSVP and
		// the waitlist row are stored at this millisecond, as a JavaScript Date
		// holds them, so a TypeScript waitlist counts them as Go does.
		now := s.now()
		if event.StartsAt.UnixMilli() <= now.UnixMilli() {
			return badRequest("This event has already started.")
		}

		going, err := q.EventRsvpExists(ctx, buzz.EventRsvpExistsParams{EventId: event.ID, UserId: c.ID})
		if err != nil || going {
			return err
		}

		if event.MaxCheckIns.Valid {
			taken, err := q.EventRsvpTotal(ctx, event.ID)
			if err != nil {
				return err
			}
			if position, err = s.joinWaitlist(ctx, tx, event, c.ID, taken >= event.MaxCheckIns.Int32, now); err != nil || position != nil {
				return err
			}
		}
		n, err := q.EventRsvpAdd(ctx, buzz.EventRsvpAddParams{EventID: event.ID, UserIds: []string{c.ID}, At: pgtype.Timestamptz{Time: now, Valid: true}})
		if err != nil {
			return err
		}
		added = n > 0
		// Seated: the member's own place in line goes, or a later promotion would pick
		// them again and tell them a seat opened.
		if added && event.MaxCheckIns.Valid {
			return s.leaveLine(ctx, tx, event.ID, c.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	res := &buzzv1.EventServiceRsvpResponse{EventId: event.ID}
	if position != nil {
		res.Waitlisted, res.WaitlistPosition = true, position
		return connect.NewResponse(res), nil
	}
	res.Rsvped = true
	// After the commit, and only for the RSVP that was new: the calendar entry says
	// "you're going", which a repeat has already said.
	if added && c.Email != "" {
		res.Invited = s.notify.MemberInvite(ctx, notify.Request, inviteEvent(event), c.Email)
	}
	return connect.NewResponse(res), nil
}

// leaveLine takes the member off the waitlist, in a savepoint that tolerates a
// table that does not exist yet.
func (s *Service) leaveLine(ctx context.Context, tx pgx.Tx, eventID, userID string) error {
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		return s.q.WithTx(sp).EventWaitlistLeave(ctx, buzz.EventWaitlistLeaveParams{EventId: eventID, UserId: userID})
	})
	if db.IsUndefinedTable(err) {
		return nil
	}
	return err
}

// leaveSeat takes the member off the waitlist and, when they gave up a seat,
// moves the next in line onto it. It runs in a savepoint and answers nobody when
// the waitlist table does not exist yet, as promoteInSavepoint does.
func (s *Service) leaveSeat(ctx context.Context, tx pgx.Tx, e buzz.BuzzEvent, userID string, hadSeat bool, now time.Time) ([]notify.Recipient, error) {
	var moved []notify.Recipient
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		q := s.q.WithTx(sp)
		if err := q.EventWaitlistLeave(ctx, buzz.EventWaitlistLeaveParams{EventId: e.ID, UserId: userID}); err != nil || !hadSeat {
			return err
		}
		var err error
		moved, err = promoteWaitlist(ctx, q, e, now)
		return err
	})
	if db.IsUndefinedTable(err) {
		return nil, nil
	}
	return moved, err
}

// CancelRsvp leaves: it gives up the seat or the place in line. A freed seat goes
// to the first member on the waitlist inside the same transaction, who is told
// after it commits, and told whatever they chose for event emails.
func (s *Service) CancelRsvp(ctx context.Context, req *connect.Request[buzzv1.EventServiceCancelRsvpRequest]) (*connect.Response[buzzv1.EventServiceCancelRsvpResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "rsvp:"+c.ID, ratelimit.RSVP); err != nil {
		return nil, err
	}

	var (
		event    buzz.BuzzEvent
		found    bool
		removed  bool
		promoted []notify.Recipient
	)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		// An event that is not there, or is archived, is still left: nothing to do
		// is not an error.
		if event, found, err = lockedEvent(ctx, q, req.Msg.EventId); err != nil || !found {
			return err
		}
		n, err := q.EventRsvpDrop(ctx, buzz.EventRsvpDropParams{EventID: event.ID, UserID: c.ID})
		if err != nil {
			return err
		}
		removed = n > 0
		// An uncapped event never has a waitlist, so there is nothing more to do
		// for it.
		if !event.MaxCheckIns.Valid && !removed {
			return nil
		}
		promoted, err = s.leaveSeat(ctx, tx, event, c.ID, removed, s.now())
		return err
	})
	if err != nil {
		return nil, err
	}

	res := &buzzv1.EventServiceCancelRsvpResponse{EventId: req.Msg.EventId}
	if !found {
		return connect.NewResponse(res), nil
	}
	if removed && c.Email != "" {
		res.Uninvited = s.notify.MemberInvite(ctx, notify.Cancel, inviteEvent(event), c.Email)
	}
	s.notify.WaitlistPromotion(ctx, inviteEvent(event), promoted)
	return connect.NewResponse(res), nil
}
