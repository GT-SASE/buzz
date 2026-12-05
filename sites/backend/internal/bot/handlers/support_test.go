package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The tests here run the real router over a real Postgres, built from
// the bot's migrations and reached as bot_app, as the bot reaches it. Discord is a fake:
// it records the edits to the original reply, refuses every other way of posting, and
// fails the reads a test tells it to. Each test skips without TEST_DATABASE_URL.
//
// ports: sites/discord-bot/test/support/interactions.ts and test/db/handler-db.ts.

type obj = map[string]any

var (
	guildID      = testsupport.FakeID()
	appID        = testsupport.FakeID()
	memberID     = testsupport.FakeID()
	officerRole  = testsupport.FakeID()
	adminRole    = testsupport.FakeID()
	signer       = testsupport.NewSigner()
	signedAtMs   = int64(1_700_000_000) * 1000
	wantNotReady = "This server hasn't been set up yet. An administrator can run /setup."
)

const (
	administratorBit = "8"
	maybeSaved       = "Something went wrong and this may or may not have been saved. Check before trying again."
	ephemeralFlags   = float64(discord.MessageFlagEphemeral | discord.MessageFlagSuppressEmbeds)
)

func member(id string, roles []string, permissions string) obj {
	if roles == nil {
		roles = []string{}
	}
	return obj{"user": obj{"id": id}, "roles": roles, "permissions": permissions}
}

var (
	administrator = member(memberID, nil, administratorBit)
	adminMember   = member(memberID, []string{adminRole}, "0")
	officer       = member(memberID, []string{officerRole}, "0")
	plainMember   = member(memberID, nil, "0")
)

func base(fields obj) obj {
	payload := obj{
		"id":                             testsupport.FakeID(),
		"token":                          "test-interaction-token",
		"application_id":                 appID,
		"guild_id":                       guildID,
		"channel":                        obj{"id": testsupport.FakeID(), "type": 0},
		"context":                        discord.ContextGuild,
		"authorizing_integration_owners": obj{"0": guildID},
		"member":                         administrator,
	}
	maps.Copy(payload, fields)
	return payload
}

func with(data, extra obj) obj {
	out := obj{}
	maps.Copy(out, data)
	maps.Copy(out, extra)
	return out
}

func commandPayload(name string, fields, data obj) obj {
	return base(with(obj{
		"type": discord.InteractionApplicationCommand,
		"data": with(obj{"type": discord.CommandTypeChatInput, "name": name}, data),
	}, fields))
}

func componentPayload(customID any, fields, data obj) obj {
	return base(with(obj{
		"type":    discord.InteractionMessageComponent,
		"message": obj{"id": testsupport.FakeID(), "flags": discord.MessageFlagEphemeral},
		"data":    with(obj{"custom_id": customID, "component_type": discord.ComponentButton}, data),
	}, fields))
}

func modalPayload(customID any, fields obj) obj {
	return base(with(obj{
		"type": discord.InteractionModalSubmit,
		"data": obj{"custom_id": customID},
	}, fields))
}

func autocompletePayload(name string, typed any, fields obj) obj {
	return base(with(obj{
		"type": discord.InteractionApplicationCommandAutocomplete,
		"data": obj{
			"type": discord.CommandTypeChatInput, "name": name,
			"options": []any{obj{"name": "event", "type": discord.OptionString, "value": typed, "focused": true}},
		},
	}, fields))
}

// statementCounter counts the statements the bot's pool sends.
type statementCounter struct{ n atomic.Int64 }

func (c *statementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (*statementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// world is one test's database, Discord and dependencies.
type world struct {
	t       *testing.T
	b       *testdb.Bot
	store   *bot.Store
	sent    *statementCounter
	discord *fakeDiscord
	logs    *syncBuffer
	deps    Dependencies
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newWorld(t *testing.T, discordData fakeData) *world {
	t.Helper()
	testdb.Parallel(t)
	return buildWorld(t, discordData)
}

// buildWorld is newWorld for a test that cannot run in parallel, which sets the
// environment.
func buildWorld(t *testing.T, discordData fakeData) *world {
	t.Helper()
	b := testdb.NewBot(t)
	cfg, err := pgxpool.ParseConfig(b.BotURL)
	if err != nil {
		t.Fatal(err)
	}
	counter := &statementCounter{}
	cfg.ConnConfig.Tracer = counter
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	store := bot.NewStore(pool)
	fake := &fakeDiscord{t: t, data: discordData}
	logs := &syncBuffer{}
	w := &world{t: t, b: b, store: store, sent: counter, discord: fake, logs: logs}
	w.deps = Dependencies{
		DB:       func() (*bot.Store, error) { return store, nil },
		FinishDB: func() (*bot.Store, error) { return store, nil },
		Discord:  func() (client.Client, error) { return fake, nil },
		Log:      slog.New(slog.NewJSONHandler(logs, nil)),
	}
	return w
}

// fakeData is what the fake Discord reports. A "fail" flag makes that read fail.
type fakeData struct {
	roles          []discord.GuildRole
	rolesFail      bool
	channels       []discord.GuildChannel
	channelsFail   bool
	botRoleIDs     []string
	botRoleIDsFail bool
}

type edit struct {
	Content         string `json:"content"`
	Components      []any  `json:"components"`
	Flags           int    `json:"flags"`
	AllowedMentions obj    `json:"allowed_mentions"`
	raw             string
}

var errNoPost = errors.New("this route must not post to a channel")

// refuseAll refuses every way of reaching Discord, so a fake overrides only what it allows.
type refuseAll struct{}

func (refuseAll) SendMessage(context.Context, client.SendTarget, discord.Body[discord.ChannelMessage]) (client.Resource, error) {
	return client.Resource{}, errNoPost
}

func (refuseAll) EditMessage(context.Context, client.SendTarget, string, discord.Body[discord.MessageEdit]) (client.Resource, error) {
	return client.Resource{}, errNoPost
}
func (refuseAll) ReopenThread(context.Context, client.ThreadTarget) error { return errNoPost }
func (refuseAll) GetChannel(context.Context, string, string) (client.Channel, error) {
	return client.Channel{}, errNoPost
}

func (refuseAll) CreateThread(context.Context, client.ChannelTarget, discord.Body[discord.ThreadCreate]) (client.ForumPost, error) {
	return client.ForumPost{}, errNoPost
}

func (refuseAll) ReplyToInteraction(context.Context, discord.VerifiedInteraction, discord.Body[discord.CheckedResponse]) error {
	return errNoPost
}

func (refuseAll) EditInteractionReply(context.Context, discord.VerifiedInteraction, discord.Body[discord.MessageEdit]) (client.Resource, error) {
	return client.Resource{}, errNoPost
}

func (refuseAll) SendFollowUp(context.Context, discord.VerifiedInteraction, discord.Body[discord.FollowUp]) (client.Resource, error) {
	return client.Resource{}, errNoPost
}

func (refuseAll) RespondEphemerally(context.Context, discord.VerifiedInteraction, discord.Body[discord.DirectResponse]) error {
	return errNoPost
}

func (refuseAll) EditEphemeralReply(context.Context, discord.VerifiedInteraction, discord.Body[discord.MessageEdit]) (client.Resource, error) {
	return client.Resource{}, errNoPost
}

func (refuseAll) GetGuildRoles(context.Context, string) ([]discord.GuildRole, error) {
	return nil, errNoPost
}

func (refuseAll) GetGuildChannels(context.Context, string) ([]discord.GuildChannel, error) {
	return nil, errNoPost
}

func (refuseAll) GetGuildChannel(context.Context, string, string) (discord.GuildChannel, error) {
	return discord.GuildChannel{}, errNoPost
}

func (refuseAll) DescribeChannel(context.Context, string) (client.ChannelSummary, error) {
	return client.ChannelSummary{}, errNoPost
}

func (refuseAll) GetGuildMemberRoleIDs(context.Context, string, string) ([]string, error) {
	return nil, errNoPost
}

// fakeDiscord records edits to the original reply, and refuses every way of posting
// elsewhere.
type fakeDiscord struct {
	refuseAll
	t     *testing.T
	data  fakeData
	mu    sync.Mutex
	edits []edit
	// editError, when set, is what every edit answers.
	editError error
}

func (f *fakeDiscord) EditEphemeralReply(_ context.Context, _ discord.VerifiedInteraction, body discord.Body[discord.MessageEdit]) (client.Resource, error) {
	testsupport.ExpectInert(f.t, body.JSON())
	if f.editError != nil {
		return client.Resource{}, f.editError
	}
	var e edit
	if err := json.Unmarshal(body.JSON(), &e); err != nil {
		f.t.Fatalf("an edit that is not JSON: %v", err)
	}
	e.raw = string(body.JSON())
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits = append(f.edits, e)
	return client.Resource{ID: testsupport.FakeID()}, nil
}

func (f *fakeDiscord) GetGuildRoles(context.Context, string) ([]discord.GuildRole, error) {
	if f.data.rolesFail {
		return nil, errors.New("discord failure")
	}
	return f.data.roles, nil
}

func (f *fakeDiscord) GetGuildChannels(context.Context, string) ([]discord.GuildChannel, error) {
	if f.data.channelsFail {
		return nil, errors.New("discord failure")
	}
	return f.data.channels, nil
}

func (f *fakeDiscord) GetGuildMemberRoleIDs(context.Context, string, string) ([]string, error) {
	if f.data.botRoleIDsFail {
		return nil, errors.New("discord failure")
	}
	return f.data.botRoleIDs, nil
}

func (f *fakeDiscord) all() []edit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slicesClone(f.edits)
}

func slicesClone(edits []edit) []edit { return append([]edit(nil), edits...) }

func (f *fakeDiscord) last() edit {
	edits := f.all()
	if len(edits) == 0 {
		f.t.Fatal("Discord was sent no edit")
	}
	return edits[len(edits)-1]
}

// role is a role as Discord reports it.
func role(id, name string, permissions *big.Int, position int, managed bool) discord.GuildRole {
	if permissions == nil {
		permissions = new(big.Int)
	}
	return discord.GuildRole{ID: id, Name: name, Permissions: permissions, Position: position, Managed: managed}
}

// ran is what one interaction came to: what the endpoint would answer, and whether
// the route had work after it.
type ran struct {
	reply    obj
	deferred bool
}

func (r ran) content() string {
	content, _ := r.reply["data"].(obj)["content"].(string)
	return content
}

// verify passes the real signature check, which is the only way to get these two values.
func verify(t testing.TB, payload any) (discord.GuildInteraction, discord.VerifiedInteraction) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	signed, ok := discord.VerifySignedRequest(discord.SignedRequest{
		Body: body, Signature: signer.Sign(testsupport.SignedAt, body), Timestamp: testsupport.SignedAt,
	}, signer.PublicKeyHex, signedAtMs)
	if !ok {
		t.Fatal("test payload was not signed")
	}
	interaction, ok := discord.ParseAllowedGuildInteraction(signed.Payload(), discord.GuildAccessPolicy{
		ApplicationID: appID, AllowedGuildIDs: map[string]struct{}{guildID: {}},
	})
	verified, verifiedOK := discord.VerifiedInteractionFrom(signed)
	if !ok || !verifiedOK {
		t.Fatal("test payload was not accepted")
	}
	return interaction, verified
}

// run runs one interaction to the end, including the work done after the reply.
func (w *world) run(router *Router, payload any) ran {
	w.t.Helper()
	return w.runWith(router, payload, w.deps)
}

func (w *world) runWith(router *Router, payload any, deps Dependencies) ran {
	w.t.Helper()
	interaction, verified := verify(w.t, payload)
	got, err := execute(w.t, router, interaction, verified, deps)
	if err != nil {
		w.t.Fatal(err)
	}
	return got
}

// execute is Handle and then Finish, for a test that runs interactions side by side
// and so may not stop the test from every goroutine.
func execute(t testing.TB, router *Router, interaction discord.GuildInteraction, verified discord.VerifiedInteraction, deps Dependencies) (ran, error) {
	outcome, err := router.Handle(t.Context(), interaction, verified, deps)
	if err != nil {
		return ran{}, fmt.Errorf("Handle: %w", err)
	}
	reply, err := discord.SerializeDirectResponse(outcome.Reply)
	if err != nil {
		return ran{}, fmt.Errorf("the reply could not be serialized: %w", err)
	}
	testsupport.ExpectInert(t, reply)
	var decoded obj
	if err := json.Unmarshal(reply, &decoded); err != nil {
		return ran{}, err
	}
	if outcome.Deferred {
		router.Finish(t.Context(), interaction, verified, deps)
	}
	return ran{reply: decoded, deferred: outcome.Deferred}, nil
}

// runTogether runs interactions at the same time, as Discord delivers two clicks.
func (w *world) runTogether(router *Router, payloads ...any) []ran {
	w.t.Helper()
	type prepared struct {
		interaction discord.GuildInteraction
		verified    discord.VerifiedInteraction
	}
	ready := make([]prepared, len(payloads))
	for i, payload := range payloads {
		ready[i].interaction, ready[i].verified = verify(w.t, payload)
	}
	results := make([]ran, len(payloads))
	errs := make([]error, len(payloads))
	var wg sync.WaitGroup
	for i := range ready {
		wg.Go(func() { results[i], errs[i] = execute(w.t, router, ready[i].interaction, ready[i].verified, w.deps) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		w.t.Fatal(err)
	}
	return results
}

// registry is the real router.
func registry(t testing.TB) (*Router, []CommandDefinition) {
	t.Helper()
	router, commands, err := Registry()
	if err != nil {
		t.Fatal(err)
	}
	return router, commands
}

// ---- the database, seeded and read as the superuser ----

type configRow struct {
	officer, admin                  string
	eboard, committee, treasury, mk *string
	timezone                        string
	reminders                       bool
	version                         int32
}

func defaultConfig() configRow {
	return configRow{officer: officerRole, admin: adminRole, timezone: "America/New_York", reminders: true, version: 3}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.b.Admin.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// setConfig replaces the guild's config row, or removes it for nil.
func (w *world) setConfig(row *configRow) {
	w.t.Helper()
	w.exec(`DELETE FROM discord_bot.guild_config WHERE guild_id = $1`, guildID)
	if row == nil {
		return
	}
	w.exec(`INSERT INTO discord_bot.guild_config
		(guild_id, officer_role_id, admin_role_id, eboard_role_id, events_committee_role_id, treasury_role_id,
		 marketing_role_id, timezone, reminders_enabled, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		guildID, row.officer, row.admin, row.eboard, row.committee, row.treasury, row.mk, row.timezone, row.reminders, row.version)
}

func (w *world) addChannel(channelID, status string) {
	w.t.Helper()
	w.exec(`INSERT INTO discord_bot.managed_channels (guild_id, channel_id, status) VALUES ($1, $2, $3::discord_bot.managed_channel_status)`,
		guildID, channelID, status)
}

// config reads the guild's config row back, or nil.
func (w *world) config() *configRow {
	w.t.Helper()
	var row configRow
	err := w.b.Admin.QueryRow(w.t.Context(), `SELECT officer_role_id, admin_role_id, eboard_role_id, events_committee_role_id,
		treasury_role_id, marketing_role_id, timezone, reminders_enabled, version
		FROM discord_bot.guild_config WHERE guild_id = $1`, guildID).
		Scan(&row.officer, &row.admin, &row.eboard, &row.committee, &row.treasury, &row.mk, &row.timezone, &row.reminders, &row.version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return &row
}

func (w *world) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.b.Admin.QueryRow(w.t.Context(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (w *world) claims() int {
	w.t.Helper()
	return w.count(`SELECT count(*)::int FROM discord_bot.interaction_claims`)
}

// changes is the guild's audit rows, as "actor action".
func (w *world) changes() []string {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT actor_id || ' ' || action FROM discord_bot.config_audit WHERE guild_id = $1 ORDER BY id`, guildID)
	if err != nil {
		w.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) settingsSaves() int {
	return w.count(`SELECT count(*)::int FROM discord_bot.config_audit WHERE guild_id = $1 AND action = 'settings'`, guildID)
}

func (w *world) channelStatuses() map[string]string {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT channel_id, status::text FROM discord_bot.managed_channels WHERE guild_id = $1`, guildID)
	if err != nil {
		w.t.Fatal(err)
	}
	statuses := map[string]string{}
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			w.t.Fatal(err)
		}
		statuses[id] = status
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return statuses
}

// breakRead makes every statement on a table fail for bot_app, as Postgres refuses it.
func (w *world) breakRead(table string) {
	w.t.Helper()
	w.exec(`REVOKE SELECT ON discord_bot.` + table + ` FROM bot_app`)
}

// breakWrite makes every insert into a table fail for bot_app.
func (w *world) breakWrite(table string) {
	w.t.Helper()
	w.exec(`REVOKE INSERT ON discord_bot.` + table + ` FROM bot_app`)
}
