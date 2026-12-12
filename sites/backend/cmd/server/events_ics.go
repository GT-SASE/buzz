package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/eventfeed"
)

// eventsICSPath is the public calendar, the address calendar apps subscribe to.
// A rewrite in the root vercel.toml sends it here, ahead of the catch-all.
const eventsICSPath = "/events.ics"

// eventsICSTimeout bounds the read, so a database that is asleep answers 503
// well before any platform timeout.
const eventsICSTimeout = 10 * time.Second

// eventsICSMemo is how long a rendered feed is reused. The CDN keeps the answer
// an hour, but it keys on the whole URL, so a caller who adds a changing query
// string reaches this service every time: with the memo that costs the database
// one read a minute, not one a request.
const eventsICSMemo = time.Minute

// mountEventsICS serves the public events as a subscribable iCalendar feed on
// engine, to anyone: GET and HEAD, with no secret. It is what the site's calendar
// shows, read at most once a minute and kept by the CDN an hour. now is the
// clock, and origin the site's own address (siteurl.FromEnv).
//
// A feed that cannot be read answers 503 and says nothing of why. It is never
// an empty calendar: that would tell every subscriber's calendar that all of
// these events were cancelled, while a calendar app that gets a 503 keeps what
// it had. The same goes for a service with no database, and for an origin that
// cannot be the site's (eventfeed.CheckOrigin), whose UIDs would make every
// calendar add each event a second time once it is fixed.
func mountEventsICS(engine *gin.Engine, pool *pgxpool.Pool, origin string, now func() time.Time) {
	originErr := eventfeed.CheckOrigin(origin)
	if originErr != nil {
		slog.Error("SITE_URL is not an origin: /events.ics will answer 503", "err", originErr)
	}
	memo := newFeedMemo(func(ctx context.Context, at time.Time) ([]byte, error) {
		events, err := eventfeed.Load(ctx, buzz.New(pool), at)
		if err != nil {
			return nil, err
		}
		return []byte(eventfeed.Calendar(events, at, origin)), nil
	}, eventsICSMemo, now)

	getHead(engine, eventsICSPath, func(c *gin.Context) {
		if pool == nil || originErr != nil {
			feedUnavailable(c)
			return
		}
		begun := time.Now()
		body, err := memo.get(c.Request.Context())
		if err != nil {
			if callerLeft(c, err, begun) {
				return
			}
			if c.Request.Context().Err() != nil {
				// The caller gave up after waiting long: the read goes on and may still
				// be kept, so the feed has not failed, but it was slow.
				slog.WarnContext(c.Request.Context(), "caller gave up on events feed", "after", time.Since(begun))
				feedUnavailable(c)
				return
			}
			// A connection error names the host and the user: it stays in the log.
			slog.ErrorContext(c.Request.Context(), "events feed failed", "err", err)
			feedUnavailable(c)
			return
		}
		c.Header("Content-Disposition", `inline; filename="gt-sase-events.ics"`)
		c.Header("Cache-Control", "public, s-maxage=3600")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/calendar; charset=utf-8", body)
	})
}

func feedUnavailable(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	http.Error(c.Writer, "unavailable", http.StatusServiceUnavailable)
}

// feedMemo renders the feed at most once per ttl, however many callers ask, as
// cachedProbe does for /healthz/db: callers that arrive while a read runs share
// its answer. Only a success is kept. A failure is passed to the callers that
// were waiting and the next caller reads again, so one blip never becomes a
// minute of 503s, and a failure is never taken for the calendar. A caller waits
// for the read no longer than its own context lasts, and the read goes on
// without it.
type feedMemo struct {
	render func(context.Context, time.Time) ([]byte, error)
	ttl    time.Duration
	now    func() time.Time

	flight singleflight.Group
	mu     sync.Mutex
	at     time.Time // when body was rendered; zero before the first success.
	body   []byte
}

func newFeedMemo(render func(context.Context, time.Time) ([]byte, error), ttl time.Duration, now func() time.Time) *feedMemo {
	return &feedMemo{render: render, ttl: ttl, now: now}
}

// get returns the feed, read at most once per ttl. A caller whose context ends
// first is answered with its error at once: a calendar app that hangs up must not
// hold its request, and the connection under it, for as long as the database
// takes (eventsICSTimeout at most). The read goes on for the callers still
// waiting, and is kept when it ends, so the next call finds it.
func (m *feedMemo) get(ctx context.Context) ([]byte, error) {
	if body, ok := m.fresh(); ok {
		return body, nil
	}
	res := m.flight.DoChan("feed", func() (any, error) { return m.read(ctx) })
	select {
	case r := <-res:
		if r.Err != nil {
			return nil, r.Err
		}
		body, _ := r.Val.([]byte)
		return body, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// read is the read the callers of get share. DoChan runs it on a goroutine of its
// own, where nothing can recover a panic and the process would end, so a panic in
// render is returned as an error with its stack, and ends the read as any error
// does.
func (m *feedMemo) read(ctx context.Context) (_ any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("events feed render panicked: %v\n%s", p, debug.Stack())
		}
	}()
	// A caller that missed the memo just as another's read finished comes here as a
	// flight of its own. It takes that answer, and does not read again.
	if body, ok := m.fresh(); ok {
		return body, nil
	}
	// The caller that starts the read may hang up while others wait on it.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventsICSTimeout)
	defer cancel()
	at := m.now()
	body, err := m.render(rctx, at)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.at, m.body = at, body
	m.mu.Unlock()
	return body, nil
}

func (m *feedMemo) fresh() ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.body, !m.at.IsZero() && m.now().Sub(m.at) < m.ttl
}
