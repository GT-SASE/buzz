package reminders

import (
	"context"
	"errors"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// What one cron invocation does. The route only checks the secret and turns the outcome
// into a fixed response.

// DailyDeps is what the daily jobs share: one time budget and one Discord client for
// both, so a token refused by the first is not tried again by the second.
type DailyDeps struct {
	DB            DB
	Client        Discord
	AllowedGuilds map[string]struct{}
	Now           func() time.Time
	Log           func(string)
	Limits        Limits
}

// Production is the dependencies of a real invocation, built from the environment on each
// call, so a warm function cannot carry the Discord client's memory, such as a refused
// token, to the next run. The error is a *lib.ConfigError, whose message is written to be
// safe to log. A test passes options to point the client somewhere else.
func Production(db DB, log func(string), options ...func(*client.Options)) (DailyDeps, error) {
	opts := client.Options{Check: ManagedCheck{DB: db}, OperationBudget: DiscordOperation}
	for _, option := range options {
		option(&opts)
	}
	discordClient, err := client.New(opts)
	if err != nil {
		return DailyDeps{}, err
	}
	allowed, err := lib.GetAllowedGuildIDs()
	if err != nil {
		return DailyDeps{}, err
	}
	return DailyDeps{DB: db, Client: discordClient, AllowedGuilds: allowed, Log: log}, nil
}

// RunDailyJobs is true unless something failed, so the platform's logs show a failed
// invocation. The reminders go first, then the health check, then the expiry of old
// interaction claims.
func RunDailyJobs(ctx context.Context, deps DailyDeps) (ok bool) {
	logf := deps.Log
	if logf == nil {
		logf = func(string) {}
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	defer func() {
		if recover() != nil {
			// Not the value: it could quote data.
			logf("Daily jobs failed: unexpected error")
			ok = false
		}
	}()

	startedAt := now()
	deadline := startedAt.Add(DefaultLimits().Work)
	db := deps.DB.WithDeadline(DatabaseCall)
	// Read first, because the success this run is about to record would hide a gap before it.
	remindersFreshness := Freshness(ctx, db, bot.JobReminders, now())
	reminders := RunReminders(ctx, RunDeps{
		DB: deps.DB, Client: deps.Client, AllowedGuilds: deps.AllowedGuilds, Now: now, Log: logf, Limits: deps.Limits, StartedAt: startedAt,
	})
	if reminders.Status == StatusFailed {
		logf("Reminder run failed: " + orUnrecorded(reminders.Error))
	}
	if !now().Before(deadline) {
		// Its own reads and record could pass the function's limit. Reminders went first,
		// and this job's slot is still open for the recovery cron.
		logf("Health check left for the next cron: out of time")
		return reminders.Status != StatusFailed
	}
	health := RunHealthCheck(ctx, HealthDeps{
		DB: deps.DB, Client: deps.Client, AllowedGuilds: deps.AllowedGuilds, Now: now, Log: logf, Deadline: deadline, RemindersFreshness: &remindersFreshness,
	})
	if health.Status == StatusFailed {
		logf("Health check failed: " + orUnrecorded(health.Error))
	}
	_, err := db.ExpireInteractionClaims(ctx)
	if err != nil {
		logf("Claim expiry failed: " + summaryOf(err))
	}
	return reminders.Status != StatusFailed && health.Status != StatusFailed && err == nil
}

func orUnrecorded(s string) string {
	if s == "" {
		return "unrecorded"
	}
	return s
}

// IsConfigError is whether err is a missing or malformed setting, whose message is safe
// to log.
func IsConfigError(err error) (*lib.ConfigError, bool) {
	var ce *lib.ConfigError
	ok := errors.As(err, &ce)
	return ce, ok
}
