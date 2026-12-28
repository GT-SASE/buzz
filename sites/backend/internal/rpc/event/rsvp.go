package event

import (
	"context"
	"slices"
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

// line is what the waitlist decides for a member who asks for a seat of an event
// with seats.
type line struct {
	// position is the member's place in line (1 is next) when they were put in it,
	// and nil when they take a seat.
	position *int32
	// promoted is who the line was moved up onto free seats, and self says the
	// member was among them: they have a seat, and are told like the others.
	promoted []notify.Recipient
	self     bool
}

// lineFor decides between a seat and a place in line, given how many seats are
// taken. A seat can be free while members wait (an event cancelled and restored,
// or moved to a later time, after seats were freed), and the line has it before a
// newcomer does: the free seats go to whoever has waited longest first, and the
// member is seated only if one is still free and nobody waits, or queued behind
// the rest. A full event queues them. It runs in a savepoint and answers a seat
// when the waitlist table does not exist yet (a preview ahead of its migration),
// so the member is seated as before the feature.
func (s *Service) lineFor(ctx context.Context, tx pgx.Tx, e buzz.BuzzEvent, userID string, taken int32, now time.Time) (line, error) {
	var l line
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		q := s.q.WithTx(sp)
		if taken < e.MaxCheckIns.Int32 {
			others, err := q.EventWaitlistOthers(ctx, buzz.EventWaitlistOthersParams{EventId: e.ID, UserId: userID})
			if err != nil {
				return err
			}
			if others > 0 {
				if l.promoted, err = promoteWaitlist(ctx, q, e, now); err != nil {
					return err
				}
				taken += count(len(l.promoted))
				if l.self = slices.ContainsFunc(l.promoted, func(m notify.Recipient) bool { return m.ID == userID }); l.self {
					return nil
				}
			}
			// A free seat that nobody is waiting for is the member's.
			if taken < e.MaxCheckIns.Int32 {
				return nil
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
		l.position = &n
		return err
	})
	if db.IsUndefinedTable(err) {
		return line{}, nil
	}
	return l, err
}

// Rsvp says the caller plans to come, before the event starts. Repeats are
// no-ops, and a campus listing (public.sql) takes no new RSVP. An event with
// seats takes RSVPs until they are gone and then a waitlist, and the count, the
// insert and the choice between the two happen under the event row's lock, so
// two members taking the last seat cannot both get it.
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
		position *int32             // set when the member was put in line instead of seated
		promoted []notify.Recipient // who the line moved up onto free seats on the way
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
		if event.PointsValue == 0 && !event.CheckInEnabled {
			checkIns, err := q.EventRosterCount(ctx, event.ID)
			if err != nil {
				return err
			}
			if checkIns == 0 {
				return badRequest("This event takes no RSVPs.")
			}
		}

		if event.MaxCheckIns.Valid {
			taken, err := q.EventRsvpTotal(ctx, event.ID)
			if err != nil {
				return err
			}
			l, err := s.lineFor(ctx, tx, event, c.ID, taken, now)
			if err != nil {
				return err
			}
			promoted, position = l.promoted, l.position
			// The line was moved up onto the free seats and the member was in it, or they
			// were put in line behind the rest.
			if l.self || position != nil {
				return nil
			}
		}
		n, err := q.EventRsvpAdd(ctx, buzz.EventRsvpAddParams{EventID: event.ID, UserIds: []string{c.ID}, At: pgtype.Timestamptz{Time: now, Valid: true}})
		if err != nil {
			return err
		}
		added = n > 0
		// Seated: the member's own place in line goes, or a later promotion would pick
		// them again and tell them a seat opened.
		if added {
			return s.leaveLine(ctx, tx, event.ID, c.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Members the line moved up onto free seats are told once the seats are theirs
	// for good. The caller, when the line gave them their seat, is told by the same
	// calendar entry, and the answer says whether it went out.
	var self *notify.Recipient
	if i := slices.IndexFunc(promoted, func(m notify.Recipient) bool { return m.ID == c.ID }); i >= 0 {
		moved := promoted[i]
		self, promoted = &moved, slices.Delete(promoted, i, i+1)
	}

	res := &buzzv1.EventServiceRsvpResponse{EventId: event.ID}
	// The caller's own message goes out with the promotions through one set of
	// senders, first, under the budget that has the answer inside the web's 15 s. The
	// members moved up hold a seat the line gave them and do not know it until told, so
	// they are not under it (see MemberChange): a slow mail server and a long line can
	// hold the answer past the web's 15 s, as they can an edit.
	var own func(context.Context) bool
	budget, kind := ownMail, string(notify.Request)
	if position == nil {
		res.Rsvped = true
		switch {
		case self != nil:
			budget, kind = promotionMail, promotionKind
			own = func(ctx context.Context) bool {
				res.Invited = s.notify.PromotionInvite(ctx, inviteEvent(event), self.Email)
				return res.Invited
			}
		// After the commit, and only for the RSVP that was new: the calendar entry says
		// "you're going", which a repeat has already said.
		case added && c.Email != "":
			own = func(ctx context.Context) bool {
				res.Invited = s.notify.MemberInvite(ctx, notify.Request, inviteEvent(event), c.Email)
				return res.Invited
			}
		}
		// Either message draws on the caller's hourly mail budget, the notice of a seat
		// on the one for those: when it is spent the seat stays and no email goes out.
		if own != nil && !s.mayMailOwn(ctx, budget, c.ID, kind) {
			own = nil
		}
	} else {
		res.Waitlisted, res.WaitlistPosition = true, position
	}
	s.notify.MemberChange(ctx, inviteEvent(event), own, s.inviteBudgeted(ctx, promoted))
	return connect.NewResponse(res), nil
}

// mailBudget is a member's hourly allowance of one kind of calendar email: the
// limit, and the prefix of the key it counts under ("<prefix><member id>").
type mailBudget struct {
	prefix string
	limit  ratelimit.Options
}

// A member has two, so that no number of RSVPs and cancels of their own can use up
// the one that tells them a seat opened: that notice is the only way they learn the
// seat is theirs.
var (
	ownMail       = mailBudget{prefix: "invite-mail:", limit: ratelimit.MemberInviteMail}
	promotionMail = mailBudget{prefix: "invite-promo:", limit: ratelimit.MemberPromotionMail}
)

// promotionKind is what the log calls a withheld notice of a seat, where an RSVP's
// and a cancel's are their calendar METHOD.
const promotionKind = "PROMOTION"

// mayMailInvite takes one token of the member's budget and says whether the email
// of that kind may go out. It runs after the commit and outside the transaction,
// under the context of the send it stands before (mayMailOwn, inviteBudgeted), so
// it survives the request's cancellation as the send does: the change has
// committed. It runs before the sends, each take under its own window of that
// length, and is normally one round trip, so a stalled database followed by a slow
// mail server can add one window to the other. A spent budget or a budget that
// cannot be read withholds the email only, and is logged without the member's
// address. Call it once per email.
func (s *Service) mayMailInvite(ctx context.Context, b mailBudget, memberID, kind string) bool {
	ok, err := s.limit.Take(ctx, b.prefix+memberID, b.limit)
	switch {
	case err != nil:
		s.notify.Logger().ErrorContext(ctx, "invite email withheld: its budget could not be read", "member", memberID, "kind", kind, "err", err)
	case !ok:
		s.notify.Logger().WarnContext(ctx, "invite email withheld: member is over their hourly budget", "member", memberID, "kind", kind, "limit", b.limit.Limit)
	}
	return ok && err == nil
}

// mayMailOwn is mayMailInvite for the caller's own email, under the budget that
// message is sent under (Notifier.WithBudget).
func (s *Service) mayMailOwn(ctx context.Context, b mailBudget, memberID, kind string) bool {
	budget, stop := s.notify.WithBudget(ctx)
	defer stop()
	return s.mayMailInvite(budget, b, memberID, kind)
}

// inviteBudgeted is promoted less the members whose budget for the notice of a
// seat is spent. A seat the line gave a member because of the caller's RSVP or
// cancel is told by an email that the caller caused, so it is charged to the member
// it goes to, not to the caller: two accounts that pass one seat back and forth,
// each cancelling to promote the other, would otherwise send an email for every call
// at the first limit. It is not the budget of their own RSVPs and cancels, which no
// number of those can spend, and a member can only be promoted again after joining
// the line again. Only their email is withheld, the seat is theirs and written
// already, so a member who churns past the budget holds a seat without being told.
// An officer's edit is not here: it is theirs, and unbudgeted. The takes run under
// the ceiling the promotions are sent under, never the caller's own budget: a
// promotion is not lost because the caller's message ran out of time.
func (s *Service) inviteBudgeted(ctx context.Context, promoted []notify.Recipient) []notify.Recipient {
	ceiling, stop := s.notify.WithCeiling(ctx)
	defer stop()
	return slices.DeleteFunc(promoted, func(m notify.Recipient) bool {
		return !s.mayMailInvite(ceiling, promotionMail, m.ID, promotionKind)
	})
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
// the waitlist table does not exist yet, as promoteManyInSavepoint does.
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

// left is what leaving one event did.
type left struct {
	event          buzz.BuzzEvent
	found, removed bool
	// promoted is who the line moved up onto the seat that came free.
	promoted []notify.Recipient
}

// leave takes userID off one event inside tx: the event row's lock first, then
// their seat, then their place in line, and a freed seat goes to the first one
// waiting. It is how a member gives a seat up, whether by CancelRsvp or by
// having their account removed (Release).
func (s *Service) leave(ctx context.Context, tx pgx.Tx, eventID, userID string) (l left, err error) {
	q := s.q.WithTx(tx)
	// An event that is not there, or is archived, is still left: nothing to do
	// is not an error.
	if l.event, l.found, err = lockedEvent(ctx, q, eventID); err != nil || !l.found {
		return l, err
	}
	n, err := q.EventRsvpDrop(ctx, buzz.EventRsvpDropParams{EventID: eventID, UserID: userID})
	if err != nil {
		return l, err
	}
	l.removed = n > 0
	// An uncapped event never has a waitlist, so there is nothing more to do
	// for it.
	if !l.event.MaxCheckIns.Valid && !l.removed {
		return l, nil
	}
	l.promoted, err = s.leaveSeat(ctx, tx, l.event, userID, l.removed, s.now())
	return l, err
}

// Release gives up every seat and place in line userID holds, inside tx, each as
// CancelRsvp gives one up. The function it returns tells the members a line
// moved up: call it once tx has committed. All of them are told under one
// WithBudget, however many events there are, so the caller still answers inside
// the web's 15 s; each one not told in time is logged, as nothing sends it again.
func (s *Service) Release(ctx context.Context, tx pgx.Tx, userID string) (func(context.Context), error) {
	q := s.q.WithTx(tx)
	ids, err := q.EventIDsHeldBy(ctx, userID)
	if err != nil {
		return nil, err
	}
	// All of the rows at once, in the order every writer of several events takes
	// them.
	events, err := q.EventLockMany(ctx, ids)
	if err != nil {
		return nil, err
	}
	var moved []left
	for _, e := range events {
		l, err := s.leave(ctx, tx, e.ID, userID)
		if err != nil {
			return nil, err
		}
		if len(l.promoted) > 0 {
			moved = append(moved, l)
		}
	}
	return func(ctx context.Context) {
		budget, stop := s.notify.WithBudget(ctx)
		defer stop()
		var notices []notify.SeatNotice
		for _, l := range moved {
			for _, m := range l.promoted {
				if s.mayMailInvite(budget, promotionMail, m.ID, promotionKind) {
					notices = append(notices, notify.SeatNotice{Event: inviteEvent(l.event), To: m})
				}
			}
		}
		for _, n := range s.notify.PromotionInvites(budget, notices) {
			s.notify.Logger().ErrorContext(ctx, "promotion not sent: a member holds a seat they have not been told of", "member", n.To.ID, "event", n.Event.ID)
		}
	}, nil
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

	var l left
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		l, err = s.leave(ctx, tx, req.Msg.EventId, c.ID)
		return err
	})
	if err != nil {
		return nil, err
	}

	res := &buzzv1.EventServiceCancelRsvpResponse{EventId: req.Msg.EventId}
	if !l.found {
		return connect.NewResponse(res), nil
	}
	// The member's cancellation and the promotions of the waiters go out through one
	// set of senders, as in Rsvp: the member's own message first, under the budget,
	// and the waiters who got a seat under the ceiling. Each is under the budget of
	// the one it is for (see inviteBudgeted).
	var own func(context.Context) bool
	if l.removed && c.Email != "" && s.mayMailOwn(ctx, ownMail, c.ID, string(notify.Cancel)) {
		own = func(ctx context.Context) bool {
			res.Uninvited = s.notify.MemberInvite(ctx, notify.Cancel, inviteEvent(l.event), c.Email)
			return res.Uninvited
		}
	}
	s.notify.MemberChange(ctx, inviteEvent(l.event), own, s.inviteBudgeted(ctx, l.promoted))
	return connect.NewResponse(res), nil
}
