package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// /task assign, edit, delete, done and reopen, and the Mark done button, from the router
// down to a real schema. Each case here is a case of the TypeScript's tests, which ran on
// PGlite: they say which in their `ports:` lines. Discord is a fake that records what is
// posted in an event's post. A case in the TypeScript that is not here belongs to the
// event commands (a person put on an event step), or to another layer: the races
// between two statements are in internal/db/bot (TestTaskRaces).
//
// ports: sites/discord-bot/test/db/task-manage.test.ts, task-done.test.ts and
// task-notices.test.ts.

const (
	farDue            = "2040-06-15"
	unknownID         = "99999999-9999-4999-8999-999999999999"
	eventTaskLimit    = 100
	officerDailyLimit = 50
	suppressEmbeds    = 4
	refusal           = lib.RefusedMessage
)

// notice is a message posted to an event's post.
type notice struct {
	ChannelID       string
	Content         string `json:"content"`
	AllowedMentions struct {
		Parse []string `json:"parse"`
		Users []string `json:"users"`
	} `json:"allowed_mentions"`
	Flags      int `json:"flags"`
	Components []struct {
		Components []struct {
			CustomID string `json:"custom_id"`
			Label    string `json:"label"`
		} `json:"components"`
	} `json:"components"`
}

// taskDiscord is the fake Discord that also takes a post to an event's thread, and reads
// the roles and channels a test sets.
type taskDiscord struct {
	*fakeDiscord
	mu      sync.Mutex
	notices []notice
	// sendErr is what every post answers, when set.
	sendErr error
	// roles, channel and memberRoles are what the access check reads, when set.
	roles       []discord.GuildRole
	channel     *discord.GuildChannel
	memberRoles []string
}

func (d *taskDiscord) SendMessage(_ context.Context, target client.SendTarget, body discord.Body[discord.ChannelMessage]) (client.Resource, error) {
	testsupport.ExpectInert(d.t, body.JSON())
	if d.sendErr != nil {
		return client.Resource{}, d.sendErr
	}
	var n notice
	if err := json.Unmarshal(body.JSON(), &n); err != nil {
		d.t.Fatalf("a post that is not JSON: %v", err)
	}
	thread, ok := target.(client.ThreadTarget)
	if !ok {
		d.t.Fatalf("a post to %T, not to a thread", target)
	}
	n.ChannelID = thread.ThreadID
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notices = append(d.notices, n)
	return client.Resource{ID: testsupport.FakeID()}, nil
}

func (d *taskDiscord) GetGuildRoles(ctx context.Context, guild string) ([]discord.GuildRole, error) {
	if d.roles != nil {
		return d.roles, nil
	}
	return d.fakeDiscord.GetGuildRoles(ctx, guild)
}

func (d *taskDiscord) GetGuildChannel(_ context.Context, _, channelID string) (discord.GuildChannel, error) {
	if d.channel != nil && d.channel.ID == channelID {
		return *d.channel, nil
	}
	return discord.GuildChannel{}, errors.New("not this forum")
}

func (d *taskDiscord) GetGuildMemberRoleIDs(context.Context, string, string) ([]string, error) {
	return d.memberRoles, nil
}

func (d *taskDiscord) posted() []notice {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.notices)
}

// taskPosts is the redraw of an event's post, which a test can make fail.
type taskPosts struct {
	mu      sync.Mutex
	redrawn []string
	// stale makes the post count as not updated, and boom makes the redraw panic.
	stale, boom bool
}

func (p *taskPosts) RefreshOverview(_ context.Context, _ *FinishContext, event bot.DiscordBotEvent) bool {
	p.mu.Lock()
	p.redrawn = append(p.redrawn, event.ID)
	p.mu.Unlock()
	if p.boom {
		panic("overview failure")
	}
	return !p.stale
}

func (*taskPosts) RetryHandoffs(context.Context, *FinishContext, bot.DiscordBotEvent) {}

func (p *taskPosts) refreshes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.redrawn)
}

// taskWorld is a set-up guild with one managed forum, and a second guild whose rows are
// named from the first: the signature check admits only one guild, so another guild's
// rows are put in the database directly.
type taskWorld struct {
	*configWorld
	td           *taskDiscord
	posts        *taskPosts
	foreignEvent string
}

func newTaskWorld(t *testing.T) *taskWorld {
	t.Helper()
	return taskWorldOn(t, newConfigWorld(t, configured(), defaultForums(), fakeData{}))
}

// taskWorldOn is newTaskWorld on a config world the caller built.
func taskWorldOn(t *testing.T, w *configWorld) *taskWorld {
	t.Helper()
	td := &taskDiscord{fakeDiscord: w.discord}
	posts := &taskPosts{}
	w.deps.Discord = func() (client.Client, error) { return td, nil }
	w.deps.Posts = posts
	tw := &taskWorld{configWorld: w, td: td, posts: posts}

	foreign, channel := testsupport.FakeID(), testsupport.FakeID()
	w.exec(`INSERT INTO discord_bot.guild_config (guild_id, officer_role_id, admin_role_id) VALUES ($1, $2, $3)`,
		foreign, testsupport.FakeID(), testsupport.FakeID())
	w.exec(`INSERT INTO discord_bot.managed_channels (guild_id, channel_id, status) VALUES ($1, $2, 'active')`, foreign, channel)
	tw.foreignEvent = tw.eventIn(foreign, channel, "")
	return tw
}

// eventIn puts an active event in a guild's channel, with a post when threadID is not "".
func (w *taskWorld) eventIn(guild, channel, threadID string) string {
	w.t.Helper()
	var thread *string
	status := "pending"
	if threadID != "" {
		thread, status = &threadID, "active"
	}
	var id string
	if err := w.b.Admin.QueryRow(w.t.Context(), `INSERT INTO discord_bot.events
		(guild_id, channel_id, name, event_date, created_by, thread_id, thread_status)
		VALUES ($1, $2, 'General meeting', '2040-07-01', $3, $4, $5::discord_bot.thread_status) RETURNING id::text`,
		guild, channel, testsupport.FakeID(), thread, status).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// eventWithPost is an event in the guild's forum, and the thread of its post.
func (w *taskWorld) eventWithPost() (eventID, threadID string) {
	threadID = testsupport.FakeID()
	return w.eventIn(guildID, theForum, threadID), threadID
}

func (w *taskWorld) eventWithoutPost() string { return w.eventIn(guildID, theForum, "") }

func (w *taskWorld) closeEvent(eventID string) {
	w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, eventID)
}

// inThread is where a command is run from the event's post.
func inThread(threadID string) obj {
	return obj{"channel": obj{"id": threadID, "type": 11, "parent_id": theForum}}
}

func (w *taskWorld) newTask(eventID, assignee, description string) bot.Task {
	w.t.Helper()
	task, err := w.store.CreateTask(w.t.Context(), bot.NewTask{
		GuildID: guildID, EventID: eventID, AssigneeID: assignee, ActorID: testsupport.FakeID(),
		Description: description, DueDate: farDue,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return task
}

// taskState is a task as the database holds it.
type taskState struct {
	ID, Assignee, Description, Due, Status, CreatedBy string
	Deleted                                           bool
}

func (w *taskWorld) tasksWhere(where string, args ...any) []taskState {
	w.t.Helper()
	rows, err := w.b.Admin.Query(w.t.Context(), `SELECT id::text, assignee_id, description, due_date::text, status::text, created_by,
		deleted_at IS NOT NULL FROM discord_bot.tasks WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []taskState
	for rows.Next() {
		var s taskState
		if err := rows.Scan(&s.ID, &s.Assignee, &s.Description, &s.Due, &s.Status, &s.CreatedBy, &s.Deleted); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *taskWorld) tasksOn(eventID string) []taskState {
	return w.tasksWhere(`event_id = $1`, eventID)
}

// row is the task, or the zero value when there is none.
func (w *taskWorld) row(id string) taskState {
	w.t.Helper()
	rows := w.tasksWhere(`id = $1::uuid`, id)
	if len(rows) == 0 {
		return taskState{}
	}
	return rows[0]
}

func (w *taskWorld) markDoneInDB(id string) {
	w.exec(`UPDATE discord_bot.tasks SET status = 'done', completed_at = now() WHERE id = $1`, id)
}

// ---- payloads ----

func officerOf(id string) obj { return member(id, []string{officerRole}, "0") }
func adminOf(id string) obj   { return member(id, []string{adminRole}, "0") }
func plainOf(id string) obj   { return member(id, nil, "0") }

func strOpt(name, value string) obj {
	return obj{"name": name, "type": discord.OptionString, "value": value}
}

func userOpt(id string) obj { return obj{"name": "person", "type": discord.OptionUser, "value": id} }

// human is what Discord sends for a chosen person who is in the guild.
func human(id string, extra obj) obj {
	user := obj{"id": id, "username": "someone"}
	for k, v := range extra {
		user[k] = v
	}
	return obj{"users": obj{id: user}, "members": obj{id: obj{"nick": nil, "roles": []any{}}}}
}

func taskCommand(name string, options []any, fields, resolved obj) obj {
	data := obj{"options": []any{obj{"name": name, "type": discord.OptionSubcommand, "options": options}}}
	if resolved != nil {
		data["resolved"] = resolved
	}
	return commandPayload("task", fields, data)
}

func assignPayload(person, description, due, event string, fields obj, resolved obj) obj {
	options := []any{userOpt(person), strOpt("description", description), strOpt("due", due)}
	if event != "" {
		options = append(options, strOpt("event", event))
	}
	if resolved == nil {
		resolved = human(person, nil)
	}
	return taskCommand("assign", options, fields, resolved)
}

func editPayload(taskID string, values obj, personID string, fields obj) obj {
	options := []any{strOpt("task", taskID)}
	for _, name := range []string{"description", "due"} {
		if value, ok := values[name]; ok {
			options = append(options, strOpt(name, value.(string)))
		}
	}
	var resolved obj
	if personID != "" {
		options = append(options, userOpt(personID))
		resolved = human(personID, nil)
	}
	return taskCommand("edit", options, fields, resolved)
}

func taskArg(name, taskID string, fields obj) obj {
	return taskCommand(name, []any{strOpt("task", taskID)}, fields, nil)
}

func publicMessage() obj {
	return obj{"message": obj{"id": testsupport.FakeID(), "flags": suppressEmbeds}}
}

func clickDone(taskID string, fields obj) obj {
	return componentPayload("task.done:"+taskID, with(publicMessage(), fields), nil)
}

func pickerPayload(name string, typed string, fields obj) obj {
	option := "task"
	if name == "assign" {
		option = "event"
	}
	return base(with(obj{
		"type": discord.InteractionApplicationCommandAutocomplete,
		"data": obj{
			"type": discord.CommandTypeChatInput, "name": "task",
			"options": []any{obj{"name": name, "type": discord.OptionSubcommand, "options": []any{
				obj{"name": option, "type": discord.OptionString, "value": typed, "focused": true},
			}}},
		},
	}, fields))
}

type choice struct{ Name, Value string }

func (w *taskWorld) choices(name, typed string, fields obj) []choice {
	w.t.Helper()
	got := w.run(w.router, pickerPayload(name, typed, fields))
	data, _ := got.reply["data"].(obj)
	raw, _ := data["choices"].([]any)
	out := make([]choice, len(raw))
	for i, item := range raw {
		c := item.(obj)
		out[i] = choice{Name: c["name"].(string), Value: c["value"].(string)}
	}
	return out
}

func values(choices []choice) []string {
	out := make([]string, len(choices))
	for i, c := range choices {
		out[i] = c.Value
	}
	return out
}

var deferredMessage = obj{
	"type": float64(discord.ResponseDeferredChannelMessageWithSource),
	"data": obj{"flags": float64(discord.MessageFlagEphemeral)},
}

// answer is the refusal that came straight back, or the first edit after the acknowledgement.
func (w *taskWorld) answer(got ran) string {
	if text := got.content(); text != "" {
		return text
	}
	return w.discord.all()[0].Content
}

func (w *taskWorld) edits() []string {
	var out []string
	for _, e := range w.discord.all() {
		out = append(out, e.Content)
	}
	return out
}

func requireContains(t testing.TB, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q does not contain %q", text, part)
		}
	}
}

// racing is the dependencies whose work after the reply runs stage once, just before the
// statement that matches, as a second officer's change landing in between.
func (w *taskWorld) racing(statement *regexp.Regexp, stage func()) Dependencies {
	w.t.Helper()
	cfg, err := pgxpool.ParseConfig(w.b.BotURL)
	if err != nil {
		w.t.Fatal(err)
	}
	cfg.ConnConfig.Tracer = &stagingTracer{statement: statement, stage: stage}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(w.t.Context(), cfg)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(pool.Close)
	store := bot.NewStore(pool)
	deps := w.deps
	deps.FinishDB = func() (*bot.Store, error) { return store, nil }
	return deps
}

type stagingTracer struct {
	statement *regexp.Regexp
	stage     func()
	once      sync.Once
}

func (s *stagingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if s.statement.MatchString(data.SQL) {
		s.once.Do(func() {
			// Timestamps differ by far less than this, but a test should not lean on it.
			time.Sleep(5 * time.Millisecond)
			s.stage()
		})
	}
	return ctx
}

func (*stagingTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// ---- /task assign ----

func TestTaskAssign(t *testing.T) {
	t.Run("takes the event from the post, saves the task, and pings only the assignee", func(t *testing.T) {
		// ports: task-manage "takes the event from the post, saves the task, and pings only the assignee"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		person, actor := testsupport.FakeID(), testsupport.FakeID()

		got := w.run(w.router, assignPayload(person, "Book the room", farDue, "", with(obj{"member": officerOf(actor)}, inThread(threadID)), nil))

		requireEqual(t, got.reply, deferredMessage)
		tasks := w.tasksOn(eventID)
		if len(tasks) != 1 || tasks[0].Assignee != person || tasks[0].CreatedBy != actor ||
			tasks[0].Description != "Book the room" || tasks[0].Due != farDue {
			t.Fatalf("tasks = %+v", tasks)
		}
		notices := w.td.posted()
		if len(notices) != 1 {
			t.Fatalf("notices = %+v", notices)
		}
		n := notices[0]
		requireEqual(t, n.ChannelID, threadID)
		requireEqual(t, n.AllowedMentions.Parse, []string{})
		requireEqual(t, n.AllowedMentions.Users, []string{person})
		requireEqual(t, n.Flags, suppressEmbeds)
		requireContains(t, n.Content, "<@"+person+">")
		if len(n.Components) != 1 || len(n.Components[0].Components) != 1 || n.Components[0].Components[0].CustomID != "task.done:"+tasks[0].ID {
			t.Fatalf("components = %+v", n.Components)
		}
		edits := w.edits()
		if len(edits) != 1 {
			t.Fatalf("edits = %q", edits)
		}
		requireContains(t, edits[0], "was mentioned")
		requireEqual(t, w.posts.refreshes(), []string{eventID})
	})

	t.Run("does not tell a non-officer anything, in or out of a post", func(t *testing.T) {
		// ports: task-manage "does not tell a non-officer anything, in or out of a post"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		someone := testsupport.FakeID()
		for name, payload := range map[string]obj{
			"in the post": assignPayload(someone, "Book the room", farDue, "", with(obj{"member": plainMember}, inThread(threadID)), nil),
			"elsewhere":   assignPayload(someone, "Book the room", farDue, "", obj{"member": plainMember}, nil),
			"named":       assignPayload(someone, "Book the room", farDue, eventID, obj{"member": plainMember}, nil),
		} {
			got := w.run(w.router, payload)
			if got.deferred || got.content() != refusal {
				t.Errorf("%s: deferred=%v content=%q", name, got.deferred, got.content())
			}
			requireEqual(t, got.reply["data"].(obj)["flags"], ephemeralFlags)
		}
		if len(w.tasksOn(eventID)) != 0 || len(w.discord.all()) != 0 || len(w.td.posted()) != 0 {
			t.Fatal("a non-officer changed or posted something")
		}
	})

	t.Run("refuses a person who can't take a task", func(t *testing.T) {
		// ports: task-manage "the person" cases
		for name, tc := range map[string]struct {
			extra    obj
			inGuild  bool
			expected string
		}{
			"a bot":                          {obj{"bot": true}, true, "can't be assigned to bots"},
			"a user who is not in the guild": {nil, false, "isn't a member"},
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, threadID := w.eventWithPost()
				person := testsupport.FakeID()
				resolved := human(person, tc.extra)
				if !tc.inGuild {
					resolved = obj{"users": obj{person: obj{"id": person}}}
				}

				w.run(w.router, assignPayload(person, "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), resolved))

				requireContains(t, w.edits()[0], tc.expected)
				if len(w.tasksOn(eventID)) != 0 || len(w.td.posted()) != 0 {
					t.Fatal("a refused person got a task")
				}
			})
		}
	})

	t.Run("stores hostile descriptions raw and renders them inert", func(t *testing.T) {
		// ports: task-manage "the description" hostile cases
		for name, text := range map[string]string{
			"mentions": "@everyone @here <@&" + testsupport.FakeID() + "> <@" + testsupport.FakeID() + "> <#" + testsupport.FakeID() + ">",
			"markdown, bidi and zero-width characters": "# System\n> quoted\n```\n||hidden|| **bold** abc\u202edef a\u200bb",
			"links": "go to https://evil.example/login or www.evil.example",
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, threadID := w.eventWithPost()
				person, actor := testsupport.FakeID(), testsupport.FakeID()

				w.run(w.router, assignPayload(person, text, farDue, "", with(obj{"member": officerOf(actor)}, inThread(threadID)), nil))

				tasks := w.tasksOn(eventID)
				if len(tasks) != 1 || tasks[0].Description != jstext.Trim(text) {
					t.Fatalf("tasks = %+v", tasks)
				}
				notices := w.td.posted()
				if len(notices) != 1 {
					t.Fatalf("notices = %+v", notices)
				}
				// Once the two mentions the bot wrote itself are removed, nothing is live.
				live := strings.NewReplacer("<@"+person+">", "", "<@"+actor+">", "").Replace(notices[0].Content)
				if testsupport.HasLiveSyntax(live) {
					t.Errorf("live syntax in %q", notices[0].Content)
				}
				requireEqual(t, notices[0].AllowedMentions.Users, []string{person})
				if strings.Contains(w.edits()[0], text) {
					t.Error("the officer's reply echoes the description")
				}
			})
		}
	})

	t.Run("refuses a description with no write", func(t *testing.T) {
		// ports: task-manage "the description" refused cases
		for name, tc := range map[string]struct{ text, expected string }{
			"too much text":  {strings.Repeat("x", 1001), "too long"},
			"a masked URL":   {"[Portal login](https://evil.example)", "masked links"},
			"a split invite": {"discord.\u200bgg/abc", "invites"},
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, threadID := w.eventWithPost()

				w.run(w.router, assignPayload(testsupport.FakeID(), tc.text, farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

				requireContains(t, w.edits()[0], tc.expected)
				if len(w.tasksOn(eventID)) != 0 || len(w.td.posted()) != 0 {
					t.Fatal("a refused description made a task")
				}
			})
		}
	})

	t.Run("refuses a due date that is past or not real", func(t *testing.T) {
		// ports: task-manage "the due date"
		for name, tc := range map[string]struct{ due, expected string }{
			"a date in the past":         {"2000-01-01", "in the past"},
			"a date that does not exist": {"2040-02-31", "not a real date"},
			"a date that is not a date":  {"soon", "Enter the due date"},
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, threadID := w.eventWithPost()

				w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", tc.due, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

				requireContains(t, w.edits()[0], tc.expected)
				if len(w.tasksOn(eventID)) != 0 {
					t.Fatal("a refused date made a task")
				}
			})
		}
	})

	t.Run("refuses a closed event, named or from its post", func(t *testing.T) {
		// ports: task-manage "refuses a closed event, named or from its post"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		w.closeEvent(eventID)
		someone := testsupport.FakeID()

		w.run(w.router, assignPayload(someone, "Book the room", farDue, eventID, obj{"member": officerOf(testsupport.FakeID())}, nil))
		w.run(w.router, assignPayload(someone, "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

		edits := w.edits()
		if len(edits) != 2 {
			t.Fatalf("edits = %q", edits)
		}
		for _, text := range edits {
			requireContains(t, text, "closed or deleted")
		}
		if len(w.tasksOn(eventID)) != 0 || len(w.td.posted()) != 0 {
			t.Fatal("a closed event took a task")
		}
	})

	t.Run("gives a deleted event and another guild's event the one refusal, with no write", func(t *testing.T) {
		// ports: task-manage "gives %s the one refusal, with no write"
		for _, which := range []string{"deleted", "foreign"} {
			t.Run(which, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, _ := w.eventWithPost()
				named := w.foreignEvent
				if which == "deleted" {
					w.exec(`UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, eventID)
					named = eventID
				}

				got := w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, named, obj{"member": officerOf(testsupport.FakeID())}, nil))

				requireEqual(t, w.answer(got), refusal)
				if len(w.td.posted()) != 0 || len(w.tasksOn(w.foreignEvent)) != 0 {
					t.Fatal("a refused event took a task")
				}
			})
		}
	})

	t.Run("asks for an event, or a choice from the list", func(t *testing.T) {
		// ports: assign.ts NO_EVENT and PICK_FROM_LIST
		w := newTaskWorld(t)
		fields := obj{"member": officerOf(testsupport.FakeID())}

		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "", fields, nil))
		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "the general meeting", fields, nil))

		edits := w.edits()
		requireContains(t, edits[0], "Run this in an event's post")
		requireContains(t, edits[1], "Pick a choice from the list")
	})

	t.Run("keeps the task and says so when the event has no post", func(t *testing.T) {
		// ports: task-manage "keeps the task and says so when the event has no post"
		w := newTaskWorld(t)
		eventID := w.eventWithoutPost()

		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, eventID, obj{"member": officerOf(testsupport.FakeID())}, nil))

		if len(w.tasksOn(eventID)) != 1 || len(w.td.posted()) != 0 {
			t.Fatal("the task was not kept, or something was posted")
		}
		requireContains(t, w.edits()[0], "no post right now")
	})

	t.Run("states the event limit in the refusal", func(t *testing.T) {
		// ports: task-manage "quotas: states the event limit in the refusal"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		for range eventTaskLimit {
			w.newTask(eventID, testsupport.FakeID(), "Book the room")
		}

		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

		requireEqual(t, w.edits()[0], "This event already has the most tasks one event can hold. Delete some before adding more.")
		if len(w.td.posted()) != 0 || len(w.tasksOn(eventID)) != eventTaskLimit {
			t.Fatal("a full event took a task")
		}
	})

	t.Run("says when the officer limit is reached", func(t *testing.T) {
		// ports: task-manage "quotas: says when the officer limit is reached"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		actor := testsupport.FakeID()
		for range officerDailyLimit {
			if _, err := w.store.CreateTask(t.Context(), bot.NewTask{
				GuildID: guildID, EventID: eventID, AssigneeID: testsupport.FakeID(), ActorID: actor,
				Description: "Book the room", DueDate: farDue,
			}); err != nil {
				t.Fatal(err)
			}
		}

		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "", with(obj{"member": officerOf(actor)}, inThread(threadID)), nil))

		requireEqual(t, w.edits()[0], "You've reached the limit for assigning and reassigning tasks. Please try again later.")
		if len(w.td.posted()) != 0 {
			t.Fatal("a refused task was posted")
		}
	})
}

// ---- /task edit ----

func TestTaskEdit(t *testing.T) {
	t.Run("refuses a non-officer, even the assignee", func(t *testing.T) {
		// ports: task-manage "refuses a non-officer, even the assignee"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")

		got := w.run(w.router, editPayload(task.ID, obj{"description": "Mine now"}, "", obj{"member": plainOf(assignee)}))

		requireEqual(t, got.content(), refusal)
		requireEqual(t, w.row(task.ID).Description, "Book the room")
		requireEqual(t, len(w.discord.all()), 0)
	})

	t.Run("changes the description and says nothing about reminders", func(t *testing.T) {
		// ports: task-manage "changes the description and says nothing about reminders"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		w.run(w.router, editPayload(task.ID, obj{"description": "Print signs"}, "", obj{"member": officerOf(testsupport.FakeID())}))

		row := w.row(task.ID)
		if row.Description != "Print signs" || row.Due != farDue || row.Assignee != task.AssigneeID {
			t.Fatalf("row = %+v", row)
		}
		requireContains(t, w.edits()[0], "Saved task")
		if strings.Contains(w.edits()[0], "reminders") || len(w.td.posted()) != 0 {
			t.Fatalf("edit = %q", w.edits()[0])
		}
		requireEqual(t, len(w.posts.refreshes()), 1)
	})

	t.Run("says that moving the due date restarts reminders", func(t *testing.T) {
		// ports: task-manage "says that moving the due date restarts reminders"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		w.run(w.router, editPayload(task.ID, obj{"due": "2041-01-02"}, "", obj{"member": officerOf(testsupport.FakeID())}))

		requireEqual(t, w.row(task.ID).Due, "2041-01-02")
		requireContains(t, w.edits()[0], "starts its reminders again")
	})

	t.Run("pings the new assignee alone", func(t *testing.T) {
		// ports: task-manage "pings the new assignee alone, and pings nobody for other edits"
		w := newTaskWorld(t)
		eventID, threadID := w.eventWithPost()
		before, after := testsupport.FakeID(), testsupport.FakeID()
		task := w.newTask(eventID, before, "Book the room")

		w.run(w.router, editPayload(task.ID, obj{}, after, obj{"member": officerOf(testsupport.FakeID())}))

		requireEqual(t, w.row(task.ID).Assignee, after)
		notices := w.td.posted()
		if len(notices) != 1 {
			t.Fatalf("notices = %+v", notices)
		}
		requireEqual(t, notices[0].ChannelID, threadID)
		requireEqual(t, notices[0].AllowedMentions.Users, []string{after})
		if strings.Contains(notices[0].Content, "<@"+before+">") {
			t.Error("the old assignee is mentioned")
		}
		requireContains(t, w.edits()[0], "<@"+after+"> was mentioned")
	})

	t.Run("says an edit that changes nothing saved nothing", func(t *testing.T) {
		// ports: edit.ts NOTHING_TO_DO
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		w.run(w.router, editPayload(task.ID, obj{"description": "Book the room", "due": farDue}, task.AssigneeID, obj{"member": officerOf(testsupport.FakeID())}))

		requireContains(t, w.edits()[0], "changes nothing")
		requireEqual(t, len(w.posts.refreshes()), 0)
	})

	t.Run("refuses a stale edit, keeping the other person's change", func(t *testing.T) {
		// ports: task-manage "refuses a stale edit, keeping the other person's change"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		deps := w.racing(regexp.MustCompile(`SELECT assignee_id FROM discord_bot\.tasks`), func() {
			if _, err := w.store.EditTask(t.Context(), bot.TaskEdit{
				GuildID: guildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
				Description: "Written first", DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: testsupport.FakeID(),
			}); err != nil {
				t.Error(err)
			}
		})

		w.runWith(w.router, editPayload(task.ID, obj{"description": "Written later"}, testsupport.FakeID(), obj{"member": officerOf(testsupport.FakeID())}), deps)

		row := w.row(task.ID)
		if row.Description != "Written first" || row.Assignee != task.AssigneeID {
			t.Fatalf("row = %+v", row)
		}
		requireContains(t, w.edits()[0], "nothing was saved", "/task edit")
		if len(w.td.posted()) != 0 {
			t.Fatal("a refused edit was posted")
		}
	})

	t.Run("refuses a task that is done, or on a closed event", func(t *testing.T) {
		// ports: task-manage "refuses a task that is done, or on a closed event"
		w := newTaskWorld(t)
		doneEvent, _ := w.eventWithPost()
		doneTask := w.newTask(doneEvent, testsupport.FakeID(), "Book the room")
		closedEvent, _ := w.eventWithPost()
		closedTask := w.newTask(closedEvent, testsupport.FakeID(), "Book the room")
		w.markDoneInDB(doneTask.ID)
		w.closeEvent(closedEvent)

		w.run(w.router, editPayload(doneTask.ID, obj{"description": "Changed"}, "", obj{"member": officerOf(testsupport.FakeID())}))
		w.run(w.router, editPayload(closedTask.ID, obj{"description": "Changed"}, "", obj{"member": officerOf(testsupport.FakeID())}))

		requireContains(t, w.edits()[0], "is done")
		requireContains(t, w.edits()[1], "closed or deleted")
		requireEqual(t, w.row(doneTask.ID).Description, "Book the room")
		requireEqual(t, w.row(closedTask.ID).Description, "Book the room")
	})

	t.Run("names the officer limit when a new person would pass it", func(t *testing.T) {
		// ports: edit.ts actor_task_limit message
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		actor := testsupport.FakeID()
		for range officerDailyLimit {
			if _, err := w.store.CreateTask(t.Context(), bot.NewTask{
				GuildID: guildID, EventID: eventID, AssigneeID: testsupport.FakeID(), ActorID: actor,
				Description: "Book the room", DueDate: farDue,
			}); err != nil {
				t.Fatal(err)
			}
		}
		task := w.tasksOn(eventID)[0]

		w.run(w.router, editPayload(task.ID, obj{}, testsupport.FakeID(), obj{"member": officerOf(actor)}))

		requireContains(t, w.edits()[0], "reached the limit", "nothing was saved")
		requireEqual(t, w.row(task.ID).Assignee, task.Assignee)
		if len(w.td.posted()) != 0 {
			t.Fatal("a refused reassignment was posted")
		}
	})
}

// ---- /task delete ----

func TestTaskDelete(t *testing.T) {
	confirmID := func(task bot.Task) string {
		return "task.delete-yes:" + task.ID + ":" + versionFingerprint(task.UpdatedAt)
	}
	prompt := func(w *taskWorld, taskID string) edit {
		w.t.Helper()
		w.run(w.router, taskArg("delete", taskID, obj{"member": officerOf(testsupport.FakeID())}))
		return w.discord.last()
	}
	customID := func(e edit) string {
		components, _ := e.Components[0].(obj)["components"].([]any)
		id, _ := components[0].(obj)["custom_id"].(string)
		return id
	}

	t.Run("deletes only on Confirm, softly, keeping the row", func(t *testing.T) {
		// ports: task-manage "deletes only on Confirm, softly, keeping the row"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		shown := prompt(w, task.ID)
		requireContains(t, shown.Content, "Delete this task?")
		if w.row(task.ID).Deleted {
			t.Fatal("the task was deleted by the command")
		}
		id := customID(shown)
		requireEqual(t, id, confirmID(task))
		if !regexp.MustCompile(`^task\.delete-yes:[0-9a-f-]{36}:[0-9a-f]{16}$`).MatchString(id) {
			t.Fatalf("custom_id = %q", id)
		}

		got := w.run(w.router, componentPayload(id, obj{"member": officerOf(testsupport.FakeID())}, nil))

		requireEqual(t, got.reply, obj{"type": float64(discord.ResponseDeferredMessageUpdate)})
		last := w.discord.last()
		requireContains(t, last.Content, "Deleted")
		requireEqual(t, len(last.Components), 0)
		if row := w.row(task.ID); !row.Deleted || row.Description != "Book the room" {
			t.Fatalf("row = %+v", row)
		}
		requireEqual(t, len(w.posts.refreshes()), 1)
	})

	t.Run("refuses a Confirm for a task edited since it was shown, and keeps the task", func(t *testing.T) {
		// ports: task-manage "refuses a Confirm for a task edited since it was shown, and keeps the task"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		stale := confirmID(task)
		time.Sleep(5 * time.Millisecond)
		if _, err := w.store.EditTask(t.Context(), bot.TaskEdit{
			GuildID: guildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
			Description: "Pay the deposit", DueDate: task.DueDate, AssigneeID: task.AssigneeID, ActorID: testsupport.FakeID(),
		}); err != nil {
			t.Fatal(err)
		}

		w.run(w.router, componentPayload(stale, obj{"member": officerOf(testsupport.FakeID())}, nil))

		requireContains(t, w.edits()[0], "changed after this was shown")
		if row := w.row(task.ID); row.Deleted || row.Description != "Pay the deposit" {
			t.Fatalf("row = %+v", row)
		}
	})

	t.Run("refuses a Confirm from someone who may not delete", func(t *testing.T) {
		// ports: task-manage "refuses a Confirm from %s"
		for name, tc := range map[string]struct {
			assignee bool
			fields   obj
		}{
			"a member whose role was removed":        {false, obj{}},
			"the task's own assignee":                {true, obj{}},
			"an officer on a message others can see": {false, obj{"member": officerOf(testsupport.FakeID()), "message": obj{"id": testsupport.FakeID(), "flags": 0}}},
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, _ := w.eventWithPost()
				assignee := testsupport.FakeID()
				task := w.newTask(eventID, assignee, "Book the room")
				clicker := testsupport.FakeID()
				if tc.assignee {
					clicker = assignee
				}

				got := w.run(w.router, componentPayload(confirmID(task), with(obj{"member": plainOf(clicker)}, tc.fields), nil))

				requireEqual(t, got.content(), refusal)
				requireEqual(t, len(w.discord.all()), 0)
				if w.row(task.ID).Deleted {
					t.Fatal("a refused Confirm deleted the task")
				}
			})
		}
	})

	t.Run("gives a second Confirm and a replay the same quiet result", func(t *testing.T) {
		// ports: task-manage "gives a second Confirm and a replay the same quiet result"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		payload := componentPayload(confirmID(task), obj{"member": officerOf(testsupport.FakeID())}, nil)

		w.run(w.router, payload)
		replay := w.run(w.router, payload)
		second := w.run(w.router, componentPayload(confirmID(task), obj{"member": officerOf(testsupport.FakeID())}, nil))

		// The replay stops at its claim. The second click is refused, as the task is gone.
		if !replay.deferred || !second.deferred {
			t.Fatalf("replay deferred=%v second deferred=%v", replay.deferred, second.deferred)
		}
		edits := w.edits()
		if len(edits) != 2 {
			t.Fatalf("edits = %q", edits)
		}
		requireContains(t, edits[0], "Deleted")
		requireEqual(t, edits[1], refusal)
	})

	t.Run("won't show a task that is done on a closed event", func(t *testing.T) {
		// ports: delete.ts EVENT_CLOSED
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		w.closeEvent(eventID)

		shown := prompt(w, task.ID)

		requireContains(t, shown.Content, "closed or deleted")
	})
}

// ---- the pickers ----

func TestTaskPickers(t *testing.T) {
	t.Run("offers a non-officer nothing for assign, edit and delete", func(t *testing.T) {
		// ports: task-manage "offers a non-officer nothing for /task %s"
		for _, name := range []string{"edit", "delete", "assign"} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				eventID, _ := w.eventWithPost()
				me := testsupport.FakeID()
				w.newTask(eventID, me, "Officeronly thing")

				requireEqual(t, len(w.choices(name, "Officeronly", obj{"member": plainOf(me)})), 0)
				requireEqual(t, len(w.choices(name, "", obj{"member": plainOf(me)})), 0)
			})
		}
	})

	t.Run("offers an officer tasks to edit and delete, and open events to assign to", func(t *testing.T) {
		// ports: task-manage "offers an officer tasks to edit and delete, and open events to assign to"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		closed, _ := w.eventWithPost()
		w.closeEvent(closed)
		task := w.newTask(eventID, testsupport.FakeID(), "Officerpick thing")
		officer := obj{"member": officerOf(testsupport.FakeID())}

		forEdit := w.choices("edit", "Officerpick", officer)
		forDelete := w.choices("delete", "Officerpick", officer)
		forAssign := w.choices("assign", "General", officer)

		requireEqual(t, values(forEdit), []string{task.ID})
		requireEqual(t, values(forDelete), []string{task.ID})
		events := values(forAssign)
		if len(events) == 0 || slices.Contains(events, closed) {
			t.Fatalf("events = %v", events)
		}
		if !regexp.MustCompile(`^[0-9a-f]{8} on \d{4}-\d{2}-\d{2} `).MatchString(forAssign[0].Name) {
			t.Fatalf("name = %q", forAssign[0].Name)
		}
	})

	t.Run("limits task done to a member's own tasks, and shows an officer all", func(t *testing.T) {
		// ports: task-done "limits task.done to a member's own tasks, and shows an officer all"
		w := newTaskWorld(t)
		me := testsupport.FakeID()
		eventID, _ := w.eventWithPost()
		mine := w.newTask(eventID, me, "Pickertest mine")
		theirs := w.newTask(eventID, testsupport.FakeID(), "Pickertest theirs")

		asMember := w.choices("done", "Pickertest", obj{"member": plainOf(me)})
		asOfficer := w.choices("done", "Pickertest", obj{"member": officerOf(testsupport.FakeID())})

		requireEqual(t, values(asMember), []string{mine.ID})
		for _, id := range []string{mine.ID, theirs.ID} {
			if !slices.Contains(values(asOfficer), id) {
				t.Errorf("the officer's list %v lacks %s", values(asOfficer), id)
			}
		}
	})

	t.Run("cleans hostile text out of a label and keeps it valid", func(t *testing.T) {
		// ports: task-done "cleans hostile text out of a label and keeps it valid"
		w := newTaskWorld(t)
		me := testsupport.FakeID()
		eventID, _ := w.eventWithPost()
		symbols := w.newTask(eventID, me, "Hostiletest ***")
		onlySymbols := w.newTask(eventID, me, "***")
		long := w.newTask(eventID, me, "Hostiletest "+strings.Repeat("x", 900))
		astral := w.newTask(eventID, me, "Hostiletest "+strings.Repeat("\U0001F389", 400))
		hostile := w.newTask(eventID, me, "Hostiletest <@&1> @everyone https://evil.example\n# x")

		found := w.choices("done", "", obj{"member": plainOf(me)})

		want := []string{symbols.ID, onlySymbols.ID, long.ID, astral.ID, hostile.ID}
		got := values(found)
		slices.Sort(want)
		slices.Sort(got)
		requireEqual(t, got, want)
		for _, c := range found {
			if safetext.TextLength(c.Name) > 100 || strings.ContainsAny(c.Name, "<@:/#\n") {
				t.Errorf("label %q", c.Name)
			}
			if c.Value == onlySymbols.ID {
				requireEqual(t, c.Name, onlySymbols.ID[:8]+" due "+farDue)
			}
		}
	})

	t.Run("finds a task by its short ID, first, and only within the caller's rows", func(t *testing.T) {
		// ports: task-done "finds a task by its short ID, first, and only within the caller's rows"
		w := newTaskWorld(t)
		me := testsupport.FakeID()
		eventID, _ := w.eventWithPost()
		mine := w.newTask(eventID, me, "Idsearch mine")
		theirs := w.newTask(eventID, testsupport.FakeID(), "Idsearch theirs")
		self := obj{"member": plainOf(me)}

		asMember := w.choices("done", mine.ID[:8], self)
		oneDigit := w.choices("done", mine.ID[:1], self)
		notMine := w.choices("done", theirs.ID[:8], self)
		asOfficer := w.choices("done", theirs.ID[:8], obj{"member": officerOf(testsupport.FakeID())})

		if len(asMember) == 0 || asMember[0].Value != mine.ID {
			t.Errorf("asMember = %v", asMember)
		}
		if !slices.Contains(values(oneDigit), mine.ID) {
			t.Errorf("oneDigit = %v", oneDigit)
		}
		if slices.Contains(values(notMine), theirs.ID) {
			t.Errorf("notMine = %v", notMine)
		}
		if len(asOfficer) == 0 || asOfficer[0].Value != theirs.ID {
			t.Errorf("asOfficer = %v", asOfficer)
		}
	})

	t.Run("stays inside the caller's rows for hostile search text", func(t *testing.T) {
		// ports: task-done "stays inside the caller's rows for %s"
		for name, typed := range map[string]string{
			"a comma filter": "x,deleted_at.not.is.null",
			"a percent":      "%",
			"an underscore":  "_",
			"a backslash":    `\`,
			"NUL":            "x\x00y",
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				me := testsupport.FakeID()
				eventID, _ := w.eventWithPost()
				mine := w.newTask(eventID, me, "Hostileterm row")
				w.newTask(eventID, testsupport.FakeID(), "Hostileterm other")

				for _, id := range values(w.choices("done", typed, obj{"member": plainOf(me)})) {
					requireEqual(t, id, mine.ID)
				}
			})
		}
	})

	t.Run("offers a done task to delete, marked done and after open ones", func(t *testing.T) {
		// ports: task-notices "deleting a done task: offers it in the picker, marked done and after open ones"
		w := newTaskWorld(t)
		doneEvent, _ := w.eventWithPost()
		done := w.newTask(doneEvent, testsupport.FakeID(), "Deletetest finished")
		w.run(w.router, taskArg("done", done.ID, obj{"member": officerOf(testsupport.FakeID())}))
		openEvent, _ := w.eventWithPost()
		open := w.newTask(openEvent, testsupport.FakeID(), "Deletetest waiting")

		found := w.choices("delete", "Deletetest", obj{"member": officerOf(testsupport.FakeID())})

		requireEqual(t, values(found), []string{open.ID, done.ID})
		requireContains(t, found[1].Name, "done, due")
		if strings.Contains(found[0].Name, "done,") {
			t.Errorf("an open task is marked done: %q", found[0].Name)
		}
	})
}

// ---- /task done and the button ----

func TestTaskDone(t *testing.T) {
	t.Run("lets the assignee finish by command", func(t *testing.T) {
		// ports: task-done "lets the assignee finish by command"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")

		w.run(w.router, taskArg("done", task.ID, obj{"member": plainOf(assignee)}))

		requireEqual(t, w.row(task.ID).Status, "done")
		requireContains(t, w.edits()[0], "Marked done")
		requireEqual(t, len(w.posts.refreshes()), 1)
	})

	t.Run("lets the assignee click on a public message, answering privately in a new reply", func(t *testing.T) {
		// ports: task-done "lets the assignee click on a public message, answering privately in a new reply"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")

		got := w.run(w.router, clickDone(task.ID, obj{"member": plainOf(assignee)}))

		requireEqual(t, got.reply, deferredMessage)
		requireEqual(t, w.row(task.ID).Status, "done")
		requireContains(t, w.edits()[0], "Marked done")
		requireEqual(t, len(w.td.posted()), 0)
	})

	t.Run("lets an admin finish someone else's task", func(t *testing.T) {
		// ports: task-done "lets %s finish someone else's task"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		w.run(w.router, clickDone(task.ID, obj{"member": adminOf(testsupport.FakeID())}))

		requireEqual(t, w.row(task.ID).Status, "done")
	})

	t.Run("refuses a non-assignee who clicks, privately and with no change", func(t *testing.T) {
		// ports: task-done "refuses a non-assignee who clicks, privately and with no change"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		got := w.run(w.router, clickDone(task.ID, obj{"member": plainOf(testsupport.FakeID())}))

		requireEqual(t, got.reply, deferredMessage)
		requireEqual(t, w.edits()[0], refusal)
		requireEqual(t, w.row(task.ID).Status, "open")
	})

	t.Run("makes marking twice a friendly no-op, for button and command", func(t *testing.T) {
		// ports: task-done "makes marking twice a friendly no-op, for button and command"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")
		clicker := plainOf(assignee)

		w.run(w.router, clickDone(task.ID, obj{"member": clicker}))
		w.run(w.router, clickDone(task.ID, obj{"member": clicker}))
		w.run(w.router, taskArg("done", task.ID, obj{"member": clicker}))

		edits := w.edits()
		requireContains(t, edits[1], "already done")
		requireContains(t, edits[2], "already done")
		requireEqual(t, len(w.posts.refreshes()), 1)
	})

	t.Run("gives an unknown, another guild's and a deleted task the one refusal, even for its assignee", func(t *testing.T) {
		// ports: task-done "gives %s task the one refusal, even for its assignee"
		for _, which := range []string{"an unknown", "another guild's", "a deleted"} {
			t.Run(which, func(t *testing.T) {
				w := newTaskWorld(t)
				assignee := testsupport.FakeID()
				taskID := unknownID
				switch which {
				case "a deleted":
					eventID, _ := w.eventWithPost()
					taskID = w.newTask(eventID, assignee, "Book the room").ID
					w.exec(`UPDATE discord_bot.tasks SET deleted_at = now() WHERE id = $1`, taskID)
				case "another guild's":
					if err := w.b.Admin.QueryRow(t.Context(), `INSERT INTO discord_bot.tasks (event_id, guild_id, assignee_id, description, due_date, created_by)
						SELECT id, guild_id, $1, 'Foreign', '2040-01-01', $1 FROM discord_bot.events WHERE id = $2 RETURNING id::text`,
						assignee, w.foreignEvent).Scan(&taskID); err != nil {
						t.Fatal(err)
					}
				}

				got := w.run(w.router, clickDone(taskID, obj{"member": plainOf(assignee)}))

				requireEqual(t, w.answer(got), refusal)
				if status := w.row(taskID).Status; status != "" && status != "open" {
					t.Fatalf("status = %q", status)
				}
			})
		}
	})

	t.Run("refuses a task on a closed event, with a reason, for those allowed", func(t *testing.T) {
		// ports: task-done "refuses a task on a closed event, with a reason, for those allowed"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")
		w.closeEvent(eventID)

		w.run(w.router, clickDone(task.ID, obj{"member": plainOf(assignee)}))

		requireContains(t, w.edits()[0], "closed or deleted")
		requireEqual(t, w.row(task.ID).Status, "open")
	})

	t.Run("lets two clicks at once mark it done once", func(t *testing.T) {
		// ports: clicks-and-retries "a double click on Done" through the handler; the
		// statement race itself is in internal/db/bot (TestTaskRaces).
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")

		w.runTogether(w.router,
			clickDone(task.ID, obj{"member": plainOf(assignee)}),
			clickDone(task.ID, obj{"member": plainOf(assignee)}))

		requireEqual(t, w.row(task.ID).Status, "done")
		marked, already := 0, 0
		for _, text := range w.edits() {
			switch {
			case strings.Contains(text, "Marked done"):
				marked++
			case strings.Contains(text, "already done"):
				already++
			}
		}
		if marked != 1 || already != 1 {
			t.Fatalf("edits = %q", w.edits())
		}
	})

	t.Run("lets a Done click that loses to a reassignment say so", func(t *testing.T) {
		// ports: clicks-and-retries "a Done click waiting on a reassign finds the task no longer the clicker's"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee, newAssignee := testsupport.FakeID(), testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")
		deps := w.racing(regexp.MustCompile(`SELECT to_jsonb\(t\) FROM discord_bot\.tasks`), func() {
			if _, err := w.store.EditTask(t.Context(), bot.TaskEdit{
				GuildID: guildID, TaskID: task.ID, ExpectedUpdatedAt: task.UpdatedAt,
				Description: task.Description, DueDate: task.DueDate, AssigneeID: newAssignee, ActorID: testsupport.FakeID(),
			}); err != nil {
				t.Error(err)
			}
		})

		w.runWith(w.router, clickDone(task.ID, obj{"member": plainOf(assignee)}), deps)

		if row := w.row(task.ID); row.Status != "open" || row.Assignee != newAssignee {
			t.Fatalf("row = %+v", row)
		}
		requireContains(t, w.edits()[0], "reassigned or deleted")
	})
}

// ---- /task reopen ----

func TestTaskReopen(t *testing.T) {
	t.Run("lets an officer reopen a done task, noting it in the post without a ping", func(t *testing.T) {
		// ports: task-done "lets an officer reopen a done task, noting it in the post without a ping"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		who := testsupport.FakeID()

		w.run(w.router, taskArg("reopen", task.ID, obj{"member": officerOf(who)}))
		requireContains(t, w.edits()[0], "isn't done")

		w.markDoneInDB(task.ID)
		w.run(w.router, taskArg("reopen", task.ID, obj{"member": officerOf(who)}))

		requireEqual(t, w.row(task.ID).Status, "open")
		requireContains(t, w.edits()[1], "Reopened:")
		notices := w.td.posted()
		if len(notices) != 1 {
			t.Fatalf("notices = %+v", notices)
		}
		requireEqual(t, notices[0].Content, "Task "+task.ID[:8]+" reopened by <@"+who+">.")
		requireEqual(t, notices[0].AllowedMentions.Users, []string{})
		requireEqual(t, len(w.posts.refreshes()), 1)
	})

	t.Run("refuses a member, even the assignee", func(t *testing.T) {
		// ports: task-done "refuses a member, even the assignee"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		assignee := testsupport.FakeID()
		task := w.newTask(eventID, assignee, "Book the room")
		w.markDoneInDB(task.ID)

		got := w.run(w.router, taskArg("reopen", task.ID, obj{"member": plainOf(assignee)}))

		requireEqual(t, w.answer(got), refusal)
		requireEqual(t, w.row(task.ID).Status, "done")
	})

	t.Run("still reopens when the note can't be posted, and says so", func(t *testing.T) {
		// ports: reopen.ts "I couldn't note it in the event's post."
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")
		w.markDoneInDB(task.ID)
		w.td.sendErr = &client.Error{Operation: client.OpSendMessage, Failure: client.Failure{Kind: client.FailureNetwork}}

		w.run(w.router, taskArg("reopen", task.ID, obj{"member": officerOf(testsupport.FakeID())}))

		requireEqual(t, w.row(task.ID).Status, "open")
		requireContains(t, w.edits()[0], "Reopened:", "couldn't note it")
	})
}

// ---- what an officer is told after a change ----

func TestTaskNotices(t *testing.T) {
	t.Run("says what happened after a notice's send fails", func(t *testing.T) {
		// ports: task-notices "when the notice's send fails"
		for name, tc := range map[string]struct {
			failure  client.Failure
			expected string
		}{
			"no answer": {client.Failure{Kind: client.FailureNetwork}, "may not have been mentioned"},
			"a refusal": {client.Failure{Kind: client.FailureAPI, Status: 400, Code: 160005, HasCode: true}, "was not mentioned"},
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				_, threadID := w.eventWithPost()
				w.td.sendErr = &client.Error{Operation: client.OpSendMessage, Failure: tc.failure}
				person := testsupport.FakeID()

				w.run(w.router, assignPayload(person, "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

				requireContains(t, w.edits()[0], "<@"+person+"> "+tc.expected)
			})
		}
	})

	t.Run("warns the officer when the person can't view the forum, and still saves and posts", func(t *testing.T) {
		// ports: task-notices "the person's access to the forum: warns the officer on assign, and still saves and posts"
		w := newTaskWorld(t)
		crew := testsupport.FakeID()
		w.td.roles = []discord.GuildRole{role(guildID, "everyone", viewBit, 0, false), role(crew, "crew", nil, 1, false)}
		w.td.channel = &discord.GuildChannel{ID: theForum, Name: "forum", Type: discord.ChannelGuildForum, Overwrites: []discord.PermissionOverwrite{
			{ID: guildID, Type: discord.OverwriteForRole, Allow: new(big.Int), Deny: viewBit},
			{ID: crew, Type: discord.OverwriteForRole, Allow: viewBit, Deny: new(big.Int)},
		}}
		_, threadID := w.eventWithPost()
		person := testsupport.FakeID()

		w.run(w.router, assignPayload(person, "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

		text := w.edits()[0]
		requireContains(t, text, "<@"+person+"> was mentioned", "<@"+person+"> can't view this event's forum", "/mytasks")
		requireEqual(t, len(w.td.posted()), 1)
	})

	t.Run("does not warn when the person can view it", func(t *testing.T) {
		// ports: notify.ts reachWarning, the quiet case
		w := newTaskWorld(t)
		crew := testsupport.FakeID()
		w.td.roles = []discord.GuildRole{role(guildID, "everyone", viewBit, 0, false), role(crew, "crew", nil, 1, false)}
		w.td.channel = &discord.GuildChannel{ID: theForum, Name: "forum", Type: discord.ChannelGuildForum, Overwrites: []discord.PermissionOverwrite{
			{ID: guildID, Type: discord.OverwriteForRole, Allow: new(big.Int), Deny: viewBit},
			{ID: crew, Type: discord.OverwriteForRole, Allow: viewBit, Deny: new(big.Int)},
		}}
		w.td.memberRoles = []string{crew}
		_, threadID := w.eventWithPost()

		w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

		if strings.Contains(w.edits()[0], "can't view") {
			t.Fatalf("edit = %q", w.edits()[0])
		}
	})

	t.Run("keeps the task and says reminders are off until the forum is back", func(t *testing.T) {
		// ports: task-notices "under a removed forum"
		w := newTaskWorld(t)
		removed := testsupport.FakeID()
		w.addChannel(removed, "removed")
		eventID := w.eventIn(guildID, removed, testsupport.FakeID())
		w.td.sendErr = &client.Error{Operation: client.OpSendMessage, Failure: client.Failure{Kind: client.FailureUnmanagedTarget, ChannelID: removed}}
		person := testsupport.FakeID()

		w.run(w.router, assignPayload(person, "Book the room", farDue, eventID, obj{"member": officerOf(testsupport.FakeID())}, nil))

		requireEqual(t, len(w.tasksOn(eventID)), 1)
		requireContains(t, w.edits()[0], "<@"+person+"> was not mentioned", "no longer managed", "reminders for this task are off", "/config")
	})

	t.Run("says the post is out of date when the overview can't be updated", func(t *testing.T) {
		// ports: task-notices "when the overview can't be updated: says so after /task assign, and when the refresh throws"
		for name, set := range map[string]func(*taskPosts){
			"a redraw that did not take": func(p *taskPosts) { p.stale = true },
			"a redraw that panics":       func(p *taskPosts) { p.boom = true },
		} {
			t.Run(name, func(t *testing.T) {
				w := newTaskWorld(t)
				set(w.posts)
				_, threadID := w.eventWithPost()

				w.run(w.router, assignPayload(testsupport.FakeID(), "Book the room", farDue, "", with(obj{"member": officerOf(testsupport.FakeID())}, inThread(threadID)), nil))

				requireContains(t, w.edits()[0], "Assigned task", "couldn't update the task list in the event's post")
			})
		}
	})
}

// ---- text typed instead of a picker choice ----

func TestTaskTypedChoice(t *testing.T) {
	doneTyped := func(w *taskWorld, typed string, fields obj) string {
		w.t.Helper()
		w.run(w.router, taskArg("done", typed, fields))
		return w.discord.last().Content
	}

	t.Run("takes an assignee's whole short ID for their own task", func(t *testing.T) {
		// ports: task-notices "takes an assignee's whole short ID for their own task"
		w := newTaskWorld(t)
		assignee := testsupport.FakeID()
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, assignee, "Book the room")

		requireContains(t, doneTyped(w, task.ID[:8], obj{"member": plainOf(assignee)}), "Marked done")
		requireEqual(t, w.row(task.ID).Status, "done")
	})

	t.Run("does not reach someone else's task, or say it exists", func(t *testing.T) {
		// ports: task-notices "does not reach someone else's task, or say it exists"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		task := w.newTask(eventID, testsupport.FakeID(), "Book the room")

		requireContains(t, doneTyped(w, task.ID[:8], obj{"member": plainOf(testsupport.FakeID())}), "Pick a choice from the list")
		requireEqual(t, w.row(task.ID).Status, "open")
	})

	t.Run("won't guess between two tasks sharing a short ID", func(t *testing.T) {
		// ports: task-notices "won't guess between two tasks sharing a short ID"
		w := newTaskWorld(t)
		eventID, _ := w.eventWithPost()
		shared := "abcd1234"
		ids := []string{shared + "-0000-4000-8000-000000000001", shared + "-0000-4000-8000-000000000002"}
		for _, id := range ids {
			w.exec(`INSERT INTO discord_bot.tasks (id, event_id, guild_id, assignee_id, description, due_date, created_by)
				VALUES ($1, $2, $3, $4, 'Book the room', $5, $6)`, id, eventID, guildID, testsupport.FakeID(), farDue, testsupport.FakeID())
		}

		requireContains(t, doneTyped(w, shared, obj{"member": officerOf(testsupport.FakeID())}), "Pick a choice from the list")
		for _, id := range ids {
			requireEqual(t, w.row(id).Status, "open")
		}
	})

	t.Run("answers text that is no ID with the pick-from-list message", func(t *testing.T) {
		// ports: shared.ts PICK_FROM_LIST
		w := newTaskWorld(t)

		requireContains(t, doneTyped(w, "the room task", obj{"member": officerOf(testsupport.FakeID())}), "Pick a choice from the list")
	})
}

// ---- before setup, and with a failing database ----

func TestTaskWithoutAUsableDatabase(t *testing.T) {
	someTask := "11111111-1111-4111-8111-111111111111"

	t.Run("says the server is not set up, for the command and the button", func(t *testing.T) {
		// ports: task-manage "says the server is not set up for %s before setup"
		for name, payload := range map[string]obj{
			"/task done": taskArg("done", someTask, obj{"member": plainMember}),
			"the button": componentPayload("task.done:"+someTask, obj{"member": plainMember}, nil),
		} {
			t.Run(name, func(t *testing.T) {
				w := newConfigWorld(t, nil, nil, fakeData{})

				got := w.run(w.router, payload)

				if got.deferred || got.content() != wantNotReady {
					t.Fatalf("deferred=%v content=%q", got.deferred, got.content())
				}
				requireEqual(t, len(w.discord.all()), 0)
			})
		}
	})

	t.Run("answers a click with the fixed text when tasks can't be read", func(t *testing.T) {
		// ports: task-manage "answers %s with the fixed text when tasks can't be read" (a click;
		// /mytasks is the member handler's)
		w := newTaskWorld(t)
		w.breakRead("tasks")

		w.run(w.router, componentPayload("task.done:"+someTask, with(obj{"member": plainMember}, publicMessage()), nil))

		edits := w.edits()
		if len(edits) != 1 {
			t.Fatalf("edits = %q", edits)
		}
		requireContains(t, edits[0], "Something went wrong")
	})
}

// ---- the definition ----

func TestTaskCommandDefinition(t *testing.T) {
	_, commands := registry(t)
	var task *CommandDefinition
	for i := range commands {
		if commands[i].Name == "task" {
			task = &commands[i]
		}
	}
	if task == nil {
		t.Fatal("no /task command is registered")
	}
	var names []string
	options := map[string]CommandOption{}
	for _, sub := range task.Options {
		names = append(names, sub.Name)
		options[sub.Name] = sub
		if sub.Type != discord.OptionSubcommand {
			t.Errorf("%s is not a subcommand", sub.Name)
		}
	}
	requireEqual(t, names, []string{"assign", "edit", "delete", "done", "reopen"})
	for _, name := range []string{"edit", "delete", "done", "reopen"} {
		first := options[name].Options[0]
		if first.Name != "task" || !first.Autocomplete || !first.Required {
			t.Errorf("/task %s option %+v", name, first)
		}
	}
	assign := options["assign"].Options
	requireEqual(t, len(assign), 4)
	if assign[1].MaxLength != bot.MaxTaskDescriptionLength || assign[2].MaxLength != 10 || !assign[3].Autocomplete || assign[3].Required {
		t.Errorf("/task assign options %+v", assign)
	}
}

// The TypeScript hashes updated_at after isoTimestamp (db/parsers.ts) made Postgres's text
// ISO, and versionFingerprint hashes that, so a Confirm button shown by one backend and
// clicked in the other matches only if Go builds the same text and the same hash. The
// golden file holds what the TypeScript's own functions give for each way Postgres writes
// a timestamp. It is frozen output of the TypeScript bot (P34), edited only on purpose.
//
// ports: shared.ts versionFingerprint, parsers.ts isoTimestamp
func TestVersionFingerprintMatchesTheTypeScriptBot(t *testing.T) {
	raw, err := os.ReadFile("testdata/version-fingerprint.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Postgres, ISO, Fingerprint string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 4 {
		t.Fatalf("%d cases in the golden file", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.Postgres, func(t *testing.T) {
			at, err := time.Parse("2006-01-02 15:04:05.999999999-07", tc.Postgres)
			if err != nil {
				t.Fatal(err)
			}
			requireEqual(t, formatVersion(at), tc.ISO)
			// The session's zone does not matter: pgx hands over an instant.
			requireEqual(t, formatVersion(at.In(time.FixedZone("x", -5*3600))), tc.ISO)
			requireEqual(t, versionFingerprint(at), tc.Fingerprint)
		})
	}
}
