package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// ports: sites/discord-bot/test/db/router.test.ts

var (
	fixedRefusal = obj{
		"type": float64(discord.ResponseChannelMessageWithSource),
		"data": obj{
			"content": lib.RefusedMessage, "flags": ephemeralFlags,
			"allowed_mentions": obj{"parse": []any{}, "users": []any{}},
		},
	}
	noChoices = obj{
		"type": float64(discord.ResponseApplicationCommandAutocompleteResult),
		"data": obj{"choices": []any{}},
	}
	someUUID = "11111111-1111-4111-8111-111111111111"
)

// recorder remembers what the test routes were called with.
type recorder struct {
	mu    sync.Mutex
	calls []any
}

func (r *recorder) add(v any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, v)
}

func (r *recorder) all() []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

type scopeAndTyped struct {
	scope lib.AutocompleteFilter
	typed string
}

// testRouter holds the routes of the TypeScript test's TEST_HANDLERS.
type testRouter struct {
	*Router
	finished  *recorder
	deadlines []time.Duration
	mu        sync.Mutex
}

func done(text safetext.SafeText) FinishFunc {
	return func(context.Context, *FinishContext, Values) (discord.MessageInput, error) {
		return discord.MessageInput{Content: text}, nil
	}
}

func newTestRouter(t *testing.T) *testRouter {
	t.Helper()
	tr := &testRouter{finished: &recorder{}}
	finishing := func(record any, text safetext.SafeText) FinishFunc {
		return func(_ context.Context, _ *FinishContext, values Values) (discord.MessageInput, error) {
			if record == nil {
				tr.finished.add(slices.Clone(values))
			} else {
				tr.finished.add(record)
			}
			return discord.MessageInput{Content: text}, nil
		}
	}
	handler := Handler{
		Commands: []CommandDefinition{
			{Name: "ping", Description: "Public"},
			{Name: "config.admin", Description: "Admin tier"},
			{Name: "config.boom", Description: "Throws"},
			{Name: "event", Description: "With a subcommand", Options: []CommandOption{{Type: discord.OptionSubcommand, Name: "one", Description: "One"}}},
		},
		Routes: []*Route{
			CommandRoute(CommandInput{
				Path: "ping", Gate: NoRow(lib.ActionPing),
				Reply: func(*RouteContext) (discord.Body[discord.DirectResponse], error) { return refusalReply, nil },
			}),
			CommandRoute(CommandInput{Path: "config.admin", Gate: NoRow(lib.ActionConfigView), Finish: finishing("admin", lit("hi"))}),
			CommandRoute(CommandInput{
				Path: "config.boom", Gate: NoRow(lib.ActionConfigView),
				Finish: func(context.Context, *FinishContext, Values) (discord.MessageInput, error) {
					return discord.MessageInput{}, errors.New("row text")
				},
			}),
			CommandRoute(CommandInput{Path: "event one", Gate: NoRow(lib.ActionEventList), Finish: finishing("event one", lit("hi"))}),
			ComponentRoute(CustomIDInput{
				Prefix: "config.test-change", Fields: []FieldKind{FieldVersion, FieldSnowflake},
				Gate: NoRow(lib.ActionConfigChange), ChangesState: true, Finish: finishing(nil, lit("done")),
			}),
			ComponentRoute(CustomIDInput{
				Prefix: "config.test-look", Fields: []FieldKind{FieldUUID},
				Gate: NoRow(lib.ActionConfigView), Finish: finishing(nil, lit("seen")),
			}),
			ModalRoute(CustomIDInput{
				Prefix: "config.test-submit", Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
				Finish: finishing("modal", lit("sent")),
			}),
		},
		Autocompletes: []*AutocompleteRoute{{
			Path: "event one", Action: lib.ActionEventStatus,
			Choices: func(_ context.Context, rc *RouteContext, scope lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error) {
				tr.finished.add(scopeAndTyped{scope, typed})
				tr.mu.Lock()
				tr.deadlines = append(tr.deadlines, rc.DB.Deadline())
				tr.mu.Unlock()
				return []discord.AutocompleteChoice{{Name: safetext.PlainLit("Choice"), Value: "value"}}, nil
			},
		}},
	}
	router, err := NewRouter(handler)
	if err != nil {
		t.Fatal(err)
	}
	tr.Router = router
	return tr
}

// setupWorld is a world whose guild has run /setup, as the TypeScript test's default seed.
func setupWorld(t *testing.T, data fakeData) *world {
	t.Helper()
	w := newWorld(t, data)
	w.setConfig(&[]configRow{defaultConfig()}[0])
	return w
}

func requireEqual(t testing.TB, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestTheRegisteredTables(t *testing.T) {
	router, commands := registry(t)

	// it("has a route for every registered command and subcommand")
	var paths []string
	for _, definition := range commands {
		paths = append(paths, commandsOf(definition)...)
	}
	var routes []string
	for _, route := range router.Routes() {
		if route.Surface == SurfaceCommand {
			routes = append(routes, route.Key)
		}
	}
	slices.Sort(paths)
	slices.Sort(routes)
	if len(paths) == 0 || !slices.Equal(paths, routes) {
		t.Fatalf("commands %v, routes %v", paths, routes)
	}

	// it("maps the action of every route, including every custom_id prefix")
	if len(router.Routes()) == 0 {
		t.Fatal("no routes")
	}
	for _, route := range router.Routes() {
		if _, ok := router.Tier(route.Action); !ok {
			t.Errorf("route %s has an action with no tier", route.Key)
		}
		// it("has every state-changing route on an action that is not public")
		if tier, _ := router.Tier(route.Action); route.ChangesState && tier == lib.TierPublic {
			t.Errorf("route %s changes state on a public action", route.Key)
		}
	}
}

func TestNewRouterFails(t *testing.T) {
	finish := done(lit("x"))
	panelButton := func(prefix string) *Route {
		return ComponentRoute(CustomIDInput{Prefix: prefix, Gate: NoRow(lib.ActionConfigView), Finish: finish})
	}
	forged := func() *Route {
		route := panelButton("config.x")
		copied := *route.gate // a copy of a real gate with its check replaced
		copied.tierOnly = true
		route.gate = &copied
		return route
	}
	unmapped := func() *Route {
		route := panelButton("config.x")
		route.Action = "__proto__"
		return route
	}

	for _, tt := range []struct {
		name     string
		handlers func() []Handler
		message  string
	}{
		{"a route with an unmapped action", func() []Handler { return []Handler{{Routes: []*Route{unmapped()}}} }, "unmapped action"},
		{"a copy of a real gate with its check replaced", func() []Handler { return []Handler{{Routes: []*Route{forged()}}} }, "gate not made by this module"},
		{"a tier-only gate beside a reply, which would check no row at all", func() []Handler {
			return []Handler{{
				Commands: []CommandDefinition{{Name: "task", Description: "x"}},
				Routes: []*Route{CommandRoute(CommandInput{
					Path: "task", Gate: TierOnly(lib.ActionTaskEdit),
					Reply: func(*RouteContext) (discord.Body[discord.DirectResponse], error) { return refusalReply, nil },
				})},
			}}
		}, "checks no row"},
		{"a gate made for another action", func() []Handler {
			route := panelButton("config.x")
			route.Action = lib.ActionConfigChange
			return []Handler{{Routes: []*Route{route}}}
		}, "gate not made by this module"},
		{"a public route that does more than reply", func() []Handler {
			return []Handler{{
				Commands: []CommandDefinition{{Name: "ping", Description: "x"}},
				Routes:   []*Route{CommandRoute(CommandInput{Path: "ping", Gate: NoRow(lib.ActionPing), Finish: finish})},
			}}
		}, "public, so it can only reply"},
		{"a no-row gate on an action that needs a row", func() []Handler {
			return []Handler{{
				Commands: []CommandDefinition{{Name: "task", Description: "x"}},
				Routes:   []*Route{CommandRoute(CommandInput{Path: "task", Gate: NoRow(lib.ActionTaskEdit), Finish: finish})},
			}}
		}, "does not fit the row"},
		{"a badly formed prefix", func() []Handler {
			return []Handler{{Routes: []*Route{panelButton("config.X:")}}}
		}, "badly formed prefix"},
		{"a route of another command's family", func() []Handler {
			return []Handler{{Routes: []*Route{panelButton("event.x")}}}
		}, "does not match action"},
		{"a duplicate route", func() []Handler {
			return []Handler{{Routes: []*Route{panelButton("config.x"), panelButton("config.x")}}}
		}, "duplicate route"},
		{"a command with no route", func() []Handler {
			return []Handler{{Commands: []CommandDefinition{{Name: "ping", Description: "x"}}}}
		}, "has no route"},
		{"a route with no command", func() []Handler {
			return []Handler{{Routes: []*Route{CommandRoute(CommandInput{Path: "ping", Gate: NoRow(lib.ActionPing), Reply: func(*RouteContext) (discord.Body[discord.DirectResponse], error) { return refusalReply, nil }})}}}
		}, "has no registered command"},
	} {
		t.Run("fails on "+tt.name, func(t *testing.T) {
			_, err := NewRouter(tt.handlers()...)
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("error = %v, want one containing %q", err, tt.message)
			}
		})
	}
}

func TestNamesThatExistOnEveryObject(t *testing.T) {
	for _, name := range []string{"constructor", "__proto__"} {
		t.Run("refuses "+name+" as a command, subcommand, custom_id or picker, with no database read", func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			for _, payload := range []obj{
				commandPayload(name, nil, nil),
				commandPayload("event", nil, obj{"options": []any{obj{"type": 1, "name": name}}}),
				componentPayload(name+":1", nil, nil),
				modalPayload(name, nil),
			} {
				got := w.run(tr.Router, payload)
				requireEqual(t, got.reply, fixedRefusal)
				if got.deferred {
					t.Fatal("a refusal was deferred")
				}
			}
			requireEqual(t, w.run(tr.Router, autocompletePayload(name, "x", nil)).reply, noChoices)
			if n := w.sent.n.Load(); n != 0 {
				t.Fatalf("sent %d statements, want 0", n)
			}
		})
	}
}

func TestCustomIDParsing(t *testing.T) {
	id := testsupport.FakeID()
	for _, tt := range []struct {
		name     string
		customID any
	}{
		{"an extra field", "config.test-change:3:" + id + ":" + id},
		{"a version too big for the column", "config.test-change:2147483648:" + id},
		{"a bad UUID", "config.test-look:not-a-uuid"},
		{"a custom_id that is not a string", nil},
	} {
		t.Run("refuses "+tt.name+", with no database read", func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			got := w.run(tr.Router, componentPayload(tt.customID, nil, nil))
			requireEqual(t, got.reply, fixedRefusal)
			if len(tr.finished.all()) != 0 || w.sent.n.Load() != 0 {
				t.Fatalf("ran %v, sent %d", tr.finished.all(), w.sent.n.Load())
			}
		})
	}
}

func TestAuthorizationOnEveryKindOfInteraction(t *testing.T) {
	id := testsupport.FakeID()
	for _, tt := range []struct {
		name    string
		payload func() obj
	}{
		{"a command", func() obj { return commandPayload("config.admin", obj{"member": officer}, nil) }},
		{"a subcommand", func() obj {
			return commandPayload("event", obj{"member": plainMember}, obj{"options": []any{obj{"type": 1, "name": "one"}}})
		}},
		{"a button", func() obj { return componentPayload("config.test-look:"+someUUID, obj{"member": officer}, nil) }},
		{"a modal", func() obj { return modalPayload("config.test-submit", obj{"member": officer}) }},
	} {
		t.Run("refuses "+tt.name+" below the tier, before any work", func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			got := w.run(tr.Router, tt.payload())
			requireEqual(t, got.reply, fixedRefusal)
			if got.deferred || len(tr.finished.all()) != 0 {
				t.Fatalf("deferred %v, ran %v", got.deferred, tr.finished.all())
			}
			// Only the config read, which the tier check needs.
			if n := w.sent.n.Load(); n != 1 {
				t.Fatalf("sent %d statements, want 1", n)
			}
			if w.claims() != 0 {
				t.Fatal("claimed an interaction")
			}
		})
	}

	for name, who := range map[string]obj{"a role": adminMember, "the Administrator bit": administrator} {
		t.Run("allows "+name, func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			w.run(tr.Router, componentPayload("config.test-change:3:"+id, obj{"member": who}, nil))
			if len(tr.finished.all()) != 1 {
				t.Fatalf("ran %d times, want 1", len(tr.finished.all()))
			}
		})
	}

	t.Run("says the server is not set up for everything but public routes before setup", func(t *testing.T) {
		w := newWorld(t, fakeData{})
		tr := newTestRouter(t)
		got := w.run(tr.Router, commandPayload("config.admin", obj{"member": administrator}, nil))
		if got.content() != wantNotReady {
			t.Fatalf("content = %q", got.content())
		}
	})

	for _, tt := range []struct {
		name string
		who  obj
	}{
		{"no permissions", obj{"user": obj{"id": id}, "roles": []any{}}},
		{"numeric permissions", obj{"user": obj{"id": id}, "roles": []any{}, "permissions": 8}},
		{"a bad role", obj{"user": obj{"id": id}, "roles": []any{"x"}, "permissions": "8"}},
	} {
		t.Run("refuses a member with "+tt.name, func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			got := w.run(tr.Router, commandPayload("config.admin", obj{"member": tt.who}, nil))
			requireEqual(t, got.reply, fixedRefusal)
			if w.sent.n.Load() != 0 {
				t.Fatalf("sent %d statements, want 0", w.sent.n.Load())
			}
		})
	}

	t.Run("answers a public route with no database or Discord settings at all", func(t *testing.T) {
		w := newWorld(t, fakeData{})
		tr := newTestRouter(t)
		real, _ := registry(t)
		missing := Dependencies{
			DB:       func() (*bot.Store, error) { t.Error("read the database"); return nil, errors.New("no settings") },
			FinishDB: func() (*bot.Store, error) { t.Error("read the database"); return nil, errors.New("no settings") },
			Discord: func() (client.Client, error) {
				t.Error("built a Discord client")
				return nil, errors.New("no settings")
			},
		}

		test := w.runWith(tr.Router, commandPayload("ping", nil, nil), missing)
		live := w.runWith(real, commandPayload("ping", nil, nil), missing)

		requireEqual(t, test.reply, fixedRefusal)
		if live.content() != "Pong!" || live.reply["data"].(obj)["flags"] != ephemeralFlags {
			t.Fatalf("reply = %v", live.reply)
		}
	})
}

func TestPrivateReplies(t *testing.T) {
	t.Run("defers a command privately, and a click as an update", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)

		command := w.run(tr.Router, commandPayload("config.admin", nil, nil))
		click := w.run(tr.Router, componentPayload("config.test-look:"+someUUID, nil, nil))

		requireEqual(t, command.reply, obj{
			"type": float64(discord.ResponseDeferredChannelMessageWithSource),
			"data": obj{"flags": float64(discord.MessageFlagEphemeral)},
		})
		requireEqual(t, click.reply, obj{"type": float64(discord.ResponseDeferredMessageUpdate)})
		if edits := w.discord.all(); len(edits) != 2 || len(edits[0].Components) != 0 || edits[0].Components == nil {
			t.Fatalf("edits = %+v, want each to clear the components", edits)
		}
	})

	for name, message := range map[string]any{
		"a public message": obj{"id": testsupport.FakeID(), "flags": 0},
		"no message":       nil,
	} {
		t.Run("refuses a click on "+name+", with no reads", func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			got := w.run(tr.Router, componentPayload("config.test-look:"+someUUID, obj{"message": message}, nil))
			requireEqual(t, got.reply, fixedRefusal)
			if len(tr.finished.all()) != 0 || w.sent.n.Load() != 0 {
				t.Fatalf("ran %v, sent %d", tr.finished.all(), w.sent.n.Load())
			}
		})
	}
}

func TestClaims(t *testing.T) {
	id := testsupport.FakeID()

	t.Run("claims once before a state-changing route runs, and not for one that changes nothing", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)
		payload := componentPayload("config.test-change:3:"+id, nil, nil)

		w.run(tr.Router, componentPayload("config.test-look:"+someUUID, nil, nil))
		if w.claims() != 0 {
			t.Fatal("a route that changes nothing claimed")
		}
		w.run(tr.Router, payload)

		if got := w.count(`SELECT count(*)::int FROM discord_bot.interaction_claims WHERE interaction_id = $1`, payload["id"]); got != 1 || w.claims() != 1 {
			t.Fatalf("claims for the interaction %d, in all %d, want 1", got, w.claims())
		}
	})

	for name, build := range map[string]func() obj{
		"a click":        func() obj { return componentPayload("config.test-change:3:"+id, nil, nil) },
		"a modal submit": func() obj { return modalPayload("config.test-submit", nil) },
	} {
		t.Run("runs a replayed "+name+" once and answers Discord once", func(t *testing.T) {
			w := setupWorld(t, fakeData{})
			tr := newTestRouter(t)
			payload := build()

			w.run(tr.Router, payload)
			w.run(tr.Router, payload)

			if len(tr.finished.all()) != 1 || len(w.discord.all()) != 1 {
				t.Fatalf("ran %d times, edited %d times, want once each", len(tr.finished.all()), len(w.discord.all()))
			}
		})
	}

	t.Run("does not run if the claim fails, and says so privately", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)
		w.breakWrite("interaction_claims")

		w.run(tr.Router, componentPayload("config.test-change:3:"+id, nil, nil))

		if len(tr.finished.all()) != 0 {
			t.Fatal("ran after a failed claim")
		}
		if got := w.discord.last().Content; got != maybeSaved {
			t.Fatalf("edit = %q", got)
		}
	})
}

func TestFailures(t *testing.T) {
	throwing, err := NewRouter(Handler{Routes: []*Route{
		ComponentRoute(CustomIDInput{
			Prefix: "config.write-fails", Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
			Finish: func(context.Context, *FinishContext, Values) (discord.MessageInput, error) {
				return discord.MessageInput{}, errors.New("thrown")
			},
		}),
		ComponentRoute(CustomIDInput{
			Prefix: "config.read-fails", Gate: NoRow(lib.ActionConfigView),
			Finish: func(context.Context, *FinishContext, Values) (discord.MessageInput, error) {
				return discord.MessageInput{}, errors.New("thrown")
			},
		}),
		ComponentRoute(CustomIDInput{
			Prefix: "config.panics", Gate: NoRow(lib.ActionConfigView),
			Finish: func(context.Context, *FinishContext, Values) (discord.MessageInput, error) {
				panic("row text")
			},
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("does not claim a failed write saved nothing, since it may have", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		w.run(throwing, componentPayload("config.write-fails", nil, nil))
		if got := w.discord.last().Content; got != maybeSaved {
			t.Fatalf("edit = %q", got)
		}
	})

	t.Run("says nothing was changed for a failed read", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		w.run(throwing, componentPayload("config.read-fails", nil, nil))
		if got := w.discord.last().Content; !strings.Contains(got, "Nothing else was changed") {
			t.Fatalf("edit = %q", got)
		}
	})

	t.Run("says only try again when the first read fails", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)
		w.breakRead("guild_config")

		got := w.run(tr.Router, commandPayload("config.admin", nil, nil))

		if !strings.Contains(got.content(), "Something went wrong") || got.reply["data"].(obj)["flags"] != ephemeralFlags || got.deferred {
			t.Fatalf("reply = %v, deferred %v", got.reply, got.deferred)
		}
	})

	t.Run("shows a thrown error as the fixed text and logs only its type", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)

		w.run(tr.Router, commandPayload("config.boom", nil, nil))

		edits := w.discord.all()
		if len(edits) != 1 || !strings.Contains(edits[0].Content, "Something went wrong") {
			t.Fatalf("edits = %+v", edits)
		}
		logs := w.logs.String()
		if !strings.Contains(logs, "config.view") || strings.Contains(logs, "row text") {
			t.Fatalf("log = %s", logs)
		}
	})

	t.Run("keeps what a panic quotes out of the log, and still answers", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		w.run(throwing, componentPayload("config.panics", nil, nil))
		if got := w.discord.last().Content; !strings.Contains(got, "Something went wrong") {
			t.Fatalf("edit = %q", got)
		}
		if strings.Contains(w.logs.String(), "row text") {
			t.Fatalf("log = %s", w.logs.String())
		}
	})

	t.Run("finishes even if Discord refuses the edit, so the work after the reply never fails outward", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)
		w.discord.editError = errors.New("thrown")

		got := w.run(tr.Router, commandPayload("config.boom", nil, nil))

		if got.reply == nil {
			t.Fatal("no reply")
		}
	})
}

func TestAutocomplete(t *testing.T) {
	payload := func(typed any, who obj) obj {
		return autocompletePayload("event", typed, obj{"member": who, "data": obj{
			"type": 1, "name": "event",
			"options": []any{obj{"type": 1, "name": "one", "options": []any{obj{"name": "event", "type": 3, "value": typed, "focused": true}}}},
		}})
	}

	t.Run("gives the route what is left of one deadline after the config read", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)
		start := time.Now()
		var reads atomic.Int64
		// The first read of the clock starts the request, and every later one is 1.5 s on.
		deps := w.deps
		deps.Now = func() time.Time {
			if reads.Add(1) == 1 {
				return start
			}
			return start.Add(1500 * time.Millisecond)
		}
		deps.DB = func() (*bot.Store, error) { return w.store.WithDeadline(2200 * time.Millisecond), nil }

		w.runWith(tr.Router, payload("text", officer), deps)

		requireEqual(t, tr.deadlines, []time.Duration{700 * time.Millisecond})
	})

	t.Run("passes the scope and the text to the route", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		tr := newTestRouter(t)

		got := w.run(tr.Router, payload("text", officer))

		requireEqual(t, tr.finished.all(), []any{scopeAndTyped{lib.AutocompleteFilter{GuildID: guildID}, "text"}})
		requireEqual(t, got.reply["data"], obj{"choices": []any{obj{"name": "Choice", "value": "value"}}})
	})

	for _, tt := range []struct {
		name   string
		config bool
		body   obj
	}{
		{"a member below the tier", true, payload("x", plainMember)},
		{"text over the cap", true, payload(strings.Repeat("x", 101), officer)},
		{"anyone before setup", false, payload("x", administrator)},
	} {
		t.Run("offers nothing to "+tt.name, func(t *testing.T) {
			w := newWorld(t, fakeData{})
			if tt.config {
				w.setConfig(&[]configRow{defaultConfig()}[0])
			}
			tr := newTestRouter(t)

			got := w.run(tr.Router, tt.body)

			requireEqual(t, got.reply, noChoices)
			if len(tr.finished.all()) != 0 {
				t.Fatal("the route ran")
			}
		})
	}
}

func TestNewRouterRefusesAnAutocompleteOnACommandWithNoPicker(t *testing.T) {
	_, err := NewRouter(Handler{
		Commands:      []CommandDefinition{{Name: "ping", Description: "x"}},
		Routes:        []*Route{CommandRoute(CommandInput{Path: "ping", Gate: NoRow(lib.ActionPing), Reply: func(*RouteContext) (discord.Body[discord.DirectResponse], error) { return refusalReply, nil }})},
		Autocompletes: []*AutocompleteRoute{{Path: "ping", Action: lib.ActionPing}},
	})
	if err == nil || !strings.Contains(err.Error(), "cannot use autocomplete") {
		t.Fatalf("error = %v", err)
	}
}

// ports: the describe "the client built by liveDependencies" of the same file. Each case
// runs /task assign on an event whose post is in a forum of one status, with the real
// client and its managed forum check, and Discord's HTTP answered here: a post goes out
// while the forum is active, nothing goes once it is removed or unavailable, and the
// task is kept either way.
func TestTheClientBuiltByLiveDependencies(t *testing.T) {
	for _, tt := range []struct {
		status string
		posts  int
	}{{"active", 1}, {"removed", 0}, {"unavailable", 0}} {
		name := "posts in the event's post while its forum is active"
		if tt.posts == 0 {
			name = "posts nothing once the forum is " + tt.status + ", and keeps the task"
		}
		t.Run(name, func(t *testing.T) {
			w := taskWorldOn(t, configWorldOn(t, buildWorld(t, fakeData{}), configured(), defaultForums()))
			forum, thread := testsupport.FakeID(), testsupport.FakeID()
			w.addChannel(forum, tt.status)
			eventID := w.eventIn(guildID, forum, thread)
			var posted atomic.Int64
			transport := roundTripper(func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/channels/"+thread):
					return jsonResponse(`{"id":"` + thread + `","type":11,"guild_id":"` + guildID + `","parent_id":"` + forum + `"}`), nil
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/channels/"+thread+"/messages"):
					posted.Add(1)
					return jsonResponse(`{"id":"` + testsupport.FakeID() + `"}`), nil
				}
				return nil, errors.New("an unexpected request")
			})
			t.Setenv("DISCORD_BOT_TOKEN", "unit-test-bot-token-value")
			t.Setenv("DISCORD_APP_ID", appID)
			if _, err := LiveDependencies(w.store, nil).Discord(); err != nil {
				t.Fatalf("the live client was not built: %v", err)
			}
			// The same check, with the requests that would reach discord.com answered here.
			live, err := client.New(client.Options{Check: managedChannels{w.store}, HTTPClient: &http.Client{Transport: transport}})
			if err != nil {
				t.Fatal(err)
			}
			w.deps.Discord = func() (client.Client, error) { return sendsThrough{w.td, live}, nil }
			person := testsupport.FakeID()

			w.run(w.router, assignPayload(person, "Book the room", farDue, eventID, obj{"member": officerOf(testsupport.FakeID())}, nil))

			if int(posted.Load()) != tt.posts {
				t.Errorf("posted %d times, want %d", posted.Load(), tt.posts)
			}
			if n := len(w.tasksOn(eventID)); n != 1 {
				t.Errorf("%d tasks on the event, want the one assigned", n)
			}
			if tt.posts == 0 {
				requireContains(t, w.edits()[0], "<@"+person+"> was not mentioned", "no longer managed")
			}
		})
	}

	t.Run("a failed read of the forum refuses the send and says the check failed", func(t *testing.T) {
		w := setupWorld(t, fakeData{})
		w.breakRead("managed_channels")
		allowed, err := (managedChannels{w.store}).IsManaged(t.Context(), guildID, testsupport.FakeID())
		if allowed || err == nil {
			t.Fatalf("IsManaged = %v, %v, want a refusal with an error", allowed, err)
		}
		if strings.Contains(err.Error(), "managed_channels") {
			t.Fatalf("the error passes on the driver's text: %v", err)
		}
	})
}

// sendsThrough is the task world's Discord, except that a post goes through the real
// client, with its managed forum check.
type sendsThrough struct {
	*taskDiscord
	live client.Client
}

func (s sendsThrough) SendMessage(ctx context.Context, target client.SendTarget, body discord.Body[discord.ChannelMessage]) (client.Resource, error) {
	return s.live.SendMessage(ctx, target, body)
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(body)),
	}
}

func TestAProcessWithNoBotDatabaseFailsOnlyTheRoutesThatReadIt(t *testing.T) {
	router, _ := registry(t)
	deps := LiveDependencies(nil, nil)
	w := newWorld(t, fakeData{})
	w.t = t

	if got := w.runWith(router, commandPayload("ping", nil, nil), deps); got.content() != "Pong!" {
		t.Fatalf("ping = %q", got.content())
	}
	interaction, verified := verify(t, commandPayload("config", nil, nil))
	_, err := router.Handle(t.Context(), interaction, verified, deps)
	var failure *lib.ConfigError
	if !errors.As(err, &failure) || failure.Setting != "DISCORD_BOT_DATABASE_URL" {
		t.Fatalf("error = %v, want a ConfigError for DISCORD_BOT_DATABASE_URL", err)
	}
}
