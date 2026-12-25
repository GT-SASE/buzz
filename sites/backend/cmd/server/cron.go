package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/member"
)

// electionsPath is the cron route of the election flips, the path the Next route
// of the same name had. Vercel Cron calls it at 09:00 UTC, from the schedule in
// the root vercel.toml, whose rewrite for this exact path sends it here.
const electionsPath = "/api/cron/elections"

// electionsRun is what the cron answers: how many elections moved and how many
// were left where they were, as the Next route counted them.
type electionsRun struct {
	Flipped int `json:"flipped"`
	Skipped int `json:"skipped"`
}

// mountCron serves the cron routes on engine. Each answers GET only, with
// `Authorization: Bearer $CRON_SECRET`; without a usable CRON_SECRET every call is
// refused. flows is nil when no database is configured, and a call that gets
// past the secret then fails. sweep is the daily cleanup of removed accounts
// (member.Service.Sweep), nil with no database.
func mountCron(engine *gin.Engine, flows *flow.Flow, sweep func(context.Context) error, secret string) {
	getHead(engine, electionsPath, gin.WrapH(cron.Handler("cron.elections", secret, func(ctx context.Context) (any, error) {
		if flows == nil {
			return nil, errors.New("DATABASE_URL is not set")
		}
		run, err := flows.RunScheduledFlips(ctx, time.Now())
		if err != nil {
			return nil, err
		}
		// The announcements the flips owe, and any a request left behind (the 09:00
		// backstop of the web's drain). The run waits for the sends, so they
		// never depend on a goroutine outliving a response. A failure is logged and
		// the next run, or a drain, resumes it: the flips stand.
		if _, err := flows.Drain(ctx, time.Now().Add(drainWindow)); err != nil {
			slog.ErrorContext(ctx, "election announcement drain failed", "err", err)
		}
		// Last, so that it takes no time from the flips and their announcements. A
		// failure is logged and the next run tries again.
		if sweep != nil {
			if err := sweep(ctx); err != nil {
				slog.ErrorContext(ctx, "removed account sweep failed", "err", err)
			}
		}
		return electionsRun{Flipped: len(run.Flipped), Skipped: len(run.Skipped)}, nil
	})))
}

// cronSweep is the sweep the cron runs, with the live notifier for the seats it
// gives away. It is nil with no database.
func cronSweep(pool *pgxpool.Pool, n *notify.Notifier) func(context.Context) error {
	if pool == nil {
		return nil
	}
	return member.New(pool, newEvent(pool, n)).Sweep
}

// cronFlow is the flow the cron and the drain route run: on the live pool, and
// with the live notifier, so what it opens and publishes is announced as an
// officer's click is. It is nil with no database.
func cronFlow(pool *pgxpool.Pool, n *notify.Notifier) *flow.Flow {
	if pool == nil {
		return nil
	}
	return newFlow(pool, flow.NewSender(n, pool))
}
