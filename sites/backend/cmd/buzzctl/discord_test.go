package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
)

// ports: sites/discord-bot/scripts/register-commands.test.ts, and the commands as
// the TypeScript bot registers them, which testdata/commands.golden.json holds. Regenerate
// it with `bun cmd/buzzctl/testdata/gen-golden.ts` from sites/backend.

const (
	appID      = "444444444444444444"
	guildA     = "111111111111111111"
	guildB     = "222222222222222222"
	otherGuild = "333333333333333333"
	token      = "token-that-must-not-be-printed"
)

// golden is the TypeScript bot's commands, one compact JSON text for each, keyed by name.
func golden(t *testing.T) (names []string, byName map[string][]byte) {
	t.Helper()
	raw, err := os.ReadFile("testdata/commands.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(raw, &elements); err != nil {
		t.Fatal(err)
	}
	byName = map[string][]byte{}
	for _, element := range elements {
		var named struct{ Name string }
		if err := json.Unmarshal(element, &named); err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, element); err != nil {
			t.Fatal(err)
		}
		names = append(names, named.Name)
		byName[named.Name] = compact.Bytes()
	}
	return names, byName
}

func registered(t *testing.T) []handlers.CommandDefinition {
	t.Helper()
	_, commands, err := handlers.Registry()
	if err != nil {
		t.Fatal(err)
	}
	return commands
}

func TestEveryCommandGoRegistersIsTheOneTypeScriptRegisters(t *testing.T) {
	_, want := golden(t)
	for _, command := range registered(t) {
		got, err := commandsJSON([]handlers.CommandDefinition{command})
		if err != nil {
			t.Fatal(err)
		}
		// One command as a JSON array holds exactly the command's own text.
		got = bytes.TrimSuffix(bytes.TrimPrefix(got, []byte("[")), []byte("]"))
		if !bytes.Equal(got, want[command.Name]) {
			t.Errorf("/%s differs from the TypeScript bot's:\n go: %s\n ts: %s", command.Name, got, want[command.Name])
		}
	}
}

// TODO(P27, P28): these are the commands the registration still lacks. Each of the two
// PRs adds its handler to handlers.Registry and drops its name from the pending list, and
// this test fails until both are done, so none can be left out of what is registered.
func TestCommandsTheGoRouterDoesNotHaveYetAreTheOnesListedAsPending(t *testing.T) {
	names, _ := golden(t)
	var have []string
	for _, command := range registered(t) {
		have = append(have, command.Name)
	}
	var missing []string
	for _, name := range names {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	pending := handlers.PendingCommands()
	slices.Sort(pending)
	if !slices.Equal(missing, pending) {
		t.Fatalf("the TypeScript bot registers %v that Go does not, but PendingCommands lists %v", missing, pending)
	}
	for _, name := range have {
		if !slices.Contains(names, name) {
			t.Errorf("Go registers /%s, which the TypeScript bot does not", name)
		}
	}
}

func TestPrintShowsTheCommandsAndSendsNothing(t *testing.T) {
	t.Setenv("DISCORD_APP_ID", "")
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("ALLOWED_GUILD_IDS", "")
	var out bytes.Buffer

	if err := discord(t.Context(), []string{"register", "--print"}, &out); err != nil {
		t.Fatal(err)
	}

	want, err := commandsJSON(registered(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(out.String(), "\n"); got != string(want) {
		t.Fatalf("printed %s, want %s", got, want)
	}
}

// discordFake records what the registration sent, as Discord's API would receive it.
type discordFake struct {
	mu       sync.Mutex
	requests []*http.Request
	bodies   [][]byte
	status   int
}

func (f *discordFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	w.WriteHeader(f.status)
}

// complete is a registration with nothing pending, against a fake Discord.
func complete(t *testing.T, status int, guildIDs ...string) (registration, *discordFake) {
	t.Helper()
	fake := &discordFake{status: status}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return registration{
		appID: appID, token: token, guildIDs: guildIDs,
		allowed:  map[string]struct{}{guildA: {}, guildB: {}},
		commands: registered(t), apiBase: server.URL, httpClient: server.Client(),
	}, fake
}

func TestRegistrationReplacesTheCommandsOfEachGivenServerAndNowhereElse(t *testing.T) {
	r, fake := complete(t, http.StatusOK, guildA, guildB)
	var out bytes.Buffer

	if err := r.register(t.Context(), &out); err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, request := range fake.requests {
		paths = append(paths, request.Method+" "+request.URL.Path)
	}
	wantPaths := []string{
		"PUT /applications/" + appID + "/guilds/" + guildA + "/commands",
		"PUT /applications/" + appID + "/guilds/" + guildB + "/commands",
	}
	if !slices.Equal(paths, wantPaths) {
		t.Fatalf("requests = %v, want %v", paths, wantPaths)
	}
	want, _ := commandsJSON(r.commands)
	first := fake.requests[0]
	if first.Header.Get("Authorization") != "Bot "+token || first.Header.Get("Content-Type") != "application/json" ||
		first.Header.Get("User-Agent") != client.UserAgent {
		t.Errorf("headers = %v", first.Header)
	}
	for _, body := range fake.bodies {
		if !bytes.Equal(body, want) {
			t.Errorf("body = %s, want %s", body, want)
		}
	}
	count := strconv.Itoa(len(r.commands))
	if got := out.String(); got != "Registered "+count+" command(s) in server "+guildA+"\nRegistered "+count+" command(s) in server "+guildB+"\n" {
		t.Errorf("printed %q", got)
	}
}

func TestRegistrationSendsNothingIfAnyServerIsNotAllowed(t *testing.T) {
	r, fake := complete(t, http.StatusOK, guildA, otherGuild)

	err := r.register(t.Context(), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "Server ID 2 on the command line is not in ALLOWED_GUILD_IDS") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("sent %d requests", len(fake.requests))
	}
}

func TestRegistrationStopsAtTheFirstRefusalWithoutPrintingTheToken(t *testing.T) {
	r, fake := complete(t, http.StatusForbidden, guildA, guildB)

	err := r.register(t.Context(), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "403 for server "+guildA) || strings.Contains(describeFailure(err), token) {
		t.Fatalf("error = %v", err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("sent %d requests, want 1", len(fake.requests))
	}
}

func TestRegistrationRefusesWhileACommandIsMissingFromTheRouter(t *testing.T) {
	r, fake := complete(t, http.StatusOK, guildA)
	r.pending = []string{"event", "task"}

	err := r.register(t.Context(), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "/event, /task") || !strings.Contains(err.Error(), "remove them") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("sent %d requests", len(fake.requests))
	}
}

func TestRegistrationRefusesARedirect(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	t.Cleanup(elsewhere.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	r := registration{
		appID: appID, token: token, guildIDs: []string{guildA}, allowed: map[string]struct{}{guildA: {}},
		commands: registered(t), apiBase: redirecting.URL,
		httpClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	// The production client refuses outright; this one shows the redirect is not a success.
	if err := r.register(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("error = %v", err)
	}
}

func TestDescribeFailurePrintsOnlyTheTypeOfAnUnexpectedError(t *testing.T) {
	err := &os.PathError{Op: "Bot " + token, Path: token, Err: os.ErrClosed}
	if got := describeFailure(err); got != "*fs.PathError" || strings.Contains(got, token) {
		t.Fatalf("printed %q", got)
	}
}

func TestDiscordCommandReadsItsSettingsAndNeverPrintsTheirValues(t *testing.T) {
	for name, tt := range map[string]struct {
		appID, token, allowed string
		args                  []string
		want                  string
	}{
		"no guild":               {appID, token, guildA, []string{"register"}, "usage: buzzctl discord register"},
		"no subcommand":          {appID, token, guildA, nil, "usage: buzzctl discord register"},
		"an app ID not an ID":    {"not-an-id", token, guildA, []string{"register", guildA}, "DISCORD_APP_ID"},
		"a token with a newline": {appID, "head-not-printed\ntail-not-printed", guildA, []string{"register", guildA}, "DISCORD_BOT_TOKEN"},
		"no allowed servers":     {appID, token, "", []string{"register", guildA}, "ALLOWED_GUILD_IDS"},
		"a malformed server":     {appID, token, "oops", []string{"register", guildA}, "ALLOWED_GUILD_IDS"},
		"print with a guild":     {appID, token, guildA, []string{"register", "--print", guildA}, "usage: buzzctl discord register"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DISCORD_APP_ID", tt.appID)
			t.Setenv("DISCORD_BOT_TOKEN", tt.token)
			t.Setenv("ALLOWED_GUILD_IDS", tt.allowed)

			err := discord(context.Background(), tt.args, io.Discard)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
			for _, secret := range []string{"head-not-printed", "tail-not-printed", token, "not-an-id", "oops"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error prints %q: %v", secret, err)
				}
			}
		})
	}
}

func TestWithCommandsStillPendingTheRealCommandRefusesBeforeAnyRequest(t *testing.T) {
	// The command's own run, with its own HTTP client: it must refuse with no network.
	t.Setenv("DISCORD_APP_ID", appID)
	t.Setenv("DISCORD_BOT_TOKEN", token)
	t.Setenv("ALLOWED_GUILD_IDS", guildA)
	if len(handlers.PendingCommands()) == 0 {
		t.Skip("nothing is pending: the real command would send")
	}

	err := discord(t.Context(), []string{"register", guildA}, io.Discard)

	if err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("error = %v", err)
	}
}
