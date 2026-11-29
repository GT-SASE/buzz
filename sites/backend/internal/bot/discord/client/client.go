// Package client is the one package meant to call Discord's REST API.
//
// Every send names its target, and the injected check must accept that target
// before the send is made. A thread is judged by its parent, which comes from
// Discord or from a signed payload and never from the caller. The only exception
// is an ephemeral first response or an edit of one, which is seen by the invoking
// user alone and posts nothing to the channel.
//
// Nothing here logs, and errors carry no request or response content and no
// underlying cause: URLs can hold interaction tokens, bodies hold user text, and
// lower-level errors can quote either.
//
// Make one Client per run or request. It remembers within its lifetime that the
// token was refused or a channel is unavailable, and does not ask Discord again,
// because Discord restricts an IP after too many 401, 403 and 429 responses.
//
// golangci-lint's forbidigo rule refuses the usual ways to build or send an
// outbound HTTP request in every other bot package. It is a guard for review, not
// a sandbox: the one way out is this package by convention.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

const (
	apiBase = "https://discord.com/api/v10"
	webBase = "https://discord.com/channels"
	// UserAgent is how the bot names itself. Discord asks bots to give a URL.
	UserAgent      = "DiscordBot (https://github.com/GT-SASE/discordBot)"
	requestTimeout = 10 * time.Second
	maxAttempts    = 3
	// maxResponseBytes bounds what one response may make this process hold.
	maxResponseBytes = 16 << 20

	defaultRetryWait = time.Second
	// Discord drops an interaction that is not answered within 3 seconds.
	defaultCallbackBudget  = 2500 * time.Millisecond
	defaultOperationBudget = 8 * time.Second
)

// A deferred reply can take a moment to exist after the acknowledgement, and
// Discord's webhook routes can fail for a moment. The total stays inside the
// operation budget.
var originalRetryWaits = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}

// Discord error codes that callers are expected to act on.
const (
	CodeUnknownChannel     = 10003
	CodeUnknownMessage     = 10008
	CodeUnknownInteraction = 10062
	CodeMissingAccess      = 50001
	CodeMissingPermissions = 50013
	CodeThreadArchived     = 50083
	CodeForumTagRequired   = 40067
	CodeAutoModBlocked     = 200000
)

// ChannelTarget names a channel of a guild. Take the IDs, and any message ID,
// from a row loaded for this guild, never from a custom_id or command input.
type ChannelTarget struct {
	GuildID   string
	ChannelID string
}

// ThreadTarget names a thread of a guild. Its parent is never taken from the
// caller: the client asks Discord.
type ThreadTarget struct {
	GuildID  string
	ThreadID string
}

// SendTarget is a channel or a thread that a message goes to.
type SendTarget interface {
	ids() (guildID, channelID string)
}

func (t ChannelTarget) ids() (string, string) { return t.GuildID, t.ChannelID }
func (t ThreadTarget) ids() (string, string)  { return t.GuildID, t.ThreadID }

// ManagedChannelCheck decides whether the bot may post to a channel of a guild.
// A thread's ID is unknown to it and the client then asks about the thread's
// parent. An error returned from here refuses the send, as does any answer other
// than true, and so does running past the operation's budget. IsManaged must stop
// when ctx is done: the client stops waiting then, but cannot stop the call.
type ManagedChannelCheck interface {
	IsManaged(ctx context.Context, guildID, channelID string) (bool, error)
}

// FailureKind says what went wrong.
type FailureKind string

const (
	// FailureInvalidTarget: an ID, token or interaction was malformed. Nothing was sent.
	FailureInvalidTarget FailureKind = "invalid_target"
	// FailureUnmanagedTarget: the check refused the channel. Nothing was sent.
	FailureUnmanagedTarget FailureKind = "unmanaged_target"
	// FailureCheckFailed: the check failed or ran out of time, so the send was refused.
	FailureCheckFailed FailureKind = "check_failed"
	// FailureNotForum: forum posts can only be created in a forum or media channel.
	FailureNotForum FailureKind = "not_forum"
	// FailureNotEphemeral: could not confirm that this response or reply is ephemeral.
	FailureNotEphemeral FailureKind = "not_ephemeral"
	// FailureRateLimited: still limited after the retries, or the wait would not
	// fit the budget.
	FailureRateLimited FailureKind = "rate_limited"
	// FailureUnauthorized: Discord refused the bot token. Nothing further will
	// work in this run.
	FailureUnauthorized FailureKind = "unauthorized"
	// FailureChannelUnavailable: Discord said it cannot use this channel. Do not
	// try it again.
	FailureChannelUnavailable FailureKind = "channel_unavailable"
	// FailureBudgetExhausted: the operation's time ran out before a request could start.
	FailureBudgetExhausted FailureKind = "budget_exhausted"
	// FailureAPI: Discord refused a request. HasCode is false if it sent no usable code.
	FailureAPI FailureKind = "api"
	// FailureNetwork: no response arrived, so a send may or may not have taken effect.
	FailureNetwork FailureKind = "network"
	// FailureInvalidResponse: a success response did not have the expected shape.
	FailureInvalidResponse FailureKind = "invalid_response"
)

// Failure is what went wrong, with only the fields its kind uses set. It holds
// no request or response content.
type Failure struct {
	Kind FailureKind
	// ChannelID is set for unmanaged_target, check_failed, not_forum and
	// channel_unavailable.
	ChannelID string
	// Status is set for channel_unavailable, api and invalid_response.
	Status  int
	Code    int
	HasCode bool
	// RetryAfterMs and Attempts are set for rate_limited. Scope is
	// X-RateLimit-Scope: user, global or shared, if Discord sent it.
	RetryAfterMs int64
	Attempts     int
	Scope        string
}

// Operation names what the client was doing, for the error message.
type Operation string

const (
	OpSendMessage          Operation = "send message"
	OpEditMessage          Operation = "edit message"
	OpReopenThread         Operation = "reopen thread"
	OpCreateThread         Operation = "create thread"
	OpReplyToInteraction   Operation = "reply to interaction"
	OpEditInteractionReply Operation = "edit interaction reply"
	OpSendFollowUp         Operation = "send follow-up"
	OpReadChannel          Operation = "read channel"
	OpReadGuild            Operation = "read guild"
)

func optionalCode(f Failure) string {
	if !f.HasCode {
		return "undefined"
	}
	return strconv.Itoa(f.Code)
}

func describeFailure(f Failure) string {
	switch f.Kind {
	case FailureInvalidTarget:
		return "the target has a malformed ID or token"
	case FailureUnmanagedTarget:
		return "the target is not a managed channel"
	case FailureCheckFailed:
		return "the managed channel check failed"
	case FailureNotForum:
		return "the target is not a forum or media channel"
	case FailureNotEphemeral:
		return "could not confirm the response is ephemeral"
	case FailureRateLimited:
		return fmt.Sprintf("rate limited after %d attempts, retry after %d ms", f.Attempts, f.RetryAfterMs)
	case FailureUnauthorized:
		return "Discord refused the bot token"
	case FailureChannelUnavailable:
		return fmt.Sprintf("the channel is unavailable, status %d, code %s", f.Status, optionalCode(f))
	case FailureBudgetExhausted:
		return "the operation ran out of time"
	case FailureAPI:
		return fmt.Sprintf("Discord responded %d, code %s", f.Status, optionalCode(f))
	case FailureNetwork:
		return "no response from Discord"
	case FailureInvalidResponse:
		return fmt.Sprintf("unexpected success response, status %d", f.Status)
	}
	return "unknown failure"
}

// Error is every failure of this package. Match it with errors.As.
type Error struct {
	Operation Operation
	Failure   Failure
}

func (e *Error) Error() string {
	return "Could not " + string(e.Operation) + ": " + describeFailure(e.Failure)
}

func fail(operation Operation, failure Failure) error {
	return &Error{Operation: operation, Failure: failure}
}

func failKind(operation Operation, kind FailureKind) error {
	return fail(operation, Failure{Kind: kind})
}

// FailureAction is what a run should do after a failure.
type FailureAction string

const (
	// ActionStopRun stops the whole run: more requests cannot work and count
	// against the bot.
	ActionStopRun FailureAction = "stop_run"
	// ActionMarkChannelUnavailable marks the channel unavailable and goes on with
	// other channels.
	ActionMarkChannelUnavailable FailureAction = "mark_channel_unavailable"
	// ActionRetryLater leaves this item for the next run.
	ActionRetryLater FailureAction = "retry_later"
	// ActionSkipItem is for when Discord blames this item's text: record it as
	// failed and go on.
	ActionSkipItem FailureAction = "skip_item"
)

// textRefused are the codes with which Discord blames the text of a message:
// AutoMod's two blocks and an invalid form body. A locked thread (160005) or a
// proxy's refusal (40333) says nothing about the text, and neither does a 4xx
// with no code at all.
func textRefused(f Failure) bool {
	if !f.HasCode {
		return false
	}
	switch f.Code {
	case 200000, 240000, 50035:
		return true
	}
	return false
}

// ActionForFailure says what a run should do after a failure.
func ActionForFailure(f Failure) FailureAction {
	switch f.Kind {
	case FailureUnauthorized:
		return ActionStopRun
	case FailureChannelUnavailable:
		return ActionMarkChannelUnavailable
	case FailureRateLimited:
		if f.Scope == "global" {
			return ActionStopRun
		}
		return ActionRetryLater
	case FailureAPI:
		if f.Status == 400 && textRefused(f) {
			return ActionSkipItem
		}
		return ActionRetryLater
	}
	return ActionRetryLater
}

// MayHaveLanded says whether a send that got no clear answer may have taken
// effect all the same.
func MayHaveLanded(f Failure) bool {
	return f.Kind == FailureNetwork || f.Kind == FailureInvalidResponse ||
		(f.Kind == FailureAPI && f.Status >= 500)
}

// Resource is what Discord created or edited.
type Resource struct{ ID string }

// Channel is what the bot reads of a channel to see that it is still there.
type Channel struct {
	Type int
	// GuildID is empty if Discord sent none.
	GuildID string
}

// ForumPost is a new forum post. Discord gives its first message the post's own ID.
type ForumPost struct {
	ID             string
	FirstMessageID string
}

// ChannelSummary is what Discord says a channel or thread is now. Judge it by
// these, not by a payload. An empty field is one Discord did not send.
type ChannelSummary struct {
	ID       string
	Type     int
	GuildID  string
	ParentID string
	// OwnerID is, for a thread, who started it.
	OwnerID string
	// Name is controlled by anyone who can name a post, so normalise it before use.
	Name string
}

// Client is the one way to reach Discord. Every method checks its target first.
type Client interface {
	SendMessage(ctx context.Context, target SendTarget, body discord.Body[discord.ChannelMessage]) (Resource, error)
	EditMessage(ctx context.Context, target SendTarget, messageID string, body discord.Body[discord.MessageEdit]) (Resource, error)
	// ReopenThread unarchives a managed thread, so that its messages can be
	// edited. Discord asks for Send Messages unless the thread is also locked.
	// Posts nothing.
	ReopenThread(ctx context.Context, target ThreadTarget) error
	// GetChannel reads a channel, to see that it is still there. Posts nothing.
	GetChannel(ctx context.Context, guildID, channelID string) (Channel, error)
	// CreateThread creates a post in a managed forum or media channel.
	CreateThread(ctx context.Context, parent ChannelTarget, body discord.Body[discord.ThreadCreate]) (ForumPost, error)
	// ReplyToInteraction sends a first response, after checking the interaction's channel.
	ReplyToInteraction(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.CheckedResponse]) error
	// EditInteractionReply edits the original response, after checking the
	// interaction's channel.
	EditInteractionReply(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.MessageEdit]) (Resource, error)
	// SendFollowUp sends a further message, after checking the interaction's channel.
	SendFollowUp(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.FollowUp]) (Resource, error)
	// RespondEphemerally sends a first response that must be ephemeral, in any channel.
	RespondEphemerally(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.DirectResponse]) error
	// EditEphemeralReply edits the original response, in any channel, if Discord
	// says it is ephemeral.
	EditEphemeralReply(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.MessageEdit]) (Resource, error)
	// GetGuildRoles lists every role in the guild, as Discord reports it now.
	GetGuildRoles(ctx context.Context, guildID string) ([]discord.GuildRole, error)
	// GetGuildChannels lists every channel in the guild, as Discord reports it now.
	GetGuildChannels(ctx context.Context, guildID string) ([]discord.GuildChannel, error)
	// GetGuildChannel reads one channel of the guild, as Discord reports it now.
	// Posts nothing.
	GetGuildChannel(ctx context.Context, guildID, channelID string) (discord.GuildChannel, error)
	// DescribeChannel reads everything Discord reports about a channel or thread,
	// whichever guild it is in.
	DescribeChannel(ctx context.Context, channelID string) (ChannelSummary, error)
	// GetGuildMemberRoleIDs lists the roles a member holds, leaving out the
	// @everyone role.
	GetGuildMemberRoleIDs(ctx context.Context, guildID, userID string) ([]string, error)
}

// Options configures New. Only Check is required.
type Options struct {
	Check ManagedChannelCheck
	// HTTPClient sends the requests. The default refuses redirects.
	HTTPClient *http.Client
	// Sleep waits between retries. The default waits on a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now is the clock the budgets run on.
	Now func() time.Time
	// CallbackBudget and OperationBudget are the total time of an operation,
	// including checks, lookups and retries. Zero means the default.
	CallbackBudget  time.Duration
	OperationBudget time.Duration
}

// MessageURL is a link to a message, for use in message text.
func MessageURL(guildID, channelID, messageID string) (string, error) {
	for _, id := range []string{guildID, channelID, messageID} {
		if !lib.IsSnowflake(id) {
			return "", errors.New("a message link needs three Discord IDs")
		}
	}
	return webBase + "/" + guildID + "/" + channelID + "/" + messageID, nil
}

// encodeURIComponent escapes like JavaScript's function of that name, which
// leaves A-Z a-z 0-9 - _ . ! ~ * ' ( ) as they are.
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			strings.IndexByte("-_.!~*'()", c) >= 0:
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(hex[c>>4])
			out.WriteByte(hex[c&15])
		}
	}
	return out.String()
}

// isTransient is Discord's own fault, or no answer at all. Safe to repeat only
// where the request is idempotent, so this is for reading and editing an
// interaction's original reply and not for anything that creates a message.
func isTransient(err error) bool {
	var clientErr *Error
	if !errors.As(err, &clientErr) {
		return false
	}
	f := clientErr.Failure
	return f.Kind == FailureNetwork || (f.Kind == FailureAPI && f.Status >= 500)
}

func isNotFound(err error) bool {
	var clientErr *Error
	return errors.As(err, &clientErr) && clientErr.Failure.Kind == FailureAPI && clientErr.Failure.Status == 404
}

// parseJSON is false when the body is not JSON.
func parseJSON(body []byte) (any, bool) {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return nil, false
	}
	return value, true
}

// secondsToMs reads a number of seconds, as header text or a JSON number, and
// rounds it up to milliseconds.
func secondsToMs(value any) (time.Duration, bool) {
	var seconds float64
	switch v := value.(type) {
	case float64:
		seconds = v
	case string:
		text := strings.TrimSpace(v)
		if text == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, false
		}
		seconds = parsed
	default:
		return 0, false
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > 1<<31 {
		return 0, false
	}
	return time.Duration(math.Ceil(seconds*1000)) * time.Millisecond, true
}

func retryWait(header http.Header, body any) time.Duration {
	if value := header.Get("Retry-After"); value != "" {
		if wait, ok := secondsToMs(value); ok {
			return wait
		}
	}
	if wait, ok := secondsToMs(lib.Field(body, "retry_after")); ok {
		return wait
	}
	return defaultRetryWait
}

// rateLimitScope treats a 429 with no JSON body as global, because it comes
// from the network edge and not from a route.
func rateLimitScope(header http.Header, body any, bodyIsJSON bool) string {
	if scope := header.Get("X-RateLimit-Scope"); scope != "" {
		return scope
	}
	if header.Get("X-RateLimit-Global") == "true" || lib.Field(body, "global") == true || !bodyIsJSON {
		return "global"
	}
	return ""
}

type route struct {
	method string
	path   string
	// botAuth is false for interaction routes, which are authorized by the token
	// in their path.
	botAuth bool
	// channelID is the channel a 403 or 404 from this route counts against.
	channelID string
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r reply) json() any {
	value, _ := parseJSON(r.body)
	return value
}

type remaining func() time.Duration

type discordClient struct {
	check           ManagedChannelCheck
	httpClient      *http.Client
	sleep           func(ctx context.Context, d time.Duration) error
	now             func() time.Time
	callbackBudget  time.Duration
	operationBudget time.Duration
	// botToken is behind a function, which fmt prints as an address under every
	// verb, such as in a private field of another struct.
	botToken func() string
	appID    string

	mu           sync.Mutex
	tokenRefused bool
	unavailable  map[string]Failure
}

// Format keeps the bot token out of logs under every fmt verb.
func (*discordClient) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "client.Client")
}

func sleepOnTimer(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// New makes a Client from the bot's environment: DISCORD_BOT_TOKEN and
// DISCORD_APP_ID, which it reads now and checks, so a misconfiguration fails
// here with an error that never quotes them.
func New(options Options) (Client, error) {
	botToken, err := lib.GetDiscordBotToken()
	if err != nil {
		return nil, err
	}
	appID, err := lib.GetDiscordAppID()
	if err != nil {
		return nil, err
	}
	if options.Check == nil {
		return nil, errors.New("client: a managed channel check is required")
	}
	c := &discordClient{
		check:           options.Check,
		httpClient:      options.HTTPClient,
		sleep:           options.Sleep,
		now:             options.Now,
		callbackBudget:  options.CallbackBudget,
		operationBudget: options.OperationBudget,
		botToken:        func() string { return botToken },
		appID:           appID,
		unavailable:     make(map[string]Failure),
	}
	if c.httpClient == nil {
		c.httpClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are refused")
		}}
	}
	if c.sleep == nil {
		c.sleep = sleepOnTimer
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.callbackBudget == 0 {
		c.callbackBudget = defaultCallbackBudget
	}
	if c.operationBudget == 0 {
		c.operationBudget = defaultOperationBudget
	}
	return c, nil
}

func (c *discordClient) startBudget(d time.Duration) remaining {
	deadline := c.now().Add(d)
	return func() time.Duration { return deadline.Sub(c.now()) }
}

func (c *discordClient) isTokenRefused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tokenRefused
}

func (c *discordClient) refuseToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokenRefused = true
}

func (c *discordClient) unavailableFailure(channelID string) (Failure, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	failure, ok := c.unavailable[channelID]
	return failure, ok
}

func (c *discordClient) markUnavailable(channelID string, failure Failure) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unavailable[channelID] = failure
}

// send makes one request and reads the whole answer. It returns an error only
// when no answer arrived.
func (c *discordClient) send(ctx context.Context, r route, payload []byte, timeout time.Duration) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, r.method, apiBase+r.path, body)
	if err != nil {
		return reply{}, errors.New("request could not be built")
	}
	request.Header.Set("User-Agent", UserAgent)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if r.botAuth {
		request.Header.Set("Authorization", "Bot "+c.botToken())
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return reply{}, errors.New("no response")
	}
	defer func() { _ = response.Body.Close() }()
	// A body that cannot be read in full is no JSON, which callers handle.
	data, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if readErr != nil {
		data = nil
	}
	return reply{status: response.StatusCode, header: response.Header, body: data}, nil
}

func (c *discordClient) request(ctx context.Context, operation Operation, r route, payload []byte, left remaining) (reply, error) {
	if r.botAuth && c.isTokenRefused() {
		return reply{}, failKind(operation, FailureUnauthorized)
	}
	if r.channelID != "" {
		if failure, ok := c.unavailableFailure(r.channelID); ok {
			return reply{}, fail(operation, failure)
		}
	}

	for attempt := 1; ; attempt++ {
		budget := left()
		if budget <= 0 {
			return reply{}, failKind(operation, FailureBudgetExhausted)
		}
		answer, err := c.send(ctx, r, payload, min(requestTimeout, budget))
		if err != nil {
			return reply{}, failKind(operation, FailureNetwork)
		}

		if answer.status != http.StatusTooManyRequests {
			if answer.status >= 200 && answer.status < 300 {
				return answer, nil
			}
			code, hasCode := lib.AsInt(lib.Field(answer.json(), "code"))
			if answer.status == http.StatusUnauthorized && r.botAuth {
				c.refuseToken()
				return reply{}, failKind(operation, FailureUnauthorized)
			}
			if (answer.status == http.StatusForbidden || answer.status == http.StatusNotFound) &&
				r.channelID != "" && hasCode &&
				(code == CodeUnknownChannel || code == CodeMissingAccess || code == CodeMissingPermissions) {
				failure := Failure{
					Kind:      FailureChannelUnavailable,
					ChannelID: r.channelID,
					Status:    answer.status,
					Code:      code,
					HasCode:   true,
				}
				c.markUnavailable(r.channelID, failure)
				return reply{}, fail(operation, failure)
			}
			return reply{}, fail(operation, Failure{Kind: FailureAPI, Status: answer.status, Code: code, HasCode: hasCode})
		}

		body, bodyIsJSON := parseJSON(answer.body)
		wait := retryWait(answer.header, body)
		scope := rateLimitScope(answer.header, body, bodyIsJSON)
		limited := fail(operation, Failure{
			Kind:         FailureRateLimited,
			RetryAfterMs: wait.Milliseconds(),
			Attempts:     attempt,
			Scope:        scope,
		})
		if scope == "global" || attempt >= maxAttempts || wait >= left() {
			return reply{}, limited
		}
		// A 429 says Discord did not process the request, so a wait cut short leaves
		// it limited and not landed, never a network failure.
		if c.sleep(ctx, wait) != nil {
			return reply{}, limited
		}
	}
}

func (c *discordClient) isManaged(ctx context.Context, operation Operation, guildID, channelID string, left remaining) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, max(0, left()))
	defer cancel()
	type answer struct {
		managed bool
		err     error
	}
	answers := make(chan answer, 1)
	go func() {
		defer func() {
			if recover() != nil {
				answers <- answer{err: errors.New("the check panicked")}
			}
		}()
		managed, err := c.check.IsManaged(ctx, guildID, channelID)
		answers <- answer{managed: managed, err: err}
	}()
	select {
	case result := <-answers:
		if result.err != nil {
			return false, fail(operation, Failure{Kind: FailureCheckFailed, ChannelID: channelID})
		}
		return result.managed, nil
	case <-ctx.Done():
		return false, fail(operation, Failure{Kind: FailureCheckFailed, ChannelID: channelID})
	}
}

type channelLookup struct {
	channelType int
	parentID    any
	guildID     any
	ownerID     any
	name        any
}

func (c *discordClient) lookUpChannel(ctx context.Context, operation Operation, channelID string, left remaining) (channelLookup, error) {
	answer, err := c.request(ctx, operation, route{method: http.MethodGet, path: "/channels/" + channelID, botAuth: true, channelID: channelID}, nil, left)
	if err != nil {
		return channelLookup{}, err
	}
	channel := answer.json()
	channelType, ok := lib.AsInt(lib.Field(channel, "type"))
	if !ok {
		return channelLookup{}, fail(operation, Failure{Kind: FailureInvalidResponse, Status: answer.status})
	}
	return channelLookup{
		channelType: channelType,
		parentID:    lib.Field(channel, "parent_id"),
		guildID:     lib.Field(channel, "guild_id"),
		ownerID:     lib.Field(channel, "owner_id"),
		name:        lib.Field(channel, "name"),
	}, nil
}

func optionalSnowflake(v any) string {
	if text, ok := v.(string); ok && lib.IsSnowflake(text) {
		return text
	}
	return ""
}

// lookUpThreadParent is the parent Discord reports, if the channel really is a
// thread of the guild, and empty otherwise.
func (c *discordClient) lookUpThreadParent(ctx context.Context, operation Operation, guildID, channelID string, left remaining) (string, error) {
	channel, err := c.lookUpChannel(ctx, operation, channelID, left)
	if err != nil {
		return "", err
	}
	if channel.guildID != guildID || !discord.IsThreadChannelType(channel.channelType) {
		return "", nil
	}
	return optionalSnowflake(channel.parentID), nil
}

func refuseUnmanaged(operation Operation, channelID string) error {
	return fail(operation, Failure{Kind: FailureUnmanagedTarget, ChannelID: channelID})
}

func (c *discordClient) assertManaged(ctx context.Context, operation Operation, guildID, channelID string, left remaining) error {
	if !lib.IsSnowflake(guildID) || !lib.IsSnowflake(channelID) {
		return failKind(operation, FailureInvalidTarget)
	}
	managed, err := c.isManaged(ctx, operation, guildID, channelID, left)
	if err != nil {
		return err
	}
	if managed {
		return nil
	}
	parentID, err := c.lookUpThreadParent(ctx, operation, guildID, channelID, left)
	if err != nil {
		return err
	}
	if parentID == "" {
		return refuseUnmanaged(operation, channelID)
	}
	parentManaged, err := c.isManaged(ctx, operation, guildID, parentID, left)
	if err != nil {
		return err
	}
	if !parentManaged {
		return refuseUnmanaged(operation, channelID)
	}
	return nil
}

func (c *discordClient) assertInteractionManaged(ctx context.Context, operation Operation, interaction discord.VerifiedInteraction, left remaining) error {
	guildID, channelID := interaction.GuildID(), interaction.ChannelID()
	managedID := channelID
	if discord.IsThreadChannelType(interaction.ChannelType()) {
		var err error
		managedID, _ = interaction.ParentID()
		if managedID == "" {
			if managedID, err = c.lookUpThreadParent(ctx, operation, guildID, channelID, left); err != nil {
				return err
			}
		}
	}
	if managedID == "" {
		return refuseUnmanaged(operation, channelID)
	}
	managed, err := c.isManaged(ctx, operation, guildID, managedID, left)
	if err != nil {
		return err
	}
	if !managed {
		return refuseUnmanaged(operation, channelID)
	}
	return nil
}

func tokenOf(operation Operation, interaction discord.VerifiedInteraction) (string, error) {
	token := interaction.Token()
	if token == "" {
		return "", failKind(operation, FailureInvalidTarget)
	}
	return encodeURIComponent(token), nil
}

func readResource(operation Operation, answer reply) (Resource, error) {
	id, ok := lib.Field(answer.json(), "id").(string)
	if !ok {
		return Resource{}, fail(operation, Failure{Kind: FailureInvalidResponse, Status: answer.status})
	}
	return Resource{ID: id}, nil
}

func callbackRoute(operation Operation, interaction discord.VerifiedInteraction) (route, error) {
	token, err := tokenOf(operation, interaction)
	if err != nil {
		return route{}, err
	}
	return route{method: http.MethodPost, path: "/interactions/" + interaction.ID() + "/" + token + "/callback"}, nil
}

func (c *discordClient) originalPath(operation Operation, interaction discord.VerifiedInteraction) (string, error) {
	token, err := tokenOf(operation, interaction)
	if err != nil {
		return "", err
	}
	return "/webhooks/" + c.appID + "/" + token + "/messages/@original", nil
}

func readGuild[T any](ctx context.Context, c *discordClient, ids []string, path string, parse func(any) (T, bool)) (T, error) {
	var zero T
	for _, id := range ids {
		if !lib.IsSnowflake(id) {
			return zero, failKind(OpReadGuild, FailureInvalidTarget)
		}
	}
	answer, err := c.request(ctx, OpReadGuild, route{method: http.MethodGet, path: path, botAuth: true}, nil, c.startBudget(c.operationBudget))
	if err != nil {
		return zero, err
	}
	parsed, ok := parse(answer.json())
	if !ok {
		return zero, fail(OpReadGuild, Failure{Kind: FailureInvalidResponse, Status: answer.status})
	}
	return parsed, nil
}

// retryOriginal repeats a request on the original reply, for as long as the
// budget allows.
func (c *discordClient) retryOriginal(ctx context.Context, send func() (reply, error), shouldRetry func(error) bool, left remaining) (reply, error) {
	for _, wait := range originalRetryWaits {
		answer, err := send()
		if err == nil {
			return answer, nil
		}
		if !shouldRetry(err) || wait >= left() {
			return reply{}, err
		}
		if c.sleep(ctx, wait) != nil {
			return reply{}, err
		}
	}
	return send()
}

// readOriginal reads the original reply, waiting briefly if Discord does not
// have it yet.
func (c *discordClient) readOriginal(ctx context.Context, operation Operation, path string, left remaining) (reply, error) {
	r := route{method: http.MethodGet, path: path}
	return c.retryOriginal(ctx,
		func() (reply, error) { return c.request(ctx, operation, r, nil, left) },
		func(err error) bool { return isNotFound(err) || isTransient(err) },
		left)
}

// patchOriginal replaces the original reply. Sending the same edit twice changes
// nothing more.
func (c *discordClient) patchOriginal(ctx context.Context, operation Operation, path string, payload []byte, left remaining) (Resource, error) {
	r := route{method: http.MethodPatch, path: path}
	answer, err := c.retryOriginal(ctx,
		func() (reply, error) { return c.request(ctx, operation, r, payload, left) },
		isTransient,
		left)
	if err != nil {
		return Resource{}, err
	}
	return readResource(operation, answer)
}

func (c *discordClient) GetChannel(ctx context.Context, guildID, channelID string) (Channel, error) {
	if !lib.IsSnowflake(guildID) || !lib.IsSnowflake(channelID) {
		return Channel{}, failKind(OpReadChannel, FailureInvalidTarget)
	}
	channel, err := c.lookUpChannel(ctx, OpReadChannel, channelID, c.startBudget(c.operationBudget))
	if err != nil {
		return Channel{}, err
	}
	return Channel{Type: channel.channelType, GuildID: optionalSnowflake(channel.guildID)}, nil
}

func (c *discordClient) SendMessage(ctx context.Context, target SendTarget, body discord.Body[discord.ChannelMessage]) (Resource, error) {
	left := c.startBudget(c.operationBudget)
	guildID, channelID := target.ids()
	if err := c.assertManaged(ctx, OpSendMessage, guildID, channelID, left); err != nil {
		return Resource{}, err
	}
	answer, err := c.request(ctx, OpSendMessage, route{method: http.MethodPost, path: "/channels/" + channelID + "/messages", botAuth: true, channelID: channelID}, body.JSON(), left)
	if err != nil {
		return Resource{}, err
	}
	return readResource(OpSendMessage, answer)
}

func (c *discordClient) EditMessage(ctx context.Context, target SendTarget, messageID string, body discord.Body[discord.MessageEdit]) (Resource, error) {
	if !lib.IsSnowflake(messageID) {
		return Resource{}, failKind(OpEditMessage, FailureInvalidTarget)
	}
	left := c.startBudget(c.operationBudget)
	guildID, channelID := target.ids()
	if err := c.assertManaged(ctx, OpEditMessage, guildID, channelID, left); err != nil {
		return Resource{}, err
	}
	answer, err := c.request(ctx, OpEditMessage, route{method: http.MethodPatch, path: "/channels/" + channelID + "/messages/" + messageID, botAuth: true, channelID: channelID}, body.JSON(), left)
	if err != nil {
		return Resource{}, err
	}
	return readResource(OpEditMessage, answer)
}

func (c *discordClient) ReopenThread(ctx context.Context, target ThreadTarget) error {
	left := c.startBudget(c.operationBudget)
	if err := c.assertManaged(ctx, OpReopenThread, target.GuildID, target.ThreadID, left); err != nil {
		return err
	}
	// No channelID: a refusal here means locked, and says nothing against the thread.
	_, err := c.request(ctx, OpReopenThread, route{method: http.MethodPatch, path: "/channels/" + target.ThreadID, botAuth: true}, []byte(`{"archived":false}`), left)
	return err
}

func (c *discordClient) CreateThread(ctx context.Context, parent ChannelTarget, body discord.Body[discord.ThreadCreate]) (ForumPost, error) {
	if !lib.IsSnowflake(parent.GuildID) || !lib.IsSnowflake(parent.ChannelID) {
		return ForumPost{}, failKind(OpCreateThread, FailureInvalidTarget)
	}
	left := c.startBudget(c.operationBudget)
	// A forum must be managed itself: there is no parent to fall back on.
	managed, err := c.isManaged(ctx, OpCreateThread, parent.GuildID, parent.ChannelID, left)
	if err != nil {
		return ForumPost{}, err
	}
	if !managed {
		return ForumPost{}, refuseUnmanaged(OpCreateThread, parent.ChannelID)
	}
	channel, err := c.lookUpChannel(ctx, OpCreateThread, parent.ChannelID, left)
	if err != nil {
		return ForumPost{}, err
	}
	if channel.guildID != parent.GuildID {
		return ForumPost{}, refuseUnmanaged(OpCreateThread, parent.ChannelID)
	}
	if !discord.IsForumChannelType(channel.channelType) {
		return ForumPost{}, fail(OpCreateThread, Failure{Kind: FailureNotForum, ChannelID: parent.ChannelID})
	}
	answer, err := c.request(ctx, OpCreateThread, route{method: http.MethodPost, path: "/channels/" + parent.ChannelID + "/threads", botAuth: true, channelID: parent.ChannelID}, body.JSON(), left)
	if err != nil {
		return ForumPost{}, err
	}
	created := answer.json()
	id, _ := lib.Field(created, "id").(string)
	if !lib.IsSnowflake(id) {
		return ForumPost{}, fail(OpCreateThread, Failure{Kind: FailureInvalidResponse, Status: answer.status})
	}
	first := optionalSnowflake(lib.Field(lib.Field(created, "message"), "id"))
	if first == "" {
		first = id
	}
	return ForumPost{ID: id, FirstMessageID: first}, nil
}

func (c *discordClient) ReplyToInteraction(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.CheckedResponse]) error {
	r, err := callbackRoute(OpReplyToInteraction, interaction)
	if err != nil {
		return err
	}
	left := c.startBudget(c.callbackBudget)
	if err := c.assertInteractionManaged(ctx, OpReplyToInteraction, interaction, left); err != nil {
		return err
	}
	_, err = c.request(ctx, OpReplyToInteraction, r, body.JSON(), left)
	return err
}

func (c *discordClient) EditInteractionReply(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.MessageEdit]) (Resource, error) {
	path, err := c.originalPath(OpEditInteractionReply, interaction)
	if err != nil {
		return Resource{}, err
	}
	left := c.startBudget(c.operationBudget)
	if err := c.assertInteractionManaged(ctx, OpEditInteractionReply, interaction, left); err != nil {
		return Resource{}, err
	}
	return c.patchOriginal(ctx, OpEditInteractionReply, path, body.JSON(), left)
}

func (c *discordClient) SendFollowUp(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.FollowUp]) (Resource, error) {
	token, err := tokenOf(OpSendFollowUp, interaction)
	if err != nil {
		return Resource{}, err
	}
	left := c.startBudget(c.operationBudget)
	if err := c.assertInteractionManaged(ctx, OpSendFollowUp, interaction, left); err != nil {
		return Resource{}, err
	}
	answer, err := c.request(ctx, OpSendFollowUp, route{method: http.MethodPost, path: "/webhooks/" + c.appID + "/" + token}, body.JSON(), left)
	if err != nil {
		return Resource{}, err
	}
	return readResource(OpSendFollowUp, answer)
}

func (c *discordClient) RespondEphemerally(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.DirectResponse]) error {
	if !discord.IsEphemeralInitialResponse(body) {
		return failKind(OpReplyToInteraction, FailureNotEphemeral)
	}
	r, err := callbackRoute(OpReplyToInteraction, interaction)
	if err != nil {
		return err
	}
	_, err = c.request(ctx, OpReplyToInteraction, r, body.JSON(), c.startBudget(c.callbackBudget))
	return err
}

func (c *discordClient) EditEphemeralReply(ctx context.Context, interaction discord.VerifiedInteraction, body discord.Body[discord.MessageEdit]) (Resource, error) {
	path, err := c.originalPath(OpEditInteractionReply, interaction)
	if err != nil {
		return Resource{}, err
	}
	left := c.startBudget(c.operationBudget)
	original, err := c.readOriginal(ctx, OpEditInteractionReply, path, left)
	if err != nil {
		return Resource{}, err
	}
	if !lib.HasFlag(lib.Field(original.json(), "flags"), discord.MessageFlagEphemeral) {
		return Resource{}, failKind(OpEditInteractionReply, FailureNotEphemeral)
	}
	return c.patchOriginal(ctx, OpEditInteractionReply, path, body.JSON(), left)
}

func parseRole(value any) (discord.GuildRole, bool) {
	id, _ := lib.Field(value, "id").(string)
	name, nameOK := lib.Field(value, "name").(string)
	position, positionOK := lib.AsInt(lib.Field(value, "position"))
	managed, managedOK := lib.Field(value, "managed").(bool)
	permissions := lib.ParsePermissions(lib.Field(value, "permissions"))
	if !lib.IsSnowflake(id) || !nameOK || !positionOK || !managedOK || permissions == nil {
		return discord.GuildRole{}, false
	}
	return discord.GuildRole{ID: id, Name: name, Permissions: permissions, Position: position, Managed: managed}, true
}

func parseOverwrite(value any) (discord.PermissionOverwrite, bool) {
	id, _ := lib.Field(value, "id").(string)
	overwriteType, typeOK := lib.AsInt(lib.Field(value, "type"))
	allow := lib.ParsePermissions(lib.Field(value, "allow"))
	deny := lib.ParsePermissions(lib.Field(value, "deny"))
	if !lib.IsSnowflake(id) || !typeOK || allow == nil || deny == nil {
		return discord.PermissionOverwrite{}, false
	}
	return discord.PermissionOverwrite{ID: id, Type: overwriteType, Allow: allow, Deny: deny}, true
}

// parseAll is all or nothing: half a list could hide the role or overwrite that
// matters.
func parseAll[T any](value any, parse func(any) (T, bool)) ([]T, bool) {
	list, ok := value.([]any)
	if !ok {
		return nil, false
	}
	items := make([]T, 0, len(list))
	for _, item := range list {
		parsed, ok := parse(item)
		if !ok {
			return nil, false
		}
		items = append(items, parsed)
	}
	return items, true
}

func parseChannel(value any) (discord.GuildChannel, bool) {
	id, _ := lib.Field(value, "id").(string)
	name, nameOK := lib.Field(value, "name").(string)
	channelType, typeOK := lib.AsInt(lib.Field(value, "type"))
	overwrites, overwritesOK := parseAll(lib.Field(value, "permission_overwrites"), parseOverwrite)
	if !lib.IsSnowflake(id) || !nameOK || !typeOK || !overwritesOK {
		return discord.GuildChannel{}, false
	}
	return discord.GuildChannel{ID: id, Name: name, Type: channelType, Overwrites: overwrites}, true
}

func parseSnowflake(value any) (string, bool) {
	text, ok := value.(string)
	return text, ok && lib.IsSnowflake(text)
}

func (c *discordClient) GetGuildRoles(ctx context.Context, guildID string) ([]discord.GuildRole, error) {
	return readGuild(ctx, c, []string{guildID}, "/guilds/"+guildID+"/roles", func(body any) ([]discord.GuildRole, bool) {
		return parseAll(body, parseRole)
	})
}

func (c *discordClient) GetGuildChannels(ctx context.Context, guildID string) ([]discord.GuildChannel, error) {
	return readGuild(ctx, c, []string{guildID}, "/guilds/"+guildID+"/channels", func(body any) ([]discord.GuildChannel, bool) {
		return parseAll(body, parseChannel)
	})
}

func (c *discordClient) GetGuildChannel(ctx context.Context, guildID, channelID string) (discord.GuildChannel, error) {
	// Read as a guild read, so a refusal says nothing against sending to the channel.
	return readGuild(ctx, c, []string{guildID, channelID}, "/channels/"+channelID, func(body any) (discord.GuildChannel, bool) {
		if lib.Field(body, "guild_id") != guildID {
			return discord.GuildChannel{}, false
		}
		return parseChannel(body)
	})
}

func (c *discordClient) DescribeChannel(ctx context.Context, channelID string) (ChannelSummary, error) {
	if !lib.IsSnowflake(channelID) {
		return ChannelSummary{}, failKind(OpReadChannel, FailureInvalidTarget)
	}
	channel, err := c.lookUpChannel(ctx, OpReadChannel, channelID, c.startBudget(c.operationBudget))
	if err != nil {
		return ChannelSummary{}, err
	}
	name, _ := channel.name.(string)
	return ChannelSummary{
		ID:       channelID,
		Type:     channel.channelType,
		GuildID:  optionalSnowflake(channel.guildID),
		ParentID: optionalSnowflake(channel.parentID),
		OwnerID:  optionalSnowflake(channel.ownerID),
		Name:     name,
	}, nil
}

func (c *discordClient) GetGuildMemberRoleIDs(ctx context.Context, guildID, userID string) ([]string, error) {
	return readGuild(ctx, c, []string{guildID, userID}, "/guilds/"+guildID+"/members/"+userID, func(body any) ([]string, bool) {
		return parseAll(lib.Field(body, "roles"), parseSnowflake)
	})
}
