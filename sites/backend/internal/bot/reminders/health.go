package reminders

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The daily health check: one GET per managed channel, and a freshness flag for the jobs
// themselves.
//
// A channel is disabled only on an explicit Unknown Channel from a GET of that channel. A
// 404 with no such code, a permissions failure or an outage flags it and changes nothing,
// because none of them shows the channel is gone, and disabling it would stop reminders
// until an admin noticed.
//
// A cron that stops firing writes no rows, so nothing in a run can report that it did not
// run. JobFreshness is what a separate monitor should call, or do the same sum on job_runs
// directly: the latest succeeded row's started_at for a job. Each health check also stores
// the answer it saw, in reminders_stale and health_check_stale. The daily job reads the
// reminders answer before it runs them, since their own success would otherwise hide the
// gap, so a gap that has just ended stays visible in the row of the day it ended.
//
// It also copies out what the latest reminder run left for a person to look at, such as
// reminders put off by the message cap, even though that run succeeded. Event IDs stay in
// that run's own row.

const (
	// maxRunAge: a daily job fires within its hour, so two runs can be up to 25 hours apart.
	maxRunAge = 26 * time.Hour
	// clockTolerance: the database's clock and ours can disagree by this much without it
	// meaning anything.
	clockTolerance = 5 * time.Minute
)

// reminderAttentionCounts are the counts in a reminder run's results that mean a person
// should look, though it succeeded.
var reminderAttentionCounts = []string{"deferred_cap", "threads_missing", "events_stopped"}

// Freshness states.
const (
	Fresh   = "fresh"
	Stale   = "stale"
	Future  = "future"
	Never   = "never"
	Unknown = "unknown"
)

// JobFreshness says how recently a job succeeded. Future is a latest success dated in
// the future, which a real run cannot do: it shows nothing about the job, and would
// otherwise look like the freshest run there could be. Never is no run ever succeeded,
// and Unknown is a check that could not read job_runs, which does not show the job is well.
type JobFreshness struct {
	State    string
	AgeHours int
}

// Freshness is how recently the job's latest success started.
func Freshness(ctx context.Context, db DB, name bot.JobName, now time.Time) JobFreshness {
	latest, err := db.GetLatestSucceededJobRun(ctx, name)
	if err != nil {
		return JobFreshness{State: Unknown}
	}
	if latest == nil {
		return JobFreshness{State: Never}
	}
	age := now.Sub(latest.StartedAt)
	if age < -clockTolerance {
		return JobFreshness{State: Future}
	}
	hours := int(math.Max(0, math.Floor(age.Hours())))
	if age > maxRunAge {
		return JobFreshness{State: Stale, AgeHours: hours}
	}
	return JobFreshness{State: Fresh, AgeHours: hours}
}

// freshnessCounts are a job's freshness as the counts a health check records.
func freshnessCounts(prefix string, f JobFreshness) map[string]int {
	switch f.State {
	case Fresh:
		return map[string]int{prefix + "_stale": 0, prefix + "_age_hours": f.AgeHours}
	case Stale:
		return map[string]int{prefix + "_stale": 1, prefix + "_age_hours": f.AgeHours}
	case Future:
		return map[string]int{prefix + "_stale": 1, prefix + "_future_dated": 1}
	case Never:
		return map[string]int{prefix + "_stale": 1, prefix + "_never_run": 1}
	}
	return map[string]int{prefix + "_stale": 1, prefix + "_unreadable": 1}
}

// HealthDeps is what a health check needs.
type HealthDeps struct {
	DB            DB
	Client        Discord
	AllowedGuilds map[string]struct{}
	Now           func() time.Time
	Log           func(string)
	// Deadline is when to stop, so the function can record itself. Zero is the run's
	// usual working time from now.
	Deadline time.Time
	// RemindersFreshness is what was true before this invocation ran the reminders. Read
	// here if nil.
	RemindersFreshness *JobFreshness
}

// stopFailure is the failure that ends a health check at a Discord answer that more
// requests would not get past.
func stopFailure(f client.Failure) *bot.RunFailure {
	if f.Kind == client.FailureUnauthorized {
		return failure("discord_unauthorized", "401")
	}
	return failure("discord_rate_limited", "429")
}

// HealthResult is what a health check did. Status is StatusDuplicate when another
// check holds the lock or one succeeded in this slot.
type HealthResult struct {
	Status  string
	Results bot.JobResults
	Error   string
}

// RunHealthCheck is the daily health check, under its own job lock.
func RunHealthCheck(ctx context.Context, deps HealthDeps) HealthResult {
	db := deps.DB.WithDeadline(DatabaseCall)
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	logf := deps.Log
	if logf == nil {
		logf = func(string) {}
	}
	deadline := deps.Deadline
	if deadline.IsZero() {
		deadline = now().Add(DefaultLimits().Work)
	}

	// Read first: a run's own new row must not hide a gap before it.
	var remindersFresh JobFreshness
	if deps.RemindersFreshness != nil {
		remindersFresh = *deps.RemindersFreshness
	} else {
		remindersFresh = Freshness(ctx, db, bot.JobReminders, now())
	}
	ownFresh := Freshness(ctx, db, bot.JobHealthCheck, now())

	lock, err := db.BeginJobRun(ctx, bot.JobBegin{JobName: bot.JobHealthCheck, StaleAfterSeconds: LockStaleSeconds, SlotStart: SlotStart(now())})
	if err != nil {
		return HealthResult{Status: StatusFailed, Error: summaryOf(err)}
	}
	if lock == "" {
		return HealthResult{Status: StatusDuplicate}
	}

	c := counts{values: map[string]int{"channels_checked": 0, "channels_ok": 0}}
	for _, part := range []map[string]int{freshnessCounts("reminders", remindersFresh), freshnessCounts("health_check", ownFresh)} {
		for key, value := range part {
			c.values[key] = value
		}
	}
	for _, job := range []struct {
		name  string
		fresh JobFreshness
	}{{"reminders", remindersFresh}, {"health_check", ownFresh}} {
		if job.fresh.State != Fresh {
			logf(fmt.Sprintf("Job %s has no recent successful run: %s", job.name, job.fresh.State))
		}
	}

	latest, err := db.GetLatestJobRun(ctx, bot.JobReminders)
	switch {
	case err != nil:
		c.add("reminders_results_unreadable", 1)
	case latest != nil:
		var stored map[string]any
		_ = json.Unmarshal(latest.Results, &stored)
		for _, key := range reminderAttentionCounts {
			if value, ok := stored[key].(float64); ok && value > 0 && value == math.Trunc(value) && value < 1<<53 {
				c.add("reminders_"+key, int(value))
				logf(fmt.Sprintf("Latest reminder run needs a look: %s %d", key, int(value)))
			}
		}
	}

	var runFailure *bot.RunFailure
	channels, err := db.ListActiveManagedChannels(ctx)
	if err != nil {
		runFailure = failureOfDB(err)
	} else {
		if channels.Truncated {
			c.add("truncated", 1)
		}
		for _, ch := range channels.Rows {
			if runFailure != nil {
				break
			}
			if !now().Before(deadline) {
				c.add("channels_not_reached", 1)
				continue
			}
			if _, ok := deps.AllowedGuilds[ch.GuildID]; !ok {
				c.add("guilds_not_allowed", 1)
				continue
			}
			c.add("channels_checked", 1)
			runFailure = checkChannel(ctx, db, deps.Client, &c, logf, ch)
		}
	}

	results := bot.JobResults{Counts: c.snapshot()}
	_, err = db.FinishJobRun(ctx, bot.JobFinish{ID: lock, Now: now(), Results: results, Failure: runFailure})
	if err != nil {
		logf("Health check could not be recorded: " + summaryOf(err))
	}
	status := StatusSucceeded
	if runFailure != nil || err != nil {
		status = StatusFailed
	}
	return HealthResult{Status: status, Results: results, Error: summary(runFailure)}
}

// checkChannel makes one GET of a channel and counts what it found. It returns a failure
// only for an answer that ends the whole check.
func checkChannel(ctx context.Context, db DB, d Discord, c *counts, logf func(string), ch bot.ManagedChannel) *bot.RunFailure {
	channel, err := d.GetChannel(ctx, ch.GuildID, ch.ChannelID)
	if err == nil {
		switch {
		case channel.GuildID != ch.GuildID:
			c.add("channels_wrong_guild", 1)
			logf("Channel " + ch.ChannelID + " is not in its guild")
		case !discord.IsForumChannelType(channel.Type):
			c.add("channels_not_forum", 1)
			logf("Channel " + ch.ChannelID + " is not a forum")
		default:
			c.add("channels_ok", 1)
		}
		return nil
	}
	f, ok := failureOf(err)
	switch {
	case ok && client.ActionForFailure(f) == client.ActionStopRun:
		return stopFailure(f)
	case ok && f.Kind == client.FailureChannelUnavailable && f.HasCode && f.Code == client.CodeUnknownChannel:
		if _, err := db.MarkChannelUnavailable(ctx, ch.GuildID, ch.ChannelID); err != nil {
			c.add("channels_unknown", 1)
		} else {
			c.add("channels_gone", 1)
			logf("Channel " + ch.ChannelID + " is gone and was marked unavailable")
		}
	case ok && f.Kind == client.FailureChannelUnavailable:
		c.add("channels_inaccessible", 1)
		logf("Channel " + ch.ChannelID + " is not accessible to the bot")
	default:
		c.add("channels_unknown", 1)
	}
	return nil
}
