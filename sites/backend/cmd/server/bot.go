package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/endpoint"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// botPrefix is where the bot's two routes sit. It is under /internal, outside
// /api/backend, the cron paths and the Discord path, the only prefixes the public
// rewrites send here: the root vercel.toml keeps it so, with no rewrite source that
// matches /internal (tests/repo/deploy.test.ts fails if one does).
const botPrefix = "/internal/discord/"

// botRoutes is every path under botPrefix, for any method: the subtree that a
// pattern ending in a slash was.
const botRoutes = botPrefix + "*path"

// openBot connects the bot's own role, bot_app, from DISCORD_BOT_DATABASE_URL. It is
// not DATABASE_URL: the bot's role has no grant on buzz's tables, and buzz's has none
// on the bot's. It returns nil when the variable is unset, and the bot's routes then
// answer only what needs no database, such as /ping.
func openBot(ctx context.Context) (*bot.Store, error) {
	url, err := lib.GetDatabaseURL()
	if err != nil {
		return nil, nil //nolint:nilnil // an unset variable is a deployment without the bot, not a failure.
	}
	return bot.Open(ctx, url)
}

// mountBot serves the bot's two internal routes, which only a caller holding the
// internal secret reaches.
func mountBot(engine *gin.Engine, store *bot.Store, secret string) error {
	router, _, err := handlers.Registry()
	if err != nil {
		return err
	}
	handler, err := endpoint.New(endpoint.Config{
		Router:   router,
		Deps:     handlers.LiveDependencies(store, slog.New(slog.NewJSONHandler(os.Stdout, nil))),
		Internal: auth.Internal(secret),
		Secret:   secret,
	})
	if err != nil {
		return err
	}
	engine.Any(botRoutes, gin.WrapH(handler))
	return nil
}

// mountBotOff answers the bot's routes when it could not be set up: 401 to a caller
// without the internal secret, as the real routes do, and a fixed 503 to one with it.
func mountBotOff(engine *gin.Engine, secret string) {
	internal := auth.Internal(secret)
	engine.Any(botRoutes, func(c *gin.Context) {
		if !internal(c.Request.Header) {
			http.Error(c.Writer, "internal secret required", http.StatusUnauthorized)
			return
		}
		http.Error(c.Writer, "the bot is unavailable", http.StatusServiceUnavailable)
	})
}

// startBot opens the bot's database and mounts its routes. It returns the store, which
// the bot's cron route shares and which is nil when there is no database to use, and
// what closes it. Whatever is wrong with the bot, the rest of the server runs: its
// routes answer 503 instead, and the log names the setting and never its value, because
// a connection error can quote the connection string.
func startBot(ctx context.Context, engine *gin.Engine, secret string) (store *bot.Store, stop func()) {
	return startBotWith(ctx, engine, secret, mountBot)
}

func startBotWith(ctx context.Context, engine *gin.Engine, secret string, mount func(*gin.Engine, *bot.Store, string) error) (store *bot.Store, stop func()) {
	store, err := openBot(ctx)
	if err != nil {
		slog.Error("the bot is off, and so is its cron route: DISCORD_BOT_DATABASE_URL is not usable", "setting", "DISCORD_BOT_DATABASE_URL")
		mountBotOff(engine, secret)
		return nil, func() {}
	}
	stop = func() {
		if store != nil {
			store.Close()
		}
	}
	if err := mount(engine, store, secret); err != nil {
		slog.Error("the bot is off: its routes could not be set up", "detail", fmt.Sprintf("%T", err))
		mountBotOff(engine, secret)
	}
	return store, stop
}
