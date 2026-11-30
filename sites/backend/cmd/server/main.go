// Command server is the buzz backend: a stdlib net/http service that Vercel
// runs from sites/backend and that listens on $PORT.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/GT-SASE/buzz/sites/backend"
	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// version is a fuller repo version than package.json has, when a build knows
// one (the site's footer counts a patch from git history). It is set with
// go build -ldflags "-X main.version=3.0.12" ./cmd/server and is empty
// otherwise, so the version is the one in package.json (backend.Version).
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

// newMux serves the routes. checkDB is the probe behind /healthz/db.
func newMux(b build, checkDB func(context.Context) error) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("GET /healthz/db", func(w http.ResponseWriter, r *http.Request) {
		if err := checkDB(r.Context()); err != nil {
			// The cause stays in the log: a connection error names the host and
			// the user, and this route sits behind no secret.
			slog.Warn("database check failed", "err", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("GET /api/backend/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b)
	})
	return mux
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

	checkDB := func(context.Context) error { return errors.New("DATABASE_URL is not set") }
	secret := os.Getenv("BACKEND_INTERNAL_SECRET")
	live := stack{cfg: rpc.Config{Log: os.Stdout, Internal: auth.Internal(secret)}}
	var shadow *stack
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
		live.cfg.Authenticate = auth.NewSessions(pool).Authenticate
		live.pool = pool

		// A shadow call must not write, so it gets its own pool, held read only by
		// Postgres. Without it only shadow calls fail; live traffic is unaffected.
		if shadowPool, err := db.ConnectReadOnly(ctx, url); err != nil {
			slog.Error("read-only pool failed: shadow calls will answer 503", "err", err)
		} else {
			defer shadowPool.Close()
			shadow = &stack{
				cfg:  rpc.Config{Log: os.Stdout, Internal: live.cfg.Internal, Authenticate: auth.NewSessions(shadowPool).Authenticate},
				pool: shadowPool,
			}
		}
	}

	addr := ":" + cmp.Or(os.Getenv("PORT"), "3001")
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		slog.Error("listen failed", "addr", addr, "err", err)
		os.Exit(1)
	}
	mux := newMux(currentBuild(), checkDB)
	if err := mountRPC(mux, live, shadow); err != nil {
		slog.Error("rpc setup failed", "err", err)
		os.Exit(1)
	}
	// The bot has its own database and its own failures, and neither stops the rest.
	botStore, stopBot := startBot(ctx, mux, secret)
	defer stopBot()
	announcer := cronFlow(live.pool, notify.FromEnv(os.Getenv))
	mountCron(mux, announcer, os.Getenv("CRON_SECRET"))
	mountDrain(mux, announcer, secret)
	mountBotCron(mux, botStore, os.Getenv("CRON_SECRET"), nil)
	if !cron.SecretUsable(os.Getenv("CRON_SECRET")) {
		slog.Warn("CRON_SECRET is unset or too short: every cron call will be refused", "minLength", cron.MinSecretLen)
	}
	slog.Info("listening", "addr", ln.Addr().String())
	if err := run(ctx, ln, mux); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
