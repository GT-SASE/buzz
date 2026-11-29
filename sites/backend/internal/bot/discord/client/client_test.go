// ports: sites/discord-bot/src/discord/client.test.ts
//
// The case "comes from the database" of that file has two halves. The half where the
// managed channel check fails and the send is refused is below. The half that reads the
// database (`managedChannelCheck(db)`) moves with the database layer.
package client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

const (
	botKey       = "unit-test-bot-token-value"
	callbackKey  = "unit-test-interaction-token/with+symbols"
	encodedToken = "unit-test-interaction-token%2Fwith%2Bsymbols"
	secretText   = "privatemessagetext"
	api          = "https://discord.com/api/v10"
)

var (
	appID           = testsupport.NumberedID(9)
	managedForum    = testsupport.NumberedID(1)
	unmanagedChan   = testsupport.NumberedID(2)
	thread          = testsupport.NumberedID(3)
	message         = testsupport.NumberedID(4)
	interactionID   = testsupport.NumberedID(5)
	guild           = testsupport.NumberedID(6)
	otherGuild      = testsupport.NumberedID(7)
	createdID       = testsupport.NumberedID(100)
	originalURL     = api + "/webhooks/" + appID + "/" + encodedToken + "/messages/@original"
	managedTarget   = client.ChannelTarget{GuildID: guild, ChannelID: managedForum}
	unmanagedTarget = client.ChannelTarget{GuildID: guild, ChannelID: unmanagedChan}
	threadTarget    = client.ThreadTarget{GuildID: guild, ThreadID: thread}
	signer          = testsupport.NewSigner()
)

type object = map[string]any

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

var (
	secretContent = discord.MessageInput{Content: must(safetext.EscapeUserText(secretText, 0))}
	messageBody   = must(discord.NewChannelMessage(secretContent))
	editBody      = must(discord.NewMessageEdit(secretContent))
	replyBody     = must(discord.NewInteractionReply(secretContent))
	threadBody    = must(discord.NewThreadCreate(discord.ThreadInput{MessageInput: secretContent, Name: safetext.PlainLit("Event")}))
)

// interactionIn gets a VerifiedInteraction the only way there is: through a real
// signature check.
func interactionIn(t *testing.T, channel object) discord.VerifiedInteraction {
	t.Helper()
	body, err := json.Marshal(object{"id": interactionID, "token": callbackKey, "guild_id": guild, "channel": channel})
	if err != nil {
		t.Fatal(err)
	}
	signed, ok := discord.VerifySignedRequest(
		discord.SignedRequest{Body: body, Signature: signer.Sign(testsupport.SignedAt, body), Timestamp: testsupport.SignedAt},
		signer.PublicKeyHex, 1_700_000_000*1000)
	if !ok {
		t.Fatal("the test interaction did not verify")
	}
	interaction, ok := discord.VerifiedInteractionFrom(signed)
	if !ok {
		t.Fatal("the test interaction did not verify")
	}
	return interaction
}

// checkFunc stands in for the database check, which knows channels and not threads.
type checkFunc func(ctx context.Context, guildID, channelID string) (bool, error)

func (f checkFunc) IsManaged(ctx context.Context, guildID, channelID string) (bool, error) {
	return f(ctx, guildID, channelID)
}

var managedForumOnly = checkFunc(func(_ context.Context, guildID, channelID string) (bool, error) {
	return guildID == guild && channelID == managedForum, nil
})

type recorded struct {
	Method string
	URL    string
	Header http.Header
	Body   object
}

type fakeDiscord struct {
	mu       sync.Mutex
	requests []recorded
	respond  func(*http.Request) (*http.Response, error)
	sleeps   []time.Duration
}

func (f *fakeDiscord) RoundTrip(r *http.Request) (*http.Response, error) {
	var body object
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				return nil, err
			}
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded{Method: r.Method, URL: r.URL.String(), Header: r.Header.Clone(), Body: body})
	f.mu.Unlock()
	return f.respond(r)
}

func (f *fakeDiscord) writes() []recorded {
	var out []recorded
	for _, request := range f.requests {
		if request.Method != http.MethodGet {
			out = append(out, request)
		}
	}
	return out
}

func (f *fakeDiscord) urls() []string {
	var out []string
	for _, request := range f.requests {
		out = append(out, request.URL)
	}
	return out
}

func jsonResponse(status int, body any, header ...string) *http.Response {
	encoded, _ := json.Marshal(body)
	response := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(encoded))}
	for i := 0; i+1 < len(header); i += 2 {
		response.Header.Set(header[i], header[i+1])
	}
	return response
}

func created() *http.Response { return jsonResponse(200, object{"id": createdID}) }

func status(code int, body any) *http.Response { return jsonResponse(code, body) }

func setup(t *testing.T) *fakeDiscord {
	t.Helper()
	t.Setenv("DISCORD_BOT_TOKEN", botKey)
	t.Setenv("DISCORD_APP_ID", appID)
	return &fakeDiscord{respond: func(*http.Request) (*http.Response, error) { return created(), nil }}
}

func (f *fakeDiscord) client(t *testing.T, check client.ManagedChannelCheck) client.Client {
	t.Helper()
	c, err := client.New(client.Options{
		Check:      check,
		HTTPClient: &http.Client{Transport: f},
		Sleep: func(_ context.Context, d time.Duration) error {
			f.mu.Lock()
			f.sleeps = append(f.sleeps, d)
			f.mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// serve answers channel lookups by ID, so that a test can look at only the writes.
func (f *fakeDiscord) serve(channels map[string]object, original func() *http.Response) {
	f.respond = func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			return created(), nil
		}
		if strings.HasSuffix(r.URL.Path, "/messages/@original") {
			if original != nil {
				return original(), nil
			}
			return status(404, object{}), nil
		}
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		channel := object{"id": id, "type": 0, "guild_id": guild}
		for key, value := range channels[id] {
			channel[key] = value
		}
		return jsonResponse(200, channel), nil
	}
}

func failureOf(t *testing.T, err error) client.Failure {
	t.Helper()
	var clientErr *client.Error
	if !errors.As(err, &clientErr) {
		t.Fatalf("err = %v, want a *client.Error", err)
	}
	return clientErr.Failure
}

func TestNewRefusesBadSettings(t *testing.T) {
	for _, tc := range []struct {
		label, name, value string
		unset              bool
	}{
		{"missing token", "DISCORD_BOT_TOKEN", "", true},
		{"prefixed token", "DISCORD_BOT_TOKEN", "Bot " + botKey, false},
		{"missing application ID", "DISCORD_APP_ID", "", true},
	} {
		t.Run(fmt.Sprintf("refuses a %s without quoting it", tc.label), func(t *testing.T) {
			setup(t)
			if tc.unset {
				t.Setenv(tc.name, "")
			} else {
				t.Setenv(tc.name, tc.value)
			}

			_, err := client.New(client.Options{Check: managedForumOnly})

			var configErr *lib.ConfigError
			if !errors.As(err, &configErr) {
				t.Fatalf("err = %v, want a *lib.ConfigError", err)
			}
			if strings.Contains(err.Error(), botKey) {
				t.Errorf("the error quotes the token: %v", err)
			}
		})
	}

	t.Run("refuses a missing managed channel check", func(t *testing.T) {
		setup(t)
		if _, err := client.New(client.Options{}); err == nil {
			t.Error("a client was made with no check")
		}
	})
}

func TestSendsTheTokenTrimmed(t *testing.T) {
	t.Run("sends the token trimmed when the setting has a trailing newline", func(t *testing.T) {
		fake := setup(t)
		t.Setenv("DISCORD_BOT_TOKEN", botKey+"\n")

		if _, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody); err != nil {
			t.Fatal(err)
		}

		if got := fake.requests[0].Header.Get("Authorization"); got != "Bot "+botKey {
			t.Errorf("Authorization = %q", got)
		}
	})
}

func TestSends(t *testing.T) {
	t.Run("sends a channel message with the bot token and the built body", func(t *testing.T) {
		fake := setup(t)
		fake.serve(nil, nil)

		got, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)

		if err != nil || got != (client.Resource{ID: createdID}) {
			t.Fatalf("got %+v, %v", got, err)
		}
		if len(fake.requests) != 1 {
			t.Fatalf("requests = %v", fake.urls())
		}
		request := fake.requests[0]
		wantBody := object{"content": secretText, "flags": float64(4), "allowed_mentions": object{"parse": []any{}, "users": []any{}}}
		if request.Method != "POST" || request.URL != api+"/channels/"+managedForum+"/messages" ||
			request.Header.Get("Authorization") != "Bot "+botKey ||
			request.Header.Get("User-Agent") != "DiscordBot (https://github.com/GT-SASE/discordBot)" ||
			request.Header.Get("Content-Type") != "application/json" ||
			!reflect.DeepEqual(request.Body, wantBody) {
			t.Errorf("request = %+v", request)
		}
	})

	t.Run("creates a thread only in a managed forum", func(t *testing.T) {
		fake := setup(t)
		fake.serve(map[string]object{managedForum: {"type": 15}}, nil)
		post, err := fake.client(t, managedForumOnly).CreateThread(context.Background(), managedTarget, threadBody)
		if err != nil || post != (client.ForumPost{ID: createdID, FirstMessageID: createdID}) {
			t.Fatalf("post = %+v, %v", post, err)
		}

		fake = setup(t)
		fake.serve(map[string]object{managedForum: {"type": 0}}, nil)
		_, err = fake.client(t, managedForumOnly).CreateThread(context.Background(), managedTarget, threadBody)
		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureNotForum, ChannelID: managedForum}) {
			t.Errorf("failure = %+v", got)
		}
		if len(fake.writes()) != 0 {
			t.Errorf("writes = %v", fake.writes())
		}
	})

	t.Run("takes the first message's ID from a created post", func(t *testing.T) {
		fake := setup(t)
		first := testsupport.NumberedID(101)
		fake.respond = func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet {
				return jsonResponse(200, object{"id": managedForum, "type": 15, "guild_id": guild}), nil
			}
			return jsonResponse(201, object{"id": createdID, "message": object{"id": first}}), nil
		}
		post, err := fake.client(t, managedForumOnly).CreateThread(context.Background(), managedTarget, threadBody)
		if err != nil || post.FirstMessageID != first {
			t.Errorf("post = %+v, %v", post, err)
		}
	})
}

func TestTheManagedChannelCheck(t *testing.T) {
	t.Run("sends to a thread whose parent Discord reports as managed", func(t *testing.T) {
		fake := setup(t)
		fake.serve(map[string]object{thread: {"type": 11, "parent_id": managedForum}}, nil)

		if _, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), threadTarget, messageBody); err != nil {
			t.Fatal(err)
		}

		want := []recorded{{Method: "GET", URL: api + "/channels/" + thread}, {Method: "POST", URL: api + "/channels/" + thread + "/messages"}}
		for i, request := range fake.requests {
			if request.Method != want[i].Method || request.URL != want[i].URL {
				t.Errorf("request %d = %s %s", i, request.Method, request.URL)
			}
		}
		if len(fake.requests) != len(want) {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	for _, tc := range []struct {
		label    string
		channels map[string]object
		target   client.SendTarget
	}{
		{"a channel under a managed category", nil, unmanagedTarget},
		{"a thread with an unmanaged parent", map[string]object{unmanagedChan: {"type": 11, "parent_id": testsupport.NumberedID(50)}}, unmanagedTarget},
		// A caller cannot vouch for a thread's parent: the client asks Discord, and a
		// ThreadTarget has no parent to give.
		{"a thread with a caller-supplied managed parent", map[string]object{unmanagedChan: {"type": 11, "parent_id": testsupport.NumberedID(50)}},
			client.ThreadTarget{GuildID: guild, ThreadID: unmanagedChan}},
		{"a channel managed only in another guild", nil, client.ChannelTarget{GuildID: otherGuild, ChannelID: managedForum}},
	} {
		t.Run("refuses "+tc.label, func(t *testing.T) {
			fake := setup(t)
			channels := map[string]object{unmanagedChan: {"parent_id": managedForum}}
			for id, channel := range tc.channels {
				channels[id] = channel
			}
			fake.serve(channels, nil)

			_, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), tc.target, messageBody)

			if got := failureOf(t, err).Kind; got != client.FailureUnmanagedTarget {
				t.Errorf("kind = %s", got)
			}
			if len(fake.writes()) != 0 {
				t.Errorf("writes = %v", fake.writes())
			}
		})
	}

	t.Run("refuses a malformed ID before the check or any request", func(t *testing.T) {
		fake := setup(t)
		checked := false
		discordClient := fake.client(t, checkFunc(func(context.Context, string, string) (bool, error) {
			checked = true
			return true, nil
		}))
		ctx := context.Background()

		_, sendChannel := discordClient.SendMessage(ctx, client.ChannelTarget{GuildID: guild, ChannelID: "../users/@me"}, messageBody)
		_, sendGuild := discordClient.SendMessage(ctx, client.ChannelTarget{GuildID: "../1", ChannelID: managedForum}, messageBody)
		_, roles := discordClient.GetGuildRoles(ctx, "../1")
		_, describe := discordClient.DescribeChannel(ctx, "../1")
		_, edit := discordClient.EditMessage(ctx, managedTarget, "../1", must(discord.NewMessageEdit(secretContent)))

		for i, err := range []error{sendChannel, sendGuild, roles, describe, edit} {
			if got := failureOf(t, err).Kind; got != client.FailureInvalidTarget {
				t.Errorf("attempt %d: kind = %s", i, got)
			}
		}
		if checked || len(fake.requests) != 0 {
			t.Errorf("checked = %t, requests = %v", checked, fake.urls())
		}
		if _, err := client.MessageURL("../1", thread, message); err == nil {
			t.Error("a message link was made from a malformed ID")
		}
		if got, err := client.MessageURL(guild, thread, message); err != nil || got != "https://discord.com/channels/"+guild+"/"+thread+"/"+message {
			t.Errorf("message link = %q, %v", got, err)
		}
	})

	t.Run("comes from the check, and refuses the send when it cannot answer", func(t *testing.T) {
		fake := setup(t)
		broken := checkFunc(func(context.Context, string, string) (bool, error) { return false, errors.New("XX000") })

		_, err := fake.client(t, broken).CreateThread(context.Background(), managedTarget, threadBody)

		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureCheckFailed, ChannelID: managedForum}) {
			t.Errorf("failure = %+v", got)
		}
		if len(fake.requests) != 0 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("refuses the send when the check runs past the budget", func(t *testing.T) {
		fake := setup(t)
		slow := checkFunc(func(ctx context.Context, _, _ string) (bool, error) {
			<-ctx.Done()
			return true, nil
		})
		c, err := client.New(client.Options{Check: slow, HTTPClient: &http.Client{Transport: fake}, OperationBudget: 20 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}

		_, err = c.SendMessage(context.Background(), managedTarget, messageBody)

		if got := failureOf(t, err).Kind; got != client.FailureCheckFailed {
			t.Errorf("kind = %s", got)
		}
		if len(fake.requests) != 0 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("treats a panicking check like a failing one", func(t *testing.T) {
		fake := setup(t)
		panicking := checkFunc(func(context.Context, string, string) (bool, error) { panic("boom") })

		_, err := fake.client(t, panicking).SendMessage(context.Background(), managedTarget, messageBody)

		if got := failureOf(t, err).Kind; got != client.FailureCheckFailed {
			t.Errorf("kind = %s", got)
		}
	})
}

func TestInteractionReplies(t *testing.T) {
	inManaged := func(t *testing.T) discord.VerifiedInteraction {
		return interactionIn(t, object{"id": managedForum, "type": 15})
	}
	inUnmanaged := func(t *testing.T) discord.VerifiedInteraction {
		return interactionIn(t, object{"id": unmanagedChan, "type": 0})
	}

	t.Run("checks the signed channel before it replies", func(t *testing.T) {
		fake := setup(t)
		fake.serve(nil, nil)
		c := fake.client(t, managedForumOnly)

		err := c.ReplyToInteraction(context.Background(), inUnmanaged(t), replyBody)

		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureUnmanagedTarget, ChannelID: unmanagedChan}) {
			t.Errorf("failure = %+v", got)
		}
		if len(fake.requests) != 0 {
			t.Errorf("requests = %v", fake.urls())
		}
		inThread := interactionIn(t, object{"id": thread, "type": 11, "parent_id": managedForum})
		if err := c.ReplyToInteraction(context.Background(), inThread, replyBody); err != nil {
			t.Fatal(err)
		}
		if len(fake.requests) != 1 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("asks Discord for the parent of a thread whose payload named none", func(t *testing.T) {
		fake := setup(t)
		fake.serve(map[string]object{thread: {"type": 11, "parent_id": managedForum}}, nil)

		err := fake.client(t, managedForumOnly).ReplyToInteraction(context.Background(), interactionIn(t, object{"id": thread, "type": 11}), replyBody)

		if err != nil || len(fake.requests) != 2 || fake.requests[0].URL != api+"/channels/"+thread {
			t.Errorf("err = %v, requests = %v", err, fake.urls())
		}
	})

	t.Run("refuses an interaction not made from a signed payload", func(t *testing.T) {
		fake := setup(t)

		err := fake.client(t, managedForumOnly).ReplyToInteraction(context.Background(), discord.VerifiedInteraction{}, replyBody)

		if got := failureOf(t, err).Kind; got != client.FailureInvalidTarget {
			t.Errorf("kind = %s", got)
		}
		if len(fake.requests) != 0 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("answers ephemerally anywhere, but only with an ephemeral body", func(t *testing.T) {
		fake := setup(t)
		fake.serve(nil, nil)
		checked := false
		c := fake.client(t, checkFunc(func(context.Context, string, string) (bool, error) {
			checked = true
			return false, nil
		}))
		ctx := context.Background()

		if err := c.RespondEphemerally(ctx, inUnmanaged(t), discord.DeferredEphemeralReply()); err != nil {
			t.Fatal(err)
		}
		err := c.RespondEphemerally(ctx, inManaged(t), discord.Body[discord.DirectResponse](replyBody))

		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureNotEphemeral}) {
			t.Errorf("failure = %+v", got)
		}
		if checked {
			t.Error("the managed channel check ran")
		}
		if want := []string{api + "/interactions/" + interactionID + "/" + encodedToken + "/callback"}; !reflect.DeepEqual(fake.urls(), want) {
			t.Errorf("urls = %v", fake.urls())
		}
	})

	t.Run("waits for a missing ephemeral reply, then edits it", func(t *testing.T) {
		fake := setup(t)
		reads := 0
		fake.serve(nil, func() *http.Response {
			reads++
			if reads > 3 {
				return jsonResponse(200, object{"id": message, "flags": 64})
			}
			return status(404, object{"code": 10008})
		})

		if _, err := fake.client(t, managedForumOnly).EditEphemeralReply(context.Background(), inUnmanaged(t), editBody); err != nil {
			t.Fatal(err)
		}

		if want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}; !reflect.DeepEqual(fake.sleeps, want) {
			t.Errorf("sleeps = %v", fake.sleeps)
		}
		writes := fake.writes()
		if len(writes) != 1 || writes[0].Method != "PATCH" || writes[0].URL != originalURL {
			t.Errorf("writes = %+v", writes)
		}
		if writes[0].Header.Get("Authorization") != "" {
			t.Error("an interaction route carried the bot token")
		}
	})

	t.Run("refuses to edit a reply that is not ephemeral", func(t *testing.T) {
		fake := setup(t)
		fake.serve(nil, func() *http.Response { return jsonResponse(200, object{"id": message, "flags": 0}) })

		_, err := fake.client(t, managedForumOnly).EditEphemeralReply(context.Background(), inUnmanaged(t), editBody)

		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureNotEphemeral}) {
			t.Errorf("failure = %+v", got)
		}
		if len(fake.writes()) != 0 {
			t.Errorf("writes = %+v", fake.writes())
		}
	})

	t.Run("edits the original reply and sends a follow-up through the interaction's token", func(t *testing.T) {
		fake := setup(t)
		fake.serve(nil, nil)
		c := fake.client(t, managedForumOnly)

		if _, err := c.EditInteractionReply(context.Background(), inManaged(t), editBody); err != nil {
			t.Fatal(err)
		}
		followUp := must(discord.NewFollowUp(secretContent, false))
		if _, err := c.SendFollowUp(context.Background(), inManaged(t), followUp); err != nil {
			t.Fatal(err)
		}

		want := []string{originalURL, api + "/webhooks/" + appID + "/" + encodedToken}
		for i, write := range fake.writes() {
			if write.URL != want[i] || write.Header.Get("Authorization") != "" {
				t.Errorf("write %d = %s %s", i, write.Method, write.URL)
			}
		}
	})
}

func TestRetries(t *testing.T) {
	// Answers the first writes with a 503, then normally.
	faultyWrites := func(fake *fakeDiscord, faults int) {
		count := 0
		fake.respond = func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet {
				return jsonResponse(200, object{"id": message, "flags": 64}), nil
			}
			count++
			if count <= faults {
				return status(503, object{}), nil
			}
			return created(), nil
		}
	}
	inUnmanaged := func(t *testing.T) discord.VerifiedInteraction {
		return interactionIn(t, object{"id": unmanagedChan, "type": 0})
	}

	t.Run("tries an ephemeral edit again with the same body, but never a send", func(t *testing.T) {
		fake := setup(t)
		faultyWrites(fake, 2)
		if _, err := fake.client(t, managedForumOnly).EditEphemeralReply(context.Background(), inUnmanaged(t), editBody); err != nil {
			t.Fatal(err)
		}
		if want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}; !reflect.DeepEqual(fake.sleeps, want) {
			t.Errorf("sleeps = %v", fake.sleeps)
		}
		writes := fake.writes()
		if len(writes) != 3 {
			t.Fatalf("writes = %d, want 3", len(writes))
		}
		for _, write := range writes[1:] {
			if write.URL != writes[0].URL || !reflect.DeepEqual(write.Body, writes[0].Body) {
				t.Errorf("a retry changed the request: %+v", write)
			}
		}

		for name, send := range map[string]func(client.Client) error{
			"a channel message": func(c client.Client) error {
				_, err := c.SendMessage(context.Background(), managedTarget, messageBody)
				return err
			},
			"an ephemeral first response": func(c client.Client) error {
				return c.RespondEphemerally(context.Background(), inUnmanaged(t), must(discord.NewEphemeralReply(secretContent)))
			},
		} {
			fake := setup(t)
			faultyWrites(fake, 1)

			failureOf(t, send(fake.client(t, managedForumOnly)))

			if len(fake.writes()) != 1 || len(fake.sleeps) != 0 {
				t.Errorf("%s: writes = %d, sleeps = %v", name, len(fake.writes()), fake.sleeps)
			}
		}
	})

	t.Run("waits out a 429 as told, gives up after three, and stops at once on a global one", func(t *testing.T) {
		limit := func(header ...string) *http.Response {
			return jsonResponse(429, object{}, append([]string{"Retry-After", "1.5"}, header...)...)
		}

		fake := setup(t)
		answers := []func() *http.Response{func() *http.Response { return limit() }, created}
		fake.respond = func(*http.Request) (*http.Response, error) {
			next := answers[0]
			answers = answers[1:]
			return next(), nil
		}
		if _, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody); err != nil {
			t.Fatal(err)
		}
		if want := []time.Duration{1500 * time.Millisecond}; !reflect.DeepEqual(fake.sleeps, want) {
			t.Errorf("sleeps = %v", fake.sleeps)
		}
		writes := fake.writes()
		if len(writes) != 2 || !reflect.DeepEqual(writes[0].Body, writes[1].Body) {
			t.Errorf("the retry did not repeat the same body: %+v", writes)
		}

		fake = setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) { return limit(), nil }
		_, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)
		if got := failureOf(t, err); got.Kind != client.FailureRateLimited || got.Attempts != 3 || got.RetryAfterMs != 1500 {
			t.Errorf("failure = %+v", got)
		}

		fake = setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) { return limit("X-RateLimit-Scope", "global"), nil }
		_, err = fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)
		if got := failureOf(t, err); got.Scope != "global" || got.Attempts != 1 {
			t.Errorf("failure = %+v", got)
		}
		if len(fake.sleeps) != 0 {
			t.Errorf("sleeps = %v", fake.sleeps)
		}
	})

	t.Run("reads a wait cut short after a 429 as limited and not landed", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) {
			return jsonResponse(429, object{}, "Retry-After", "1.5"), nil
		}
		c, err := client.New(client.Options{
			Check:      managedForumOnly,
			HTTPClient: &http.Client{Transport: fake},
			Sleep:      func(context.Context, time.Duration) error { return context.Canceled },
		})
		if err != nil {
			t.Fatal(err)
		}

		_, err = c.SendMessage(context.Background(), managedTarget, messageBody)

		got := failureOf(t, err)
		if got.Kind != client.FailureRateLimited || got.Attempts != 1 || got.RetryAfterMs != 1500 {
			t.Errorf("failure = %+v", got)
		}
		if client.MayHaveLanded(got) {
			t.Error("a request Discord limited was said to have landed")
		}
		if len(fake.writes()) != 1 {
			t.Errorf("writes = %d, want 1", len(fake.writes()))
		}
	})

	t.Run("treats a 429 with no JSON body as global", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<html>"))}, nil
		}

		_, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)

		if got := failureOf(t, err); got.Scope != "global" || got.Attempts != 1 {
			t.Errorf("failure = %+v", got)
		}
	})

	t.Run("stops when a wait would not fit the budget", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) {
			return jsonResponse(429, object{}, "Retry-After", "30"), nil
		}

		_, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)

		if got := failureOf(t, err); got.Kind != client.FailureRateLimited || got.Attempts != 1 || len(fake.sleeps) != 0 {
			t.Errorf("failure = %+v, sleeps = %v", got, fake.sleeps)
		}
	})
}

func TestFailures(t *testing.T) {
	t.Run("stops after one 401 for every later bot send, but still answers interactions", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "" {
				return status(401, object{"code": 0}), nil
			}
			return &http.Response{StatusCode: 204, Header: http.Header{}, Body: http.NoBody}, nil
		}
		run := fake.client(t, managedForumOnly)
		ctx := context.Background()

		_, send := run.SendMessage(ctx, managedTarget, messageBody)
		_, edit := run.EditMessage(ctx, managedTarget, message, editBody)
		_, inThread := run.SendMessage(ctx, threadTarget, messageBody)

		for i, err := range []error{send, edit, inThread} {
			if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureUnauthorized}) {
				t.Errorf("attempt %d: failure = %+v", i, got)
			}
		}
		if len(fake.requests) != 1 {
			t.Errorf("requests = %v", fake.urls())
		}
		if err := run.ReplyToInteraction(ctx, interactionIn(t, object{"id": managedForum, "type": 15}), replyBody); err != nil {
			t.Fatal(err)
		}
		if len(fake.requests) != 2 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("remembers a channel Discord cannot use, and does not ask again", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) {
			return status(403, object{"code": 50001}), nil
		}
		run := fake.client(t, managedForumOnly)

		_, first := run.SendMessage(context.Background(), managedTarget, messageBody)
		_, second := run.SendMessage(context.Background(), managedTarget, messageBody)

		want := client.Failure{Kind: client.FailureChannelUnavailable, ChannelID: managedForum, Status: 403, Code: 50001, HasCode: true}
		if failureOf(t, first) != want || failureOf(t, second) != want {
			t.Errorf("failures = %+v, %+v", failureOf(t, first), failureOf(t, second))
		}
		if len(fake.requests) != 1 {
			t.Errorf("requests = %v", fake.urls())
		}
	})

	t.Run("reports an unexpected success body, a redirect and a refusal without a code", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) { return jsonResponse(200, object{"nope": 1}), nil }
		_, err := fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)
		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureInvalidResponse, Status: 200}) {
			t.Errorf("success body: %+v", got)
		}

		fake = setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) { return status(400, object{}), nil }
		_, err = fake.client(t, managedForumOnly).SendMessage(context.Background(), managedTarget, messageBody)
		if got := failureOf(t, err); got != (client.Failure{Kind: client.FailureAPI, Status: 400}) {
			t.Errorf("no code: %+v", got)
		}
		if err.Error() != "Could not send message: Discord responded 400, code undefined" {
			t.Errorf("message = %q", err.Error())
		}

		setup(t)
		hops := 0
		c, newErr := client.New(client.Options{Check: managedForumOnly, HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				hops++
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://evil.example/"}}, Body: http.NoBody, Request: r}, nil
			}),
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are refused") },
		}, Sleep: func(context.Context, time.Duration) error { return nil }})
		if newErr != nil {
			t.Fatal(newErr)
		}
		if _, err = c.SendMessage(context.Background(), managedTarget, messageBody); err == nil {
			t.Error("a redirect was followed")
		}
		if hops != 1 {
			t.Errorf("hops = %d", hops)
		}
	})

	t.Run("keeps secrets out of the error and the client", func(t *testing.T) {
		fake := setup(t)
		leaky := botKey + " " + callbackKey + " " + secretText
		calls := 0
		fake.respond = func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return status(400, object{"code": 50035, "message": leaky}), nil
			}
			return nil, errors.New(leaky)
		}
		instance := fake.client(t, managedForumOnly)

		_, sendErr := instance.SendMessage(context.Background(), managedTarget, messageBody)
		_, editErr := instance.EditInteractionReply(context.Background(), interactionIn(t, object{"id": managedForum, "type": 15}), editBody)

		// A struct that keeps the client in a private field is out of reach of Format.
		type holder struct{ c client.Client }
		for i, value := range []any{sendErr, editErr, instance, holder{instance}, &holder{instance}} {
			var text strings.Builder
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%t", "%q"} {
				fmt.Fprintf(&text, verb, value)
			}
			encoded, _ := json.Marshal(value)
			text.Write(encoded)
			if err, ok := value.(error); ok && errors.Unwrap(err) != nil {
				t.Errorf("value %d wraps %v", i, errors.Unwrap(err))
			}
			for _, secret := range []string{botKey, callbackKey, encodedToken, secretText} {
				if strings.Contains(text.String(), secret) {
					t.Errorf("value %d shows %q: %s", i, secret, text.String())
				}
			}
		}
		if failureOf(t, editErr).Kind != client.FailureNetwork {
			t.Errorf("edit failure = %+v", failureOf(t, editErr))
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadsOfTheGuild(t *testing.T) {
	t.Run("reads roles, channels, a channel, a member's roles and a channel summary", func(t *testing.T) {
		fake := setup(t)
		everyone := object{"id": guild, "name": "@everyone", "permissions": "1024", "position": 0, "managed": false}
		forum := object{"id": managedForum, "name": "events", "type": 15, "guild_id": guild, "permission_overwrites": []any{
			object{"id": guild, "type": 0, "allow": "0", "deny": "1024"}}}
		fake.respond = func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v10/guilds/" + guild + "/roles":
				return jsonResponse(200, []any{everyone}), nil
			case "/api/v10/guilds/" + guild + "/channels":
				return jsonResponse(200, []any{forum}), nil
			case "/api/v10/channels/" + managedForum:
				return jsonResponse(200, forum), nil
			case "/api/v10/guilds/" + guild + "/members/" + interactionID:
				return jsonResponse(200, object{"roles": []any{thread}}), nil
			}
			return status(404, object{}), nil
		}
		c := fake.client(t, managedForumOnly)
		ctx := context.Background()

		roles, err := c.GetGuildRoles(ctx, guild)
		if err != nil || len(roles) != 1 || roles[0].ID != guild || roles[0].Permissions.Int64() != 1024 || roles[0].Managed {
			t.Errorf("roles = %+v, %v", roles, err)
		}
		channels, err := c.GetGuildChannels(ctx, guild)
		if err != nil || len(channels) != 1 || len(channels[0].Overwrites) != 1 || channels[0].Overwrites[0].Deny.Int64() != 1024 {
			t.Errorf("channels = %+v, %v", channels, err)
		}
		one, err := c.GetGuildChannel(ctx, guild, managedForum)
		if err != nil || one.ID != managedForum || one.Type != 15 {
			t.Errorf("channel = %+v, %v", one, err)
		}
		if _, err := c.GetGuildChannel(ctx, otherGuild, managedForum); failureOf(t, err).Kind != client.FailureInvalidResponse {
			t.Errorf("a channel of another guild: %v", err)
		}
		memberRoles, err := c.GetGuildMemberRoleIDs(ctx, guild, interactionID)
		if err != nil || !reflect.DeepEqual(memberRoles, []string{thread}) {
			t.Errorf("member roles = %v, %v", memberRoles, err)
		}
		summary, err := c.DescribeChannel(ctx, managedForum)
		if err != nil || summary != (client.ChannelSummary{ID: managedForum, Type: 15, GuildID: guild, Name: "events"}) {
			t.Errorf("summary = %+v, %v", summary, err)
		}
		channel, err := c.GetChannel(ctx, guild, managedForum)
		if err != nil || channel != (client.Channel{Type: 15, GuildID: guild}) {
			t.Errorf("channel = %+v, %v", channel, err)
		}
	})

	t.Run("refuses a list that has one bad entry, rather than half of it", func(t *testing.T) {
		fake := setup(t)
		fake.respond = func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, []any{
				object{"id": guild, "name": "@everyone", "permissions": "1024", "position": 0, "managed": false},
				object{"id": testsupport.NumberedID(8), "name": "x", "permissions": "0x8", "position": 1, "managed": false},
			}), nil
		}

		_, err := fake.client(t, managedForumOnly).GetGuildRoles(context.Background(), guild)

		if got := failureOf(t, err).Kind; got != client.FailureInvalidResponse {
			t.Errorf("kind = %s", got)
		}
	})

	t.Run("reopens a thread with an archived flag and no channel to blame", func(t *testing.T) {
		fake := setup(t)
		fake.serve(map[string]object{thread: {"type": 11, "parent_id": managedForum}}, nil)

		if err := fake.client(t, managedForumOnly).ReopenThread(context.Background(), threadTarget); err != nil {
			t.Fatal(err)
		}

		writes := fake.writes()
		if len(writes) != 1 || writes[0].Method != "PATCH" || writes[0].URL != api+"/channels/"+thread ||
			!reflect.DeepEqual(writes[0].Body, object{"archived": false}) {
			t.Errorf("writes = %+v", writes)
		}
	})
}

func TestActionForFailureAndMayHaveLanded(t *testing.T) {
	limited := func(scope string) client.Failure {
		return client.Failure{Kind: client.FailureRateLimited, RetryAfterMs: 1, Attempts: 1, Scope: scope}
	}
	for _, tc := range []struct {
		failure client.Failure
		action  client.FailureAction
		landed  bool
	}{
		{client.Failure{Kind: client.FailureUnauthorized}, client.ActionStopRun, false},
		{limited("global"), client.ActionStopRun, false},
		{limited("user"), client.ActionRetryLater, false},
		{client.Failure{Kind: client.FailureChannelUnavailable, ChannelID: managedForum, Status: 403, Code: 50001, HasCode: true}, client.ActionMarkChannelUnavailable, false},
		{client.Failure{Kind: client.FailureAPI, Status: 400, Code: 50035, HasCode: true}, client.ActionSkipItem, false},
		// A locked thread says nothing about the text.
		{client.Failure{Kind: client.FailureAPI, Status: 400, Code: 160005, HasCode: true}, client.ActionRetryLater, false},
		{client.Failure{Kind: client.FailureAPI, Status: 500}, client.ActionRetryLater, true},
		{client.Failure{Kind: client.FailureNetwork}, client.ActionRetryLater, true},
		{client.Failure{Kind: client.FailureInvalidResponse, Status: 200}, client.ActionRetryLater, true},
		{client.Failure{Kind: client.FailureNotEphemeral}, client.ActionRetryLater, false},
		{client.Failure{Kind: client.FailureAPI, Status: 400}, client.ActionRetryLater, false},
		{client.Failure{Kind: client.FailureAPI, Status: 403, Code: 50035, HasCode: true}, client.ActionRetryLater, false},
	} {
		t.Run(fmt.Sprintf("maps %+v to %s, landed %t", tc.failure, tc.action, tc.landed), func(t *testing.T) {
			if got := client.ActionForFailure(tc.failure); got != tc.action {
				t.Errorf("action = %s", got)
			}
			if got := client.MayHaveLanded(tc.failure); got != tc.landed {
				t.Errorf("landed = %t", got)
			}
		})
	}
}

func TestEncodesTheInteractionTokenLikeEncodeURIComponent(t *testing.T) {
	fake := setup(t)
	fake.serve(nil, nil)
	interaction := interactionInToken(t, "a b/c?d#e%f+g.h~i!j*k'l(m)n-o_p é")

	if err := fake.client(t, managedForumOnly).RespondEphemerally(context.Background(), interaction, discord.DeferredEphemeralReply()); err != nil {
		t.Fatal(err)
	}

	const want = "a%20b%2Fc%3Fd%23e%25f%2Bg.h~i!j*k'l(m)n-o_p%20%C3%A9"
	if got := fake.requests[0].URL; got != api+"/interactions/"+interactionID+"/"+want+"/callback" {
		t.Errorf("url = %s", got)
	}
	if _, err := url.Parse(fake.requests[0].URL); err != nil {
		t.Error(err)
	}
}

func interactionInToken(t *testing.T, token string) discord.VerifiedInteraction {
	t.Helper()
	body, err := json.Marshal(object{"id": interactionID, "token": token, "guild_id": guild, "channel": object{"id": unmanagedChan, "type": 0}})
	if err != nil {
		t.Fatal(err)
	}
	signed, _ := discord.VerifySignedRequest(
		discord.SignedRequest{Body: body, Signature: signer.Sign(testsupport.SignedAt, body), Timestamp: testsupport.SignedAt},
		signer.PublicKeyHex, 1_700_000_000*1000)
	interaction, ok := discord.VerifiedInteractionFrom(signed)
	if !ok {
		t.Fatal("the test interaction did not verify")
	}
	return interaction
}
