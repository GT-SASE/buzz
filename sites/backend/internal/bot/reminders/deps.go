package reminders

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// DB is what the jobs use of the bot's database. *bot.Store has all of it, through
// Store; a test wraps it to watch a call or fail one.
type DB interface {
	// WithDeadline is the same database with another limit on each call.
	WithDeadline(time.Duration) DB

	BeginJobRun(ctx context.Context, in bot.JobBegin) (string, error)
	FinishJobRun(ctx context.Context, in bot.JobFinish) (bot.JobRun, error)
	GetLatestJobRun(ctx context.Context, name bot.JobName) (*bot.JobRun, error)
	GetLatestSucceededJobRun(ctx context.Context, name bot.JobName) (*bot.JobRun, error)

	ListReminderCandidates(ctx context.Context, lastDueDate string) (bot.Capped[bot.ReminderCandidate], error)
	ListStaleClaims(ctx context.Context, claimedBefore time.Time) (bot.Capped[bot.StaleClaim], error)
	ClaimReminder(ctx context.Context, key bot.ReminderKey, asRead *bot.TaskAsRead) (string, error)
	ResolveStaleClaim(ctx context.Context, key bot.ReminderKey, claimToken string, staleAfter time.Duration, asRead *bot.TaskAsRead) (bot.StaleOutcome, error)
	CloseStaleClaim(ctx context.Context, key bot.ReminderKey, claimToken string) (string, error)
	MarkReminderSent(ctx context.Context, key bot.ReminderKey, claimToken, messageID string) (bool, error)
	MarkReminderSkipped(ctx context.Context, key bot.ReminderKey, claimToken string) (bool, error)
	RecordReminderRefused(ctx context.Context, key bot.ReminderKey, claimToken string) (bool, error)

	ListEventReminderCandidates(ctx context.Context, fromDate string) (bot.Capped[bot.EventReminderCandidate], error)
	ListStaleEventReminderClaims(ctx context.Context, claimedBefore time.Time) (bot.Capped[bot.EventReminderStaleClaim], error)
	ClaimEventReminder(ctx context.Context, key bot.EventReminderKey) (string, error)
	ReclaimEventReminder(ctx context.Context, key bot.EventReminderKey, claimToken string, staleAfter time.Duration) (string, error)
	MarkEventReminderSent(ctx context.Context, key bot.EventReminderKey, claimToken, messageID string) (bool, error)
	MarkEventReminderSkipped(ctx context.Context, key bot.EventReminderKey, claimToken string) (bool, error)
	CloseStaleEventClaim(ctx context.Context, key bot.EventReminderKey, claimToken, beforeDate string) (string, error)

	// CanonicalTimezone is how the database spells a zone name given in any case, or ""
	// if it does not know the zone.
	CanonicalTimezone(ctx context.Context, name string) (string, error)

	GetEventChannel(ctx context.Context, guildID, eventID string) (string, bool, error)
	MarkEventThreadMissing(ctx context.Context, guildID, eventID string) error

	GetManagedChannel(ctx context.Context, guildID, channelID string) (*bot.ManagedChannel, error)
	ListActiveManagedChannels(ctx context.Context) (bot.Capped[bot.ManagedChannel], error)
	MarkChannelUnavailable(ctx context.Context, guildID, channelID string) (bool, error)
	ExpireInteractionClaims(ctx context.Context) (int64, error)
}

// Store is a *bot.Store as the jobs' DB.
type Store struct{ *bot.Store }

// WithDeadline is the same store with another limit on each call.
func (s Store) WithDeadline(d time.Duration) DB { return Store{s.Store.WithDeadline(d)} }

// Discord is what the jobs use of Discord: a client.Client has all of it.
type Discord interface {
	SendMessage(ctx context.Context, target client.SendTarget, body discord.Body[discord.ChannelMessage]) (client.Resource, error)
	GetChannel(ctx context.Context, guildID, channelID string) (client.Channel, error)
}

// ManagedCheck is the managed channel check the Discord client asks before every send:
// the channel is managed if its row says active. A read that fails refuses the send
// without saying why, and nothing of the failure is passed on.
type ManagedCheck struct{ DB DB }

var errCheckFailed = errors.New("managed channel check failed")

// IsManaged is client.ManagedChannelCheck.
func (c ManagedCheck) IsManaged(ctx context.Context, guildID, channelID string) (bool, error) {
	row, err := c.DB.GetManagedChannel(ctx, guildID, channelID)
	if err != nil {
		return false, errCheckFailed
	}
	return row != nil && row.Status == bot.DiscordBotManagedChannelStatusActive, nil
}

// counts are the whole-number counts of a run, safe to add to from many goroutines.
type counts struct {
	mu     sync.Mutex
	values map[string]int
}

func (c *counts) add(key string, by int) {
	if by == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.values == nil {
		c.values = map[string]int{}
	}
	c.values[key] += by
}

func (c *counts) snapshot() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.values))
	for k, v := range c.values {
		out[k] = v
	}
	return out
}

// failure is what a run stores of a failure: a category and a code, never text.
func failure(category, code string) *bot.RunFailure {
	return &bot.RunFailure{Category: category, Code: code}
}

// failureOfDB is a database failure as a run stores it.
func failureOfDB(err error) *bot.RunFailure {
	if e := (*bot.Error)(nil); errors.As(err, &e) {
		return failure(string(e.Category), e.Code)
	}
	return failure("unexpected", "")
}

// summary is the text of a failure, as job_runs.error and the logs show it.
func summary(f *bot.RunFailure) string {
	if f == nil {
		return ""
	}
	return bot.ErrorSummary(f.Category, f.Code)
}

// summaryOf is the summary of an error, which must be a *bot.Error to say more than "unexpected".
func summaryOf(err error) string { return summary(failureOfDB(err)) }
