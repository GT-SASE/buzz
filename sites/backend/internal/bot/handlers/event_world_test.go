package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// The world the /event tests run in: a set-up guild with one managed forum, the real
// router and the real overview drawing, a real Postgres, and a Discord that records what
// is posted, edited and created in the event's posts and can be made to fail. Only the
// network is a stand-in.
//
// ports: sites/discord-bot/test/support/event-world.ts.

// post is a message posted to an event's post.
type post struct {
	ThreadID  string
	MessageID string
	Content   string `json:"content"`
	Mentions  struct {
		Parse []string `json:"parse"`
		Users []string `json:"users"`
		Roles []string `json:"roles"`
	} `json:"allowed_mentions"`
	Flags      int `json:"flags"`
	Components []struct {
		Components []struct {
			CustomID string `json:"custom_id"`
			Label    string `json:"label"`
		} `json:"components"`
	} `json:"components"`
	// hasComponents says whether the body had a components key, which an edit leaves
	// out to keep the buttons a message has.
	hasComponents bool
}

// buttons are the custom IDs of the buttons the message carries.
func (p post) buttons() []string {
	var ids []string
	for _, row := range p.Components {
		for _, c := range row.Components {
			ids = append(ids, c.CustomID)
		}
	}
	return ids
}

// madePost is a forum post the bot created.
type madePost struct {
	ParentID  string
	ThreadID  string
	MessageID string
	Name      string
	post
}

// eventDiscord is the fake Discord of the event tests.
type eventDiscord struct {
	*fakeDiscord
	mu sync.Mutex
	// sent are the messages posted in event posts, in order, and edited are the edits of
	// messages there, by message.
	sent    []post
	edited  []post
	created []madePost
	reopens []string
	// channels is what DescribeChannel says, by ID. A channel not here is one Discord
	// can't see.
	channels map[string]client.ChannelSummary
	// describeErr is what DescribeChannel answers for a channel, instead.
	describeErr map[string]error
	// sendErr, editErr and createErr are what every post, edit and forum post answers,
	// when set. editErrFor answers for one message only, and archived makes the first
	// edit of a thread's message say the thread is archived, until it is reopened.
	sendErr, editErr, createErr error
	editErrFor                  map[string]error
	archived                    map[string]bool
	// duringEdit runs once, in the next edit that is allowed, before it is recorded: a
	// change that lands while the bot draws.
	duringEdit func()
	// duringSend runs once, in the next post that is allowed, before it is recorded: a
	// change that lands between the steps of a reply.
	duringSend func()
	// roles, channel and memberRoles are what the access check reads, when set.
	roles       []discord.GuildRole
	channel     *discord.GuildChannel
	memberRoles []string
}

func (d *eventDiscord) decode(body []byte) post {
	var p post
	if err := json.Unmarshal(body, &p); err != nil {
		d.t.Fatalf("a body that is not JSON: %v", err)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(body, &keys)
	_, p.hasComponents = keys["components"]
	return p
}

func (d *eventDiscord) SendMessage(_ context.Context, target client.SendTarget, body discord.Body[discord.ChannelMessage]) (client.Resource, error) {
	testsupport.ExpectInert(d.t, body.JSON())
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sendErr != nil {
		return client.Resource{}, d.sendErr
	}
	thread, ok := target.(client.ThreadTarget)
	if !ok {
		d.t.Fatalf("a post to %T, not to a thread", target)
	}
	if hook := d.duringSend; hook != nil {
		d.duringSend = nil
		d.mu.Unlock()
		hook()
		d.mu.Lock()
	}
	p := d.decode(body.JSON())
	p.ThreadID, p.MessageID = thread.ThreadID, testsupport.FakeID()
	d.sent = append(d.sent, p)
	return client.Resource{ID: p.MessageID}, nil
}

func (d *eventDiscord) EditMessage(_ context.Context, target client.SendTarget, messageID string, body discord.Body[discord.MessageEdit]) (client.Resource, error) {
	testsupport.ExpectInert(d.t, body.JSON())
	d.mu.Lock()
	defer d.mu.Unlock()
	thread, ok := target.(client.ThreadTarget)
	if !ok {
		d.t.Fatalf("an edit in %T, not in a thread", target)
	}
	if d.archived[thread.ThreadID] {
		return client.Resource{}, &client.Error{Operation: client.OpEditMessage, Failure: client.Failure{
			Kind: client.FailureAPI, Status: 400, Code: client.CodeThreadArchived, HasCode: true,
		}}
	}
	if err := d.editErrFor[messageID]; err != nil {
		return client.Resource{}, err
	}
	if d.editErr != nil {
		return client.Resource{}, d.editErr
	}
	if hook := d.duringEdit; hook != nil {
		d.duringEdit = nil
		d.mu.Unlock()
		hook()
		d.mu.Lock()
	}
	p := d.decode(body.JSON())
	p.ThreadID, p.MessageID = thread.ThreadID, messageID
	d.edited = append(d.edited, p)
	return client.Resource{ID: messageID}, nil
}

func (d *eventDiscord) ReopenThread(_ context.Context, target client.ThreadTarget) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reopens = append(d.reopens, target.ThreadID)
	delete(d.archived, target.ThreadID)
	return nil
}

func (d *eventDiscord) CreateThread(_ context.Context, parent client.ChannelTarget, body discord.Body[discord.ThreadCreate]) (client.ForumPost, error) {
	testsupport.ExpectInert(d.t, body.JSON())
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.createErr != nil {
		return client.ForumPost{}, d.createErr
	}
	var made madePost
	var wire struct {
		Name    string          `json:"name"`
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(body.JSON(), &wire); err != nil {
		d.t.Fatalf("a forum post that is not JSON: %v", err)
	}
	made.post = d.decode(wire.Message)
	made.ParentID, made.Name = parent.ChannelID, wire.Name
	// Discord gives the first message of a post the post's own ID, and the post is the
	// bot's own: it can be described afterwards.
	made.ThreadID = testsupport.FakeID()
	made.MessageID = made.ThreadID
	d.created = append(d.created, made)
	d.channels[made.ThreadID] = client.ChannelSummary{
		ID: made.ThreadID, Type: discord.ChannelPublicThread, GuildID: parent.GuildID, ParentID: parent.ChannelID, OwnerID: appID, Name: wire.Name,
	}
	return client.ForumPost{ID: made.ThreadID, FirstMessageID: made.MessageID}, nil
}

func (d *eventDiscord) DescribeChannel(_ context.Context, channelID string) (client.ChannelSummary, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.describeErr[channelID]; err != nil {
		return client.ChannelSummary{}, err
	}
	if summary, ok := d.channels[channelID]; ok {
		return summary, nil
	}
	return client.ChannelSummary{}, &client.Error{Operation: client.OpReadChannel, Failure: client.Failure{
		Kind: client.FailureChannelUnavailable, Status: 404, Code: client.CodeUnknownChannel, HasCode: true,
	}}
}

func (d *eventDiscord) GetGuildRoles(ctx context.Context, guild string) ([]discord.GuildRole, error) {
	if d.roles != nil {
		return d.roles, nil
	}
	return d.fakeDiscord.GetGuildRoles(ctx, guild)
}

func (d *eventDiscord) GetGuildChannel(_ context.Context, _, channelID string) (discord.GuildChannel, error) {
	if d.channel != nil && d.channel.ID == channelID {
		return *d.channel, nil
	}
	return discord.GuildChannel{}, errors.New("not this forum")
}

func (d *eventDiscord) GetGuildMemberRoleIDs(context.Context, string, string) ([]string, error) {
	return d.memberRoles, nil
}

// posts are the messages posted in event posts so far.
func (d *eventDiscord) posts() []post {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.sent)
}

// postsIn are the messages posted in one thread.
func (d *eventDiscord) postsIn(threadID string) []post {
	var out []post
	for _, p := range d.posts() {
		if p.ThreadID == threadID {
			out = append(out, p)
		}
	}
	return out
}

func (d *eventDiscord) edits() []post {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.edited)
}

func (d *eventDiscord) forumPosts() []madePost {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.created)
}

// lastEdit is the latest edit of a message, and false if it was never edited.
func (d *eventDiscord) lastEdit(messageID string) (post, bool) {
	edits := d.edits()
	for i := len(edits) - 1; i >= 0; i-- {
		if edits[i].MessageID == messageID {
			return edits[i], true
		}
	}
	return post{}, false
}

// failure is a Discord failure of one kind, for a stand-in to answer with.
func failure(op client.Operation, f client.Failure) error {
	return &client.Error{Operation: op, Failure: f}
}

// networkFailure is a send that got no clear answer, so it may have landed.
func networkFailure(op client.Operation) error {
	return failure(op, client.Failure{Kind: client.FailureNetwork})
}

// apiRefusal is Discord refusing a request, with its code.
func apiRefusal(op client.Operation, status, code int) error {
	return failure(op, client.Failure{Kind: client.FailureAPI, Status: status, Code: code, HasCode: true})
}

// eventWorld is a set-up guild with one managed forum, theForum.
type eventWorld struct {
	*configWorld
	ed *eventDiscord
	// foreign is another guild, once a test has made one.
	foreign string
}

func newEventWorld(t *testing.T) *eventWorld {
	t.Helper()
	w := newConfigWorld(t, configured(), defaultForums(), fakeData{})
	ed := &eventDiscord{fakeDiscord: w.discord, channels: map[string]client.ChannelSummary{}, describeErr: map[string]error{},
		editErrFor: map[string]error{}, archived: map[string]bool{}}
	ed.channels[theForum] = client.ChannelSummary{ID: theForum, Type: discord.ChannelGuildForum, GuildID: guildID}
	w.deps.Discord = func() (client.Client, error) { return ed, nil }
	// The real overview drawing and hand-offs, not a recording of them.
	w.deps.Posts = nil
	return &eventWorld{configWorld: w, ed: ed}
}

// ---- payloads ----

// eventCommand is `/event <sub>` with string options, from a member given as fields.
func eventCommand(sub string, options []any, fields, resolved obj) obj {
	data := obj{"options": []any{obj{"name": sub, "type": discord.OptionSubcommand, "options": options}}}
	if resolved != nil {
		data["resolved"] = resolved
	}
	return commandPayload("event", fields, data)
}

// runEvent runs an interaction through the real router, to the end.
func (w *eventWorld) runEvent(payload obj) ran { return w.run(w.router, payload) }

// ---- rows ----

// eventSeed is an event to put in the database.
type eventSeed struct {
	name, date, status, threadStatus string
	// threadID is the post, or "" for none. A post makes the thread active unless
	// threadStatus says otherwise.
	threadID, overviewID, createdBy string
	channel                         string
}

// event is the state of an event as the database holds it.
type eventState struct {
	ID, Name, Date, Status, ThreadStatus string
	ThreadID, OverviewID                 *string
	Deleted, Attempted                   bool
}

// addEvent puts an event in the guild's forum, with a step of every kind, as the
// superuser, and returns its ID.
func (w *eventWorld) addEvent(seed eventSeed) string {
	w.t.Helper()
	if seed.name == "" {
		seed.name = "Fall Social"
	}
	if seed.date == "" {
		seed.date = "2040-07-01"
	}
	if seed.status == "" {
		seed.status = "active"
	}
	if seed.channel == "" {
		seed.channel = theForum
	}
	if seed.createdBy == "" {
		seed.createdBy = testsupport.FakeID()
	}
	var thread, overview *string
	if seed.threadID != "" {
		thread = &seed.threadID
		if seed.threadStatus == "" {
			seed.threadStatus = "active"
		}
	}
	if seed.threadStatus == "" {
		seed.threadStatus = "pending"
	}
	if seed.overviewID != "" {
		overview = &seed.overviewID
	}
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events
		(guild_id, channel_id, name, event_date, created_by, status, thread_id, thread_status, overview_message_id)
		VALUES ($1, $2, $3, $4, $5, $6::discord_bot.event_status, $7, $8::discord_bot.thread_status, $9) RETURNING id::text`,
		guildID, seed.channel, seed.name, seed.date, seed.createdBy, seed.status, thread, seed.threadStatus, overview).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	w.exec(`INSERT INTO discord_bot.event_steps (event_id, guild_id, kind)
		SELECT $1::uuid, $2::discord_bot.discord_id, kind FROM unnest(enum_range(NULL::discord_bot.event_step_kind)) AS kind`, id, guildID)
	return id
}

// postedEvent is an active event with its post and overview message, and the IDs of both.
func (w *eventWorld) postedEvent() (eventID, threadID, messageID string) {
	threadID, messageID = testsupport.FakeID(), testsupport.FakeID()
	return w.addEvent(eventSeed{threadID: threadID, overviewID: messageID}), threadID, messageID
}

// events are the events of a guild, oldest first, matching a condition.
func (w *eventWorld) events(where string, args ...any) []eventState {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT id::text, name, event_date::text, status::text, thread_status::text,
		thread_id, overview_message_id, deleted_at IS NOT NULL, post_attempt_at IS NOT NULL
		FROM discord_bot.events WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []eventState
	for rows.Next() {
		var s eventState
		if err := rows.Scan(&s.ID, &s.Name, &s.Date, &s.Status, &s.ThreadStatus, &s.ThreadID, &s.OverviewID, &s.Deleted, &s.Attempted); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// event is one event's state, and fails the test if there is none.
func (w *eventWorld) event(id string) eventState {
	w.t.Helper()
	rows := w.events(`id = $1::uuid`, id)
	if len(rows) != 1 {
		w.t.Fatalf("event %s: %d rows", id, len(rows))
	}
	return rows[0]
}

// addTask puts an open task on an event, as the superuser.
func (w *eventWorld) addTask(eventID, description string) string {
	w.t.Helper()
	if description == "" {
		description = "Book the room"
	}
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
		VALUES ($1, $2, $3, $4, '2040-06-15', $5) RETURNING id::text`, eventID, guildID, testsupport.FakeID(), description, testsupport.FakeID()).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// setForumStatus changes how the guild's forum is managed.
func (w *eventWorld) setForumStatus(channelID, status string) {
	w.exec(`UPDATE discord_bot.managed_channels SET status = $2::discord_bot.managed_channel_status WHERE channel_id = $1`, channelID, status)
}

// stepStatus is whether a step of the event is done.
func (w *eventWorld) stepStatus(eventID, kind string) string {
	w.t.Helper()
	var status string
	if err := w.b.Admin.QueryRow(w.t.Context(), `SELECT status::text FROM discord_bot.event_steps WHERE event_id = $1 AND kind = $2::discord_bot.event_step_kind`,
		eventID, kind).Scan(&status); err != nil {
		w.t.Fatal(err)
	}
	return status
}

// addThread is a post in a forum that Discord would describe, started by someone else,
// and returns its ID.
func (w *eventWorld) addThread(parent, name string) string {
	w.t.Helper()
	id := testsupport.FakeID()
	w.ed.channels[id] = client.ChannelSummary{ID: id, Type: discord.ChannelPublicThread, GuildID: guildID, ParentID: parent, OwnerID: testsupport.FakeID(), Name: name}
	return id
}

// officerFields is an officer running the command.
func officerFields() obj { return obj{"member": officerOf(memberID)} }

// denyColumnUpdate makes every update that sets the column fail for bot_app, as Postgres
// refuses it, and leaves it able to update all the others.
func (w *eventWorld) denyColumnUpdate(table, column string) {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT column_name FROM information_schema.columns
		WHERE table_schema = 'discord_bot' AND table_name = $1 AND column_name <> $2 ORDER BY ordinal_position`, table, column)
	if err != nil {
		w.t.Fatal(err)
	}
	var others []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			w.t.Fatal(err)
		}
		others = append(others, name)
	}
	rows.Close()
	w.exec(`REVOKE UPDATE ON discord_bot.` + table + ` FROM bot_app`)
	w.exec(`GRANT UPDATE (` + strings.Join(others, ", ") + `) ON discord_bot.` + table + ` TO bot_app`)
}

// allowUpdates gives bot_app back its update of a whole table.
func (w *eventWorld) allowUpdates(table string) {
	w.t.Helper()
	w.exec(`GRANT UPDATE ON discord_bot.` + table + ` TO bot_app`)
}

// forbidden is Discord saying the bot may not see the channel.
func forbidden(op client.Operation) error {
	return failure(op, client.Failure{Kind: client.FailureChannelUnavailable, Status: 403, Code: client.CodeMissingAccess, HasCode: true})
}

// foreignForum is a managed forum of another guild, with that guild set up.
func (w *eventWorld) foreignForum() string {
	w.t.Helper()
	other, forum := testsupport.FakeID(), testsupport.FakeID()
	w.exec(`INSERT INTO discord_bot.guild_config (guild_id, officer_role_id, admin_role_id) VALUES ($1, $2, $3)`,
		other, testsupport.FakeID(), testsupport.FakeID())
	w.exec(`INSERT INTO discord_bot.managed_channels (guild_id, channel_id, status) VALUES ($1, $2, 'active')`, other, forum)
	w.foreign = other
	return forum
}
