package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/endpoint"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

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
// internal secret reaches. They sit under /internal, outside /api/backend, the cron
// paths and the Discord path, the only prefixes the public rewrites send here: P2's
// root vercel.toml must keep it so, with no rewrite source that matches /internal.
func mountBot(mux *http.ServeMux, store *bot.Store, secret string) error {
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
	mux.Handle("/internal/discord/", handler)
	return nil
}
