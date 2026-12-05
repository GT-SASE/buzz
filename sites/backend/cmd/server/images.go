package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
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
// text, as both writers store it.
type storedImage struct{ bytes, etag, contentType string }

// finder reads the image stored under id. It returns pgx.ErrNoRows when there is
// none to serve.
type finder func(ctx context.Context, id string) (storedImage, error)

// mountImages serves a page image to anyone, and a board photo to anyone when its
// owner holds a seat on the current board. Both answer GET and HEAD only. pool is
// nil when no database is configured, and every lookup then fails.
func mountImages(engine *gin.Engine, pool *pgxpool.Pool) {
	var q *buzz.Queries
	if pool != nil {
		q = buzz.New(pool)
	}
	getHead(engine, boardPhotoDir+":id", serveImage(boardPhotoDir, func(ctx context.Context, id string) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		// Both are read at once and judged together, as the Next route did with
		// Promise.all: a missing photo, an unseated owner and a board that cannot be
		// read are told apart by neither the answer nor its timing.
		var (
			row           buzz.BoardPhotoByUserRow
			found, seated bool
		)
		g, gctx := errgroup.WithContext(ctx)
		g.Go(func() error {
			var err error
			row, err = q.BoardPhotoByUser(gctx, id)
			found = err == nil
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
		g.Go(func() error {
			var err error
			seated, err = headshot.Seated(gctx, q, id)
			return err
		})
		if err := g.Wait(); err != nil {
			return storedImage{}, err
		}
		if !found || !seated {
			return storedImage{}, pgx.ErrNoRows
		}
		return storedImage{row.Bytes, row.Etag, row.ContentType}, nil
	}))
	getHead(engine, pageImageDir+":id", serveImage(pageImageDir, func(ctx context.Context, id string) (storedImage, error) {
		if q == nil {
			return storedImage{}, errNoDatabase
		}
		row, err := q.PageImageByID(ctx, id)
		return storedImage{row.Bytes, row.Etag, row.ContentType}, err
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
		img, err := find(ctx, id)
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
		if holds(c.Request.Header.Values("If-None-Match"), etag) {
			headers()
			c.Status(http.StatusNotModified)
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

// holds is whether the If-None-Match values list etag, compared as the strings
// they are: a weak validator or * does not match, as in the Next routes.
func holds(values []string, etag string) bool {
	for _, v := range strings.Split(strings.Join(values, ","), ",") {
		if strings.TrimSpace(v) == etag {
			return true
		}
	}
	return false
}
