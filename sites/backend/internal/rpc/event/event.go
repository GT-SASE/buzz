// Package event is buzz.v1.EventService, a port of packages/api/src/routers/event.ts
// and attendance.ts, one procedure at a time. The reads come first: the
// officer's list, door list and export, and everything a member sees of events.
// Then the officer's writes (create, update, the door and its code, and the
// check-ins an officer makes and undoes), which every OFFICER method of this
// service is. Last the member's writes: the door (CheckIn, selfcheckin.go) and
// the seats (Rsvp and CancelRsvp, rsvp.go), each for the caller alone.
//
// Two rules hold for every method. The stored check-in key (buzz_event.checkInCode)
// is a bearer credential, so no response has a field for it, and only the queries
// named in security_test.go select it: EventByCheckInKey, for Peek, which never
// sends it on, and the writes that draw and use it. And a member's reads take the
// member from rpc.CallerFrom, never from the request.
package event

import (
	"context"
	"errors"
	"os"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const (
	// checkInWindow is how long after an event starts the door stays open. The
	// member list stops advertising an event past this point, and check-in has
	// to agree, or a photographed code keeps admitting people weeks later.
	checkInWindow = 24 * time.Hour
	// checkInGrace is how early before the start members may check in.
	checkInGrace = 2 * time.Hour
	// codeLength is the length of an event's stored key.
	codeLength = checkincode.KeyLength
	// exportCap bounds a CSV export, so an event with no cap cannot exhaust
	// the handler.
	exportCap = 5000

	defaultListLimit   = 50
	defaultRosterLimit = 100
)

// Service is the events of the chapter.
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
	// notify sends what a change to an event tells the members who RSVPed. It
	// is called after the change has committed, never inside its transaction.
	notify *notify.Notifier
	// authSecret is AUTH_SECRET, which the check-in codes derive their MAC key
	// from. It is read on each call, as the TypeScript does, so a deployment
	// without it refuses a check-in code and nothing else.
	authSecret func() string
	// clock is the time source, which a test moves. Read it through now.
	clock func() time.Time
	// newKey draws the stored key of an event, which a test makes collide.
	newKey func() (string, error)
}

// New serves from pool. n sends the notices of an edit; nil sends nothing, as the
// shadow stack's does. A nil pool is for tests of the Mux, which refuse a call
// before a handler runs.
func New(pool *pgxpool.Pool, n *notify.Notifier) *Service {
	if n == nil {
		n = &notify.Notifier{}
	}
	return &Service{
		pool:       pool,
		q:          buzz.New(pool),
		limit:      ratelimit.New(pool),
		notify:     n,
		authSecret: func() string { return os.Getenv("AUTH_SECRET") },
		clock:      time.Now,
		newKey:     checkincode.NewKey,
	}
}

// now is Date.now(): the clock to the millisecond. Every cutoff taken from it,
// whether compared here (checkInClosed) or sent to the database as a bound, is
// then the instant the TypeScript has, so an event that starts on that
// millisecond is on the same side of it in both. Read the time through this and
// never through clock.
func (s *Service) now() time.Time { return s.clock().Truncate(time.Millisecond) }

// checkInNotYetOpen is the check-in door before its grace period starts. It
// counts in whole milliseconds, as JavaScript's Date does, so a start with
// microseconds is the same instant to both.
func checkInNotYetOpen(startsAt, now time.Time) bool {
	return startsAt.UnixMilli()-checkInGrace.Milliseconds() > now.UnixMilli()
}

// checkInClosed is the door after its window has ended.
func checkInClosed(startsAt, now time.Time) bool {
	return startsAt.UnixMilli() < now.UnixMilli()-checkInWindow.Milliseconds()
}

// checkInOpen is what CheckIn accepts right now, ignoring the archive: an
// officer can turn check-in on hours before the window opens.
func checkInOpen(enabled bool, startsAt, now time.Time) bool {
	return enabled && !checkInNotYetOpen(startsAt, now) && !checkInClosed(startsAt, now)
}

func notFound() error { return rpc.Refuse(connect.CodeNotFound, "Event not found.") }

// Conversions from the columns the queries return.

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func tsOf(t pgtype.Timestamptz) *timestamppb.Timestamp {
	if !t.Valid || t.InfinityModifier != pgtype.Finite {
		return nil
	}
	return timestamppb.New(t.Time)
}

func textOf(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func intOf(i pgtype.Int4) *int32 {
	if !i.Valid {
		return nil
	}
	return &i.Int32
}

func cadenceOf(s string) (buzzv1.EventCadence, error) {
	switch s {
	case "weekly":
		return buzzv1.EventCadence_EVENT_CADENCE_WEEKLY, nil
	case "biweekly":
		return buzzv1.EventCadence_EVENT_CADENCE_BIWEEKLY, nil
	}
	return 0, errors.New("event: unknown cadence " + s)
}

func methodOf(s string) (buzzv1.EventCheckInMethod, error) {
	switch s {
	case "code":
		return buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_CODE, nil
	case "manual":
		return buzzv1.EventCheckInMethod_EVENT_CHECK_IN_METHOD_MANUAL, nil
	}
	return 0, errors.New("event: unknown check-in method " + s)
}

// seriesOf says which series each event belongs to. It is a read of its own,
// not a join: a preview that runs this build against a database the migration
// has not reached has no series table, and the officer list must still load, as
// one-offs.
func (s *Service) seriesOf(ctx context.Context, ids []string) (map[string]*buzzv1.EventSeries, error) {
	out := map[string]*buzzv1.EventSeries{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.EventSeriesOf(ctx, ids)
	if db.IsUndefinedTable(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		cadence, err := cadenceOf(r.Cadence)
		if err != nil {
			return nil, err
		}
		out[r.EventId] = &buzzv1.EventSeries{SeriesId: r.SeriesId, Cadence: cadence, Position: r.Position}
	}
	return out, nil
}

// ListAll is every event with its attendance count, newest start first.
func (s *Service) ListAll(ctx context.Context, req *connect.Request[buzzv1.EventServiceListAllRequest]) (*connect.Response[buzzv1.EventServiceListAllResponse], error) {
	limit, offset := int32(defaultListLimit), int32(0)
	if req.Msg.Limit != nil {
		limit = *req.Msg.Limit
	}
	if req.Msg.Offset != nil {
		offset = *req.Msg.Offset
	}
	rows, err := s.q.EventListPage(ctx, buzz.EventListPageParams{Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	total, err := s.q.EventCount(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	series, err := s.seriesOf(ctx, ids)
	if err != nil {
		return nil, err
	}

	// Decided here rather than in the component: reading the clock during
	// render makes the list re-sort itself on an unrelated re-render, and this
	// is the same cutoff the check-in door uses.
	now := s.now()
	res := &buzzv1.EventServiceListAllResponse{Total: total}
	for _, r := range rows {
		// The stored flag is a manual toggle that never flips itself off, so
		// report the effective state: a past event is always closed.
		past := checkInClosed(r.StartsAt, now)
		res.Events = append(res.Events, &buzzv1.EventListed{
			Id:             r.ID,
			Title:          r.Title,
			Description:    textOf(r.Description),
			Location:       textOf(r.Location),
			StartsAt:       ts(r.StartsAt),
			PointsValue:    r.PointsValue,
			CheckInEnabled: r.CheckInEnabled && !past,
			MaxCheckIns:    intOf(r.MaxCheckIns),
			ArchivedAt:     tsOf(r.ArchivedAt),
			Attendees:      r.Attendees,
			Series:         series[r.ID],
			IsPast:         past,
			// And an event more than two hours out is not open yet either.
			NotYetOpen: checkInNotYetOpen(r.StartsAt, now),
			OpensAt:    ts(r.StartsAt.Add(-checkInGrace)),
		})
	}
	return connect.NewResponse(res), nil
}

func signup(userID string, name pgtype.Text, email string, at time.Time) *buzzv1.EventSignup {
	return &buzzv1.EventSignup{UserId: userID, Name: textOf(name), Email: email, CreatedAt: ts(at)}
}

func checkInRow(userID string, name pgtype.Text, email, method string, points int32, at time.Time) (*buzzv1.EventCheckInRow, error) {
	m, err := methodOf(method)
	if err != nil {
		return nil, err
	}
	return &buzzv1.EventCheckInRow{
		UserId: userID, Name: textOf(name), Email: email, Method: m, PointsEarned: points, CheckedInAt: ts(at),
	}, nil
}

// GetById is one event with its door list, RSVPs and waitlist. The check-in key
// is not among what it returns: an officer's QR comes from the presenter.
func (s *Service) GetById(ctx context.Context, req *connect.Request[buzzv1.EventServiceGetByIdRequest]) (*connect.Response[buzzv1.EventServiceGetByIdResponse], error) {
	id := req.Msg.Id
	limit, offset := int32(defaultRosterLimit), int32(0)
	if req.Msg.Limit != nil {
		limit = *req.Msg.Limit
	}
	if req.Msg.Offset != nil {
		offset = *req.Msg.Offset
	}

	ev, err := s.q.EventDetailByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	roster, err := s.q.EventRoster(ctx, buzz.EventRosterParams{EventId: id, Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	rosterTotal, err := s.q.EventRosterCount(ctx, id)
	if err != nil {
		return nil, err
	}
	rsvps, err := s.q.EventRsvpList(ctx, id)
	if err != nil {
		return nil, err
	}
	waiting, err := s.q.EventWaitlistList(ctx, id)
	if db.IsUndefinedTable(err) {
		waiting, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	series, err := s.seriesOf(ctx, []string{id})
	if err != nil {
		return nil, err
	}

	// The officer screen shows whether the door is open. Without this it can
	// only see checkInEnabled and would keep advertising a code that CheckIn has
	// already started refusing on the 24-hour window alone.
	now := s.now()
	past := checkInClosed(ev.StartsAt, now)
	res := &buzzv1.EventServiceGetByIdResponse{
		Event: &buzzv1.EventDetail{
			Id:              ev.ID,
			Title:           ev.Title,
			Description:     textOf(ev.Description),
			Location:        textOf(ev.Location),
			StartsAt:        ts(ev.StartsAt),
			PointsValue:     ev.PointsValue,
			CheckInEnabled:  ev.CheckInEnabled && !past,
			MaxCheckIns:     intOf(ev.MaxCheckIns),
			CurrentCheckIns: ev.CurrentCheckIns,
			ArchivedAt:      tsOf(ev.ArchivedAt),
			CreatedById:     ev.CreatedById,
			CreatedAt:       ts(ev.CreatedAt),
			UpdatedAt:       tsOf(ev.UpdatedAt),
		},
		Series:      series[id],
		RosterTotal: rosterTotal,
		IsPast:      past,
		// Same for the other end: an officer can turn check-in on hours early.
		NotYetOpen: checkInNotYetOpen(ev.StartsAt, now),
		OpensAt:    ts(ev.StartsAt.Add(-checkInGrace)),
	}
	for _, r := range waiting {
		res.Waitlist = append(res.Waitlist, signup(r.UserId, r.Name, r.Email, r.CreatedAt))
	}
	for _, r := range roster {
		row, err := checkInRow(r.UserId, r.Name, r.Email, r.Method, r.PointsEarned, r.CheckedInAt)
		if err != nil {
			return nil, err
		}
		res.Roster = append(res.Roster, row)
	}
	for _, r := range rsvps {
		res.Rsvps = append(res.Rsvps, signup(r.UserId, r.Name, r.Email, r.CreatedAt))
	}
	return connect.NewResponse(res), nil
}

// ExportAttendance is the whole door list of an event, for the CSV. It takes
// one of the officer's exports a minute before it reads anything, and the audit
// row is written before the rows are returned: an export that cannot be logged
// is not served.
func (s *Service) ExportAttendance(ctx context.Context, req *connect.Request[buzzv1.EventServiceExportAttendanceRequest]) (*connect.Response[buzzv1.EventServiceExportAttendanceResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "export-attendance:"+c.ID, ratelimit.ExportAttendance); err != nil {
		return nil, err
	}
	ev, err := s.q.EventTitleByID(ctx, req.Msg.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.q.EventExportRows(ctx, buzz.EventExportRowsParams{EventId: ev.ID, Limit: exportCap})
	if err != nil {
		return nil, err
	}
	truncated := len(rows) >= exportCap
	if err := audit.Record(ctx, s.q, audit.Entry{
		ActorID:     c.ID,
		Action:      "export.attendance",
		TargetType:  "event",
		TargetID:    ev.ID,
		TargetLabel: ev.Title,
		After:       map[string]any{"rows": len(rows), "truncated": truncated},
	}); err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceExportAttendanceResponse{Truncated: truncated}
	for _, r := range rows {
		row, err := checkInRow(r.UserId, r.Name, r.Email, r.Method, r.PointsEarned, r.CheckedInAt)
		if err != nil {
			return nil, err
		}
		res.Rows = append(res.Rows, row)
	}
	return connect.NewResponse(res), nil
}

// Peek is a look at the event a scanned code belongs to, so the confirm screen
// can name it before anyone commits. It takes one of the caller's check-in
// tokens, so it cannot be used to guess codes. Whatever is wrong with the code
// is an unset event.
func (s *Service) Peek(ctx context.Context, req *connect.Request[buzzv1.EventServicePeekRequest]) (*connect.Response[buzzv1.EventServicePeekResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	// z.string().min(4).max(32), which counts UTF-16 code units.
	switch n := jstext.Len(req.Msg.Code); {
	case n < 4:
		return nil, rpc.Invalid(rpc.Violation{Field: "code", Message: "Too small: expected string to have >=4 characters"})
	case n > 32:
		return nil, rpc.Invalid(rpc.Violation{Field: "code", Message: "Too big: expected string to have <=32 characters"})
	}
	if err := s.limit.Assert(ctx, "check-in-peek:"+c.ID, ratelimit.CheckIn); err != nil {
		return nil, err
	}
	now := s.now()
	ev, ok, err := s.eventForCode(ctx, req.Msg.Code, now)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServicePeekResponse{}
	if ok {
		res.Event = &buzzv1.EventPeek{
			Title:       ev.Title,
			StartsAt:    ts(ev.StartsAt),
			Location:    textOf(ev.Location),
			PointsValue: ev.PointsValue,
			CheckInOpen: !ev.ArchivedAt.Valid && checkInOpen(ev.CheckInEnabled, ev.StartsAt, now),
		}
	}
	return connect.NewResponse(res), nil
}

// eventForCode is the event a submitted code admits to right now. The code is
// the event's stored key followed by a MAC of the current time window, so a code
// that was once right, a poster, and a guess at the key are all the same answer:
// not valid. The row it returns holds the stored key; nothing sends it on.
func (s *Service) eventForCode(ctx context.Context, raw string, now time.Time) (buzz.EventByCheckInKeyRow, bool, error) {
	code := checkincode.Normalize(raw)
	if len(code) <= codeLength {
		return buzz.EventByCheckInKeyRow{}, false, nil
	}
	ev, err := s.q.EventByCheckInKey(ctx, code[:codeLength])
	if errors.Is(err, pgx.ErrNoRows) {
		return buzz.EventByCheckInKeyRow{}, false, nil
	}
	if err != nil {
		return buzz.EventByCheckInKeyRow{}, false, err
	}
	codes, err := checkincode.New(s.authSecret())
	if err != nil {
		// Fail closed: a constant in its place would make every code forgeable.
		return buzz.EventByCheckInKeyRow{}, false, rpc.Refuse(connect.CodeInternal, "Check-in is not configured on this deployment.")
	}
	return ev, codes.IsCurrent(ev.ID, ev.CheckInCode, code, now), nil
}

// semesterNow is the points of the semester now falls in, from the ledger: the
// definition the leaderboard uses, so the card and the board agree.
func (s *Service) semesterNow(ctx context.Context, userID string, now time.Time) (buzz.EventSemesterPointsRow, error) {
	w := terms.SemesterWindow(now)
	return s.q.EventSemesterPoints(ctx, buzz.EventSemesterPointsParams{
		UserId:     userID,
		WindowFrom: pgtype.Timestamptz{Time: w.From, Valid: true},
		WindowTo:   pgtype.Timestamptz{Time: w.To, Valid: true},
	})
}
