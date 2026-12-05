package public

import (
	"context"
	"regexp"
	"time"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
)

const (
	// eventSettle is EVENT_SETTLE_MS (lib/event-time.ts): an event stays on the
	// calendar until it is a day old, then moves to the past.
	eventSettle = 24 * time.Hour
	// upcomingLimit and pastLimit are the row caps of fetchChapterEvents.
	upcomingLimit = 80
	pastLimit     = 200
)

// eventID is EVENT_ID (data/chapter-events.ts): what an event's id can be.
// Anything else never reaches the database.
var eventID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// calendar is what one read of the calendar found.
type calendar struct {
	upcoming []buzz.PublicUpcomingEventsRow
	past     []buzz.PublicPastEventsRow
}

// Calendar is getChapterCalendar (data/chapter-events.ts): the events not yet a
// day old, soonest first (80 at most), and the archive of the rest, latest first
// (200). Archived events stay off the site, and no query names the check-in
// code, a bearer credential. The cutoff is this server's clock, to the
// millisecond, as the web's was. A database error is an error and not an empty
// calendar: a feed that went out empty would wipe every subscriber's.
func (s *Service) Calendar(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceCalendarRequest]) (*connect.Response[buzzv1.PublicServiceCalendarResponse], error) {
	c, err := s.calendar.get(ctx, func(ctx context.Context) (calendar, error) {
		cutoff := jstime.Millis(s.now().Add(-eventSettle))
		upcoming, err := s.q.PublicUpcomingEvents(ctx, buzz.PublicUpcomingEventsParams{Cutoff: cutoff, RowLimit: upcomingLimit})
		if err != nil {
			return calendar{}, err
		}
		past, err := s.q.PublicPastEvents(ctx, buzz.PublicPastEventsParams{Cutoff: cutoff, RowLimit: pastLimit})
		return calendar{upcoming: upcoming, past: past}, err
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServiceCalendarResponse{
		Upcoming: make([]*buzzv1.PublicEvent, len(c.upcoming)),
		Past:     make([]*buzzv1.PublicEvent, len(c.past)),
	}
	for i, e := range c.upcoming {
		res.Upcoming[i] = publicEvent(buzz.PublicEventRow(e))
	}
	for i, e := range c.past {
		res.Past[i] = publicEvent(buzz.PublicEventRow(e))
	}
	return connect.NewResponse(res), nil
}

// Event is getChapterEvent: one event by id, past ones too, and nothing for an
// unknown id, one that cannot be an id, or an archived event. The web read the
// calendar first and the row after; the row is the same either way.
func (s *Service) Event(ctx context.Context, req *connect.Request[buzzv1.PublicServiceEventRequest]) (*connect.Response[buzzv1.PublicServiceEventResponse], error) {
	res := &buzzv1.PublicServiceEventResponse{}
	id := req.Msg.GetId()
	if !eventID.MatchString(id) {
		return connect.NewResponse(res), nil
	}
	e, err := s.event.get(ctx, id, func(ctx context.Context) (found[buzz.PublicEventRow], error) {
		return one(s.q.PublicEvent(ctx, id))
	})
	if err != nil {
		return nil, err
	}
	if e.ok {
		res.Event = publicEvent(e.row)
	}
	return connect.NewResponse(res), nil
}

// publicEvent is toStored: the display date is the web's to write.
func publicEvent(e buzz.PublicEventRow) *buzzv1.PublicEvent {
	out := &buzzv1.PublicEvent{
		Id:         e.ID,
		Title:      e.Title,
		StartsAt:   jstime.Timestamp(e.StartsAt),
		Reminder:   e.Reminder,
		ModifiedAt: jstime.Timestamp(e.ModifiedAt),
	}
	if e.Description.Valid {
		out.Description = &e.Description.String
	}
	if e.Location.Valid {
		out.Location = &e.Location.String
	}
	return out
}
