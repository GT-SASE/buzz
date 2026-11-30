// Package handlers turns a verified interaction into a reply. To add a command, write
// one file here that returns a Handler, and add it to Registry.
//
// Nothing runs unless a route was found by exact match in a map, and its gate ran
// Authorize or HoldsTierFor with an actor parsed from this interaction's own signed
// payload. Nothing in a custom_id grants anything: it names a route and carries
// validated IDs and a version, and each one is checked again by the handler that
// uses it.
//
// Discord allows 3 seconds for the first reply, so Handle makes one read of at most
// bot.InteractionDeadline before answering, which leaves time for the fixed reply if
// it fails. That read comes before any deferral because it decides whether the route
// runs at all, and some routes answer with a modal, which cannot follow a deferral.
// Anything slower goes in Finish: the reply is a private acknowledgement, and the
// work runs after it on a store with a longer deadline, with a state-changing route
// first claiming the interaction so that a replayed request changes nothing. The
// content of that work goes back through Discord with the interaction's token, so a
// replayer of the HTTP request does not receive it.
//
// Autocomplete is the exception: Discord takes its choices only in the HTTP response,
// so it cannot be deferred, and nothing claims it. Replaying a captured signed request
// inside the signature window gets the choices, read fresh, in the response.
//
// Do not log anything from the payload: only the action and an error's type.
//
// ports: sites/discord-bot/src/handlers/router.ts.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// FieldKind is what a custom_id may carry after its prefix.
type FieldKind int

// The kinds of field a custom_id carries.
const (
	FieldSnowflake FieldKind = iota
	FieldUUID
	FieldVersion
	FieldFingerprint
)

// Values are the fields of a custom_id, parsed: a string for each kind but
// FieldVersion, which is an int32.
type Values []any

// String is the field at i, for a route that declared a string kind there.
func (v Values) String(i int) string { s, _ := v[i].(string); return s }

// Version is the field at i, for a route that declared FieldVersion there.
func (v Values) Version(i int) int32 { n, _ := v[i].(int32); return n }

const separator = ":"

var (
	versionPattern     = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,9})$`)
	fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
	uuidPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// A plain name, so a prefix can never be mistaken for a field or hold a separator.
	prefixPattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,30}$`)
)

func parseField(kind FieldKind, raw string) (any, bool) {
	switch kind {
	case FieldSnowflake:
		return raw, lib.IsSnowflake(raw)
	case FieldUUID:
		return raw, uuidPattern.MatchString(raw)
	case FieldFingerprint:
		return raw, fingerprintPattern.MatchString(raw)
	case FieldVersion:
		if !versionPattern.MatchString(raw) {
			return nil, false
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n > math.MaxInt32 {
			return nil, false
		}
		return int32(n), true //nolint:gosec // G115: n is at most math.MaxInt32, checked above.
	}
	return nil, false
}

func parseFields(kinds []FieldKind, raw []string) (Values, bool) {
	if len(raw) != len(kinds) {
		return nil, false
	}
	values := make(Values, len(kinds))
	for i, kind := range kinds {
		value, ok := parseField(kind, raw[i])
		if !ok {
			return nil, false
		}
		values[i] = value
	}
	return values, true
}

// CommandOption is what Discord allows a command option to say, as sent when
// registering. Only what the handlers use is here.
type CommandOption struct {
	Type        int    `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
	// MaxLength is a string option's limit, in characters. Zero is none.
	MaxLength int `json:"max_length,omitempty"`
	// Autocomplete says the option offers choices as it is typed.
	Autocomplete bool            `json:"autocomplete,omitempty"`
	Options      []CommandOption `json:"options,omitempty"`
}

// CommandDefinition is what Discord allows a command definition to say, as sent
// when registering.
type CommandDefinition struct {
	Name                     string          `json:"name"`
	Description              string          `json:"description"`
	DefaultMemberPermissions string          `json:"default_member_permissions,omitempty"`
	Options                  []CommandOption `json:"options,omitempty"`
}

// RouteContext is what every route can read. All of it comes from this interaction's
// payload and the read the router made.
type RouteContext struct {
	// Payload is read through the parsers in internal/bot/discord.
	Payload  discord.GuildInteraction
	Verified discord.VerifiedInteraction
	Actor    lib.Actor
	// Config is read for this interaction. Nil means setup has not been done, or the
	// route is public and read nothing.
	Config *bot.GuildConfig
	// DB is nil for a public route, which reads nothing.
	DB  *bot.Store
	Now func() time.Time
}

// FinishContext is what a Finish step reads. It runs after the reply, so it has time
// to call Discord.
type FinishContext struct {
	RouteContext
	Discord client.Client
	Posts   Posts
	// Log is for a failure the handler shows and survives, with the action and an error's type.
	Log *slog.Logger
}

// Posts redraws an event's post in its forum. Re-adding a forum redraws the posts it
// holds, and each change to a task or step does. The overview and the hand-offs are
// ported with the event commands, so until then Registry runs with unportedPosts.
type Posts interface {
	// RefreshOverview redraws the event's overview message. It says whether the post
	// is now right.
	RefreshOverview(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) bool
	// RetryHandoffs sends the hand-offs an active event is owed.
	RetryHandoffs(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent)
}

// unportedPosts redraws nothing. Every event post counts as not updated, so a reply
// says so and does not claim a refresh that did not happen.
type unportedPosts struct{}

func (unportedPosts) RefreshOverview(context.Context, *FinishContext, bot.DiscordBotEvent) bool {
	return false
}
func (unportedPosts) RetryHandoffs(context.Context, *FinishContext, bot.DiscordBotEvent) {}

// authConfig is the columns of a config row that decide access.
func authConfig(c *bot.GuildConfig) *lib.AuthorizationConfig {
	if c == nil {
		return nil
	}
	return &lib.AuthorizationConfig{
		GuildID: c.GuildID, OfficerRoleID: c.OfficerRoleID, AdminRoleID: c.AdminRoleID,
		EBoardRoleID: c.EboardRoleID, TreasuryRoleID: c.TreasuryRoleID, MarketingRoleID: c.MarketingRoleID,
	}
}

// Gate decides a route. Only NoRow and TierOnly make one. NoRow passes through
// Authorize. TierOnly checks the tier and leaves the row to its Finish. A gate refers
// to itself, which a copy or a hand-written value cannot do, and NewRouter refuses
// anything else.
type Gate struct {
	action   lib.Action
	tierOnly bool
	self     *Gate
}

func mintGate(action lib.Action, tierOnly bool) *Gate {
	g := &Gate{action: action, tierOnly: tierOnly}
	g.self = g
	return g
}

// NoRow is for an action that needs no row. NewRouter refuses it on one that does.
func NoRow(action lib.Action) *Gate { return mintGate(action, false) }

// TierOnly is for an action on a row, when the router's config read has used the one
// read there is time for before answering. It refuses the wrong tier at once and
// hands over no row, so Finish must load the row and call Authorize itself, and
// NewRouter refuses to pair this gate with a Reply, which would act with no row
// checked.
func TierOnly(action lib.Action) *Gate { return mintGate(action, true) }

func (g *Gate) allows(rc *RouteContext) bool {
	config := authConfig(rc.Config)
	if g.tierOnly {
		return lib.HoldsTierFor(g.action, rc.Actor, config)
	}
	return lib.Authorize(g.action, rc.Actor, config, nil).Allowed()
}

// Surface is where a route is found.
type Surface int

// The surfaces a route sits on.
const (
	SurfaceCommand Surface = iota
	SurfaceComponent
	SurfaceModal
)

// ReplyFunc answers now, from what the router already read.
type ReplyFunc func(rc *RouteContext) (discord.Body[discord.DirectResponse], error)

// FinishFunc acknowledges now and finishes afterwards. Return an error for a failure:
// the router shows the fixed "try again" reply and logs only the error's type.
type FinishFunc func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error)

// Route is one entry in the router's tables. The router runs its gate, then its step.
type Route struct {
	Surface Surface
	// Key is the command path, or the custom_id prefix.
	Key          string
	Action       lib.Action
	ChangesState bool
	// OnPublicMessage is for a component whose message others can see, so it answers
	// in a new private one.
	OnPublicMessage bool
	Fields          []FieldKind
	gate            *Gate
	reply           ReplyFunc
	finish          FinishFunc
}

// CommandInput is a slash command or subcommand. Give it a Reply or a Finish.
type CommandInput struct {
	Path string
	Gate *Gate
	// ChangesState makes a Finish claim the interaction first.
	ChangesState bool
	Reply        ReplyFunc
	Finish       FinishFunc
}

// CommandRoute is a command, by its path: `name`, or `name sub`.
func CommandRoute(in CommandInput) *Route {
	return &Route{
		Surface: SurfaceCommand, Key: in.Path, Action: in.Gate.action, ChangesState: in.ChangesState,
		gate: in.Gate, reply: in.Reply, finish: in.Finish,
	}
}

// CustomIDInput is a button, select or modal. Fields lists what follows the prefix.
// The values are read only as row references: Finish must load and check anything it
// acts on.
type CustomIDInput struct {
	Prefix string
	Fields []FieldKind
	Gate   *Gate
	// OnPublicMessage lets a component sit on a message anyone can see, which it
	// leaves alone: the clicker gets a new private reply, and everyone else who
	// clicks gets their own. Without it a component normally sits on a private panel
	// and redraws that panel.
	OnPublicMessage bool
	ChangesState    bool
	Finish          FinishFunc
}

func customIDRoute(surface Surface, in CustomIDInput) *Route {
	return &Route{
		Surface: surface, Key: in.Prefix, Action: in.Gate.action, ChangesState: in.ChangesState,
		OnPublicMessage: surface == SurfaceComponent && in.OnPublicMessage,
		Fields:          in.Fields, gate: in.Gate, finish: in.Finish,
	}
}

// ComponentRoute is a button or select.
func ComponentRoute(in CustomIDInput) *Route { return customIDRoute(SurfaceComponent, in) }

// ModalRoute is a modal submit.
func ModalRoute(in CustomIDInput) *Route { return customIDRoute(SurfaceModal, in) }

// ID is the custom_id for this route. It fails if the parser here would refuse it.
func (r *Route) ID(values ...any) (string, error) {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = fmt.Sprint(value)
	}
	id := strings.Join(append([]string{r.Key}, parts...), separator)
	parsed, ok := parseFields(r.Fields, parts)
	if !ok || !safetext.IsWithinLimit(id, safetext.LimitCustomID) {
		return "", errors.New("this custom_id would be refused when clicked")
	}
	for i, value := range parsed {
		if fmt.Sprint(value) != parts[i] {
			return "", errors.New("this custom_id would be refused when clicked")
		}
	}
	return id, nil
}

// ChoicesFunc answers an autocomplete request, within the scope the actor may list.
type ChoicesFunc func(ctx context.Context, rc *RouteContext, scope lib.AutocompleteFilter, typed string) ([]discord.AutocompleteChoice, error)

// AutocompleteRoute answers the picker of a command. Its Action must be a command
// with an autocomplete option.
type AutocompleteRoute struct {
	Path    string
	Action  lib.Action
	Choices ChoicesFunc
}

// Handler is what a handler file provides. Its commands must each have a route.
type Handler struct {
	Commands      []CommandDefinition
	Routes        []*Route
	Autocompletes []*AutocompleteRoute
}

// Dependencies is what the router needs from outside. Each is a function, so a
// refusal reads no setting and a missing one fails only the route that needs it.
type Dependencies struct {
	// DB is for the read before the acknowledgement, with a short deadline.
	DB func() (*bot.Store, error)
	// FinishDB is for the work after the acknowledgement, which has longer to run.
	FinishDB func() (*bot.Store, error)
	Discord  func() (client.Client, error)
	// Posts redraws event posts. Nil means unportedPosts.
	Posts Posts
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Log receives the action and the type of each failure, never anything from a
	// payload. Nil means slog.Default.
	Log *slog.Logger
}

func (d Dependencies) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d Dependencies) logger() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

func (d Dependencies) posts() Posts {
	if d.Posts != nil {
		return d.Posts
	}
	return unportedPosts{}
}

// Outcome is what Handle answers.
type Outcome struct {
	// Reply is what the endpoint answers Discord over HTTP.
	Reply discord.Body[discord.DirectResponse]
	// Deferred says Reply only acknowledges: call Finish to do the rest.
	Deferred bool
}

func mustBody[K discord.Kind](body discord.Body[K], err error) discord.Body[K] {
	if err != nil {
		panic("handlers: a fixed reply failed to build: " + err.Error())
	}
	return body
}

func fixedReply(text safetext.SafeText) discord.Body[discord.DirectResponse] {
	return mustBody(discord.NewEphemeralReply(discord.MessageInput{Content: text}))
}

var (
	refusedText     = lit(lib.RefusedMessage)
	notReadyText    = lit("This server hasn't been set up yet. An administrator can run /setup.")
	unavailableText = lit("Something went wrong. Nothing else was changed. Please try again in a moment.")
	// A request that timed out may still have finished in the database, so a route that
	// writes cannot say that nothing changed.
	maybeSavedText = lit("Something went wrong and this may or may not have been saved. Check before trying again.")

	refusalReply     = fixedReply(refusedText)
	notReadyReply    = fixedReply(notReadyText)
	unavailableReply = fixedReply(unavailableText)
	noChoicesReply   = mustBody(discord.NewAutocompleteResult(nil))
)

// Refusal is the one refusal, for an unknown route, a malformed custom_id and a failed
// gate. It says the same as lib.RefusedMessage, so nothing tells a caller which of
// these it was.
func Refusal() discord.Body[discord.DirectResponse] { return refusalReply }

// handlerFailure is a failure of a handler's own, in fixed words that are safe to log.
type handlerFailure string

func (f handlerFailure) Error() string { return string(f) }

// failureDetail is what a failure may be logged as: fixed words and numbers, or the
// error's type.
func failureDetail(err error) string {
	var failure handlerFailure
	var dbFailure *bot.Error
	var discordFailure *client.Error
	switch {
	case errors.As(err, &failure):
		return failure.Error()
	case errors.As(err, &dbFailure):
		return dbFailure.Error()
	case errors.As(err, &discordFailure):
		// Fixed words and numbers only, with no ID, URL or text from Discord.
		return discordFailure.Error()
	default:
		// The type only: another error could quote request data.
		return fmt.Sprintf("%T", err)
	}
}

func logFailure(log *slog.Logger, action lib.Action, err error) {
	log.Error("interaction failed", "action", string(action), "detail", failureDetail(err))
}

func failureInput(route *Route) discord.MessageInput {
	if route.ChangesState {
		return discord.MessageInput{Content: maybeSavedText, Components: []discord.Row{}}
	}
	return discord.MessageInput{Content: unavailableText, Components: []discord.Row{}}
}

func commandsOf(definition CommandDefinition) []string {
	var paths []string
	for _, option := range definition.Options {
		if option.Type == discord.OptionSubcommand {
			paths = append(paths, definition.Name+" "+option.Name)
		}
	}
	if len(paths) == 0 {
		return []string{definition.Name}
	}
	return paths
}

// Router holds the tables built by NewRouter.
type Router struct {
	routes       []*Route
	commands     map[string]*Route
	components   map[string]*Route
	modals       map[string]*Route
	autocomplete map[string]*AutocompleteRoute
	tiers        map[lib.Action]lib.Tier
}

// Routes lists every route, for tests that check what is registered.
func (r *Router) Routes() []*Route { return r.routes }

// Tier is the policy's tier for an action.
func (r *Router) Tier(action lib.Action) (lib.Tier, bool) {
	tier, ok := r.tiers[action]
	return tier, ok
}

// checkRoute is what NewRouter holds every route to, so none of these can reach a
// deployment: an unmapped action, an action from another command's family, a gate
// not made here or for another action, a public route that does more than reply, a
// tier-only gate beside a reply, a gate for a row the action does not have, and a
// badly formed prefix.
func (r *Router) checkRoute(route *Route) error {
	if !lib.IsAction(string(route.Action)) {
		return fmt.Errorf("route %s has an unmapped action", route.Key)
	}
	if route.Surface != SurfaceCommand && !prefixPattern.MatchString(route.Key) {
		return fmt.Errorf("route %s has a badly formed prefix", route.Key)
	}
	family, _, _ := strings.Cut(string(route.Action), ".")
	if first := strings.FieldsFunc(route.Key, func(c rune) bool { return c == ' ' || c == '.' }); len(first) == 0 || first[0] != family {
		return fmt.Errorf("route %s does not match action %s", route.Key, route.Action)
	}
	gate := route.gate
	if gate == nil || gate.self != gate || gate.action != route.Action {
		return fmt.Errorf("route %s has a gate not made by this module", route.Key)
	}
	if (route.reply == nil) == (route.finish == nil) {
		return fmt.Errorf("route %s needs exactly one of a reply and a finish", route.Key)
	}
	scope, _ := lib.ScopeOf(route.Action)
	if (scope == lib.ScopeNone) == gate.tierOnly {
		return fmt.Errorf("route %s has a gate that does not fit the row its action needs", route.Key)
	}
	if gate.tierOnly && route.reply != nil {
		return fmt.Errorf("route %s checks no row, so it cannot just reply", route.Key)
	}
	if r.tiers[route.Action] == lib.TierPublic && (route.ChangesState || route.finish != nil) {
		return fmt.Errorf("route %s is public, so it can only reply", route.Key)
	}
	return nil
}

// NewRouter builds the tables. It fails on any route that checkRoute refuses, a
// duplicate key, a command with no route or a route with no command.
func NewRouter(handlers ...Handler) (*Router, error) {
	r := &Router{
		commands:     map[string]*Route{},
		components:   map[string]*Route{},
		modals:       map[string]*Route{},
		autocomplete: map[string]*AutocompleteRoute{},
		tiers:        lib.CommandPolicy(),
	}
	defined := map[string]struct{}{}
	for _, handler := range handlers {
		for _, definition := range handler.Commands {
			for _, path := range commandsOf(definition) {
				defined[path] = struct{}{}
			}
		}
		for _, route := range handler.Routes {
			if err := r.checkRoute(route); err != nil {
				return nil, err
			}
			table := map[Surface]map[string]*Route{
				SurfaceCommand: r.commands, SurfaceComponent: r.components, SurfaceModal: r.modals,
			}[route.Surface]
			if _, taken := table[route.Key]; taken {
				return nil, fmt.Errorf("duplicate route %s", route.Key)
			}
			table[route.Key] = route
			r.routes = append(r.routes, route)
		}
		for _, route := range handler.Autocompletes {
			if !lib.IsAction(string(route.Action)) {
				return nil, fmt.Errorf("route %s has an unmapped action", route.Path)
			}
			if !lib.IsAutocompleteCommand(string(route.Action)) {
				return nil, fmt.Errorf("route %s cannot use autocomplete", route.Path)
			}
			if _, taken := r.autocomplete[route.Path]; taken {
				return nil, fmt.Errorf("duplicate route %s", route.Path)
			}
			r.autocomplete[route.Path] = route
		}
	}
	for path := range defined {
		if _, ok := r.commands[path]; !ok {
			return nil, fmt.Errorf("command %s has no route", path)
		}
	}
	for path := range r.commands {
		if _, ok := defined[path]; !ok {
			return nil, fmt.Errorf("route %s has no registered command", path)
		}
	}
	for path := range r.autocomplete {
		if _, ok := defined[path]; !ok {
			return nil, fmt.Errorf("route %s has no registered command", path)
		}
	}
	return r, nil
}

func customIDTarget(table map[string]*Route, customID string) (*Route, Values, bool) {
	if !safetext.IsWithinLimit(customID, safetext.LimitCustomID) {
		return nil, nil, false
	}
	prefix, rest, _ := strings.Cut(customID, separator)
	route, ok := table[prefix]
	if !ok {
		return nil, nil, false
	}
	var raw []string
	if strings.Contains(customID, separator) {
		raw = strings.Split(rest, separator)
	}
	values, ok := parseFields(route.Fields, raw)
	return route, values, ok
}

func (r *Router) findTarget(payload discord.GuildInteraction) (*Route, Values, bool) {
	raw := payload.Raw()
	if command, ok := discord.ParseChatInputCommand(raw); ok {
		path, ok := discord.CommandPath(command)
		route, found := r.commands[path]
		return route, nil, ok && found
	}
	if customID, ok := discord.ParseComponentInteraction(raw); ok {
		return customIDTarget(r.components, customID)
	}
	if customID, ok := discord.ParseModalInteraction(raw); ok {
		return customIDTarget(r.modals, customID)
	}
	return nil, nil, false
}

type verdict int

const (
	verdictRun verdict = iota
	verdictRefused
	verdictNotReady
	verdictUnavailable
)

type resolved struct {
	route             *Route
	values            Values
	rc                RouteContext
	updatesItsMessage bool
}

// resolve finds the route and runs everything before it: the target, the actor, the
// private-message check, the config read and the gate. openDB picks the store, so
// Handle reads on the short deadline and Finish on the longer one.
func (r *Router) resolve(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, openDB func() (*bot.Store, error), now func() time.Time) (resolved, verdict, error) {
	route, values, found := r.findTarget(payload)
	actor, actorOK := payload.Actor()
	if !found || !actorOK {
		return resolved{}, verdictRefused, nil
	}
	// A deferred update edits the message the click came from, so it must be private.
	updatesItsMessage := route.Surface == SurfaceComponent && !route.OnPublicMessage
	if updatesItsMessage && !discord.IsOnEphemeralMessage(payload.Raw()) {
		return resolved{}, verdictRefused, nil
	}
	rc := RouteContext{Payload: payload, Verified: verified, Actor: actor, Now: now}
	tier := r.tiers[route.Action]
	// A public action must work before setup and with no database settings.
	if tier != lib.TierPublic {
		store, err := openDB()
		if err != nil {
			return resolved{}, verdictRun, err
		}
		rc.DB = store
		config, err := store.GetGuildConfig(ctx, actor.GuildID)
		if err != nil {
			return resolved{}, verdictUnavailable, nil
		}
		rc.Config = config
		// Only an administrator running /setup can act with no settings.
		if config == nil && (tier != lib.TierBindings || !actor.IsAdministrator) {
			return resolved{}, verdictNotReady, nil
		}
	}
	if !route.gate.allows(&rc) {
		return resolved{}, verdictRefused, nil
	}
	return resolved{route: route, values: values, rc: rc, updatesItsMessage: updatesItsMessage}, verdictRun, nil
}

// Handle answers one verified interaction. A route that has more to do acknowledges
// privately and sets Deferred, and the endpoint then calls Finish. The error is for
// a setting that is missing or a reply that could not be built, and is a 500.
func (r *Router) Handle(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, deps Dependencies) (Outcome, error) {
	raw := payload.Raw()
	if command, ok := discord.ParseAutocompleteRequest(raw); ok {
		path, pathOK := discord.CommandPath(command)
		route, found := r.autocomplete[path]
		if !pathOK || !found {
			return Outcome{Reply: noChoicesReply}, nil
		}
		return r.answerAutocomplete(ctx, payload, verified, deps, route)
	}

	target, outcome, err := r.resolve(ctx, payload, verified, deps.DB, deps.now)
	if err != nil {
		return Outcome{}, err
	}
	switch outcome {
	case verdictRefused:
		return Outcome{Reply: refusalReply}, nil
	case verdictNotReady:
		return Outcome{Reply: notReadyReply}, nil
	case verdictUnavailable:
		return Outcome{Reply: unavailableReply}, nil
	case verdictRun:
	}

	route := target.route
	if route.reply != nil {
		reply, err := route.reply(&target.rc)
		return Outcome{Reply: reply}, err
	}
	// Built now, so a missing setting fails while Discord can still be told.
	if _, err := deps.Discord(); err != nil {
		return Outcome{}, err
	}
	if _, err := deps.FinishDB(); err != nil {
		return Outcome{}, err
	}
	if target.updatesItsMessage {
		return Outcome{Reply: discord.DeferredUpdate(), Deferred: true}, nil
	}
	return Outcome{Reply: discord.DeferredEphemeralReply(), Deferred: true}, nil
}

func (r *Router) answerAutocomplete(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, deps Dependencies, route *AutocompleteRoute) (Outcome, error) {
	none := Outcome{Reply: noChoicesReply}
	actor, actorOK := payload.Actor()
	typed, typedOK := discord.FocusedOptionOf(payload.Raw())
	if !actorOK || !typedOK || !safetext.IsWithinLimit(typed.Value, safetext.LimitAutocompleteChoiceValue) {
		return none, nil
	}
	started := deps.now()
	store, err := deps.DB()
	if err != nil {
		return Outcome{}, err
	}
	config, err := store.GetGuildConfig(ctx, actor.GuildID)
	if err != nil {
		return none, nil
	}
	scope, ok := lib.AutocompleteScope(route.Action, actor, authConfig(config))
	if !ok {
		return none, nil
	}
	// Autocomplete cannot defer, so every read shares the one deadline.
	left := store.Deadline() - deps.now().Sub(started)
	if left <= 0 {
		return none, nil
	}
	rc := &RouteContext{Payload: payload, Verified: verified, Actor: actor, Config: config, DB: store.WithDeadline(left), Now: deps.now}
	choices, err := route.Choices(ctx, rc, scope, typed.Value)
	if err != nil {
		logFailure(deps.logger(), route.Action, err)
		return none, nil
	}
	body, err := discord.NewAutocompleteResult(choices)
	if err != nil {
		logFailure(deps.logger(), route.Action, err)
		return none, nil
	}
	return Outcome{Reply: body}, nil
}

// Finish runs the work a deferred route left for after its acknowledgement, and
// answers through Discord with the interaction's token. It resolves the route again,
// on the longer deadline: whatever was true when Handle ran is not assumed, so a role
// removed since then counts. It never fails outward: a failure becomes an edit of the
// reply, and a log line of the action and the failure's type.
func (r *Router) Finish(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, deps Dependencies) {
	log := deps.logger()
	discordClient, err := deps.Discord()
	if err != nil {
		// A ConfigError names the setting and never holds its value.
		log.Error("interaction finish could not start", "detail", fmt.Sprintf("%T", err))
		return
	}
	edit := func(input discord.MessageInput) error {
		if input.Components == nil {
			input.Components = []discord.Row{}
		}
		body, err := discord.NewMessageEdit(input)
		if err != nil {
			return err
		}
		_, err = discordClient.EditEphemeralReply(ctx, verified, body)
		return err
	}
	say := func(action lib.Action, text safetext.SafeText) {
		if err := edit(discord.MessageInput{Content: text}); err != nil {
			logFailure(log, action, err)
		}
	}

	target, outcome, err := r.resolve(ctx, payload, verified, deps.FinishDB, deps.now)
	switch {
	case err != nil:
		log.Error("interaction finish could not start", "detail", fmt.Sprintf("%T", err))
		return
	case outcome == verdictRefused:
		say("", refusedText)
		return
	case outcome == verdictNotReady:
		say("", notReadyText)
		return
	case outcome == verdictUnavailable:
		say("", unavailableText)
		return
	case target.route.finish == nil:
		// Only a route that defers was ever handed to Finish.
		say(target.route.Action, refusedText)
		return
	}
	fc := &FinishContext{RouteContext: target.rc, Discord: discordClient, Posts: deps.posts(), Log: log}
	r.runFinish(ctx, log, target.route, target.values, fc, edit)
}

// errReplay stops a replayed interaction: the first delivery has the reply to give.
var errReplay = errors.New("interaction already claimed")

func (r *Router) runFinish(ctx context.Context, log *slog.Logger, route *Route, values Values, fc *FinishContext, edit func(discord.MessageInput) error) {
	err := func() (err error) {
		// A panic is a failure like any other. Only its type is kept, because its
		// value could quote request data.
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("panic: %T", recovered)
			}
		}()
		if route.ChangesState {
			claimed, err := fc.DB.ClaimInteraction(ctx, fc.Verified.ID())
			if err != nil {
				return err
			}
			if !claimed {
				return errReplay
			}
		}
		input, err := route.finish(ctx, fc, values)
		if err != nil {
			return err
		}
		return edit(input)
	}()
	if err == nil || errors.Is(err, errReplay) {
		return
	}
	logFailure(log, route.Action, err)
	if err := edit(failureInput(route)); err != nil {
		logFailure(log, route.Action, err)
	}
}
