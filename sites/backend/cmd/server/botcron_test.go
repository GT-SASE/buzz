package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/reminders"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The bot's cron route: its refusals and its deployment settings, and an authorized call
// from the handler down to the schema. The run itself is in internal/bot/reminders.
// ports: sites/discord-bot/src/reminders/cron-endpoint.test.ts and the cron endpoint
// cases of sites/discord-bot/test/db/reminder-run.test.ts.

var botSecret = strings.Repeat("c", 40)

// discordStub is a Discord that takes every message and has the channels as the test says.
type discordStub struct {
	mu       sync.Mutex
	requests []string
	posts    []string
	channels map[string]map[string]any
	// refuse is answered to every request while set.
	refuse int
	// onPost runs when a message arrives, before it is answered.
	onPost func()
}

func (d *discordStub) RoundTrip(r *http.Request) (*http.Response, error) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v10")
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, r.Method+" "+path)
	respond := func(status int, body any) (*http.Response, error) {
		encoded, _ := json.Marshal(body)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(encoded))}, nil
	}
	if d.refuse != 0 {
		return respond(d.refuse, map[string]int{"code": 0})
	}
	if r.Method == http.MethodPost {
		if d.onPost != nil {
			d.onPost()
		}
		d.posts = append(d.posts, strings.Split(path, "/")[2])
		return respond(http.StatusOK, map[string]string{"id": testsupport.FakeID()})
	}
	id := strings.Split(path, "/")[2]
	if channel, ok := d.channels[id]; ok {
		return respond(http.StatusOK, channel)
	}
	return respond(http.StatusOK, map[string]any{"id": id, "type": 15, "guild_id": "0"})
}

func (d *discordStub) count() (requests, posts int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.requests), len(d.posts)
}

// botRig is a bot database with a guild that has a task due in two days, and the cron
// route mounted over it with a Discord stub.
type botRig struct {
	b        *testdb.Bot
	store    *bot.Store
	stub     *discordStub
	mux      *http.ServeMux
	threadID string
	guildID  string
}

func newBotRig(t *testing.T) *botRig {
	t.Helper()
	b := testdb.NewBot(t)
	store, err := bot.Open(t.Context(), b.BotURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	ctx := t.Context()
	guildID, officer, admin, channelID, threadID := testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID(), testsupport.FakeID()
	if _, err := store.ApplyRoleBindings(ctx, bot.RoleBindings{GuildID: guildID, ActorID: testsupport.FakeID(), OfficerRoleID: officer, AdminRoleID: admin}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyConfigChange(ctx, bot.ConfigChangeInput{GuildID: guildID, ActorID: testsupport.FakeID(), ExpectedVersion: 1, AddChannelIDs: []string{channelID}}); err != nil {
		t.Fatal(err)
	}
	var eventID string
	if err := b.Admin.QueryRow(ctx, `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, thread_id, thread_status)
		VALUES ($1, $2, 'General meeting', '2030-01-15', $3, $4, 'active') RETURNING id`, guildID, channelID, testsupport.FakeID(), threadID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	due := reminders.SlotStart(time.Now()).AddDate(0, 0, 2).Format(time.DateOnly)
	if _, err := b.Admin.Exec(ctx, `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by) VALUES ($1, $2, $3, 'Book the room', $4, $5)`,
		eventID, guildID, testsupport.FakeID(), due, testsupport.FakeID()); err != nil {
		t.Fatal(err)
	}
	stub := &discordStub{channels: map[string]map[string]any{
		channelID: {"id": channelID, "type": 15, "guild_id": guildID},
		threadID:  {"id": threadID, "type": 11, "guild_id": guildID, "parent_id": channelID},
	}}
	t.Setenv("DISCORD_BOT_TOKEN", "unit-test-token")
	t.Setenv("DISCORD_APP_ID", testsupport.FakeID())
	t.Setenv("ALLOWED_GUILD_IDS", guildID)
	mux := http.NewServeMux()
	mountBotCron(mux, store, botSecret, &http.Client{Transport: stub})
	return &botRig{b: b, store: store, stub: stub, mux: mux, threadID: threadID, guildID: guildID}
}

func callBot(mux http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, target, http.NoBody)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func bearer(secret string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + secret}
}

func TestBotCronRefusesBeforeAnyDatabaseOrDiscordCall(t *testing.T) {
	rig := newBotRig(t)
	refused := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != "unauthorized" {
			t.Errorf("answered %d %q, want 401 unauthorized", rec.Code, rec.Body.String())
		}
		if requests, _ := rig.stub.count(); requests != 0 {
			t.Errorf("%d Discord requests were made", requests)
		}
	}

	// A secret that is unset or short refuses everything, whatever the header says.
	for _, secret := range []string{"", strings.Repeat("c", 31)} {
		mux := http.NewServeMux()
		mountBotCron(mux, rig.store, secret, &http.Client{Transport: rig.stub})
		refused(callBot(mux, http.MethodGet, remindersPath, bearer("undefined")))
		refused(callBot(mux, http.MethodGet, remindersPath, bearer(secret)))
	}

	// A wrong secret, spoofed cron headers, and the secret in the query string.
	refused(callBot(rig.mux, http.MethodGet, remindersPath, bearer(strings.Repeat("d", 40))))
	refused(callBot(rig.mux, http.MethodGet, remindersPath, map[string]string{"x-vercel-cron": "1", "User-Agent": "vercel-cron/1.0"}))
	refused(callBot(rig.mux, http.MethodGet, remindersPath+"?secret="+botSecret, nil))
	refused(callBot(rig.mux, http.MethodGet, remindersPath+"?authorization=Bearer%20"+botSecret, nil))
	// The bare secret is not the header's value.
	refused(callBot(rig.mux, http.MethodGet, remindersPath, map[string]string{"Authorization": botSecret}))

	// HEAD is refused as GET is, since a GET pattern serves it (as the Next route does).
	refused(callBot(rig.mux, http.MethodHead, remindersPath, nil))
	refused(callBot(rig.mux, http.MethodHead, remindersPath, bearer(strings.Repeat("d", 40))))

	// GET and nothing else.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if rec := callBot(rig.mux, method, remindersPath, bearer(botSecret)); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d, want 405", method, rec.Code)
		}
	}
	if requests, _ := rig.stub.count(); requests != 0 {
		t.Errorf("%d Discord requests were made by refused calls", requests)
	}
}

func TestBotCronAnswersHEADAsItDoesGET(t *testing.T) {
	// The Next route handles HEAD with its GET, and so does a GET pattern here: a call that
	// has the secret runs the job, whichever of the two it is.
	rig := newBotRig(t)

	rec := callBot(rig.mux, http.MethodHead, remindersPath, bearer(botSecret))

	if rec.Code != http.StatusOK {
		t.Errorf("answered %d, want 200", rec.Code)
	}
	if _, posts := rig.stub.count(); posts != 1 {
		t.Errorf("%d messages sent, want the run to have happened", posts)
	}
}

func TestBotCronFinishesWhenTheClientHangsUpMidRun(t *testing.T) {
	// The request is cancelled as the first message goes out, as a platform that cut the
	// connection would: the send worked, so it must be marked, or the next run sends it
	// again with a ping, and the run's row must be closed, or the lock holds for minutes.
	rig := newBotRig(t)
	hungUp, hangUp := context.WithCancel(context.Background())
	rig.stub.onPost = hangUp

	req := httptest.NewRequestWithContext(hungUp, http.MethodGet, remindersPath, http.NoBody)
	req.Header.Set("Authorization", "Bearer "+botSecret)
	rec := httptest.NewRecorder()
	rig.mux.ServeHTTP(rec, req)

	rows, err := rig.b.Admin.Query(t.Context(), `SELECT state::text FROM discord_bot.reminder_log`)
	if err != nil {
		t.Fatal(err)
	}
	states, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(states, []string{"sent"}) {
		t.Errorf("reminder log = %v, want the one sent and marked", states)
	}
	var running int
	if err := rig.b.Admin.QueryRow(t.Context(), `SELECT count(*)::int FROM discord_bot.job_runs WHERE status = 'running'`).Scan(&running); err != nil || running != 0 {
		t.Errorf("%d runs still open (%v), want every run closed", running, err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("answered %d", rec.Code)
	}
}

func TestBotCronReturnsAFixedBody(t *testing.T) {
	for _, locked := range []bool{true, false} {
		name := "after a real run"
		if locked {
			name = "when another run holds the lock"
		}
		t.Run(name, func(t *testing.T) {
			rig := newBotRig(t)
			if locked {
				if _, err := rig.b.Admin.Exec(t.Context(), `INSERT INTO discord_bot.job_runs (job_name) VALUES ('reminders'), ('health_check')`); err != nil {
					t.Fatal(err)
				}
			}

			rec := callBot(rig.mux, http.MethodGet, remindersPath, bearer(botSecret))

			if rec.Code != http.StatusOK || rec.Body.String() != "ok" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("answered %d %q (%q)", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
			}
			_, posts := rig.stub.count()
			if want := map[bool]int{true: 0, false: 1}[locked]; posts != want {
				t.Errorf("%d messages sent, want %d", posts, want)
			}
		})
	}
}

func TestBotCronGivesAFixedFiveHundredAndNoDetailWhenTheDatabaseFails(t *testing.T) {
	rig := newBotRig(t)
	// A pool to a server nobody listens on: every statement fails as unavailable.
	broken, err := bot.Open(t.Context(), "postgres://bot_app:x@127.0.0.1:1/x?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broken.Close)
	mux := http.NewServeMux()
	mountBotCron(mux, broken, botSecret, &http.Client{Transport: rig.stub})

	rec := callBot(mux, http.MethodGet, remindersPath, bearer(botSecret))

	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error" {
		t.Errorf("answered %d %q, want a fixed 500", rec.Code, rec.Body.String())
	}
	if requests, _ := rig.stub.count(); requests != 0 {
		t.Errorf("%d Discord requests were made with no database", requests)
	}

	// No database configured at all: the same.
	none := http.NewServeMux()
	mountBotCron(none, nil, botSecret, nil)
	if rec := callBot(none, http.MethodGet, remindersPath, bearer(botSecret)); rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error" {
		t.Errorf("with no store: %d %q", rec.Code, rec.Body.String())
	}
}

func TestTheBotCronRouteIsOnTheLiveMuxAndNotUnderRPC(t *testing.T) {
	// The RPC mux, and with it the shadow stack that is served from it, has no cron.
	if rec := callBot(rpcServer(t, testSecret), http.MethodGet, remindersPath, bearer(botSecret)); rec.Code != http.StatusNotFound {
		t.Errorf("the RPC mux answered %d, want 404", rec.Code)
	}
	if rec := callBot(rpcServer(t, testSecret), http.MethodGet, "/rpc"+remindersPath, map[string]string{"x-buzz-internal": testSecret}); rec.Code != http.StatusNotFound {
		t.Errorf("under /rpc: %d, want 404", rec.Code)
	}
}

func TestBotCronDoesNotRememberARefusedTokenFromAnEarlierRun(t *testing.T) {
	rig := newBotRig(t)
	rig.stub.mu.Lock()
	rig.stub.refuse = http.StatusUnauthorized
	rig.stub.mu.Unlock()
	callBot(rig.mux, http.MethodGet, remindersPath, bearer(botSecret))
	if requests, _ := rig.stub.count(); requests != 1 {
		t.Fatalf("%d requests with a refused token, want 1", requests)
	}

	rig.stub.mu.Lock()
	rig.stub.refuse = 0
	rig.stub.mu.Unlock()
	if _, err := rig.b.Admin.Exec(t.Context(), `UPDATE discord_bot.reminder_log SET claimed_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	// The failed run left its row finished, so a second run starts.
	callBot(rig.mux, http.MethodGet, remindersPath, bearer(botSecret))
	if _, posts := rig.stub.count(); posts != 1 {
		t.Errorf("%d messages sent by the next run, want 1", posts)
	}
}

func TestBotCronChecksTheForumAgainJustBeforeItSends(t *testing.T) {
	// The forum is removed after the run reads the task, while it looks up the thread.
	rig := newBotRig(t)
	hook := &removeForumOnLookup{inner: rig.stub, db: rig.b, guildID: rig.guildID}
	mux := http.NewServeMux()
	mountBotCron(mux, rig.store, botSecret, &http.Client{Transport: hook})

	callBot(mux, http.MethodGet, remindersPath, bearer(botSecret))

	if requests, posts := rig.stub.count(); requests == 0 || posts != 0 {
		t.Errorf("%d requests and %d messages, want it to have looked and not posted", requests, posts)
	}
}

// removeForumOnLookup removes the guild's forum from the managed list at the first GET
// the run makes.
type removeForumOnLookup struct {
	inner   *discordStub
	db      *testdb.Bot
	guildID string
	once    sync.Once
}

func (h *removeForumOnLookup) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost {
		h.once.Do(func() {
			_, _ = h.db.Admin.Exec(r.Context(), `UPDATE discord_bot.managed_channels SET status = 'removed' WHERE guild_id = $1`, h.guildID)
		})
	}
	return h.inner.RoundTrip(r)
}

// The deployment settings: where the cron is scheduled, and the time the function has.
func TestBotCronDeploymentSettings(t *testing.T) {
	const recoveryHour = reminders.SlotStartHourUTC + 2
	// The repo's vercel.toml lists each cron as a `[[crons]]` table with a path and a
	// schedule, as the TypeScript test reads it (Bun.TOML.parse). The module has no
	// TOML parser, and the file's one shape is read here exactly: a cron written any
	// other way is not found, and the test fails for want of its schedule.
	raw, err := os.ReadFile("../../../../vercel.toml")
	if err != nil {
		t.Fatal(err)
	}
	var crons []struct{ Path, Schedule string }
	for _, m := range regexp.MustCompile(`(?m)^\[\[crons\]\]\r?\npath = "([^"]+)"\r?\nschedule = "([^"]+)"`).FindAllSubmatch(raw, -1) {
		crons = append(crons, struct{ Path, Schedule string }{string(m[1]), string(m[2])})
	}

	t.Run("schedules a morning run and a recovery run of this endpoint", func(t *testing.T) {
		var got []string
		for _, c := range crons {
			if c.Path == remindersPath {
				got = append(got, c.Schedule)
			}
		}
		want := []string{"0 " + strconv.Itoa(reminders.SlotStartHourUTC) + " * * *", "0 " + strconv.Itoa(recoveryHour) + " * * *"}
		if !slices.Equal(got, want) {
			t.Errorf("schedules = %v, want %v", got, want)
		}
	})

	t.Run("rewrites the path to this service, ahead of the catch-all", func(t *testing.T) {
		// The rewrites are read in order, as Vercel picks the first match.
		var sources []string
		for _, m := range regexp.MustCompile(`(?m)^\[\[rewrites\]\]\r?\nsource = "([^"]+)"\r?\ndestination = \{ service = "([^"]+)" \}`).FindAllSubmatch(raw, -1) {
			sources = append(sources, string(m[1])+" "+string(m[2]))
		}
		rewrite := slices.Index(sources, remindersPath+" backend")
		catchAll := slices.Index(sources, "/(.*) frontend")
		if rewrite < 0 || catchAll < 0 || rewrite > catchAll {
			t.Errorf("rewrites = %v, want %s sent to the backend before the catch-all", sources, remindersPath)
		}
	})

	t.Run("keeps the web routes at the time limit the code is built for", func(t *testing.T) {
		for _, route := range []string{"../../../web/src/app/api/cron/discord-reminders/route.ts", "../../../web/src/app/api/discord/interactions/route.ts"} {
			text, err := os.ReadFile(route) //nolint:gosec // G304: a fixed path of this repository.
			if err != nil {
				t.Fatal(err)
			}
			match := regexp.MustCompile(`export const maxDuration = (\d+);`).FindSubmatch(text)
			seconds := 0
			if match != nil {
				seconds, _ = strconv.Atoi(string(match[1]))
			}
			if match == nil || time.Duration(seconds)*time.Second != reminders.FunctionMax {
				t.Errorf("%s has maxDuration %q, want %v", route, match, reminders.FunctionMax)
			}
		}
	})

	t.Run("leaves time for a morning run's claims to go stale before the recovery run", func(t *testing.T) {
		// Hobby fires anywhere in the hour, so the morning run may start at 15:59 and the
		// recovery run at 17:00.
		if gap := time.Duration(recoveryHour-reminders.SlotStartHourUTC-1) * time.Hour; gap < reminders.FunctionMax+reminders.StaleClaim {
			t.Errorf("gap %v is shorter than a run and its claims' staleness", gap)
		}
	})
}
