package reminders

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// One reminder run: take the job's lock, read what is due, plan it per guild, then for
// each reminder claim, send and mark sent. The task reminders go first, then the event
// workflow reminders in event_run.go, which use this run's sends and failure handling.
//
// Make one Discord client per invocation, never per process. Its memory of a refused
// token and of unavailable channels lasts as long as it does, which is what stops a
// run after the first 401, and must not carry over to the next day.

const (
	// DiscordOperation is how long one Discord operation may take, whatever it retries.
	DiscordOperation = 6 * time.Second
	// DatabaseCall is how long one database call may take.
	DatabaseCall = 4 * time.Second
	workMargin   = 2 * time.Second
	// runHardStop and runWork: inside the function's time limit (FunctionMax), no new claim
	// or send starts after runWork. What is under way can still take a claim and one
	// Discord operation, and no mark starts after runHardStop, which leaves time for the
	// last marks to end and the run to record itself inside that limit.
	runHardStop = FunctionMax - 2*DatabaseCall
	runWork     = runHardStop - DatabaseCall - DiscordOperation - workMargin
	// LockStaleSeconds is longer than the function can live, so a 'running' row this old
	// is a killed run.
	LockStaleSeconds = int32(2 * FunctionMax / time.Second) //nolint:gosec // G115: 120.

	dbConcurrency = 8
	maxLogLines   = 50
	// candidateDaysAhead: today somewhere is at most one date ahead of UTC, and a task's
	// first reminder opens this many days before its due date. Event reminders read their
	// own candidates.
	candidateDaysAhead = 4
)

// threadRefused are Discord's answers that blame the thread, or the bot's place in the
// server, and not the message. 50001 also comes back for every channel once the bot is
// removed from the server, and a locked post gives 160005.
var threadRefused = map[int]bool{
	client.CodeMissingAccess:      true,
	client.CodeMissingPermissions: true,
	10004:                         true, // Unknown Guild
	160005:                        true, // Thread locked
}

// Limits bound a run. A zero field is the default.
type Limits struct {
	// MaxMessages is the send attempts per run. What does not fit is left unclaimed for
	// the next day.
	MaxMessages int
	// Work and HardStop are how long after the run began no new work starts, and no mark.
	Work, HardStop time.Duration
}

func (l Limits) withDefaults() Limits {
	if l.MaxMessages == 0 {
		l.MaxMessages = 100
	}
	if l.Work == 0 {
		l.Work = runWork
	}
	if l.HardStop == 0 {
		l.HardStop = runHardStop
	}
	return l
}

// DefaultLimits are the limits of a run in production.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

// RunDeps is what a run needs.
type RunDeps struct {
	DB     DB
	Client Discord
	// AllowedGuilds are the guilds the bot may act in. Any other is left alone.
	AllowedGuilds map[string]struct{}
	Now           func() time.Time
	Log           func(string)
	Limits        Limits
	// StartedAt is when the invocation began, if something before this run already spent
	// time. Zero is now.
	StartedAt time.Time
}

// Run statuses.
const (
	StatusDuplicate = "duplicate"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
)

// RunResult is what a run did. StatusDuplicate means another run holds the lock, or one
// succeeded in this slot, and nothing was done.
type RunResult struct {
	Status  string
	ID      string
	Results bot.JobResults
	Error   string
}

// forEachLimited runs work on each item, with a limit on how many run at once, in order
// of start. No item starts once shouldStart says no. A panic in work is raised again here,
// where the run catches it, once the others have ended.
func forEachLimited[T any](items []T, shouldStart func() bool, work func(T)) {
	var mu sync.Mutex
	var panicked any
	next := 0
	worker := func() {
		for {
			mu.Lock()
			if next >= len(items) || !shouldStart() {
				mu.Unlock()
				return
			}
			item := items[next]
			next++
			mu.Unlock()
			func() {
				defer func() {
					if v := recover(); v != nil {
						mu.Lock()
						panicked = v
						mu.Unlock()
					}
				}()
				work(item)
			}()
		}
	}
	var wg sync.WaitGroup
	for range min(dbConcurrency, len(items)) {
		wg.Go(worker)
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}
}

func keyOf(ref Ref) string { return fmt.Sprintf("%s:%s:%s", ref.TaskID, ref.DueDate, ref.Kind) }

func dbKey(ref Ref) bot.ReminderKey {
	return bot.ReminderKey{TaskID: ref.TaskID, Kind: string(ref.Kind), DueDate: string(ref.DueDate)}
}

// item is a task's reminder, rendered.
type item struct {
	ref    Ref
	asRead bot.TaskAsRead
	line   safetext.ChunkLine
	row    discord.Row
}

type claimed struct {
	item
	token string
}

type claimHeld struct {
	token string
	// possibleDeliveries are the sends that may reach someone, counting the one this
	// claim is for.
	possibleDeliveries int
}

// ThreadTarget is the event whose thread a send went to.
type ThreadTarget struct{ GuildID, EventID string }

// ThreadMessage is a message to an event's thread.
type ThreadMessage struct {
	GuildID, ThreadID string
	Content           safetext.SafeText
	MentionUserIDs    []string
	// MentionRoleIDs are only ever roles from the guild's own config row.
	MentionRoleIDs []string
	Components     []discord.Row
}

// FailureOutcome is what is left of a failed send once the run has dealt with the
// thread and forum.
type FailureOutcome string

// What is left of a failed send.
const (
	outcomeHandled    FailureOutcome = "handled"
	outcomeRetryLater FailureOutcome = "retry_later"
	outcomeSkipItem   FailureOutcome = "skip_item"
)

type forumState string

const (
	forumPresent forumState = "present"
	forumGone    forumState = "gone"
	forumRefused forumState = "refused"
	forumUnknown forumState = "unknown"
)

func discordFailure(f client.Failure) *bot.RunFailure {
	switch f.Kind {
	case client.FailureUnauthorized:
		return failure("discord_unauthorized", "401")
	case client.FailureRateLimited:
		return failure("discord_rate_limited", "429")
	case client.FailureChannelUnavailable, client.FailureAPI:
		return failure("discord_api", codeOrStatus(f))
	case client.FailureInvalidResponse:
		return failure("discord_api", fmt.Sprint(f.Status))
	}
	return failure("discord_failure", "")
}

func codeOrStatus(f client.Failure) string {
	if f.HasCode {
		return fmt.Sprint(f.Code)
	}
	return fmt.Sprint(f.Status)
}

// failureOf is a thrown client error as a Discord failure. Nothing else is one.
func failureOf(err error) (client.Failure, bool) {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Failure, true
	}
	return client.Failure{}, false
}

// isThreadRefusal is true when Discord's answer blames the thread and not the message
// or an outage.
func isThreadRefusal(f client.Failure) bool {
	return (f.Kind == client.FailureChannelUnavailable || (f.Kind == client.FailureAPI && f.Status < 500)) &&
		f.HasCode && threadRefused[f.Code]
}

// isTargetFailure is true when the failure is about where the send went: a malformed or
// unmanaged target, a channel that is not a forum, or a refusal that cannot have landed
// and is not about the text. Nothing about the send or the run would change on a retry
// within this run.
func isTargetFailure(f client.Failure) bool {
	switch f.Kind {
	case client.FailureInvalidTarget, client.FailureUnmanagedTarget, client.FailureNotForum:
		return true
	case client.FailureAPI:
		return !client.MayHaveLanded(f)
	}
	return false
}

// knownNotSent is false for a failure after which the message may exist: no response, a
// response that could not be read, a server error, or an error that is not the client's.
func knownNotSent(f client.Failure) bool {
	if f.Kind == client.FailureNetwork || f.Kind == client.FailureInvalidResponse {
		return false
	}
	return f.Kind != client.FailureAPI || f.Status < 500
}

// eventCursor is one event's messages, and how far through them a run has got.
type eventCursor struct {
	event   EventReminders
	header  safetext.ChunkLine
	batches []Batch[item]
	index   int
}

// guildPlan is a guild's plan and the rows it was made from.
type guildPlan struct {
	guildID string
	today   lib.DateOnly
	plan    Plan
	rows    map[string]bot.ReminderCandidate
}

// guildTurns is what one guild has left to send.
type guildTurns struct {
	guild     guildPlan
	events    []EventReminders
	nextEvent int
	current   *eventCursor
	blocked   string
}

// Run is one invocation's reminder run.
type run struct {
	counts counts

	db            DB
	client        Discord
	allowedGuilds map[string]struct{}
	now           func() time.Time
	log           func(string)
	limits        Limits
	deadline      time.Time
	hardStop      time.Time

	mu          sync.Mutex
	err         *bot.RunFailure // what ended the run, which marks it failed
	staleClaims map[string]bot.StaleClaim
	forums      map[string]forumState
	// zones are the zone names a guild's setting was resolved to, by the setting.
	zones        map[string]string
	missingIDs   []string
	logLines     int
	sendAttempts int

	// halted is a failure that more requests would not get past: nothing further this run.
	halted atomic.Bool
	// incomplete is set when something meant to go out did not, for a reason other than
	// the message cap.
	incomplete atomic.Bool
}

func (r *run) setError(f *bot.RunFailure) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = f
}

// setErrorIfNone is `error ??=`.
func (r *run) setErrorIfNone(f *bot.RunFailure) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = f
	}
}

func (r *run) runError() *bot.RunFailure {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *run) logLine(line string) {
	r.mu.Lock()
	r.logLines++
	n := r.logLines
	r.mu.Unlock()
	if n <= maxLogLines {
		r.log(line)
	}
}

func (r *run) pastDeadline() bool { return !r.now().Before(r.deadline) }

// mayContinue is whether to go on with work that only touches the database.
func (r *run) mayContinue() bool { return !r.halted.Load() && !r.pastDeadline() }

func (r *run) halt(f client.Failure) {
	r.halted.Store(true)
	r.setError(discordFailure(f))
}

// countIncomplete counts something that means this run did not do all it should have.
func (r *run) countIncomplete(key string, by int) {
	r.counts.add(key, by)
	if by > 0 {
		r.incomplete.Store(true)
	}
}

// RunBudget is how much of the run is left. Sends need "open". Work that only touches
// the database goes on through "cap" and stops at the rest, and a mark after a send goes
// on until "hard_stop".
type RunBudget string

// The budgets, as a run reports them.
const (
	budgetOpen     RunBudget = "open"
	budgetCap      RunBudget = "cap"
	budgetDeadline RunBudget = "deadline"
	budgetHalted   RunBudget = "halted"
	budgetHardStop RunBudget = "hard_stop"
)

// budget is past the hard stop first, since marks may go on while halted but not past it.
func (r *run) budget() RunBudget {
	r.mu.Lock()
	attempts := r.sendAttempts
	r.mu.Unlock()
	switch {
	case !r.now().Before(r.hardStop):
		return budgetHardStop
	case r.halted.Load():
		return budgetHalted
	case r.pastDeadline():
		return budgetDeadline
	case attempts+1 > r.limits.MaxMessages:
		return budgetCap
	}
	return budgetOpen
}

func (r *run) results() bot.JobResults {
	out := bot.JobResults{Counts: r.counts.snapshot()}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.missingIDs) > 0 {
		out.EventIDs = map[string][]string{"missing_event_ids": r.missingIDs[:min(len(r.missingIDs), bot.MaxEventIDsInResults)]}
	}
	return out
}

// zoneOf is the zone a guild's setting names, as this runtime knows it. A setting that
// the runtime does not know as it is written, which Intl would accept in any case, is
// looked up by the database that checked it when it was saved, which says how it is
// spelled. False if neither knows it.
func (r *run) zoneOf(ctx context.Context, setting string) (string, bool) {
	return zoneOf(ctx, r.db, &r.mu, r.zones, setting)
}

func zoneOf(ctx context.Context, db DB, mu *sync.Mutex, known map[string]string, setting string) (string, bool) {
	if lib.IsUsableTimeZone(setting) {
		return setting, true
	}
	mu.Lock()
	canonical, seen := known[setting]
	mu.Unlock()
	if !seen {
		var err error
		if canonical, err = db.CanonicalTimezone(ctx, setting); err != nil || !lib.IsUsableTimeZone(canonical) {
			canonical = ""
		}
		mu.Lock()
		known[setting] = canonical
		mu.Unlock()
	}
	return canonical, canonical != ""
}

func (r *run) noteMissing(eventID string) {
	r.mu.Lock()
	known := slices.Contains(r.missingIDs, eventID)
	if !known {
		r.missingIDs = append(r.missingIDs, eventID)
	}
	r.mu.Unlock()
	if !known {
		r.logLine("Reminders stopped for event " + eventID + ": its post is gone, until /event link gives it a new one")
	}
}

func (r *run) work(ctx context.Context) {
	now := r.now()
	r.taskReminders(ctx, now)
	// Under the same lock, cap and deadlines as the task reminders.
	step := &eventStep{db: r.db, allowedGuilds: r.allowedGuilds, host: r, zones: r.zones, zonesMu: &r.mu}
	for _, id := range step.run(ctx, now) {
		r.noteMissing(id)
	}
	if r.incomplete.Load() {
		// A failed run leaves the slot open, so the recovery cron tries again today, and
		// a monitor reading the last success sees the gap.
		r.setErrorIfNone(failure("reminders_incomplete", ""))
	}
}

func (r *run) taskReminders(ctx context.Context, now time.Time) {
	last, ok := lib.ParseIsoDate(now.Add(candidateDaysAhead * 24 * time.Hour).UTC().Format(time.DateOnly))
	if !ok {
		r.setError(failure("bad_clock", ""))
		return
	}
	candidates, err := r.db.ListReminderCandidates(ctx, string(last))
	if err != nil {
		r.setError(failureOfDB(err))
		return
	}
	r.counts.add("candidates", len(candidates.Rows))
	if candidates.Truncated {
		r.counts.add("truncated", 1)
		r.logLine("Reminder candidates truncated: rows remain unread")
	}

	r.readStaleClaims(ctx, now)
	plans := r.planGuilds(ctx, candidates.Rows, now)

	r.sendInTurns(ctx, plans)
	for _, guild := range plans {
		r.recordSkips(ctx, guild.plan.Skips)
	}
	r.closeUnplannedStaleClaims(ctx, plans)
}

func (r *run) readStaleClaims(ctx context.Context, now time.Time) {
	stale, err := r.db.ListStaleClaims(ctx, now.Add(-StaleClaim))
	if err != nil {
		// A stale claim waits for the next run, and claiming it here returns "".
		r.countIncomplete("stale_read_failed", 1)
		return
	}
	r.counts.add("stale_found", len(stale.Rows))
	if stale.Truncated {
		// The oldest are read first, and those beyond the cap wait for the next run.
		// Closing or sending these makes room, so the recovery run is asked to go on
		// with them.
		r.countIncomplete("stale_truncated", 1)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, claim := range stale.Rows {
		r.staleClaims[keyOf(Ref{TaskID: claim.TaskID, DueDate: lib.DateOnly(claim.DueDate), Kind: Kind(claim.Kind)})] = claim
	}
}

func (r *run) planGuilds(ctx context.Context, rows []bot.ReminderCandidate, now time.Time) []guildPlan {
	var order []string
	byGuild := map[string][]bot.ReminderCandidate{}
	for _, row := range rows {
		if _, ok := byGuild[row.GuildID]; !ok {
			order = append(order, row.GuildID)
		}
		byGuild[row.GuildID] = append(byGuild[row.GuildID], row)
	}
	var plans []guildPlan
	for _, guildID := range order {
		if _, ok := r.allowedGuilds[guildID]; !ok {
			r.counts.add("guilds_not_allowed", 1)
			continue
		}
		if plan, ok := r.planGuild(ctx, guildID, byGuild[guildID], now); ok {
			plans = append(plans, plan)
		}
	}
	return plans
}

// planGuild: a zone that fails here stops only that guild, but the run must say so.
func (r *run) planGuild(ctx context.Context, guildID string, rows []bot.ReminderCandidate, now time.Time) (guildPlan, bool) {
	r.counts.add("guilds", 1)
	invalid := func() (guildPlan, bool) {
		r.counts.add("guilds_invalid_zone", 1)
		r.logLine("Reminder plan failed for guild " + guildID)
		r.setErrorIfNone(failure("guild_plan_failed", ""))
		return guildPlan{}, false
	}
	timezone, ok := r.zoneOf(ctx, rows[0].Timezone)
	if !ok {
		return invalid()
	}
	today, err := SlotToday(now, timezone)
	if err != nil {
		return invalid()
	}
	input := PlanInput{Today: today, Now: now, RemindersEnabled: true} // the candidate query only returns guilds with reminders on
	seenEvents := map[string]bool{}
	byTask := make(map[string]bot.ReminderCandidate, len(rows))
	for _, row := range rows {
		byTask[row.TaskID] = row
		if !seenEvents[row.EventID] {
			seenEvents[row.EventID] = true
			threadID := ""
			if row.ThreadID != nil {
				threadID = *row.ThreadID
			}
			input.Events = append(input.Events, PlanEvent{
				ID: row.EventID, ThreadID: threadID, Active: row.EventStatus == "active", ThreadStatus: row.ThreadStatus, ForumManaged: true,
			})
		}
		input.Tasks = append(input.Tasks, PlanTask{ID: row.TaskID, EventID: row.EventID, DueDate: lib.DateOnly(row.DueDate), Open: row.Status == "open"})
		for _, l := range row.Log {
			input.Log = append(input.Log, LogRow{TaskID: row.TaskID, DueDate: lib.DateOnly(l.DueDate), Kind: Kind(l.Kind), State: State(l.State), ClaimedAt: l.ClaimedAt})
		}
	}
	plan, err := PlanReminders(input)
	if err != nil {
		return invalid()
	}
	r.counts.add("invalid_tasks", len(plan.InvalidTaskIDs))
	for _, id := range plan.InvalidTaskIDs {
		r.logLine("Reminder plan left out task " + id)
	}
	planned := 0
	for _, e := range plan.Events {
		planned += len(e.Reminders)
	}
	r.counts.add("planned", planned)
	r.counts.add("skips_planned", len(plan.Skips))
	// Without this, a rerun soon after a failed run would find nothing to do, record a
	// success and close the slot, and the recovery cron would not send them.
	r.countIncomplete("fresh_claims_waiting", len(plan.FreshClaims))
	for _, id := range plan.MissingThreadEventIDs {
		r.counts.add("events_stopped", 1)
		r.noteMissing(id)
	}
	return guildPlan{guildID: guildID, today: today, plan: plan, rows: byTask}, true
}

// eventsInOrder: events with a stale claim failed before, so they wait behind fresh ones.
func (r *run) eventsInOrder(guild guildPlan) []EventReminders {
	r.mu.Lock()
	defer r.mu.Unlock()
	goesLast := func(e EventReminders) bool {
		return slices.ContainsFunc(e.Reminders, func(ref Ref) bool { _, stale := r.staleClaims[keyOf(ref)]; return stale })
	}
	var first, last []EventReminders
	for _, e := range guild.plan.Events {
		if goesLast(e) {
			last = append(last, e)
		} else {
			first = append(first, e)
		}
	}
	return append(first, last...)
}

// sendInTurns: guilds take turns, one batch each, so neither a failing guild nor a busy
// one can use up what the others need, and what one guild has no use for flows to the rest.
func (r *run) sendInTurns(ctx context.Context, plans []guildPlan) {
	active := make([]*guildTurns, len(plans))
	for i, guild := range plans {
		active[i] = &guildTurns{guild: guild, events: r.eventsInOrder(guild)}
	}
	for len(active) > 0 {
		var still []*guildTurns
		for _, turns := range active {
			if r.takeTurn(ctx, turns) {
				still = append(still, turns)
			}
		}
		active = still
	}
}

// currentCursor is the event being sent, moving on to the next if need be. Nil if none are left.
func (r *run) currentCursor(turns *guildTurns) *eventCursor {
	for {
		if c := turns.current; c != nil && c.index < len(c.batches) {
			return c
		}
		if turns.nextEvent >= len(turns.events) {
			turns.current = nil
			return nil
		}
		event := turns.events[turns.nextEvent]
		turns.nextEvent++
		first := turns.guild.rows[event.Reminders[0].TaskID]
		header := RenderEventHeader(first.EventName)
		items := r.renderItems(turns.guild, event, header)
		batches, err := PackBatches(header, items, func(i item) safetext.ChunkLine { return i.line })
		if err != nil {
			r.countIncomplete("task_event_errors", 1)
			turns.current = nil
			continue
		}
		turns.current = &eventCursor{event: event, header: header, batches: batches}
	}
}

func (r *run) itemsLeft(turns *guildTurns, c *eventCursor) int {
	n := 0
	for _, b := range c.batches[c.index:] {
		n += len(b.Items)
	}
	for _, e := range turns.events[turns.nextEvent:] {
		n += len(e.Reminders)
	}
	return n
}

// blockFor is why this guild's next batch may not go, as the count its items are added to.
func (r *run) blockFor(turns *guildTurns, messages int) string {
	if r.halted.Load() {
		return "deferred_halted"
	}
	if r.pastDeadline() {
		return "deferred_deadline"
	}
	r.mu.Lock()
	attempts := r.sendAttempts
	r.mu.Unlock()
	if turns.blocked == "" && attempts+messages > r.limits.MaxMessages {
		// Later batches of this guild may be smaller, but they are less urgent.
		turns.blocked = "deferred_cap"
	}
	return turns.blocked
}

// takeTurn sends one batch. False if this guild has no more to do this run.
func (r *run) takeTurn(ctx context.Context, turns *guildTurns) bool {
	cursor := r.currentCursor(turns)
	if cursor == nil {
		return false
	}
	batch := cursor.batches[cursor.index]
	if block := r.blockFor(turns, len(batch.Messages)); block != "" {
		left := r.itemsLeft(turns, cursor)
		// Only the cap is a decision. The rest mean a run that did not finish its work.
		if block == "deferred_cap" {
			r.counts.add(block, left)
			r.logLine(fmt.Sprintf("Reminders left for later at the message cap: %d in guild %s", left, turns.guild.guildID))
		} else {
			r.countIncomplete(block, left)
		}
		return false
	}
	cursor.index++
	complete := r.sendBatchSafely(ctx, turns, cursor, batch.Items)
	if !complete {
		left := 0
		for _, b := range cursor.batches[cursor.index:] {
			left += len(b.Items)
		}
		r.countIncomplete("deferred_event", left)
		turns.current = nil
	}
	return true
}

// sendBatchSafely is sendBatch, with a failure nobody planned for counted and answered as a
// batch that did not complete, so it ends this event and not the run.
func (r *run) sendBatchSafely(ctx context.Context, turns *guildTurns, cursor *eventCursor, items []item) (complete bool) {
	defer func() {
		if recover() != nil {
			r.countIncomplete("task_event_errors", 1)
			complete = false
		}
	}()
	return r.sendBatch(ctx, turns, cursor, items)
}

func (r *run) renderItems(guild guildPlan, event EventReminders, header safetext.ChunkLine) []item {
	var items []item
	for _, ref := range event.Reminders {
		row, ok := guild.rows[ref.TaskID]
		if !ok {
			r.counts.add("render_failed", 1)
			continue
		}
		rendered, err := RenderReminderLine(LineInput{TaskID: ref.TaskID, AssigneeID: row.AssigneeID, Description: row.Description, DueDate: ref.DueDate, Today: guild.today})
		if err == nil {
			// Text that cannot be split into messages fails here, by itself, and not
			// later for its whole event.
			_, err = RenderMessages(header, []safetext.ChunkLine{rendered.Line})
		}
		if err != nil {
			r.counts.add("render_failed", 1)
			continue
		}
		if rendered.UsedStandIn {
			r.counts.add("render_stand_in", 1)
		}
		items = append(items, item{ref: ref, asRead: bot.TaskAsRead{AssigneeID: row.AssigneeID, UpdatedAt: row.UpdatedAt}, line: rendered.Line, row: rendered.Row})
	}
	return items
}

// countClaimError: a task that changed after the read says nothing about the database or Discord.
func (r *run) countClaimError(err error) {
	if e := (*bot.Error)(nil); errors.As(err, &e) && e.Category == bot.TaskChanged {
		// Left unclaimed. A failed run leaves the slot open, so the next one reads it again.
		r.countIncomplete("claim_outdated", 1)
		return
	}
	r.countIncomplete("claim_failed", 1)
}

// claim takes the reminder. A reclaimed stale claim is claimed here too, just before its
// send. asRead is nil for a claim that only records a skip, which shows nothing to anyone.
func (r *run) claim(ctx context.Context, ref Ref, asRead *bot.TaskAsRead) *claimHeld {
	key := keyOf(ref)
	r.mu.Lock()
	stale, isStale := r.staleClaims[key]
	delete(r.staleClaims, key)
	r.mu.Unlock()
	if !isStale {
		token, err := r.db.ClaimReminder(ctx, dbKey(ref), asRead)
		if err != nil {
			r.countClaimError(err)
			return nil
		}
		if token == "" {
			return nil
		}
		return &claimHeld{token: token, possibleDeliveries: 1}
	}
	resolved, err := r.db.ResolveStaleClaim(ctx, dbKey(ref), stale.ClaimToken, StaleClaim, asRead)
	if err != nil {
		r.countClaimError(err)
		return nil
	}
	r.counts.add("stale_"+resolved.Outcome, 1)
	if resolved.Outcome == bot.StaleLeft && asRead != nil {
		// The plan meant to send it, and it could not be taken over, so it is not sent.
		r.countIncomplete("stale_claim_lost", 1)
	}
	if resolved.Outcome != bot.StaleReclaimed {
		return nil
	}
	return &claimHeld{token: resolved.ClaimToken, possibleDeliveries: int(stale.Attempts-stale.RefusedAttempts) + 1}
}

// withoutRepeatPing: sent this many times, it has probably pinged: keep it, without the noise.
func (r *run) withoutRepeatPing(it item, possibleDeliveries int) item {
	if possibleDeliveries < MaxAttemptsWithPing {
		return it
	}
	r.counts.add("repeat_pings_withheld", 1)
	r.logLine("Reminder resent without a ping for task " + it.ref.TaskID)
	it.line.MentionUserIDs = nil
	return it
}

// claimAll: nothing starts past the deadline, and what did not start stays unclaimed.
func (r *run) claimAll(ctx context.Context, items []item) []claimed {
	held := make([]*claimed, len(items))
	var started atomic.Int64
	type indexed struct {
		item
		index int
	}
	work := make([]indexed, len(items))
	for i, it := range items {
		work[i] = indexed{it, i}
	}
	forEachLimited(work, func() bool { return !r.pastDeadline() }, func(w indexed) {
		started.Add(1)
		h := r.claim(ctx, w.ref, &w.asRead)
		if h == nil {
			r.counts.add("claim_lost", 1)
			return
		}
		held[w.index] = &claimed{item: r.withoutRepeatPing(w.item, h.possibleDeliveries), token: h.token}
	})
	r.countIncomplete("deferred_deadline", len(items)-int(started.Load()))
	var out []claimed
	for _, c := range held {
		if c != nil {
			out = append(out, *c)
		}
	}
	return out
}

func (r *run) sendBatch(ctx context.Context, turns *guildTurns, cursor *eventCursor, items []item) bool {
	got := r.claimAll(ctx, items)
	r.counts.add("claimed", len(got))
	if len(got) == 0 {
		return true
	}
	return r.deliver(ctx, turns, cursor, got)
}

// deliver sends claimed items and deals with what comes back. False stops this event.
func (r *run) deliver(ctx context.Context, turns *guildTurns, cursor *eventCursor, items []claimed) bool {
	lines := make([]safetext.ChunkLine, len(items))
	for i, it := range items {
		lines[i] = it.line
	}
	messages, err := RenderMessages(cursor.header, lines)
	if err != nil {
		r.countIncomplete("send_errors", len(items))
		return false
	}
	messageID := ""
	for i, message := range messages {
		if messageID != "" && r.pastDeadline() {
			// Left claimed, so a later run sends the whole of it again.
			r.countIncomplete("retry_later", len(items))
			return false
		}
		// On the last, where the text it belongs to has ended.
		var rows []discord.Row
		if i == len(messages)-1 {
			for _, it := range items {
				rows = append(rows, it.row)
			}
		}
		messageID, err = r.sendToThread(ctx, ThreadMessage{
			GuildID: turns.guild.guildID, ThreadID: cursor.event.ThreadID, Content: message.Content, MentionUserIDs: message.MentionUserIDs, Components: rows,
		})
		if err != nil {
			return r.handleSendFailure(ctx, turns, cursor, items, err, i > 0)
		}
	}
	if messageID == "" {
		return true
	}
	r.markSent(ctx, items, messageID)
	return true
}

// recordRefused: failing here leaves the attempt counted, and at worst costs a later ping.
func (r *run) recordRefused(ctx context.Context, items []claimed) {
	var started atomic.Int64
	forEachLimited(items, func() bool { return r.now().Before(r.hardStop) }, func(it claimed) {
		started.Add(1)
		if _, err := r.db.RecordReminderRefused(ctx, dbKey(it.ref), it.token); err != nil {
			r.counts.add("refusals_not_recorded", 1)
		}
	})
	r.counts.add("refusals_not_recorded", len(items)-int(started.Load()))
}

// sendToThread is the one way a run posts.
func (r *run) sendToThread(ctx context.Context, m ThreadMessage) (string, error) {
	// Counted before the request: a refused send still costs a request, and a cap on
	// successes would let refused text use as many as it liked.
	r.mu.Lock()
	r.sendAttempts++
	r.mu.Unlock()
	body, err := discord.NewChannelMessage(discord.MessageInput{
		Content: m.Content, MentionUserIDs: m.MentionUserIDs, MentionRoleIDs: m.MentionRoleIDs, RoleGuildID: m.GuildID, Components: m.Components,
	})
	if err != nil {
		return "", err
	}
	resource, err := r.client.SendMessage(ctx, client.ThreadTarget{GuildID: m.GuildID, ThreadID: m.ThreadID}, body)
	if err != nil {
		return "", err
	}
	r.counts.add("messages_sent", 1)
	return resource.ID, nil
}

// markSent marks with the last message's ID, since an item's text ended there. A mark
// not started by the hard stop leaves its claim, so a later run sends it again: at most
// one repeat, which is better than the platform killing the run mid-way.
func (r *run) markSent(ctx context.Context, items []claimed, messageID string) {
	var started atomic.Int64
	forEachLimited(items, func() bool { return r.now().Before(r.hardStop) }, func(it claimed) {
		started.Add(1)
		if marked, err := r.db.MarkReminderSent(ctx, dbKey(it.ref), it.token, messageID); err == nil && marked {
			r.counts.add("reminders_sent", 1)
		} else {
			r.countIncomplete("mark_failed", 1)
		}
	})
	r.countIncomplete("mark_failed", len(items)-int(started.Load()))
}

func (r *run) handleSendFailure(ctx context.Context, turns *guildTurns, cursor *eventCursor, items []claimed, err error, partlySent bool) bool {
	f, ok := failureOf(err)
	if !ok {
		r.countIncomplete("send_errors", len(items))
		return false
	}
	action := client.ActionForFailure(f)
	// A refusal of the text goes on to try each item, and records what it then leaves.
	if !partlySent && knownNotSent(f) && action != client.ActionSkipItem {
		r.recordRefused(ctx, items)
	}
	switch r.handleFailure(ctx, ThreadTarget{GuildID: turns.guild.guildID, EventID: cursor.event.EventID}, f) {
	case outcomeRetryLater:
		r.countIncomplete("retry_later", len(items))
		return false
	case outcomeSkipItem:
		return r.retryOneByOne(ctx, turns, cursor, items, f, partlySent)
	}
	return false
}

// handleFailure says what a failed send to an event's thread says about the thread, its
// forum and the run. It returns what is left for the caller, which knows what the send
// was for. A failure that leaves the item for later stops the run unless it is about
// this event's target, and the recovery cron takes over what it left.
func (r *run) handleFailure(ctx context.Context, target ThreadTarget, f client.Failure) FailureOutcome {
	if isThreadRefusal(f) {
		r.countIncomplete("channels_inaccessible", 1)
		r.logLine(fmt.Sprintf("Thread refused the bot for event %s: %s", target.EventID, summary(discordFailure(f))))
		return outcomeHandled
	}
	action := client.ActionForFailure(f)
	switch action {
	case client.ActionStopRun:
		r.halt(f)
		return outcomeHandled
	case client.ActionMarkChannelUnavailable:
		r.handleChannelUnavailable(ctx, target, f)
		return outcomeHandled
	case client.ActionRetryLater:
		if !isTargetFailure(f) {
			r.halt(f)
		}
		return outcomeRetryLater
	}
	return outcomeSkipItem
}

// retryOneByOne: a refusal of the text cannot say which item caused it, so each item goes
// by itself. One refused alone is recorded as skipped: retrying it daily would not help,
// and the task's next reminder still gets its own try.
func (r *run) retryOneByOne(ctx context.Context, turns *guildTurns, cursor *eventCursor, items []claimed, f client.Failure, partlySent bool) bool {
	if len(items) == 1 {
		only := items[0]
		r.counts.add("items_refused", 1)
		r.logLine(fmt.Sprintf("Reminder refused for task %s: %s", only.ref.TaskID, summary(discordFailure(f))))
		if skipped, err := r.db.MarkReminderSkipped(ctx, dbKey(only.ref), only.token); err != nil || !skipped {
			r.countIncomplete("mark_failed", 1)
		}
		return true
	}
	r.counts.add("batches_retried", 1)
	for i, it := range items {
		if r.blockFor(turns, 1) != "" {
			// Claimed already, so a later run takes these over.
			r.countIncomplete("retry_later", 1)
			if !partlySent {
				r.recordRefused(ctx, []claimed{it})
			}
			continue
		}
		if !r.deliver(ctx, turns, cursor, []claimed{it}) {
			// The batch never landed, so the items not tried alone were not sent either.
			if !partlySent {
				r.recordRefused(ctx, items[i+1:])
			}
			return false
		}
	}
	return true
}

// handleChannelUnavailable: the send went to a thread, so this can only say the thread
// failed. Only an explicit Unknown Channel counts as gone, and the forum is disabled only
// after a GET of the forum itself says the same. A thread's absence does not condemn its
// forum, and a permissions failure does not either, since it can be undone at any time. A
// forum that refuses the bot says nothing about the thread, and is what a bot removed from
// the server can see, so the run stays failed for it.
func (r *run) handleChannelUnavailable(ctx context.Context, target ThreadTarget, f client.Failure) {
	if f.Kind != client.FailureChannelUnavailable || !f.HasCode || f.Code != client.CodeUnknownChannel {
		r.countIncomplete("channels_inaccessible", 1)
		return
	}
	channelID, found, err := r.db.GetEventChannel(ctx, target.GuildID, target.EventID)
	if err != nil || !found {
		r.countIncomplete("thread_check_failed", 1)
		return
	}
	switch r.forumState(ctx, target.GuildID, channelID) {
	case forumGone:
		marked, err := r.db.MarkChannelUnavailable(ctx, target.GuildID, channelID)
		if err != nil {
			r.countIncomplete("thread_check_failed", 1)
			return
		}
		if marked {
			r.counts.add("channels_gone", 1)
		}
	case forumPresent:
		if err := r.db.MarkEventThreadMissing(ctx, target.GuildID, target.EventID); err != nil {
			r.countIncomplete("thread_check_failed", 1)
			return
		}
		r.counts.add("threads_missing", 1)
		r.noteMissing(target.EventID)
	case forumRefused:
		// The forum refuses the bot too, so this is not about the thread.
		r.countIncomplete("channels_inaccessible", 1)
		r.logLine(fmt.Sprintf("Forum refused the bot for event %s: %s", target.EventID, summary(discordFailure(f))))
	default:
		r.countIncomplete("thread_check_failed", 1)
	}
}

func (r *run) forumState(ctx context.Context, guildID, channelID string) forumState {
	r.mu.Lock()
	known, ok := r.forums[channelID]
	r.mu.Unlock()
	if ok {
		return known
	}
	state := forumUnknown
	forum, err := r.client.GetChannel(ctx, guildID, channelID)
	if err == nil {
		if forum.GuildID == guildID {
			state = forumPresent
		}
	} else if f, ok := failureOf(err); ok {
		switch {
		case client.ActionForFailure(f) == client.ActionStopRun:
			r.halt(f)
		case f.Kind == client.FailureChannelUnavailable && f.HasCode && f.Code == client.CodeUnknownChannel:
			state = forumGone
		case isThreadRefusal(f):
			state = forumRefused
		}
	}
	r.mu.Lock()
	r.forums[channelID] = state
	r.mu.Unlock()
	return state
}

// recordSkips runs after the sends, because these are only records and sends matter more.
func (r *run) recordSkips(ctx context.Context, skips []Ref) {
	forEachLimited(skips, r.mayContinue, func(ref Ref) {
		held := r.claim(ctx, ref, nil)
		if held == nil {
			r.counts.add("skips_not_claimed", 1)
			return
		}
		if marked, err := r.db.MarkReminderSkipped(ctx, dbKey(ref), held.token); err == nil && marked {
			r.counts.add("skips_recorded", 1)
		} else {
			r.countIncomplete("mark_failed", 1)
		}
	})
}

// closeUnplannedStaleClaims: stale claims the plan does not name. These are closed if the
// task is finished and otherwise left untouched, so a task the run will not send, such as
// one whose thread is missing, keeps its count of attempts. A reminder the plan named but
// the run did not reach stays as it is for the next run.
func (r *run) closeUnplannedStaleClaims(ctx context.Context, plans []guildPlan) {
	planned := map[string]bool{}
	for _, guild := range plans {
		for _, event := range guild.plan.Events {
			for _, ref := range event.Reminders {
				planned[keyOf(ref)] = true
			}
		}
		for _, ref := range guild.plan.Skips {
			planned[keyOf(ref)] = true
		}
	}
	var unplanned []bot.StaleClaim
	r.mu.Lock()
	for key, claim := range r.staleClaims {
		if !planned[key] {
			unplanned = append(unplanned, claim)
		}
	}
	r.mu.Unlock()
	slices.SortFunc(unplanned, func(a, b bot.StaleClaim) int { return a.ClaimedAt.Compare(b.ClaimedAt) })
	forEachLimited(unplanned, r.mayContinue, func(claim bot.StaleClaim) {
		key := bot.ReminderKey{TaskID: claim.TaskID, Kind: claim.Kind, DueDate: claim.DueDate}
		outcome, err := r.db.CloseStaleClaim(ctx, key, claim.ClaimToken)
		if err != nil {
			r.countIncomplete("claim_failed", 1)
			return
		}
		r.counts.add("stale_"+outcome, 1)
	})
}

// runWindow is when no new claim or send starts (deadline), and when no mark does
// (hardStop). A context that ends sooner than the limits say, as a route's does, pulls
// both in, with the time the last marks need left before it ends.
func runWindow(ctx context.Context, startedAt time.Time, limits Limits) (deadline, hardStop time.Time) {
	deadline, hardStop = startedAt.Add(limits.Work), startedAt.Add(limits.HardStop)
	if end, ok := ctx.Deadline(); ok {
		if latest := end.Add(-2 * DatabaseCall); latest.Before(hardStop) {
			hardStop = latest
		}
		// What is under way when the deadline passes can still take a claim and one Discord
		// operation before the hard stop.
		if latest := hardStop.Add(-(DatabaseCall + DiscordOperation + workMargin)); latest.Before(deadline) {
			deadline = latest
		}
	}
	return deadline, hardStop
}

// RunReminders is the daily reminder run: the task reminders, then the event workflow
// reminders, under the job's lock.
func RunReminders(ctx context.Context, deps RunDeps) RunResult {
	db := deps.DB.WithDeadline(DatabaseCall)
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	logf := deps.Log
	if logf == nil {
		logf = func(string) {}
	}
	startedAt := deps.StartedAt
	if startedAt.IsZero() {
		startedAt = now()
	}
	lock, err := db.BeginJobRun(ctx, bot.JobBegin{JobName: bot.JobReminders, StaleAfterSeconds: LockStaleSeconds, SlotStart: SlotStart(now())})
	if err != nil {
		return RunResult{Status: StatusFailed, Error: summaryOf(err)}
	}
	if lock == "" {
		return RunResult{Status: StatusDuplicate}
	}

	limits := deps.Limits.withDefaults()
	deadline, hardStop := runWindow(ctx, startedAt, limits)
	r := &run{
		db: db, client: deps.Client, allowedGuilds: deps.AllowedGuilds, now: now, log: logf, limits: limits,
		deadline: deadline, hardStop: hardStop, zones: map[string]string{},
		staleClaims: map[string]bot.StaleClaim{}, forums: map[string]forumState{},
	}
	func() {
		defer func() {
			if recover() != nil {
				r.setErrorIfNone(failure("unexpected", ""))
			}
		}()
		r.work(ctx)
	}()

	results, runFailure := r.results(), r.runError()
	_, err = db.FinishJobRun(ctx, bot.JobFinish{ID: lock, Now: now(), Results: results, Failure: runFailure})
	if err != nil {
		r.logLine("Reminder run could not be recorded: " + summaryOf(err))
	}
	status := StatusSucceeded
	if runFailure != nil || err != nil {
		status = StatusFailed
	}
	return RunResult{Status: status, ID: lock, Results: results, Error: summary(runFailure)}
}
