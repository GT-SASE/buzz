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
	"golang.org/x/sync/errgroup"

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
	// edgeMaxAge is how long Vercel's CDN may keep a stored image, for all the
	// callers of the page that lists it. Vercel caches a Function's response only
	// when its Cache-Control has s-maxage (or CDN-Cache-Control is set): max-age
	// alone is for the browser, so without this every visitor's first request for
	// a photo reached the database (https://vercel.com/docs/caching/cdn-cache#using-vercel-functions).
	// It is shorter than storedMaxAge because the CDN, unlike a browser, is shared:
	// a photo whose owner left the board or deleted it is served from there for no
	// longer than this.
	edgeMaxAge = time.Hour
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
	// noStore is the 404 of a lookup that failed: nothing may keep it.
	noStore = "no-store"
)

var (
	storedCache  = fmt.Sprintf("public, max-age=%d, s-maxage=%d, immutable", int(storedMaxAge/time.Second), int(edgeMaxAge/time.Second))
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

// mountImages serves a page image to anyone, and a board photo to anyone when its
// owner holds a seat on the current board, which pub knows. Both answer GET and
// HEAD only. pool is nil when no database is configured, and every lookup then
// fails; pub is nil with it.
func mountImages(engine *gin.Engine, pool *pgxpool.Pool, pub *public.Service) {
	var q *buzz.Queries
	if pool != nil {
		q = buzz.New(pool)
	}
	getHead(engine, boardPhotoDir+":id", serveImage(boardPhotoDir, func(ctx context.Context, id string, n need) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		// Both are asked at once and judged together, as the Next route did with
		// Promise.all: a missing photo, an unseated owner and a board that cannot be
		// read are told apart by neither the answer nor its timing. The seats come
		// from the board the public page lists, which pub reads once per ttl for all
		// callers, so a page of photos does not read them once each. An owner who
		// left the board still has a photo for the rest of that time, as a stored
		// photo is kept by caches for a year (storedCache) once it has been served.
		var (
			row           buzz.BoardPhotoByUserRow
			found, seated bool
		)
		g, gctx := errgroup.WithContext(ctx)
		g.Go(func() error {
			var err error
			row, err = q.BoardPhotoByUser(gctx, buzz.BoardPhotoByUserParams{ID: id, Held: n.held, Head: n.head})
			found = err == nil
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
		g.Go(func() error {
			var err error
			seated, err = pub.Seated(gctx, id)
			return err
		})
		if err := g.Wait(); err != nil {
			return storedImage{}, err
		}
		if !found || !seated {
			return storedImage{}, pgx.ErrNoRows
		}
		return storedImage{row.Bytes, row.Etag, row.ContentType, row.ByteSize}, nil
	}))
	getHead(engine, pageImageDir+":id", serveImage(pageImageDir, func(ctx context.Context, id string, n need) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		row, err := q.PageImageByID(ctx, buzz.PageImageByIDParams{ID: id, Held: n.held, Head: n.head})
		return storedImage{row.Bytes, row.Etag, row.ContentType, row.ByteSize}, err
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

// failed answers a lookup that went wrong with a 404 nothing may keep. The cause
// stays in the log: it can name the database host and user.
func failed(c *gin.Context, err error) {
	slog.WarnContext(c.Request.Context(), "image lookup failed", "route", c.FullPath(), "err", err)
	c.Header("Cache-Control", noStore)
	c.Status(http.StatusNotFound)
}

// validID is whether id can name a stored image: one to idMax characters of valid
// UTF-8 without a NUL, which a Postgres text value cannot hold. Anything else is
// not looked up.
func validID(id string) bool {
	return id != "" && utf8.ValidString(id) && utf8.RuneCountInString(id) <= idMax && !strings.ContainsRune(id, 0)
}

// heldEtags is the entries of the If-None-Match values, each as written (quoted),
// to be compared as the strings they are: a weak validator or * is held by no
// etag, as in the Next routes.
func heldEtags(values []string) []string {
	held := []string{}
	for v := range strings.SplitSeq(strings.Join(values, ","), ",") {
		if v = strings.TrimSpace(v); v != "" {
			held = append(held, v)
		}
	}
	return held
}
