package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/eventfeed"
)

// eventsICSPath is the public calendar, the address calendar apps subscribe to.
// A rewrite in the root vercel.toml sends it here, ahead of the catch-all.
const eventsICSPath = "/events.ics"

// eventsICSTimeout bounds the read, so a database that is asleep answers 503
// well before any platform timeout.
const eventsICSTimeout = 10 * time.Second

// mountEventsICS serves the public events as a subscribable iCalendar feed on
// engine, to anyone: GET and HEAD, with no secret. It is what the site's calendar
// shows, read afresh on each request, and the CDN keeps it an hour. now is the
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
	getHead(engine, eventsICSPath, func(c *gin.Context) {
		if pool == nil || originErr != nil {
			feedUnavailable(c)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), eventsICSTimeout)
		defer cancel()
		at := now()
		events, err := eventfeed.Load(ctx, buzz.New(pool), at)
		if err != nil {
			// A connection error names the host and the user: it stays in the log.
			slog.ErrorContext(ctx, "events feed failed", "err", err)
			feedUnavailable(c)
			return
		}
		c.Header("Content-Disposition", `inline; filename="gt-sase-events.ics"`)
		c.Header("Cache-Control", "public, s-maxage=3600")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/calendar; charset=utf-8", []byte(eventfeed.Calendar(events, at, origin)))
	})
}

func feedUnavailable(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	http.Error(c.Writer, "unavailable", http.StatusServiceUnavailable)
}
