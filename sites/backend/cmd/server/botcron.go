package main

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/reminders"
	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// remindersPath is the cron route of the Discord bot's daily jobs, the path of
// sites/web/src/app/api/cron/discord-reminders/route.ts. Vercel Cron calls it at 15:00
// and 17:00 UTC, from the schedule in sites/web/vercel.json, and the public rewrite that
// sends it here comes with the project's move onto Services (P2): until then the Next
// route answers it and this one is reached by nobody.
const remindersPath = "/api/cron/discord-reminders"

// mountBotCron serves the bot's cron route on mux, which is the live mux: the shadow
// stack has no cron. It answers GET only, with `Authorization: Bearer $CRON_SECRET`; a
// missing or short secret refuses every call. The run uses the bot's own database role
// (DISCORD_BOT_DATABASE_URL, which is not DATABASE_URL), and its reply is a fixed text: it
// says nothing of what the run found, and the run logs its own reasons. store is nil when
// that variable is not set, and a call that gets past the secret then fails. A test
// passes the HTTP client the Discord client sends with; production passes nil.
func mountBotCron(mux *http.ServeMux, store *bot.Store, secret string, httpClient *http.Client) {
	mux.Handle("GET "+remindersPath, cron.TextHandler("cron.discord-reminders", secret, func(ctx context.Context) bool {
		if store == nil {
			slog.ErrorContext(ctx, "DISCORD_BOT_DATABASE_URL is not set")
			return false
		}
		deps, err := reminders.Production(reminders.Store{Store: store}, func(line string) { slog.WarnContext(ctx, line) },
			func(o *client.Options) { o.HTTPClient = httpClient })
		if err != nil {
			// A ConfigError's message names the setting and never its value.
			if ce, ok := reminders.IsConfigError(err); ok {
				slog.ErrorContext(ctx, ce.Error())
			} else {
				slog.ErrorContext(ctx, "Daily jobs failed: could not be set up")
			}
			return false
		}
		return reminders.RunDailyJobs(ctx, deps)
	}))
}

// openBotStore is the pool of the bot's own database role, or nil when it is not
// configured or cannot be set up. Like every pool here it dials nothing until the first
// statement. Nothing of the URL is logged, whose password a driver's error can quote.
func openBotStore(ctx context.Context) *bot.Store {
	url, err := lib.GetDatabaseURL()
	if err != nil {
		slog.Warn("DISCORD_BOT_DATABASE_URL is not set: the bot's cron route will fail")
		return nil
	}
	store, err := bot.Open(ctx, url)
	if err != nil {
		slog.Error("the bot's database pool failed: its cron route will fail")
		return nil
	}
	return store
}
