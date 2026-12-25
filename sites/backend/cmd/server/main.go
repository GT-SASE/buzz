// Command server is the buzz backend: a Gin service that Vercel runs from
// sites/backend and that listens on $PORT.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend"
	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/page"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
	"github.com/GT-SASE/buzz/sites/backend/internal/siteurl"
)

// version is a fuller repo version than package.json has, when a build knows
// one (the site's footer counts a patch from git history). It is set with
// go build -ldflags "-s -w -X main.version=3.0.12" ./cmd/server and is empty
// otherwise, so the version is the one in package.json (backend.Version). Keep
// one -ldflags: a second one replaces the first, and vercel.toml's has -s -w.
var version string

type build struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// currentBuild mirrors sites/web/build-version.ts: the commit is the first 7
// characters of VERCEL_GIT_COMMIT_SHA.
func currentBuild() build {
	commit := os.Getenv("VERCEL_GIT_COMMIT_SHA")
	if len(commit) > 7 {
		commit = commit[:7]
	}
	return build{Version: cmp.Or(version, backend.Version()), Commit: commit}
}

// dbTimeout bounds the readiness probe, so a database that is down or asleep
// answers 503 well before any platform timeout. dbCacheTTL is how long its
// answer is reused: see cachedProbe.
const (
	dbTimeout  = 2 * time.Second
	dbCacheTTL = 15 * time.Second
)

// newEngine returns the engine every route is mounted on, with the three that
// need nothing else. checkDB is the probe behind /healthz/db.
//
// Its one middleware is plainPath. There is no access log, and a panic that
// escapes a handler is still the http.Server's to recover. The settings are
// what net/http's mux did: a wrong method on a known path is 405, a path that
// ends in a slash its pattern does not is 404, not a redirect, and a path is
// matched as it was sent, so an encoded slash is not a separator. A route
// parameter is handed over as it was sent too (still escaped), and a handler
// decodes it once: Gin would decode it, and a handler that decoded it again
// would turn %252F into a slash.
func newEngine(b build, checkDB func(context.Context) error) *gin.Engine {
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.RedirectTrailingSlash = false
	engine.UseEscapedPath = true
	engine.UnescapePathValues = false
	engine.Use(plainPath)
	getHead(engine, "/healthz", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	getHead(engine, "/healthz/db", func(c *gin.Context) {
		begun := time.Now()
		if err := checkDB(c.Request.Context()); err != nil {
			if callerLeft(c, err, begun) {
				return
			}
			// The cause stays in the log: a connection error names the host and
			// the user, and this route sits behind no secret.
			slog.Warn("database check failed", "err", err)
			http.Error(c.Writer, "unavailable", http.StatusServiceUnavailable)
			return
		}
		c.String(http.StatusOK, "ok")
	})
	getHead(engine, "/api/backend/version", func(c *gin.Context) {
		c.Header("Content-Type", "application/json")
		_ = json.NewEncoder(c.Writer).Encode(b)
	})
	return engine
}

// statusCallerLeft is what a caller that hung up is answered, as Connect and the
// web's proxy answer a canceled call. Nobody reads it, the caller is gone; it is
// not a 5xx, so nothing in front counts the call as a failure of ours.
const statusCallerLeft = 499

// callerLeft ends the request of a caller that hung up while a shared read ran,
// when err says so (rpc.Gone: its context was canceled and it had waited less than
// a few seconds, as a navigation does). That is no fault of ours, so it is a
// line at info and not the error of a read that failed, and it answers
// statusCallerLeft with nothing a client could take for the answer. It reports
// whether it did. A cancellation late in the request is slow work the caller gave
// up on, and a deadline is never gone: both stay what the handler logs for any
// failure.
func callerLeft(c *gin.Context, err error, begun time.Time) bool {
	ran := time.Since(begun)
	if !rpc.Gone(c.Request.Context(), err, ran) {
		return false
	}
	slog.InfoContext(c.Request.Context(), "caller left", "route", c.FullPath(), "after", ran)
	c.Header("Cache-Control", "no-store")
	c.Status(statusCallerLeft)
	return true
}

// plainPath answers 404 to a path that needs cleaning: an empty segment that is
// not the last, a "." or ".." segment (also percent-encoded), or an encoded
// slash. net/http's mux redirected the first kinds and did not match the last;
// Gin would route them as sent, so /rpc/../api/backend/version would reach the
// /rpc handler. Nothing is cleaned or redirected: the path is served as sent
// or not at all.
func plainPath(c *gin.Context) {
	segments := strings.Split(strings.TrimPrefix(strings.ToLower(c.Request.URL.EscapedPath()), "/"), "/")
	for i, segment := range segments {
		switch dots := strings.ReplaceAll(segment, "%2e", "."); {
		case dots == "." || dots == "..", segment == "" && i < len(segments)-1, strings.Contains(segment, "%2f"):
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
	}
}

// getHead routes GET and HEAD to handlers, as a "GET /path" pattern of net/http's
// mux did.
func getHead(routes gin.IRoutes, path string, handlers ...gin.HandlerFunc) {
	routes.Match([]string{http.MethodGet, http.MethodHead}, path, handlers...)
}

// run serves h on ln until ctx is cancelled, then drains in-flight requests.
func run(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := siteurl.Check(os.Getenv); err != nil {
		slog.Error("no site origin: links in messages would point at localhost", "err", err)
		os.Exit(1)
	}

	checkDB := func(context.Context) error { return errors.New("DATABASE_URL is not set") }
	secret := os.Getenv("BACKEND_INTERNAL_SECRET")
	live := stack{cfg: rpc.Config{Log: os.Stdout, Internal: auth.Internal(secret)}}
	if !auth.SecretUsable(secret) {
		slog.Warn("BACKEND_INTERNAL_SECRET is unset or too short: every /rpc call and the election announcement drain will be refused", "minLength", auth.MinSecretLen)
	}
	if url := os.Getenv("DATABASE_URL"); url != "" {
		pool, err := db.Connect(ctx, url)
		if err != nil {
			slog.Error("database pool failed", "err", err)
			os.Exit(1)
		}
		defer pool.Close()
		checkDB = newCachedProbe(func(ctx context.Context) error { return db.Check(ctx, pool, dbTimeout) }, dbCacheTTL).check
		sessions := auth.NewSessions(pool)
		slog.Info("session cookie", "name", sessions.CookieName())
		live.cfg.Authenticate = sessions.Authenticate
		live.fromRequest = sessions.FromRequest
		live.pool = pool
	}

	addr := ":" + cmp.Or(os.Getenv("PORT"), "3001")
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		slog.Error("listen failed", "addr", addr, "err", err)
		os.Exit(1)
	}
	// Gin reads GIN_MODE itself and defaults to debug, which prints every route at
	// startup; the server runs in release mode unless the variable says otherwise.
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := newEngine(currentBuild(), checkDB)
	if err := mountRPC(engine, live); err != nil {
		slog.Error("rpc setup failed", "err", err)
		os.Exit(1)
	}
	mountResume(engine, resume.New(live.pool), live.fromRequest)
	mountUploads(engine, headshot.New(live.pool), page.New(live.pool), live.fromRequest)
	pub, err := mountPublic(engine, live, publicTTL)
	if err != nil {
		slog.Error("public rpc setup failed", "err", err)
		os.Exit(1)
	}
	// The bot has its own database and its own failures, and neither stops the rest.
	botStore, stopBot := startBot(ctx, engine, secret)
	defer stopBot()
	notifier := notify.FromEnv(os.Getenv)
	announcer := cronFlow(live.pool, notifier)
	mountCron(engine, announcer, cronSweep(live.pool, notifier), os.Getenv("CRON_SECRET"))
	mountDrain(engine, announcer, secret)
	mountBotCron(engine, botStore, os.Getenv("CRON_SECRET"), nil)
	mountImages(engine, live.pool, pub)
	mountEventsICS(engine, live.pool, siteurl.FromEnv(os.Getenv), clock)
	mountEventICS(engine, live.pool, pub, siteurl.FromEnv(os.Getenv), clock)
	if !cron.SecretUsable(os.Getenv("CRON_SECRET")) {
		slog.Warn("CRON_SECRET is unset or too short: every cron call will be refused", "minLength", cron.MinSecretLen)
	}
	if w := mail.EnvWarning(os.Getenv); w != "" {
		slog.Warn(w)
	}
	slog.Info("listening", "addr", ln.Addr().String())
	if err := run(ctx, ln, engine); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
