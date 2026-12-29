package event

import (
	"context"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// RSVPs, from the member's side: Rsvp and CancelRsvp are event.rsvp and
// event.cancelRsvp. An RSVP says "I plan to come" and puts the event on the
// member's calendar. It holds no seat, and check-in is never limited. Both take
// the event row's lock first (lockedEvent) and do all of their work in that one
// transaction, so an RSVP and an officer's edit or cancellation of the event
// queue behind each other.

// Rsvp says the caller plans to come, before the event starts. Repeats are
// no-ops, and a campus listing (public.sql) takes no new RSVP.
func (s *Service) Rsvp(ctx context.Context, req *connect.Request[buzzv1.EventServiceRsvpRequest]) (*connect.Response[buzzv1.EventServiceRsvpResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "rsvp:"+c.ID, ratelimit.RSVP); err != nil {
		return nil, err
	}

	var (
		event buzz.BuzzEvent
		added bool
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
		// Read once the lock is held, as the TypeScript's Date.now() is.
		now := s.now()
		if event.StartsAt.UnixMilli() <= now.UnixMilli() {
			return badRequest("This event has already started.")
		}

		going, err := q.EventRsvpExists(ctx, buzz.EventRsvpExistsParams{EventId: event.ID, UserId: c.ID})
		if err != nil || going {
			return err
		}
		if event.PointsValue == 0 && !event.CheckInEnabled {
			checkIns, err := q.EventRosterCount(ctx, event.ID)
			if err != nil {
				return err
			}
			if checkIns == 0 {
				return badRequest("This event takes no RSVPs.")
			}
		}

		n, err := q.EventRsvpAdd(ctx, buzz.EventRsvpAddParams{EventID: event.ID, UserID: c.ID, At: now})
		added = n > 0
		return err
	})
	if err != nil {
		return nil, err
	}

	res := &buzzv1.EventServiceRsvpResponse{EventId: event.ID, Rsvped: true}
	// After the commit, and only for the RSVP that was new: the calendar entry says
	// "you're going", which a repeat has already said. With the hourly mail budget
	// spent the RSVP stays and no email goes out.
	if added && c.Email != "" && s.mayMailInvite(ctx, c.ID, string(notify.Request)) {
		send, stop := s.notify.WithBudget(ctx)
		defer stop()
		res.Invited = s.notify.MemberInvite(send, notify.Request, inviteEvent(event), c.Email)
	}
	return connect.NewResponse(res), nil
}

// mayMailInvite takes one token of the member's hourly budget of calendar email
// and says whether this one may go out. It runs after the commit and outside the
// transaction, under a window of its own (Notifier.WithBudget), so it survives the
// request's cancellation as the send does: the change has committed. A spent
// budget or a budget that cannot be read withholds the email only, and is logged
// without the member's address. Call it once per email.
func (s *Service) mayMailInvite(ctx context.Context, memberID, kind string) bool {
	budget, stop := s.notify.WithBudget(ctx)
	defer stop()
	ok, err := s.limit.Take(budget, "invite-mail:"+memberID, ratelimit.MemberInviteMail)
	switch {
	case err != nil:
		s.notify.Logger().ErrorContext(budget, "invite email withheld: its budget could not be read", "member", memberID, "kind", kind, "err", err)
	case !ok:
		s.notify.Logger().WarnContext(budget, "invite email withheld: member is over their hourly budget", "member", memberID, "kind", kind, "limit", ratelimit.MemberInviteMail.Limit)
	}
	return ok && err == nil
}

// CancelRsvp takes the caller's RSVP back. A repeat, or an event that is not
// there, is not an error.
func (s *Service) CancelRsvp(ctx context.Context, req *connect.Request[buzzv1.EventServiceCancelRsvpRequest]) (*connect.Response[buzzv1.EventServiceCancelRsvpResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "rsvp:"+c.ID, ratelimit.RSVP); err != nil {
		return nil, err
	}

	var (
		event   buzz.BuzzEvent
		removed bool
	)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var found bool
		var err error
		if event, found, err = lockedEvent(ctx, q, req.Msg.EventId); err != nil || !found {
			return err
		}
		n, err := q.EventRsvpDrop(ctx, buzz.EventRsvpDropParams{EventID: event.ID, UserID: c.ID})
		removed = n > 0
		return err
	})
	if err != nil {
		return nil, err
	}

	res := &buzzv1.EventServiceCancelRsvpResponse{EventId: req.Msg.EventId}
	if removed && c.Email != "" && s.mayMailInvite(ctx, c.ID, string(notify.Cancel)) {
		send, stop := s.notify.WithBudget(ctx)
		defer stop()
		res.Uninvited = s.notify.MemberInvite(send, notify.Cancel, inviteEvent(event), c.Email)
	}
	return connect.NewResponse(res), nil
}
