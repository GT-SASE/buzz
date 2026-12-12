// Package public is buzz.v1.PublicService: what the public site reads with no
// session. Its methods are ACCESS_PUBLIC and are mounted at rpc.PublicPrefix
// only, by a Mux that asks nobody who is calling, so a handler here has no
// caller and must not return anything a member or an officer is trusted with.
// Each method is the read of one of the web's cached loaders (sites/web/src/data),
// and keeps its rules: what the loader gave its page, this gives its caller.
//
// Anyone on the internet can call a method here as often as they like, so each
// reads through a memo: one query at a time, and its answer kept for the ttl New
// is given. A ttl of 0 is the plain read. A read that takes a slug or an id has
// a memo for each (a miss is not kept), and every query takes a slot (fixedSlots,
// keyedSlots; a keyed read with none free waits briefly in a short line and is
// refused past it), so a caller who asks for a new key each time cannot take the
// connections /rpc shares, nor hold up the reads of the banner or the calendar.
// The routes that look up one row by an id the caller chose (Lookup, SeatedNow)
// read through the same keyed slots, so the package holds three connections at
// most however it is asked.
package public

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
)

// Service answers the public pages' reads.
type Service struct {
	q *buzz.Queries
	// now is the clock the calendar's cutoff and the current recruiting cycle are
	// read from. A test moves it.
	now func() time.Time

	announcement *memo[found[buzz.GetAnnouncementRow]]
	page         *keyed[found[buzz.PublicPageRow]]
	pageList     *memo[[]buzz.PublicPageListRow]
	redirect     *keyed[string]
	calendar     *memo[calendar]
	event        *keyed[found[buzz.PublicEventRow]]
	cycles       *memo[[]buzz.PublicRecentCommitteeCyclesRow]
	board        *memo[board]
	// recent keeps, for a tenth of the ttl, the answer "no seat" of a read of the
	// board made for one id (SeatedNow), and lookups is the gate of the row reads
	// of routes that take an id (Lookup): a slot of its own, then a keyed one.
	recent  *keyed[bool]
	lookups *gate
}

// found is the row of a query that may find none.
type found[T any] struct {
	row T
	ok  bool
}

// hit is whether a query found its row: the answer a keyed memo keeps.
func hit[T any](f found[T]) bool { return f.ok }

// one reads the result of a :one query: no row is not an error.
func one[T any](row T, err error) (found[T], error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return found[T]{}, nil
	case err != nil:
		return found[T]{}, err
	}
	return found[T]{row: row, ok: true}, nil
}

// New serves from pool, keeping each answer for ttl. pool is not nil: a server
// with no database does not mount the service.
func New(pool *pgxpool.Pool, ttl time.Duration) *Service {
	fixed, byKey := newGate(fixedSlots, fixedWait, 0), newGate(keyedSlots, keyedWait, keyedLine)
	lookups := newGate(lookupSlots, lookupWait, lookupLine)
	lookups.under = byKey
	return &Service{
		q:            buzz.New(pool),
		now:          time.Now,
		announcement: newGated[found[buzz.GetAnnouncementRow]](ttl, fixed),
		page:         newKeyed(ttl, byKey, hit[buzz.PublicPageRow]),
		pageList:     newGated[[]buzz.PublicPageListRow](ttl, fixed),
		redirect:     newKeyed(ttl, byKey, func(to string) bool { return to != "" }),
		calendar:     newGated[calendar](ttl, fixed),
		event:        newKeyed(ttl, byKey, hit[buzz.PublicEventRow]),
		cycles:       newGated[[]buzz.PublicRecentCommitteeCyclesRow](ttl, fixed),
		board:        newGated[board](ttl, fixed),
		recent:       newKeyed(ttl/recentShare, lookups, func(seated bool) bool { return !seated }),
		lookups:      lookups,
	}
}

// recentShare is the part of the ttl for which SeatedNow keeps a "no": the shared
// answer is not trusted to say no past ttl, and this one past a tenth of it, a
// second where ttl is ten.
const recentShare = 10

// Lookup runs read, the lookup of one row by an id the caller chose (a stored
// image, an event's calendar file), in a keyed slot, so a caller who asks for id
// after id holds one of the pool's connections at most, and a cold page or event
// still has a slot of its own. A lookup takes a place of its own first, waits for
// it a moment in a line of lookupLine, and is refused past that (IsBusy) without
// running read. read runs on ctx, the request's own: a lookup that is not shared
// with anyone stops when its caller does. Unlike a memo read it has no timeout of
// its own for the query, which would otherwise be cut short by the wait for the
// place: the deadline of ctx is the one budget of the whole request (10 s for the
// image and calendar routes). The board photo route has spent up to 7 s of it on
// the shared read of the seats (fixedWait + queryTimeout) before its lookups, so
// about 3 s is left for them, and a request that has waited at length for a place
// may find less and end, as one that waited in a line too long does. A row read by
// its key takes milliseconds.
func (s *Service) Lookup(ctx context.Context, read func(context.Context) error) error {
	if err := s.lookups.enter(ctx); err != nil {
		return err
	}
	defer s.lookups.leave()
	return read(ctx)
}

// Announcement is the banner of every public page (data/announcement.ts): the
// row of the reserved slug through announcementFromRow, or no banner when there
// is no row. A database error is an error, never an empty banner, so the web
// does not cache a failure as "no banner".
func (s *Service) Announcement(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceAnnouncementRequest]) (*connect.Response[buzzv1.PublicServiceAnnouncementResponse], error) {
	a, err := s.announcement.get(ctx, func(ctx context.Context) (found[buzz.GetAnnouncementRow], error) {
		return one(s.q.GetAnnouncement(ctx, announcement.Slug))
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServiceAnnouncementResponse{}
	if a.ok {
		res.Banner = banner(a.row)
	}
	return connect.NewResponse(res), nil
}

// banner is announcementFromRow (lib/announcement.ts): nothing when the banner
// is off or its message is blank once trimmed, and a link only when it has both
// a label and an address. The text is trimmed as JavaScript does.
func banner(row buzz.GetAnnouncementRow) *buzzv1.Banner {
	message := jstext.Trim(row.Title)
	if !row.Published || message == "" {
		return nil
	}
	b := &buzzv1.Banner{Message: message, UpdatedAt: jstime.Timestamp(row.UpdatedAt)}
	if label, href := jstext.Trim(row.Description), jstext.Trim(row.Body); label != "" && href != "" {
		b.LinkLabel, b.LinkHref = label, href
	}
	return b
}
