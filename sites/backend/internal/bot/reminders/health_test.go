package reminders

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The health check and the daily job against the real schema, with Discord mocked at the
// transport. ports: sites/discord-bot/test/db/reminder-run.test.ts describe("the health check").

func (w *world) health(allowed []guildFx, deadline time.Time) HealthResult {
	w.t.Helper()
	return RunHealthCheck(w.t.Context(), HealthDeps{DB: w.db, Client: w.client(), AllowedGuilds: allowedSet(allowed), Log: w.log, Deadline: deadline})
}

func allowedSet(guilds []guildFx) map[string]struct{} { return allowed(guilds...) }

func (w *world) daily(guild guildFx) bool {
	w.t.Helper()
	return RunDailyJobs(w.t.Context(), DailyDeps{DB: w.db, Client: w.client(), AllowedGuilds: allowed(guild), Log: w.log})
}

func (w *world) channelStatus(g guildFx) string {
	return w.text(`SELECT status::text FROM discord_bot.managed_channels WHERE guild_id = $1`, g.GuildID)
}

// succeededRun is a finished run of the job this many hours ago, by this machine's clock,
// which is the one a freshness is measured on: the database's may differ by a moment.
func (w *world) succeededRun(job string, hoursAgo int) {
	startedAt := time.Now().Add(-time.Duration(hoursAgo) * time.Hour)
	w.exec(`INSERT INTO discord_bot.job_runs (job_name, status, started_at, heartbeat_at, finished_at) VALUES ($1, 'succeeded', $2, $2, $2)`, job, startedAt)
}

func TestTheHealthCheck(t *testing.T) {
	t.Run("makes one GET per channel and posts nothing", func(t *testing.T) {
		w := newWorld(t)
		one, two := w.guildInZone(), w.guildInZone()

		if got := w.health([]guildFx{one, two}, time.Time{}).Status; got != StatusSucceeded {
			t.Fatalf("status = %s", got)
		}

		var got []string
		for _, r := range w.requestList() {
			got = append(got, r.Method+" "+r.Path)
		}
		slices.Sort(got)
		want := []string{"GET /channels/" + one.ChannelID, "GET /channels/" + two.ChannelID}
		slices.Sort(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
		if n := w.jobRow("health_check").count("channels_ok"); n != 2 {
			t.Errorf("channels_ok = %d", n)
		}
	})

	for _, tc := range []struct {
		label          string
		status, code   int
		after, counter string
	}{
		{"Unknown Channel", 404, 10003, "unavailable", "channels_gone"},
		{"an outage", 503, 0, "active", "channels_unknown"},
		{"Missing Access", 403, 50001, "active", "channels_inaccessible"},
	} {
		t.Run("on "+tc.label+", leaves the channel "+tc.after, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			w.gate = func(string, string, *sent) *http.Response {
				return jsonResponse(tc.status, map[string]int{"code": tc.code})
			}

			w.health([]guildFx{g}, time.Time{})

			if got := w.channelStatus(g); got != tc.after {
				t.Errorf("channel is %s, want %s", got, tc.after)
			}
			if n := w.jobRow("health_check").count(tc.counter); n != 1 {
				t.Errorf("%s = %d", tc.counter, n)
			}
		})
	}

	for _, tc := range []struct {
		label, counter string
		allowed        bool
		deadline       time.Time
	}{
		{"for a guild no longer allowed", "guilds_not_allowed", false, time.Time{}},
		{"past the deadline", "channels_not_reached", true, time.Now().Add(-time.Hour)},
	} {
		t.Run("makes no request "+tc.label, func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			var guilds []guildFx
			if tc.allowed {
				guilds = []guildFx{g}
			}
			w.health(guilds, tc.deadline)
			if len(w.requestList()) != 0 || w.channelStatus(g) != "active" {
				t.Errorf("%d requests, channel %s", len(w.requestList()), w.channelStatus(g))
			}
			if n := w.jobRow("health_check").count(tc.counter); n != 1 {
				t.Errorf("%s = %d", tc.counter, n)
			}
		})
	}

	t.Run("reads a job as never run, fresh, stale or future-dated", func(t *testing.T) {
		w := newWorld(t)
		ctx := t.Context()
		if got := Freshness(ctx, w.db, bot.JobReminders, time.Now()); got != (JobFreshness{State: Never}) {
			t.Errorf("no run: %+v", got)
		}
		w.succeededRun("reminders", 0)
		// A clock a minute behind the database's still reads it as fresh.
		if got := Freshness(ctx, w.db, bot.JobReminders, time.Now().Add(-time.Minute)); got != (JobFreshness{State: Fresh}) {
			t.Errorf("a minute behind: %+v", got)
		}
		w.exec(`DELETE FROM discord_bot.job_runs`)
		w.succeededRun("reminders", 30)
		if got := Freshness(ctx, w.db, bot.JobReminders, time.Now()); got != (JobFreshness{State: Stale, AgeHours: 30}) {
			t.Errorf("30 hours: %+v", got)
		}
		// A success hours after "now" is not trusted.
		if got := Freshness(ctx, w.db, bot.JobReminders, time.Now().Add(-31*time.Hour)); got != (JobFreshness{State: Future}) {
			t.Errorf("in the future: %+v", got)
		}
	})

	for _, tc := range []struct{ hours, stale int }{{40, 1}, {24, 0}} {
		t.Run("after a reminder run "+strconv.Itoa(tc.hours)+" hours ago, flags the gap", func(t *testing.T) {
			w := newWorld(t)
			g := w.guildInZone()
			w.succeededRun("reminders", tc.hours)
			w.succeededRun("health_check", tc.hours)

			if !w.daily(g) {
				t.Fatalf("the daily jobs failed: %s", w.logged())
			}
			row := w.jobRow("health_check")
			if row.count("reminders_stale") != tc.stale || row.count("reminders_age_hours") != tc.hours {
				t.Errorf("results = %v", row.Results)
			}
		})
	}

	t.Run("limits the claim expiry to a database call, like the rest of the run", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		spy := newSpy(w.db)
		w.db = spy

		if !w.daily(g) {
			t.Fatalf("the daily jobs failed: %s", w.logged())
		}
		if got := spy.expiryDeadline(); got != DatabaseCall {
			t.Errorf("the expiry had %v, want %v", got, DatabaseCall)
		}
	})

	t.Run("runs after the reminders, and a rerun is a duplicate, not a failure", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		if !w.daily(g) {
			t.Fatalf("the daily jobs failed: %s", w.logged())
		}
		got := map[string]string{}
		for _, r := range w.rows(`SELECT job_name, status::text AS status FROM discord_bot.job_runs`) {
			got[r["job_name"].(string)] = r["status"].(string)
		}
		if !reflect.DeepEqual(got, map[string]string{"health_check": "succeeded", "reminders": "succeeded"}) {
			t.Errorf("job runs = %v", got)
		}
		if n := w.jobRow("health_check").count("health_check_never_run"); n != 1 {
			t.Errorf("health_check_never_run = %d", n)
		}
		w.reset()
		if !w.daily(g) || len(w.requestList()) != 0 {
			t.Errorf("a rerun failed or made %d requests", len(w.requestList()))
		}
	})

	t.Run("copies out what the latest reminder run left for a person to look at", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.exec(`INSERT INTO discord_bot.job_runs (job_name, status, finished_at, results) VALUES ('reminders', 'succeeded', now(), '{"deferred_cap": 4, "threads_missing": 0, "sent": 9}')`)

		w.health([]guildFx{g}, time.Time{})

		row := w.jobRow("health_check")
		if row.count("reminders_deferred_cap") != 4 || row.count("reminders_threads_missing") != 0 || row.count("reminders_sent") != 0 {
			t.Errorf("results = %v", row.Results)
		}
		if !strings.Contains(w.logged(), "deferred_cap 4") {
			t.Errorf("log = %q", w.logged())
		}
	})

	t.Run("is left for the next cron when out of time", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		base := time.Now()
		reads := 0
		clock := func() time.Time {
			reads++
			if reads == 1 {
				return base
			}
			return base.Add(41 * time.Second)
		}

		ok := RunDailyJobs(t.Context(), DailyDeps{DB: w.db, Client: w.client(), AllowedGuilds: allowed(g), Now: clock, Log: w.log})

		if !ok || len(w.requestList()) != 0 || !strings.Contains(w.logged(), "out of time") {
			t.Errorf("ok = %v, %d requests, log %q", ok, len(w.requestList()), w.logged())
		}
		var health int
		if err := w.b.Admin.QueryRow(t.Context(), `SELECT count(*) FROM discord_bot.job_runs WHERE job_name = 'health_check'`).Scan(&health); err != nil || health != 0 {
			t.Errorf("health check runs = %d (%v), want none", health, err)
		}
	})

	t.Run("a daily run fails, and says so, when a job does", func(t *testing.T) {
		w := newWorld(t)
		g := w.guildInZone()
		w.eventsDueIn(g, 3)
		w.gate = unavailable503

		if w.daily(g) {
			t.Error("a failed reminder run was reported as success")
		}
		if !strings.Contains(w.logged(), "Reminder run failed: discord_api:503") {
			t.Errorf("log = %q", w.logged())
		}
	})
}

// deadlineSpy is a DB that remembers the limit of the call that expires interaction
// claims. Every copy WithDeadline makes writes to the same state.
type deadlineSpy struct {
	DB
	limit time.Duration
	state *spyState
}

type spyState struct {
	mu     sync.Mutex
	expiry time.Duration
}

func newSpy(db DB) *deadlineSpy { return &deadlineSpy{DB: db, state: &spyState{}} }

func (s *deadlineSpy) WithDeadline(d time.Duration) DB {
	return &deadlineSpy{DB: s.DB.WithDeadline(d), limit: d, state: s.state}
}

func (s *deadlineSpy) ExpireInteractionClaims(ctx context.Context) (int64, error) {
	s.state.mu.Lock()
	s.state.expiry = s.limit
	s.state.mu.Unlock()
	return s.DB.ExpireInteractionClaims(ctx)
}

func (s *deadlineSpy) expiryDeadline() time.Duration {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return s.state.expiry
}
