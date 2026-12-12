package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
)

// The two public image routes, the paths the Next routes of the same names had.
// The root vercel.toml rewrites both here, ahead of its catch-all, and
// testdata/image-routes.golden.json is what those Next routes answered.
const (
	boardPhotoDir = "/board/photo/"
	pageImageDir  = "/page-image/"
)

const (
	// storedMaxAge is how long a stored image may be kept. Neither kind changes
	// under its address: a page image row is never edited, and a board photo's
	// URL carries the etag of the image (?v=).
	storedMaxAge = 365 * 24 * time.Hour
	// missMaxAge is how long a 404 may be kept, so a guessed address is not asked
	// of the database again at once.
	missMaxAge = time.Minute
	// imageTimeout bounds the lookups of one request, as dbTimeout bounds the
	// readiness probe: a database that is down or asleep answers 404 well before
	// any platform timeout.
	imageTimeout = 10 * time.Second
	// imageCSP lets a browser that opens an image address as a document run and
	// load nothing.
	imageCSP = "default-src 'none'"
	// idMax is the width of the id columns (varchar(255)).
	idMax = 255
	// etagMax is the width of the etag columns (varchar(32)).
	etagMax = 32
	// heldMax is how many of a caller's If-None-Match entries are looked at. A
	// browser sends the one it holds; the rest is room for a cache or a proxy that
	// adds its own.
	heldMax = 8
	// noStore is the 404 of a lookup that failed: nothing may keep it.
	noStore = "no-store"
)

var (
	storedCache  = fmt.Sprintf("public, max-age=%d, immutable", int(storedMaxAge/time.Second))
	missingCache = fmt.Sprintf("public, max-age=%d", int(missMaxAge/time.Second))
)

// errNoDatabase is what a lookup returns when no DATABASE_URL is configured.
var errNoDatabase = errors.New("DATABASE_URL is not set")

// storedImage is a row of buzz_board_photo or buzz_page_image. bytes is base64
// text, as both writers store it, and is empty when the request did not need it
// (see need). size is what bytes decodes to.
type storedImage struct {
	bytes, etag, contentType string
	size                     int32
}

// need is what a request wants of a stored image, so that the body, the one big
// column, is read only when it will be sent. held are the etags the caller sent in
// If-None-Match (see heldEtags), and an image with one of them is a 304; head is a
// HEAD, which answers with the headers alone.
type need struct {
	held []string
	head bool
}

// finder reads the image stored under id, with its body unless n says the request
// needs none. It returns pgx.ErrNoRows when there is none to serve.
type finder func(ctx context.Context, id string, n need) (storedImage, error)

// lookups is the slots of the anonymous routes that look up one row by an id the
// caller chose, as *public.Service has them.
type lookups interface {
	// Lookup runs the read of one row in a slot, or refuses it when none comes free
	// (public.IsBusy): the routes are anonymous, and what they read must not take
	// the connections the rest of the server shares.
	Lookup(ctx context.Context, read func(context.Context) error) error
}

// seats is who holds a seat on the current board, as *public.Service knows it, and
// the slots its reads share.
type seats interface {
	lookups
	// Seated answers from the read of the board that every caller shares, which is
	// up to the service's ttl old and may fail on the limits of its own read (a wait
	// for its slot, then a query timeout). It also
	// ends with ctx, whatever the read is doing: a caller that is gone, or out of
	// time, gets ctx's error and the read goes on for the others.
	Seated(ctx context.Context, userID string) (bool, error)
	// SeatedNow reads the board for userID in a slot of the lookups, and keeps a
	// "no" for a moment (public.Service.SeatedNow). Like a shared read it runs on a
	// context of its own, under the service's query timeout, and ctx only ends the
	// wait for it.
	SeatedNow(ctx context.Context, userID string) (bool, error)
}

// slotted runs read, one lookup of a stored image, in a slot of pub.
func slotted[T any](ctx context.Context, pub lookups, read func(context.Context) (T, error)) (row T, err error) {
	err = pub.Lookup(ctx, func(ctx context.Context) (err error) {
		row, err = read(ctx)
		return err
	})
	return row, err
}

// mountImages serves a page image to anyone, and a board photo to anyone when its
// owner holds a seat on the current board, which pub knows. Both answer GET and
// HEAD only. pool is nil when no database is configured, and every lookup then
// fails; pub is nil with it. Every read of a row takes a slot of pub (see seats),
// so the two routes hold, with the board reads, the connections of the public
// package and no more.
func mountImages(engine *gin.Engine, pool *pgxpool.Pool, pub seats) {
	var q *buzz.Queries
	if pool != nil {
		q = buzz.New(pool)
	}
	getHead(engine, boardPhotoDir+":id", serveImage(boardPhotoDir, func(ctx context.Context, id string, n need) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		// row reads the photo as n asks, or only what is stored about it (head).
		row := func(n need) (buzz.BoardPhotoByUserRow, error) {
			return slotted(ctx, pub, func(ctx context.Context) (buzz.BoardPhotoByUserRow, error) {
				return q.BoardPhotoByUser(ctx, buzz.BoardPhotoByUserParams{ID: id, Held: n.held, Head: n.head})
			})
		}
		// Who holds a seat is public on /board. A shared answer that says yes is
		// served as it is: an owner who left the board still has a photo for the rest
		// of that time, as a stored photo is kept by caches for a year (storedCache)
		// once it has been served. It is not trusted to say no: it can be up to ttl
		// old, and a 404 is kept by caches for a minute, so the photo of a seat given
		// since would stay missing long after; and its read has limits of its own (a
		// wait for its slot, then a query timeout), so it can fail where this request
		// has the time to ask again. So a no, or a failure, for a photo that is stored is asked
		// again for this id (SeatedNow).
		//
		// Anyone can ask for any id, so the body, the one big column, is read last,
		// for a photo that is served and for no other: until the seats say yes the
		// row is read without it. An id with no stored photo is a 404 whatever the
		// seats and costs that one row, unless the shared read failed, and then its
		// error is the answer, the 404 nothing keeps that a board that cannot be read
		// gets.
		seated, seatErr := pub.Seated(ctx, id)
		if !seated {
			if _, err := row(need{held: n.held, head: true}); err != nil {
				if errors.Is(err, pgx.ErrNoRows) && seatErr != nil {
					return storedImage{}, seatErr
				}
				return storedImage{}, err
			}
			var err error
			if seated, err = pub.SeatedNow(ctx, id); err != nil {
				return storedImage{}, err
			}
			if !seated {
				return storedImage{}, pgx.ErrNoRows
			}
		}
		r, err := row(n)
		return storedImage{r.Bytes, r.Etag, r.ContentType, r.ByteSize}, err
	}))
	getHead(engine, pageImageDir+":id", serveImage(pageImageDir, func(ctx context.Context, id string, n need) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		r, err := slotted(ctx, pub, func(ctx context.Context) (buzz.PageImageByIDRow, error) {
			return q.PageImageByID(ctx, buzz.PageImageByIDParams{ID: id, Held: n.held, Head: n.head})
		})
		return storedImage{r.Bytes, r.Etag, r.ContentType, r.ByteSize}, err
	}))
}

// serveImage answers the route dir+":id" with what find returns: the image, as its
// stored type, or a 304 when the caller already holds it; a 404 that may be kept
// for a minute when there is none; a 404 that may not be kept when the lookup
// failed. The id is read from the escaped path and decoded as a path segment is
// (url.PathUnescape, as Next's decodeURIComponent did): c.Param decodes as a query
// is, and would turn a + into a space.
func serveImage(dir string, find finder) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := url.PathUnescape(strings.TrimPrefix(c.Request.URL.EscapedPath(), dir))
		if err != nil || !validID(id) {
			c.Header("Cache-Control", missingCache)
			c.Status(http.StatusNotFound)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), imageTimeout)
		defer cancel()
		held := heldEtags(c.Request.Header.Values("If-None-Match"))
		head := c.Request.Method == http.MethodHead
		img, err := find(ctx, id, need{held, head})
		if errors.Is(err, pgx.ErrNoRows) {
			c.Header("Cache-Control", missingCache)
			c.Status(http.StatusNotFound)
			return
		}
		if err != nil {
			failed(c, err)
			return
		}

		etag := `"` + img.etag + `"`
		headers := func() {
			c.Header("ETag", etag)
			c.Header("Cache-Control", storedCache)
			c.Header("Content-Type", img.contentType)
			c.Header("Content-Security-Policy", imageCSP)
			c.Header("X-Content-Type-Options", "nosniff")
		}
		if slices.Contains(held, etag) {
			headers()
			c.Status(http.StatusNotModified)
			return
		}
		if head {
			// The body was not read; the stored size is what it decodes to.
			headers()
			c.Header("Content-Length", strconv.Itoa(int(img.size)))
			c.Status(http.StatusOK)
			return
		}
		// The lookup leaves the body out only for a 304 or a HEAD, both answered above.
		if img.bytes == "" {
			failed(c, errors.New("stored image has no body"))
			return
		}
		data, err := base64.StdEncoding.DecodeString(img.bytes)
		if err != nil {
			failed(c, err)
			return
		}
		headers()
		c.Data(http.StatusOK, img.contentType, data)
	}
}

// failed answers a lookup that went wrong with a 404 nothing may keep, or, when no
// slot came free for it (public.IsBusy), with a 503 that says to ask again in a
// second: the read never ran, and the image may well be there. A refusal leaves no
// line, as a flood of them would only be a flood of lines. The cause of a failure
// stays in the log: it can name the database host and user. A visitor who left
// while the lookup ran is no failure, and leaves no line.
func failed(c *gin.Context, err error) {
	c.Header("Cache-Control", noStore)
	if public.IsBusy(err) {
		c.Header("Retry-After", "1")
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if c.Request.Context().Err() == nil {
		slog.WarnContext(c.Request.Context(), "image lookup failed", "route", c.FullPath(), "err", err)
	}
	c.Status(http.StatusNotFound)
}

// validID is whether id can name a stored image: one to idMax characters of valid
// UTF-8 without a NUL, which a Postgres text value cannot hold. Anything else is
// not looked up.
func validID(id string) bool {
	return id != "" && utf8.ValidString(id) && utf8.RuneCountInString(id) <= idMax && !strings.ContainsRune(id, 0)
}

// heldEtags is the entries of the If-None-Match values that can be the etag of a
// stored image, each as written (quoted), to be compared as the strings they are: a
// weak validator or * is held by no etag, as in the Next routes. Only the first
// heldMax of them are kept. The list reaches the database as one parameter and a
// header may carry half a million entries, and an entry that is not text (invalid
// UTF-8, a NUL) makes Postgres refuse the whole parameter, which would turn a 200
// into a 404; neither can hold an etag, so neither is kept. The 304 decision and
// the query use this one list.
func heldEtags(values []string) []string {
	held := make([]string, 0, heldMax)
	for _, line := range values {
		for v := range strings.SplitSeq(line, ",") {
			if v = strings.TrimSpace(v); !etagShaped(v) {
				continue
			}
			if held = append(held, v); len(held) == heldMax {
				return held
			}
		}
	}
	return held
}

// etagShaped is whether v is a quoted run of visible ASCII short enough for the
// etag columns (varchar(32)). The writers store 32 lower-case hex digits
// (headshot.Upload, page.UploadImage), which this admits, as it admits the shorter
// etags the tests and the golden store.
func etagShaped(v string) bool {
	n := len(v)
	if n < 3 || n > etagMax+2 || v[0] != '"' || v[n-1] != '"' {
		return false
	}
	for i := 1; i < n-1; i++ {
		if c := v[i]; c <= ' ' || c >= 0x7f || c == '"' {
			return false
		}
	}
	return true
}
