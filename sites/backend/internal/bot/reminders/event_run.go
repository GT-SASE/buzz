package reminders

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The event workflow reminders, as a step of the daily reminder run. It runs under that
// run's lock, shares its message cap, deadlines and Discord client, and records its
// counts in the same job_runs row, under names starting event_. The cap, deadline, send
// and stop counts are the exception: they add to the totals task reminders keep under
// the same names.
//
// Each reminder is one message: claim, send, mark sent. A failed send is dealt with by
// the run, exactly as for a task reminder, so a forum that is gone is disabled the same
// way for both.

// eventHost is what the reminder run does for this step. Nothing here sends or decides
// on its own.
type eventHost interface {
	sendToThread(ctx context.Context, m ThreadMessage) (string, error)
	// handleThreadFailure is false if the error is not a Discord failure.
	handleThreadFailure(ctx context.Context, target ThreadTarget, err error) (FailureOutcome, bool)
	// count adds to a total. incomplete means the run did not do all it should have.
	count(key string, by int, incomplete bool)
	logLine(line string)
	budget() RunBudget
}

func (r *run) handleThreadFailure(ctx context.Context, target ThreadTarget, err error) (FailureOutcome, bool) {
	f, ok := failureOf(err)
	if !ok {
		return "", false
	}
	return r.handleFailure(ctx, target, f), true
}

func (r *run) count(key string, by int, incomplete bool) {
	if incomplete {
		r.countIncomplete(key, by)
		return
	}
	r.counts.add(key, by)
}

// blockOf is why no send may start: the count that what is left is added to.
func blockOf(b RunBudget) string {
	switch b {
	case budgetCap:
		return "deferred_cap"
	case budgetHalted:
		return "deferred_halted"
	case budgetDeadline, budgetHardStop:
		return "deferred_deadline"
	}
	return ""
}

// mayContinue is whether to go on with work that only touches the database.
func mayContinue(b RunBudget) bool { return b == budgetOpen || b == budgetCap }

func eventKeyOf(ref EventRef) string {
	return fmt.Sprintf("%s:%s:%s", ref.EventID, ref.Kind, ref.ReminderDate)
}

func eventDBKey(ref EventRef) bot.EventReminderKey {
	return bot.EventReminderKey{EventID: ref.EventID, Kind: string(ref.Kind), ReminderDate: string(ref.ReminderDate)}
}

// guildEvents is one guild's event reminders for the run.
type guildEvents struct {
	guildID string
	today   lib.DateOnly
	plan    EventPlan
	events  map[string]bot.EventReminderCandidate
	queue   []PlannedEvent
	blocked string
}

type eventHeld struct {
	token string
	// possibleDeliveries are the sends that may reach someone, counting the one this
	// claim is for.
	possibleDeliveries int
}

// eventStep is the event reminders of one run.
type eventStep struct {
	db            DB
	allowedGuilds map[string]struct{}
	host          eventHost
	// zones are shared with the task reminders of the run, by the same lock.
	zones   map[string]string
	zonesMu *sync.Mutex
	stale   map[string]bot.EventReminderStaleClaim
	missing []string
}

// run does the step and returns the events whose post is gone, so their reminders stopped.
func (s *eventStep) run(ctx context.Context, now time.Time) []string {
	s.stale = map[string]bot.EventReminderStaleClaim{}
	// Yesterday in UTC: today everywhere is that date or later.
	fromDate, ok := lib.ParseIsoDate(now.Add(-24 * time.Hour).UTC().Format(time.DateOnly))
	if !ok {
		s.host.count("event_bad_clock", 1, true)
		return nil
	}
	candidates, err := s.db.ListEventReminderCandidates(ctx, string(fromDate))
	if err != nil {
		s.host.count("event_read_failed", 1, true)
		return nil
	}
	s.host.count("event_candidates", len(candidates.Rows), false)
	if candidates.Truncated {
		s.host.count("event_truncated", 1, false)
		s.host.logLine("Event reminder candidates truncated: events remain unread")
	}
	s.readStaleClaims(ctx, now)
	guilds := s.planGuilds(ctx, candidates.Rows, now)
	s.sendInTurns(ctx, guilds)
	for _, guild := range guilds {
		s.recordSkips(ctx, guild.plan.Skips)
	}
	s.closeDeadClaims(ctx, candidates.Rows, fromDate, guilds)
	return s.missing
}

func (s *eventStep) readStaleClaims(ctx context.Context, now time.Time) {
	stale, err := s.db.ListStaleEventReminderClaims(ctx, now.Add(-StaleClaim))
	if err != nil {
		// A stale claim waits for the next run, and claiming it here returns "".
		s.host.count("event_stale_read_failed", 1, true)
		return
	}
	s.host.count("event_stale_found", len(stale.Rows), false)
	if stale.Truncated {
		// The oldest are read first, and closing them makes room for the rest, so the
		// recovery run is asked to go on with those beyond the cap.
		s.host.count("event_stale_truncated", 1, true)
	}
	for _, claim := range stale.Rows {
		s.stale[eventKeyOf(EventRef{claim.EventID, EventKind(claim.Kind), lib.DateOnly(claim.ReminderDate)})] = claim
	}
}

func (s *eventStep) planGuilds(ctx context.Context, rows []bot.EventReminderCandidate, now time.Time) []*guildEvents {
	var order []string
	byGuild := map[string][]bot.EventReminderCandidate{}
	for _, row := range rows {
		if _, ok := byGuild[row.GuildID]; !ok {
			order = append(order, row.GuildID)
		}
		byGuild[row.GuildID] = append(byGuild[row.GuildID], row)
	}
	var guilds []*guildEvents
	for _, guildID := range order {
		if _, ok := s.allowedGuilds[guildID]; !ok {
			s.host.count("event_guilds_not_allowed", 1, false)
			continue
		}
		if guild := s.planGuild(ctx, guildID, byGuild[guildID], now); guild != nil {
			guilds = append(guilds, guild)
		}
	}
	return guilds
}

func (s *eventStep) planGuild(ctx context.Context, guildID string, events []bot.EventReminderCandidate, now time.Time) *guildEvents {
	fail := func() *guildEvents {
		s.host.count("event_guilds_invalid_zone", 1, true)
		s.host.logLine("Event reminder plan failed for guild " + guildID)
		return nil
	}
	timezone, ok := zoneOf(ctx, s.db, s.zonesMu, s.zones, events[0].Timezone)
	if !ok {
		return fail()
	}
	// The plan and the messages go by the zone as the runtime spells it.
	events = slices.Clone(events)
	for i := range events {
		events[i].Timezone = timezone
	}
	today, err := SlotToday(now, timezone)
	if err != nil {
		return fail()
	}
	plan, err := PlanEventReminders(today, now, events)
	if err != nil {
		return fail()
	}
	byID := make(map[string]bot.EventReminderCandidate, len(events))
	for _, e := range events {
		byID[e.ID] = e
	}
	s.host.count("event_planned", len(plan.Sends), false)
	s.host.count("event_skips_planned", len(plan.Skips), false)
	// Without this a rerun soon after a failed run would close the slot unsent.
	s.host.count("event_fresh_claims_waiting", len(plan.FreshClaims), true)
	for _, id := range plan.MissingThreadEventIDs {
		s.host.count("events_stopped", 1, false)
		s.missing = append(s.missing, id)
	}
	// Events with a stale claim failed before, so they wait behind fresh ones.
	var first, last []PlannedEvent
	for _, send := range plan.Sends {
		if _, stale := s.stale[eventKeyOf(send.Ref)]; stale {
			last = append(last, send)
		} else {
			first = append(first, send)
		}
	}
	return &guildEvents{guildID: guildID, today: today, plan: plan, events: byID, queue: append(first, last...)}
}

// sendInTurns: guilds take turns, one message each, so a busy guild shares the cap.
func (s *eventStep) sendInTurns(ctx context.Context, guilds []*guildEvents) {
	active := slices.Clone(guilds)
	for len(active) > 0 {
		var still []*guildEvents
		for _, guild := range active {
			if s.takeTurn(ctx, guild) {
				still = append(still, guild)
			}
		}
		active = still
	}
}

// takeTurn sends one reminder. False once this guild has no more to do this run.
func (s *eventStep) takeTurn(ctx context.Context, guild *guildEvents) bool {
	if len(guild.queue) == 0 {
		return false
	}
	shared := blockOf(s.host.budget())
	if shared == "deferred_cap" && guild.blocked == "" {
		guild.blocked = "deferred_cap"
	}
	block := guild.blocked
	if shared == "deferred_halted" || shared == "deferred_deadline" {
		block = shared
	}
	if block != "" {
		left := len(guild.queue)
		if block == "deferred_cap" {
			s.host.count("deferred_cap", left, false)
			s.host.logLine(fmt.Sprintf("Event reminders left for later at the message cap: %d in guild %s", left, guild.guildID))
		} else {
			s.host.count(block, left, true)
		}
		guild.queue = nil
		return false
	}
	send := guild.queue[0]
	guild.queue = guild.queue[1:]
	if !s.sendOne(ctx, guild, send) {
		s.host.count("event_errors", 1, true)
	}
	return true
}

// sendOne is false when something unexpected stopped it.
func (s *eventStep) sendOne(ctx context.Context, guild *guildEvents, send PlannedEvent) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	host := s.host
	ref := send.Ref
	event, found := guild.events[ref.EventID]
	if !found {
		host.count("event_render_failed", 1, false)
		return true
	}
	rendered, err := RenderEventReminder(ref.Kind, event, guild.today)
	if err != nil {
		host.count("event_render_failed", 1, false)
		host.logLine("Event reminder could not be written for event " + ref.EventID)
		return true
	}
	held := s.claim(ctx, ref)
	if held == nil {
		return true
	}
	host.count("event_claimed", 1, false)
	message := s.withoutRepeatPing(ref, rendered, held)
	target := ThreadTarget{GuildID: guild.guildID, EventID: ref.EventID}
	messageID, err := host.sendToThread(ctx, ThreadMessage{
		GuildID: guild.guildID, ThreadID: send.ThreadID, Content: message.Content, MentionUserIDs: message.MentionUserIDs, MentionRoleIDs: message.MentionRoleIDs,
	})
	if err != nil {
		s.handleSendFailure(ctx, target, ref, held, err)
		return true
	}
	s.markSent(ctx, ref, held, messageID)
	return true
}

// withoutRepeatPing: sent this many times, it has probably pinged: keep it, without the noise.
func (s *eventStep) withoutRepeatPing(ref EventRef, rendered RenderedEvent, held *eventHeld) RenderedEvent {
	if held.possibleDeliveries < MaxAttemptsWithPing {
		return rendered
	}
	s.host.count("repeat_pings_withheld", 1, false)
	s.host.logLine("Event reminder resent without a ping for event " + ref.EventID)
	rendered.MentionUserIDs, rendered.MentionRoleIDs = nil, nil
	return rendered
}

// claim: a stale claim is taken over here, just before its send. Nil if not held.
func (s *eventStep) claim(ctx context.Context, ref EventRef) *eventHeld {
	key := eventKeyOf(ref)
	stale, isStale := s.stale[key]
	delete(s.stale, key)
	var token string
	var err error
	if isStale {
		token, err = s.db.ReclaimEventReminder(ctx, eventDBKey(ref), stale.ClaimToken, StaleClaim)
	} else {
		token, err = s.db.ClaimEventReminder(ctx, eventDBKey(ref))
	}
	if err != nil {
		s.host.count("event_claim_failed", 1, true)
		return nil
	}
	if token == "" {
		s.host.count("event_claim_lost", 1, false)
		if isStale {
			// The plan meant to send it today, and it could not be taken over.
			s.host.count("event_stale_claim_lost", 1, true)
		}
		return nil
	}
	possible := 1
	if isStale {
		s.host.count("event_stale_reclaimed", 1, false)
		possible = int(stale.Attempts) + 1
	}
	return &eventHeld{token: token, possibleDeliveries: possible}
}

func (s *eventStep) markSent(ctx context.Context, ref EventRef, held *eventHeld, messageID string) {
	host := s.host
	if host.budget() == budgetHardStop {
		// Left claimed, so a later run sends it again: at most one repeat.
		host.count("mark_failed", 1, true)
		return
	}
	if marked, err := s.db.MarkEventReminderSent(ctx, eventDBKey(ref), held.token, messageID); err == nil && marked {
		host.count("event_reminders_sent", 1, false)
		host.count("event_"+string(ref.Kind)+"_sent", 1, false)
		return
	}
	host.count("mark_failed", 1, true)
}

// handleSendFailure: the claim stays unless the text itself was refused, so a later run
// tries again.
func (s *eventStep) handleSendFailure(ctx context.Context, target ThreadTarget, ref EventRef, held *eventHeld, err error) {
	host := s.host
	outcome, ok := host.handleThreadFailure(ctx, target, err)
	switch {
	case !ok:
		host.count("send_errors", 1, true)
	case outcome == outcomeRetryLater:
		host.count("retry_later", 1, true)
	case outcome == outcomeSkipItem:
		// Retrying text Discord refused would not help, and tomorrow brings a new one.
		host.count("event_items_refused", 1, false)
		host.logLine("Event reminder refused for event " + ref.EventID)
		if skipped, err := s.db.MarkEventReminderSkipped(ctx, eventDBKey(ref), held.token); err != nil || !skipped {
			host.count("mark_failed", 1, true)
		}
	}
}

// recordSkips closes stale claims on reminders that will not go out. Only records.
func (s *eventStep) recordSkips(ctx context.Context, skips []EventRef) {
	for _, ref := range skips {
		if !mayContinue(s.host.budget()) {
			return
		}
		stale, ok := s.stale[eventKeyOf(ref)]
		if !ok {
			s.host.count("event_skips_not_claimed", 1, false)
			continue
		}
		s.closeStale(ctx, stale)
	}
}

// closeStale closes a stale claim as skipped with the token it was left with. A takeover
// would be refused here, since the database no longer allows a reminder for a past day, a
// closed or deleted event or an unmanaged forum, and the claim would stay open for good.
// The token changes on any takeover, so a claim someone else took is left alone.
func (s *eventStep) closeStale(ctx context.Context, stale bot.EventReminderStaleClaim) {
	ref := EventRef{stale.EventID, EventKind(stale.Kind), lib.DateOnly(stale.ReminderDate)}
	delete(s.stale, eventKeyOf(ref))
	marked, err := s.db.MarkEventReminderSkipped(ctx, eventDBKey(ref), stale.ClaimToken)
	switch {
	case err != nil:
		s.host.count("mark_failed", 1, true)
	case marked:
		s.host.count("event_skips_recorded", 1, false)
	default:
		s.host.count("event_skips_not_claimed", 1, false)
	}
}

// closeDeadClaims: stale claims that no plan named. On an event the candidates hold, a
// claim for a day before the guild's today can never go out and is closed. Any other is
// closed only once its event, read again now, shows it never can: gone, deleted, closed,
// its post gone, or dated before every guild's today, by the claim's own day for a kind
// that goes out after its event. A claim on a guild with reminders off, in a forum no
// longer managed or on a row the candidate read left out is left as it is, so it goes out
// if a later run plans it, such as after reminders are turned back on.
func (s *eventStep) closeDeadClaims(ctx context.Context, rows []bot.EventReminderCandidate, fromDate lib.DateOnly, guilds []*guildEvents) {
	candidateIDs := map[string]bool{}
	for _, row := range rows {
		candidateIDs[row.ID] = true
	}
	todayOf := map[string]lib.DateOnly{}
	for _, guild := range guilds {
		for id := range guild.events {
			todayOf[id] = guild.today
		}
	}
	remaining := make([]bot.EventReminderStaleClaim, 0, len(s.stale))
	for _, claim := range s.stale {
		remaining = append(remaining, claim)
	}
	slices.SortFunc(remaining, func(a, b bot.EventReminderStaleClaim) int { return a.ClaimedAt.Compare(b.ClaimedAt) })
	for _, stale := range remaining {
		if !mayContinue(s.host.budget()) {
			return
		}
		if candidateIDs[stale.EventID] {
			if today, ok := todayOf[stale.EventID]; ok && lib.DateOnly(stale.ReminderDate) < today {
				s.host.count("event_stale_unplanned", 1, false)
				s.closeStale(ctx, stale)
			}
			continue
		}
		s.closeIfDead(ctx, stale, fromDate)
	}
}

// closeIfDead reads an unplanned claim's event again, and closes the claim only if it is dead.
func (s *eventStep) closeIfDead(ctx context.Context, stale bot.EventReminderStaleClaim, fromDate lib.DateOnly) {
	ref := EventRef{stale.EventID, EventKind(stale.Kind), lib.DateOnly(stale.ReminderDate)}
	delete(s.stale, eventKeyOf(ref))
	closed, err := s.db.CloseStaleEventClaim(ctx, eventDBKey(ref), stale.ClaimToken, string(fromDate))
	switch {
	case err != nil:
		s.host.count("mark_failed", 1, true)
	case closed == bot.StaleClosed:
		s.host.count("event_stale_unplanned", 1, false)
		s.host.count("event_skips_recorded", 1, false)
	default:
		s.host.count("event_stale_left", 1, false)
	}
}
