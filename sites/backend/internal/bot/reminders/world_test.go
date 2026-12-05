package reminders

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// A bot database and a Discord stand-in at the HTTP transport, for the run tests. The
// run itself is real, so the database's own statements decide every claim and only the
// network is mocked. Ports of sites/discord-bot/test/db/reminder-world.ts.

const discordAPI = "/api/v10"

// sent is a message the stand-in took.
type sent struct {
	ThreadID, Content string
	Users, Roles      []string
	Parse             []string
	Flags             int
	Buttons           []string
}

type request struct{ Method, Path string }

// guildFx is a guild set up the way the bot does it: all six roles bound and one managed
// forum.
type guildFx struct {
	GuildID, OfficerRoleID, AdminRoleID, EboardRoleID, EventsCommitteeRoleID string
	TreasuryRoleID, MarketingRoleID, ChannelID                               string
}

type world struct {
	t     *testing.T
	b     *testdb.Bot
	store *bot.Store
	// db is what the runs get. A test wraps it to watch or fail a call.
	db DB

	// gate lets a test refuse or react to one Discord request. Nil answers none.
	gate func(method, path string, message *sent) *http.Response

	mu       sync.Mutex
	requests []request
	sent     []sent
	// channels is what a GET of each forum and thread returns.
	channels map[string]map[string]any
	logLines []string
}

// TestMain sets the Discord environment once: a test cannot call t.Setenv and run in
// parallel, and these two values are the same for every test, whose Discord is a stand-in.
func TestMain(m *testing.M) {
	for name, value := range map[string]string{"DISCORD_BOT_TOKEN": "unit-test-token", "DISCORD_APP_ID": testsupport.FakeID()} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func newWorld(t *testing.T) *world {
	t.Helper()
	testdb.Parallel(t)
	b := testdb.NewBot(t)
	store, err := bot.Open(t.Context(), b.BotURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return &world{t: t, b: b, store: store, db: Store{Store: store}, channels: map[string]map[string]any{}}
}

// reopen is a new connection pool to the database, for a run that follows one that
// closed its own.
func (w *world) reopen() {
	w.t.Helper()
	store, err := bot.Open(w.t.Context(), w.b.BotURL)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(store.Close)
	w.store, w.db = store, Store{Store: store}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(status int, body any) *http.Response {
	encoded, _ := json.Marshal(body)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(encoded))}
}

var threadPath = regexp.MustCompile(`^/channels/([0-9]+)`)

func (w *world) serve(r *http.Request) (*http.Response, error) {
	path := strings.TrimPrefix(r.URL.Path, discordAPI)
	id := ""
	if m := threadPath.FindStringSubmatch(path); m != nil {
		id = m[1]
	}
	var message *sent
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		testsupport.ExpectInert(w.t, body)
		if r.Method == http.MethodPost {
			var wire struct {
				Content         string `json:"content"`
				AllowedMentions struct {
					Parse []string `json:"parse"`
					Users []string `json:"users"`
					Roles []string `json:"roles"`
				} `json:"allowed_mentions"`
				Flags      *int `json:"flags"`
				Components []struct {
					Components []struct {
						CustomID string `json:"custom_id"`
					} `json:"components"`
				} `json:"components"`
			}
			if err := json.Unmarshal(body, &wire); err != nil || wire.Flags == nil {
				w.t.Errorf("a reminder must set its flags: %v", err)
				wire.Flags = new(int)
			}
			message = &sent{ThreadID: id, Content: wire.Content, Users: wire.AllowedMentions.Users, Roles: wire.AllowedMentions.Roles, Parse: wire.AllowedMentions.Parse, Flags: *wire.Flags}
			for _, row := range wire.Components {
				for _, c := range row.Components {
					message.Buttons = append(message.Buttons, c.CustomID)
				}
			}
		}
	}
	w.mu.Lock()
	w.requests = append(w.requests, request{r.Method, path})
	gate := w.gate
	w.mu.Unlock()
	if gate != nil {
		if answer := gate(r.Method, path, message); answer != nil {
			return answer, nil
		}
	}
	if message != nil {
		w.mu.Lock()
		w.sent = append(w.sent, *message)
		w.mu.Unlock()
		return jsonResponse(http.StatusOK, map[string]string{"id": testsupport.FakeID()}), nil
	}
	w.mu.Lock()
	channel, ok := w.channels[id]
	w.mu.Unlock()
	if !ok {
		channel = map[string]any{"id": id, "type": 15, "guild_id": "0"}
	}
	return jsonResponse(http.StatusOK, channel), nil
}

// client is a Discord client for one run: a new one each time, never kept.
func (w *world) client() client.Client {
	w.t.Helper()
	c, err := client.New(client.Options{
		Check:      ManagedCheck{DB: w.db},
		HTTPClient: &http.Client{Transport: roundTrip(w.serve)},
		Sleep:      func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

func (w *world) log(line string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.logLines = append(w.logLines, line)
}

func (w *world) logged() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.logLines, "\n")
}

func (w *world) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.requests, w.sent = nil, nil
}

// posts are the requests that were POSTs.
func (w *world) posts() []request {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []request
	for _, r := range w.requests {
		if r.Method == http.MethodPost {
			out = append(out, r)
		}
	}
	return out
}

func (w *world) sentMessages() []sent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]sent(nil), w.sent...)
}

func (w *world) requestList() []request {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]request(nil), w.requests...)
}

type runOpts struct {
	Now    func() time.Time
	Limits Limits
}

func allowed(guilds ...guildFx) map[string]struct{} {
	out := map[string]struct{}{}
	for _, g := range guilds {
		out[g.GuildID] = struct{}{}
	}
	return out
}

func (w *world) run(guilds []guildFx, opts ...runOpts) RunResult {
	w.t.Helper()
	var o runOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return RunReminders(w.t.Context(), RunDeps{DB: w.db, Client: w.client(), AllowedGuilds: allowed(guilds...), Log: w.log, Now: o.Now, Limits: o.Limits})
}

// exec runs setup SQL as the superuser.
func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.b.Admin.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// rows runs SQL as the superuser and returns the rows by column name.
func (w *world) rows(sql string, args ...any) []map[string]any {
	w.t.Helper()
	r, err := w.b.Admin.Query(w.t.Context(), sql, args...)
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	out, err := pgx.CollectRows(r, pgx.RowToMap)
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (w *world) text(sql string, args ...any) string {
	w.t.Helper()
	var s string
	if err := w.b.Admin.QueryRow(w.t.Context(), sql, args...).Scan(&s); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// guildInZone is a guild in this zone, UTC unless told, so test dates and "today" agree.
func (w *world) guildInZone(timezone ...string) guildFx {
	w.t.Helper()
	g := guildFx{
		GuildID: testsupport.FakeID(), OfficerRoleID: testsupport.FakeID(), AdminRoleID: testsupport.FakeID(), EboardRoleID: testsupport.FakeID(),
		EventsCommitteeRoleID: testsupport.FakeID(), TreasuryRoleID: testsupport.FakeID(), MarketingRoleID: testsupport.FakeID(), ChannelID: testsupport.FakeID(),
	}
	ctx := w.t.Context()
	if _, err := w.store.ApplyRoleBindings(ctx, bot.RoleBindings{
		GuildID: g.GuildID, ActorID: testsupport.FakeID(), OfficerRoleID: g.OfficerRoleID, AdminRoleID: g.AdminRoleID,
		EboardRoleID: &g.EboardRoleID, EventsCommitteeRoleID: &g.EventsCommitteeRoleID, TreasuryRoleID: &g.TreasuryRoleID, MarketingRoleID: &g.MarketingRoleID,
	}); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.store.ApplyConfigChange(ctx, bot.ConfigChangeInput{GuildID: g.GuildID, ActorID: testsupport.FakeID(), ExpectedVersion: 1, AddChannelIDs: []string{g.ChannelID}}); err != nil {
		w.t.Fatal(err)
	}
	zone := "UTC"
	if len(timezone) > 0 {
		zone = timezone[0]
	}
	w.exec(`UPDATE discord_bot.guild_config SET timezone = $2 WHERE guild_id = $1`, g.GuildID, zone)
	w.mu.Lock()
	w.channels[g.ChannelID] = map[string]any{"id": g.ChannelID, "type": 15, "guild_id": g.GuildID}
	w.mu.Unlock()
	return g
}

// addThread is a thread under the guild's forum, as Discord will describe it.
func (w *world) addThread(g guildFx) string {
	id := testsupport.FakeID()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.channels[id] = map[string]any{"id": id, "type": 11, "guild_id": g.GuildID, "parent_id": g.ChannelID}
	return id
}

// eventFx is an event with a post.
type eventFx struct{ ID, ThreadID string }

var stepKindsInDB = []string{"budget_sheet", "engage_post", "engage_picture", "budget_approved", "slides", "food_pickup"}

// event inserts a live event with a post, and a step of every kind, on this date.
func (w *world) event(g guildFx, name, date string) eventFx {
	w.t.Helper()
	threadID := w.addThread(g)
	var id string
	err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events (guild_id, channel_id, name, event_date, created_by, thread_id, thread_status)
		VALUES ($1, $2, $3, $4, $5, $6, 'active') RETURNING id`, g.GuildID, g.ChannelID, name, date, testsupport.FakeID(), threadID).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`INSERT INTO discord_bot.event_steps (event_id, guild_id, kind) SELECT $1, $2, unnest($3::text[])::discord_bot.event_step_kind`, id, g.GuildID, stepKindsInDB)
	return eventFx{ID: id, ThreadID: threadID}
}

// finishEventSteps marks every workflow step of an event done, so the event's own
// reminders have nothing to say: for tests about task reminders.
func (w *world) finishEventSteps(eventID string) {
	w.exec(`UPDATE discord_bot.event_steps SET status = 'done', completed_at = now(), completed_by = $2 WHERE event_id = $1`, eventID, testsupport.FakeID())
}

// task inserts an open task.
func (w *world) task(g guildFx, eventID, due, description, assignee string) string {
	w.t.Helper()
	var id string
	err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, eventID, g.GuildID, assignee, description, due, testsupport.FakeID()).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// dateOffset is days from the date a run plans for in a UTC guild: that of its slot's start.
func dateOffset(days int) string {
	return SlotStart(time.Now()).AddDate(0, 0, days).Format(time.DateOnly)
}

type jobRowFx struct {
	Status  string
	Results map[string]any
	Error   *string
}

func (w *world) jobRow(name ...string) jobRowFx {
	w.t.Helper()
	job := "reminders"
	if len(name) > 0 {
		job = name[0]
	}
	var row jobRowFx
	var results []byte
	err := w.b.Admin.QueryRow(w.t.Context(), `SELECT status::text, results, error FROM discord_bot.job_runs WHERE job_name = $1 ORDER BY started_at DESC LIMIT 1`, job).Scan(&row.Status, &results, &row.Error)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := json.Unmarshal(results, &row.Results); err != nil {
		w.t.Fatal(err)
	}
	return row
}

// count is a number in a run's results, 0 if the run recorded none under the name.
func (r jobRowFx) count(key string) int {
	v, _ := r.Results[key].(float64)
	return int(v)
}
