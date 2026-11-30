package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/cron"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

// electionsPath is the cron route of the election flips, the path of
// sites/web/src/app/api/cron/elections/route.ts. Vercel Cron calls it at 09:00
// UTC, from the schedule in sites/web/vercel.json, and the public rewrite that
// sends it here comes with the project's move onto Services: until then the Next
// route answers it and this one is reached by nobody.
const electionsPath = "/api/cron/elections"

// electionsRun is what the cron answers: how many elections moved and how many
// were left where they were, as the TypeScript route counts them.
type electionsRun struct {
	Flipped int `json:"flipped"`
	Skipped int `json:"skipped"`
}

// mountCron serves the cron routes on mux. Each answers GET only, with
// `Authorization: Bearer $CRON_SECRET`; without a usable CRON_SECRET every call is
// refused. flows is nil when no database is configured, and a call that gets
// past the secret then fails.
func mountCron(mux *http.ServeMux, flows *flow.Flow, secret string) {
	mux.Handle("GET "+electionsPath, cron.Handler("cron.elections", secret, func(ctx context.Context) (any, error) {
		if flows == nil {
			return nil, errors.New("DATABASE_URL is not set")
		}
		// No Defer: there is no response to wait for, so a notice goes in place.
		run, err := flows.RunScheduledFlips(ctx, time.Now(), nil)
		if err != nil {
			return nil, err
		}
		return electionsRun{Flipped: len(run.Flipped), Skipped: len(run.Skipped)}, nil
	}))
}

// cronFlow is the flow the cron runs: on the live pool, and with the live
// notifier, so what it opens and publishes is announced as an officer's click is.
// It is nil with no database.
func cronFlow(pool *pgxpool.Pool, n *notify.Notifier) *flow.Flow {
	if pool == nil {
		return nil
	}
	return newFlow(pool, flow.NewAnnouncer(n, pool))
}
