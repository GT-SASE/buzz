package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/eventfeed"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
)

const (
	// eventICSPath is one event's calendar file, the address the "Add to calendar"
	// links of the web app point at. A rewrite in the root vercel.toml sends it
	// here, ahead of the catch-all. No Next route holds it: the page at
	// /events/[id] is one segment, and its only child is /card.
	eventICSPath = "/events/:id/calendar.ics"

	// eventICSFound is how long a CDN keeps a file: an edit to the event shows up
	// within it.
	eventICSFound = "public, s-maxage=300"
	// eventICSMissing is how long a CDN keeps a 404, so an address that is asked
	// again is not read again.
	eventICSMissing = "public, s-maxage=60"

	// eventICSTimeout bounds the read, as eventsICSTimeout does the feed's.
	eventICSTimeout = 10 * time.Second

	// fileNameMax is how many characters of the title the file name keeps.
	fileNameMax = 60
)

// eventIDShape is what an event id can be, as the web app reads it
// (EVENT_ID in sites/web/src/data/chapter-events.ts): ids are UUIDs, and an
// address of any other shape is not looked up.
var eventIDShape = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// mountEventICS serves one event of the public calendar as an iCalendar file, to
// anyone: GET and HEAD, with no secret. It answers for the events the feed would
// list (not archived, starting within the last 90 days), without the feed's size
// caps: an event that does not exist, is archived or is older is a 404 that says
// nothing more.
//
// The file is sent inline, as /events.ics is: iOS Safari opens an inline
// text/calendar file in its Add to Calendar sheet, and saves an attachment to
// Files instead. A desktop browser cannot show it and saves it; macOS Safari and
// Outlook open it.
//
// The entry is the one the feed writes (eventfeed.Single), METHOD:PUBLISH and the
// same UID, so a calendar that has the feed does not add the event a second time.
// It is not the emailed invite's: that one is a REQUEST for one member, with the
// member's address in its UID (notify.InviteICS), which a public address cannot
// know.
//
// A read costs the database one lookup of a primary key, made on the caller's own
// context: a caller that hangs up takes its read with it, and nothing is shared
// with another caller to hold up. Any caller can ask for any id, and a query string
// gets past the CDN, so the lookup takes a slot of pub (public.Service.Lookup),
// as an image's does, and a caller who finds the line for one full is refused at
// once with a 503 and Retry-After. A read that fails is a 503 that says nothing of
// why, as the feed's is. now is the clock, and origin the site's own address
// (siteurl.FromEnv).
func mountEventICS(engine *gin.Engine, pool *pgxpool.Pool, pub lookups, origin string, now func() time.Time) {
	// The feed logs a bad origin once at its own mount.
	originErr := eventfeed.CheckOrigin(origin)
	var q *buzz.Queries
	if pool != nil {
		q = buzz.New(pool)
	}

	getHead(engine, eventICSPath, func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		id := c.Param("id")
		if !eventIDShape.MatchString(id) {
			eventICSNotFound(c)
			return
		}
		if q == nil || originErr != nil {
			feedUnavailable(c)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), eventICSTimeout)
		defer cancel()
		var (
			event eventfeed.Event
			ok    bool
		)
		err := pub.Lookup(ctx, func(ctx context.Context) (err error) {
			event, ok, err = eventfeed.LoadOne(ctx, q, id)
			return err
		})
		if err != nil {
			if errors.Is(c.Request.Context().Err(), context.Canceled) {
				// The caller hung up, and the read went with it. Nobody reads the answer.
				c.Status(499)
				return
			}
			if public.IsBusy(err) {
				// No slot came free, and nothing was read: say when to ask again.
				c.Header("Retry-After", "1")
				feedUnavailable(c)
				return
			}
			// A connection error names the host and the user: it stays in the log.
			slog.ErrorContext(c.Request.Context(), "event calendar file failed", "err", err)
			feedUnavailable(c)
			return
		}
		if !ok || !eventfeed.Listed(event, now()) {
			eventICSNotFound(c)
			return
		}
		c.Header("Content-Disposition", `inline; filename="`+icsFileName(event.Title)+`"`)
		c.Header("Cache-Control", eventICSFound)
		c.Data(http.StatusOK, "text/calendar; charset=utf-8", []byte(eventfeed.Single(event, origin)))
	})
}

func eventICSNotFound(c *gin.Context) {
	c.Header("Cache-Control", eventICSMissing)
	c.String(http.StatusNotFound, "not found")
}

// icsFileName is the name the file is saved under: the title in lower-case
// ASCII letters and digits joined by single hyphens, at most fileNameMax
// characters, and "event" when no letter or digit is left. Nothing else gets into
// a header.
func icsFileName(title string) string {
	var b strings.Builder
	hyphen := true // no leading hyphen
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			hyphen = false
		case !hyphen:
			b.WriteByte('-')
			hyphen = true
		}
		if b.Len() >= fileNameMax {
			break
		}
	}
	name := strings.TrimSuffix(b.String(), "-")
	if name == "" {
		name = "event"
	}
	return name + ".ics"
}
