// Package eventfeed is the public calendar as a subscribable iCalendar feed
// (/events.ics): everything upcoming plus the last PastDays days, soonest
// first. It is the Go of sites/web/src/lib/events-feed.ts and of the strict
// calendar loader of sites/web/src/data/chapter-events.ts.
package eventfeed

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/net/idna"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/ics"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

const (
	// PastDays is how far back the feed reaches. The archive on /events keeps the
	// rest.
	PastDays = 90
	// settle is how long an event stays on the calendar after it starts, before
	// the site moves it to the past (EVENT_SETTLE_MS).
	settle = 24 * time.Hour
	// refreshHours is how often subscribers are told to poll.
	refreshHours = 1
	// productID is PRODID: who made the calendar.
	productID = "-//GT SASE//Buzz Events//EN"
	// chapterName is the site's name (`site.name`, which tests/web/event-calendar.test.ts
	// holds this to).
	chapterName = "SASE at Georgia Tech"
)

// Event is the slice of a public event the feed reads. Description and Location
// are empty when the event has none.
type Event struct {
	ID, Title, Description, Location string
	StartsAt                         time.Time
	// ModifiedAt is when an officer last wrote the row; stable between edits.
	ModifiedAt time.Time
	// Reminder is a campus-wide listing SASE did not host: it has no real time.
	Reminder bool
}

// Load reads the events the feed is made of, as the site's calendar does: the
// ones not archived that started at most a day before now or have not started,
// and the latest ones before that. It returns the database error: a feed built
// from a failure would go out empty and tell every subscriber's calendar that
// all of these events were cancelled.
func Load(ctx context.Context, q *buzz.Queries, now time.Time) ([]Event, error) {
	rows, err := q.EventFeed(ctx, pgtype.Timestamptz{Time: jstime.Millis(now).Add(-settle), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("event feed: %w", err)
	}
	events := make([]Event, len(rows))
	for i, r := range rows {
		events[i] = fromRow(r)
	}
	return events, nil
}

// LoadOne reads one event of the public calendar by its id, with the filter Load
// has: an event that is not archived. ok is false when there is none. It returns
// the database error as Load does.
func LoadOne(ctx context.Context, q *buzz.Queries, id string) (e Event, ok bool, err error) {
	r, err := q.EventFeedByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, fmt.Errorf("event feed: %w", err)
	}
	// The two queries select the same columns, so their rows are one type.
	return fromRow(buzz.EventFeedRow(r)), true, nil
}

func fromRow(r buzz.EventFeedRow) Event {
	modified := r.CreatedAt
	if r.UpdatedAt.Valid {
		modified = r.UpdatedAt.Time
	}
	return Event{
		ID: r.ID, Title: r.Title, Description: r.Description.String, Location: r.Location.String,
		// An instant in whole milliseconds, as a JavaScript Date holds it.
		StartsAt: jstime.Millis(r.StartsAt), ModifiedAt: jstime.Millis(modified),
		Reminder: r.PointsValue == 0 && !r.CheckInEnabled,
	}
}

// webHost is how a browser turns a domain into the host of a URL (the WHATWG
// URL standard's domain to ASCII, which new URL(...).hostname applies): case
// folded, mapped and punycoded, without the STD3 and hyphen rules.
var webHost = idna.New(
	idna.MapForLookup(),
	idna.StrictDomainName(false),
	idna.CheckHyphens(false),
	idna.BidiRule(),
	idna.Transitional(false),
)

// uidHost is the host a UID is made from: the origin's hostname as the former
// TypeScript feed wrote it, new URL(site.url).hostname, so that an origin which
// differs only in case or in how a name is spelled gives the same UIDs.
func uidHost(origin string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("%q is not an http(s) origin", origin)
	}
	host, err := webHost.ToASCII(u.Hostname())
	if err != nil {
		return "", fmt.Errorf("%q has a host that is not a domain name: %w", origin, err)
	}
	return host, nil
}

// CheckOrigin reports whether origin can be the site's: an http(s) URL with a
// host. A UID is made from that host, so a feed written for a wrong one would
// make every subscriber's calendar add each event a second time once it is
// right.
func CheckOrigin(origin string) error {
	_, err := uidHost(origin)
	return err
}

// Calendar is the feed for events: everything that starts at most PastDays
// before now or later, soonest first and by id for one instant. now is passed
// in, so the same input always gives the same bytes. origin is the site's, and
// CheckOrigin has passed it.
func Calendar(events []Event, now time.Time, origin string) string {
	host, _ := uidHost(origin)
	shown := slices.DeleteFunc(slices.Clone(events), func(e Event) bool { return !Listed(e, now) })
	// An id is a lowercase UUID, so its byte order is the locale's.
	slices.SortFunc(shown, func(a, b Event) int {
		return cmp.Or(a.StartsAt.Compare(b.StartsAt), strings.Compare(a.ID, b.ID))
	})
	cal := ics.Calendar{
		ProductID:    productID,
		Name:         chapterName + " events",
		Description:  "Public events from " + chapterName + ". Details and RSVP at " + origin + "/events.",
		RefreshHours: refreshHours,
		Events:       make([]ics.Event, len(shown)),
	}
	for i, e := range shown {
		cal.Events[i] = entry(e, origin, host)
	}
	return cal.String()
}

// Listed reports whether the feed carries e at now: it starts at most PastDays
// before now, or later.
func Listed(e Event, now time.Time) bool {
	return !e.StartsAt.Before(jstime.Millis(now).Add(-PastDays * 24 * time.Hour))
}

// Single is the calendar of one event, to be downloaded and opened in a calendar
// app: the very entry Calendar writes for it (the same UID, so importing it and
// subscribing to the feed leave one entry), in a calendar that carries no name
// and no refresh hint: both are for a subscription, and a download is not one.
// origin is the site's, and CheckOrigin has passed it.
func Single(e Event, origin string) string {
	host, _ := uidHost(origin)
	return ics.Calendar{ProductID: productID, Events: []ics.Event{entry(e, origin, host)}}.String()
}

func entry(e Event, origin, host string) ics.Event {
	link := origin + "/events/" + encodeURIComponent(e.ID)
	description := link
	if e.Description != "" {
		description = e.Description + "\n\n" + link
	}
	out := ics.Event{
		// The id never changes and the host is the canonical one, so a calendar
		// that re-reads the feed updates an entry instead of adding a second.
		UID:         e.ID + "@" + host,
		Summary:     e.Title,
		Description: description,
		Location:    e.Location,
		URL:         link,
		Modified:    e.ModifiedAt,
		Start:       e.StartsAt,
		End:         e.StartsAt.Add(ics.EventLength),
	}
	if e.Reminder {
		// A date-only listing has no real time, so it goes on the calendar as a
		// whole day instead of at whatever hour the officer happened to store.
		year, month, day := e.StartsAt.In(terms.Atlanta()).Date()
		out.AllDay = true
		out.Start = time.Date(year, month, day, 0, 0, 0, 0, terms.Atlanta())
		out.End = time.Date(year, month, day+1, 0, 0, 0, 0, terms.Atlanta())
	}
	return out
}

// encodeURIComponent is the JavaScript function of that name: every byte but
// the letters, digits and - _ . ! ~ * ' ( ) is percent-encoded.
func encodeURIComponent(s string) string {
	const unreserved = "-_.!~*'()"
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(unreserved, c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
