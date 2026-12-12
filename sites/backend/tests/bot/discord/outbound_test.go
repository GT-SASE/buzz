// ports: sites/discord-bot/src/discord/outbound.test.ts
//
// The cases of that file that exercise safe-text.ts alone (escaping, truncation,
// invite detection, the safe tag, mentions, timestamps and chunking) are ported in
// the safetext package. Cases that a Go signature makes impossible to write (a plain
// string as message text, extra fields on an input, a public reply handed to the
// direct serializer) are checked by the compiler instead.
package discord_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

var (
	id1       = testsupport.NumberedID(1)
	otherUser = testsupport.NumberedID(2)
	role      = testsupport.NumberedID(3)
	guild     = testsupport.NumberedID(4)
)

type wire = map[string]any

func wireOf(t *testing.T, body []byte) wire {
	t.Helper()
	var out wire
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("a body that is not a JSON object: %v: %s", err, body)
	}
	return out
}

func sub(t *testing.T, w wire, key string) wire {
	t.Helper()
	out, ok := w[key].(map[string]any)
	if !ok {
		t.Fatalf("no %q object in %v", key, w)
	}
	return out
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func text(raw string) safetext.SafeText {
	return must(safetext.EscapeUserText(raw, 0))
}

func isBodyError(err error) bool {
	var bodyErr *discord.OutboundBodyError
	return errors.As(err, &bodyErr)
}

// Whatever is left once escaped pairs are removed has no syntax in it.
var (
	escapedPair = regexp.MustCompile(`(?s)\\.`)
	liveSyntax  = regexp.MustCompile("[<>@*_~`|#\\[\\]()\\\\:/\\p{Cc}\\p{Cf}]")
	// A character that could start syntax in a label, which Discord shows literally.
	liveInLabel = regexp.MustCompile("[<>@*_~`|#\\[\\]\\\\:/.\\p{Cc}\\p{Cf}]")
)

func hasLiveSyntax(content string) bool {
	return liveSyntax.MatchString(escapedPair.ReplaceAllString(content, ""))
}

// prefix is raw.slice(0, units): the first units UTF-16 code units, cut on a character.
func prefix(raw string, units int) string {
	var out strings.Builder
	used := 0
	for _, r := range raw {
		width := 1
		if r > 0xFFFF {
			width = 2
		}
		if used+width > units {
			break
		}
		used += width
		out.WriteRune(r)
	}
	return out.String()
}

// hostile is every input that must come out inert, as message text and as a label.
func hostile() []testsupport.Case {
	return append(append([]testsupport.Case{}, testsupport.HostileText...),
		testsupport.Case{Label: "markdown", Text: "**bold** *it* __under__ ~~gone~~ `code`"},
		testsupport.Case{Label: "escaped backslash", Text: `\\<@1>`},
		testsupport.Case{Label: "lone surrogate", Text: "\xed\xa0\x80lone"},
	)
}

type builder struct {
	name  string
	build func(discord.MessageInput) ([]byte, error)
	// message finds the message fields in the wire body.
	message func(*testing.T, wire) wire
	flags   float64
}

func builders() []builder {
	self := func(_ *testing.T, w wire) wire { return w }
	data := func(t *testing.T, w wire) wire { return sub(t, w, "data") }
	return []builder{
		{"channelMessage", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewChannelMessage(in)
			return b.JSON(), err
		}, self, 4},
		{"messageEdit", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewMessageEdit(in)
			return b.JSON(), err
		}, self, 4},
		{"interactionReply", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewInteractionReply(in)
			return b.JSON(), err
		}, data, 4},
		{"ephemeralReply", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewEphemeralReply(in)
			return b.JSON(), err
		}, data, 68},
		{"updateMessage", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewUpdateMessage(in)
			return b.JSON(), err
		}, data, 4},
		{"ephemeral followUp", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewFollowUp(in, true)
			return b.JSON(), err
		}, self, 68},
		{"threadCreate", func(in discord.MessageInput) ([]byte, error) {
			b, err := discord.NewThreadCreate(discord.ThreadInput{MessageInput: in, Name: safetext.PlainLit("Event")})
			return b.JSON(), err
		}, func(t *testing.T, w wire) wire { return sub(t, w, "message") }, 4},
	}
}

func hi() discord.MessageInput {
	return discord.MessageInput{Content: safetext.Lit("hi")}
}

// labelPlaces builds a body with the label in every place Discord shows one literally.
func labelPlaces(name safetext.PlainText) []func() ([]byte, error) {
	return []func() ([]byte, error){
		func() ([]byte, error) {
			b, err := discord.NewThreadCreate(discord.ThreadInput{MessageInput: hi(), Name: name})
			return b.JSON(), err
		},
		func() ([]byte, error) {
			button, err := discord.NewButton(discord.ButtonInput{CustomID: "a", Label: name})
			if err != nil {
				return nil, err
			}
			selectMenu, err := discord.NewStringSelect(discord.StringSelectInput{CustomID: "a", Options: []discord.SelectOption{{Label: name, Value: "a"}}})
			if err != nil {
				return nil, err
			}
			first, err := discord.ActionRow(button)
			if err != nil {
				return nil, err
			}
			second, err := discord.ActionRow(selectMenu)
			if err != nil {
				return nil, err
			}
			message := hi()
			message.Components = []discord.Row{first, second}
			b, err := discord.NewChannelMessage(message)
			return b.JSON(), err
		},
		func() ([]byte, error) {
			b, err := discord.NewAutocompleteResult([]discord.AutocompleteChoice{{Name: name, Value: "a"}})
			return b.JSON(), err
		},
		func() ([]byte, error) {
			input, err := discord.NewTextInputRow(discord.TextInputInput{CustomID: "t", Label: name})
			if err != nil {
				return nil, err
			}
			b, err := discord.NewModal(discord.ModalInput{CustomID: "m", Title: name, Rows: []discord.ModalRow{input}})
			return b.JSON(), err
		},
	}
}

var labelStrings = regexp.MustCompile(`"(?:name|label|title)":"([^"]*)"`)

func TestHostileText(t *testing.T) {
	for _, tc := range hostile() {
		t.Run(fmt.Sprintf("leaves nothing live from %s", tc.Label), func(t *testing.T) {
			rendered := must(safetext.EscapeUserText(tc.Text, 0)).String()
			if hasLiveSyntax(rendered) {
				t.Errorf("live syntax in %q", rendered)
			}

			for _, b := range builders() {
				body, err := b.build(discord.MessageInput{Content: text(tc.Text)})
				if err != nil {
					t.Fatalf("%s: %v", b.name, err)
				}
				fields := b.message(t, wireOf(t, body))
				if content, _ := fields["content"].(string); hasLiveSyntax(content) {
					t.Errorf("%s: live syntax in %q", b.name, content)
				}
				if !reflect.DeepEqual(fields["allowed_mentions"], map[string]any{"parse": []any{}, "users": []any{}}) {
					t.Errorf("%s: allowed_mentions = %v", b.name, fields["allowed_mentions"])
				}
				testsupport.ExpectInert(t, body)
			}

			label := must(safetext.PlainLabel(prefix(tc.Text, 40), 45))
			if liveInLabel.MatchString(label.String()) {
				t.Errorf("live syntax in the label %q", label.String())
			}
			for i, place := range labelPlaces(label) {
				body, err := place()
				if err != nil {
					t.Fatalf("label place %d: %v", i, err)
				}
				for _, match := range labelStrings.FindAllSubmatch(body, -1) {
					if liveInLabel.Match(match[1]) {
						t.Errorf("label place %d: live syntax in %q", i, match[1])
					}
				}
			}
		})
	}
}

func TestMessageBodies(t *testing.T) {
	for _, b := range builders() {
		t.Run(b.name+" pings only named users and roles, with its own flags", func(t *testing.T) {
			content := safetext.Safe(
				must(safetext.UserMention(id1)), safetext.Lit(" "),
				must(safetext.UserMention(otherUser)), safetext.Lit(" "),
				must(safetext.RoleMention(role)), safetext.Lit(" "),
				text("@everyone"))
			body, err := b.build(discord.MessageInput{
				Content:        content,
				MentionUserIDs: []string{id1, id1},
				MentionRoleIDs: []string{role, role},
				RoleGuildID:    guild,
			})
			if err != nil {
				t.Fatal(err)
			}

			fields := b.message(t, wireOf(t, body))

			want := map[string]any{"parse": []any{}, "users": []any{id1}, "roles": []any{role}}
			if !reflect.DeepEqual(fields["allowed_mentions"], want) {
				t.Errorf("allowed_mentions = %v, want %v", fields["allowed_mentions"], want)
			}
			if fields["flags"] != b.flags {
				t.Errorf("flags = %v, want %v", fields["flags"], b.flags)
			}
			if _, has := fields["embeds"]; has {
				t.Error("the body has embeds")
			}
		})
	}

	build := func(change func(*discord.MessageInput)) error {
		input := hi()
		change(&input)
		_, err := discord.NewChannelMessage(input)
		return err
	}

	t.Run("refuses @everyone as a role, bad mentions, and long text", func(t *testing.T) {
		manyUsers := make([]string, 101)
		for i := range manyUsers {
			manyUsers[i] = testsupport.NumberedID(uint64(i))
		}

		for _, tc := range []struct {
			name    string
			change  func(*discord.MessageInput)
			message string
		}{
			{"everyone as a role", func(in *discord.MessageInput) { in.MentionRoleIDs = []string{guild}; in.RoleGuildID = guild }, "A message cannot mention @everyone"},
			{"a bad user", func(in *discord.MessageInput) { in.MentionUserIDs = []string{"everyone"} }, "Every mentioned user must be a Discord ID"},
			{"a bad role", func(in *discord.MessageInput) { in.MentionRoleIDs = []string{"everyone"}; in.RoleGuildID = guild }, "Every mentioned role must be a Discord ID"},
			{"a role with no guild", func(in *discord.MessageInput) { in.MentionRoleIDs = []string{role} }, "A role mention needs the guild it belongs to"},
			{"too many users", func(in *discord.MessageInput) { in.MentionUserIDs = manyUsers }, "A message can mention at most 100 users, got 101"},
			{"too long", func(in *discord.MessageInput) { in.Content = text(strings.Repeat("@", 1001)) }, "Message content must be 1 to 2000 characters, got 2002"},
			{"empty", func(in *discord.MessageInput) { in.Content = safetext.SafeText{} }, "Message content must be 1 to 2000 characters, got 0"},
			{"too many rows", func(in *discord.MessageInput) {
				button := must(discord.NewButton(discord.ButtonInput{CustomID: "a", Label: safetext.PlainLit("Press")}))
				row := must(discord.ActionRow(button))
				in.Components = []discord.Row{row, row, row, row, row, row}
			}, "A message or modal holds at most 5 rows"},
		} {
			err := build(tc.change)
			if !isBodyError(err) || err.Error() != tc.message {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.message)
			}
		}
	})

	t.Run("lists roles only when there are some, and drops repeats", func(t *testing.T) {
		body := must(discord.NewChannelMessage(hi()))
		if got := string(body.JSON()); got != `{"content":"hi","allowed_mentions":{"parse":[],"users":[]},"flags":4}` {
			t.Errorf("a message with nobody to ping = %s", got)
		}
	})
}

func TestInteractionResponses(t *testing.T) {
	t.Run("send only silent bodies directly, and keep a public reply public", func(t *testing.T) {
		reply := must(discord.NewInteractionReply(hi()))
		if got := sub(t, wireOf(t, reply.JSON()), "data")["flags"]; got != float64(4) {
			t.Errorf("a public reply has flags %v", got)
		}
		if got := string(discord.DeferredEphemeralReply().JSON()); got != `{"type":5,"data":{"flags":64}}` {
			t.Errorf("deferred ephemeral reply = %s", got)
		}
		if !discord.IsEphemeralInitialResponse(must(discord.NewEphemeralReply(hi()))) {
			t.Error("an ephemeral reply was not ephemeral")
		}
		if discord.IsEphemeralInitialResponse(discord.DeferredReply()) {
			t.Error("a public deferred reply was ephemeral")
		}
		if discord.IsEphemeralInitialResponse(reply) {
			t.Error("a public reply was ephemeral")
		}

		for name, want := range map[string]string{"pong": `{"type":1}`, "deferred update": `{"type":6}`} {
			body := map[string]discord.Body[discord.DirectResponse]{"pong": discord.Pong(), "deferred update": discord.DeferredUpdate()}[name]
			got, err := discord.SerializeDirectResponse(body)
			if err != nil || string(got) != want {
				t.Errorf("%s: %s, %v", name, got, err)
			}
		}

		// Only the JSON counts, never the kind: a body forged into the direct kind
		// by a conversion is still read for what it would post.
		follow := must(discord.NewFollowUp(hi(), true))
		for name, forged := range map[string]discord.Body[discord.DirectResponse]{
			"deferred reply": discord.Body[discord.DirectResponse](discord.DeferredReply()),
			"update message": discord.Body[discord.DirectResponse](must(discord.NewUpdateMessage(hi()))),
			"follow-up":      discord.Body[discord.DirectResponse](follow),
			"public reply":   discord.Body[discord.DirectResponse](reply),
		} {
			if _, err := discord.SerializeDirectResponse(forged); !isBodyError(err) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})

	t.Run("builds the bodies the other responses send", func(t *testing.T) {
		choice := discord.AutocompleteChoice{Name: safetext.PlainLit("Open"), Value: "a1"}
		autocomplete := must(discord.NewAutocompleteResult([]discord.AutocompleteChoice{choice}))
		if got := string(autocomplete.JSON()); got != `{"type":8,"data":{"choices":[{"name":"Open","value":"a1"}]}}` {
			t.Errorf("autocomplete = %s", got)
		}

		input := must(discord.NewTextInputRow(discord.TextInputInput{CustomID: "t", Label: safetext.PlainLit("Why"), Style: discord.TextInputParagraph, Optional: true, MaxLength: 300}))
		modal := must(discord.NewModal(discord.ModalInput{CustomID: "m", Title: safetext.PlainLit("Reason"), Rows: []discord.ModalRow{input}}))
		const wantModal = `{"type":9,"data":{"custom_id":"m","title":"Reason","components":[{"type":1,"components":[{"type":4,"custom_id":"t","label":"Why","style":2,"required":false,"max_length":300}]}]}}`
		if got := string(modal.JSON()); got != wantModal {
			t.Errorf("modal = %s", got)
		}
		if _, err := discord.SerializeDirectResponse(modal); err != nil {
			t.Errorf("a modal was refused: %v", err)
		}
		if _, err := discord.SerializeDirectResponse(autocomplete); err != nil {
			t.Errorf("an autocomplete result was refused: %v", err)
		}

		thread := must(discord.NewThreadCreate(discord.ThreadInput{MessageInput: hi(), Name: safetext.PlainLit("Event")}))
		if got := string(thread.JSON()); got != `{"name":"Event","message":{"content":"hi","allowed_mentions":{"parse":[],"users":[]},"flags":4}}` {
			t.Errorf("thread = %s", got)
		}
	})

	t.Run("refuses too many autocomplete choices and a bad choice", func(t *testing.T) {
		choices := make([]discord.AutocompleteChoice, 26)
		for i := range choices {
			choices[i] = discord.AutocompleteChoice{Name: safetext.PlainLit("a"), Value: "a"}
		}
		if _, err := discord.NewAutocompleteResult(choices); !isBodyError(err) {
			t.Errorf("26 choices: %v", err)
		}
		if _, err := discord.NewAutocompleteResult([]discord.AutocompleteChoice{{Name: safetext.PlainLit("a"), Value: "a b"}}); !isBodyError(err) {
			t.Errorf("a choice value with a space: %v", err)
		}
	})
}

func TestComponentsAndModals(t *testing.T) {
	press := func(customID string) (discord.Button, error) {
		return discord.NewButton(discord.ButtonInput{CustomID: customID, Label: safetext.PlainLit("Press")})
	}
	components := func(t *testing.T, rows ...discord.Row) any {
		t.Helper()
		input := hi()
		input.Components = rows
		body, err := discord.NewChannelMessage(input)
		if err != nil {
			t.Fatal(err)
		}
		return wireOf(t, body.JSON())["components"]
	}

	t.Run("builds a button", func(t *testing.T) {
		done := must(discord.NewButton(discord.ButtonInput{CustomID: "task:done", Label: safetext.PlainLit("Done")}))

		got := components(t, must(discord.ActionRow(done)))

		want := []any{map[string]any{"type": float64(1), "components": []any{map[string]any{
			"type": float64(2), "style": float64(2), "custom_id": "task:done", "label": "Done", "disabled": false,
		}}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("components = %v", got)
		}
	})

	t.Run("builds each style, a disabled button and a select", func(t *testing.T) {
		styles := map[discord.ButtonStyle]float64{discord.ButtonPrimary: 1, discord.ButtonSecondary: 2, discord.ButtonSuccess: 3, discord.ButtonDanger: 4}
		for style, want := range styles {
			button := must(discord.NewButton(discord.ButtonInput{CustomID: "a", Label: safetext.PlainLit("A"), Style: style, Disabled: true}))
			row := components(t, must(discord.ActionRow(button))).([]any)[0].(map[string]any)["components"].([]any)[0].(map[string]any)
			if row["style"] != want || row["disabled"] != true {
				t.Errorf("style %d: %v", style, row)
			}
		}
		if _, err := discord.NewButton(discord.ButtonInput{CustomID: "a", Label: safetext.PlainLit("A"), Style: 9}); !isBodyError(err) {
			t.Errorf("an unknown style: %v", err)
		}

		hint := safetext.PlainLit("Pick")
		stringSelect := must(discord.NewStringSelect(discord.StringSelectInput{CustomID: "s", Placeholder: &hint, Options: []discord.SelectOption{{Label: safetext.PlainLit("One"), Value: "1"}}}))
		channelSelect := must(discord.NewChannelSelect(discord.ChannelSelectInput{CustomID: "c", ChannelTypes: []int{discord.ChannelGuildForum}, Placeholder: &hint}))
		roleSelect := must(discord.NewRoleSelect(discord.RoleSelectInput{CustomID: "r"}))
		for _, tc := range []struct {
			item discord.Select
			want string
		}{
			{stringSelect, `{"type":1,"components":[{"type":3,"custom_id":"s","placeholder":"Pick","options":[{"label":"One","value":"1"}]}]}`},
			{channelSelect, `{"type":1,"components":[{"type":8,"custom_id":"c","channel_types":[15],"placeholder":"Pick"}]}`},
			{roleSelect, `{"type":1,"components":[{"type":6,"custom_id":"r"}]}`},
		} {
			rows := components(t, must(discord.ActionRow(tc.item))).([]any)
			var want any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(rows[0], want) {
				t.Errorf("select row = %v, want %s", rows[0], tc.want)
			}
		}
	})

	t.Run("refuses bad custom IDs, full rows, an empty modal and a link button", func(t *testing.T) {
		var five []discord.Item
		for i := range 5 {
			five = append(five, must(press(fmt.Sprint(i))))
		}
		six := must(press("6"))
		selectMenu := must(discord.NewRoleSelect(discord.RoleSelectInput{CustomID: "role"}))
		one := must(discord.ActionRow(must(press("a"))))

		for _, customID := range []string{"a b", "a\u200bb", strings.Repeat("x", 101), ""} {
			if _, err := press(customID); !isBodyError(err) {
				t.Errorf("custom ID %q: %v", customID, err)
			}
		}
		if _, err := discord.ActionRow(append(five, six)...); !isBodyError(err) {
			t.Errorf("a sixth button: %v", err)
		}
		if _, err := discord.ActionRow(selectMenu, must(press("a"))); !isBodyError(err) {
			t.Errorf("a select with a button: %v", err)
		}
		if _, err := discord.ActionRow(selectMenu, selectMenu); !isBodyError(err) {
			t.Errorf("two selects: %v", err)
		}
		if _, err := discord.ActionRow(); !isBodyError(err) {
			t.Errorf("an empty row: %v", err)
		}
		if _, err := discord.ActionRow(nil); !isBodyError(err) {
			t.Errorf("a nil item: %v", err)
		}
		input := hi()
		input.Components = []discord.Row{one, one, one, one, one, one}
		if _, err := discord.NewChannelMessage(input); !isBodyError(err) {
			t.Errorf("six rows: %v", err)
		}
		if _, err := discord.NewModal(discord.ModalInput{CustomID: "m", Title: safetext.PlainLit("Title")}); !isBodyError(err) {
			t.Errorf("a modal with no rows: %v", err)
		}

		// A button holds no URL at all, so no link can ride on one.
		row := components(t, one).([]any)[0].(map[string]any)["components"].([]any)[0].(map[string]any)
		for key := range row {
			if !strings.Contains("type style custom_id label disabled", key) {
				t.Errorf("a button carries %q", key)
			}
		}
	})
}
