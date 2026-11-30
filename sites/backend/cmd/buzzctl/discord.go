package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

const discordUsage = "usage: buzzctl discord register <guild-id> [<guild-id>...] | buzzctl discord register --print"

// discordAPI is where Discord's REST API is. A test points the registration at its own.
const discordAPI = "https://discord.com/api/v10"

const registerTimeout = 10 * time.Second

// registrationError is a failure whose message was written here and is safe to print.
type registrationError string

func (e registrationError) Error() string { return string(e) }

// commandsJSON is the body Discord is sent: the bot's commands as one JSON array, in
// the form the TypeScript bot's `JSON.stringify(COMMANDS)` gives, so a diff of the two
// shows only a real difference.
func commandsJSON(commands []handlers.CommandDefinition) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(commands); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// registration is one run of `discord register`.
type registration struct {
	appID    string
	token    string
	guildIDs []string
	allowed  map[string]struct{}
	commands []handlers.CommandDefinition
	// pending are the commands the TypeScript bot has and the router does not.
	pending []string
	// apiBase is Discord's API, and httpClient sends to it.
	apiBase    string
	httpClient *http.Client
}

// register replaces the commands of each given server with the router's, and
// nowhere else. Commands are only ever registered per server, never globally, and only in
// servers listed in ALLOWED_GUILD_IDS. Each request replaces that server's whole command
// list, so it refuses while a command the TypeScript bot answers is missing from
// the router: sending the list now would take it away from the server. Every server is
// checked before the first request, and the first refusal stops the run.
func (r registration) register(ctx context.Context, out io.Writer) error {
	if len(r.pending) > 0 {
		return registrationError(fmt.Sprintf(
			"the Go router does not answer /%s yet, and registering replaces the server's whole command list, so it would remove them. Use --print to see what would be sent",
			strings.Join(r.pending, ", /")))
	}
	for i, guildID := range r.guildIDs {
		// Reports the position, because a mistyped argument could be anything.
		if _, ok := r.allowed[guildID]; !ok {
			return registrationError(fmt.Sprintf("Server ID %d on the command line is not in ALLOWED_GUILD_IDS", i+1))
		}
	}
	body, err := commandsJSON(r.commands)
	if err != nil {
		return err
	}
	for _, guildID := range r.guildIDs {
		if err := r.put(ctx, guildID, body); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "Registered %d command(s) in server %s\n", len(r.commands), guildID); err != nil {
			return err
		}
	}
	return nil
}

func (r registration) put(ctx context.Context, guildID string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, registerTimeout)
	defer cancel()
	url := r.apiBase + "/applications/" + r.appID + "/guilds/" + guildID + "/commands"
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bot "+r.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", client.UserAgent)
	response, err := r.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return registrationError(fmt.Sprintf("Discord answered %d for server %s", response.StatusCode, guildID))
	}
	return nil
}

// describeFailure is what is printed of an error. Errors from elsewhere can quote what
// they were given, including the Authorization header, so only the type of those is
// ever printed.
func describeFailure(err error) string {
	var configError *lib.ConfigError
	var registrationFailure registrationError
	switch {
	case errors.As(err, &configError):
		return configError.Error()
	case errors.As(err, &registrationFailure):
		return registrationFailure.Error()
	}
	return fmt.Sprintf("%T", err)
}

// discord runs `buzzctl discord ...`: register [--print] <guild-id>.... With --print it
// writes the commands it would send and reads no setting and sends nothing. Otherwise it
// reads DISCORD_APP_ID, DISCORD_BOT_TOKEN and ALLOWED_GUILD_IDS from the environment.
// What it returns is safe to print.
func discord(ctx context.Context, args []string, out io.Writer) error {
	if err := runDiscord(ctx, args, out); err != nil {
		return errors.New(describeFailure(err))
	}
	return nil
}

func runDiscord(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "register" {
		return registrationError(discordUsage)
	}
	args = args[1:]
	printOnly := slices.Contains(args, "--print")
	guildIDs := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "--print" })

	_, commands, err := handlers.Registry()
	if err != nil {
		return err
	}
	if printOnly && len(guildIDs) == 0 {
		body, err := commandsJSON(commands)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s\n", body)
		return err
	}
	if len(guildIDs) == 0 || printOnly {
		return registrationError(discordUsage)
	}

	appID, err := lib.GetDiscordAppID()
	if err != nil {
		return err
	}
	token, err := lib.GetDiscordBotToken()
	if err != nil {
		return err
	}
	allowed, err := lib.GetAllowedGuildIDs()
	if err != nil {
		return err
	}
	return registration{
		appID: appID, token: token, guildIDs: guildIDs, allowed: allowed, commands: commands,
		pending: handlers.PendingCommands(), apiBase: discordAPI,
		httpClient: newDiscordClient(),
	}.register(ctx, out)
}

// newDiscordClient is the client the registration sends with. A redirect would send the
// token somewhere else, so it follows none.
func newDiscordClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirects are refused")
	}}
}
