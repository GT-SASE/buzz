package discord

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Builds every body the bot sends to Discord. Build bodies only with these
// functions; never write one by hand.
//
// Message text must be safetext.SafeText, so user text is already escaped. Every
// message goes through messageFields, which sets allowed_mentions to only the
// users and roles the caller names (never @everyone) and turns off link
// previews.
//
// A DirectResponse cannot post anything others can see, so the endpoint may
// return it as its HTTP response. A CheckedResponse can, so it goes through the
// REST client, which checks the channel is managed first.

// OutboundBodyError is returned for input Discord would reject. The message
// never repeats the input.
type OutboundBodyError struct{ msg string }

func (e *OutboundBodyError) Error() string { return e.msg }

func bodyError(format string, args ...any) error {
	return &OutboundBodyError{msg: fmt.Sprintf(format, args...)}
}

// Kind says what a Body is for. Only the kinds below exist.
type Kind interface{ outboundKind() }

type (
	// ChannelMessage is a new message in a channel or thread.
	ChannelMessage struct{}
	// MessageEdit edits a channel message or the original interaction reply.
	MessageEdit struct{}
	// DirectResponse is an interaction response that cannot post anything others
	// can see, so the endpoint may return it as its HTTP response.
	DirectResponse struct{}
	// CheckedResponse is an interaction response that can post publicly, so it
	// goes through the REST client and its managed channel check.
	CheckedResponse struct{}
	// FollowUp is a further message after the first response.
	FollowUp struct{}
	// ThreadCreate is a new forum post.
	ThreadCreate struct{}
)

func (ChannelMessage) outboundKind()  {}
func (MessageEdit) outboundKind()     {}
func (DirectResponse) outboundKind()  {}
func (CheckedResponse) outboundKind() {}
func (FollowUp) outboundKind()        {}
func (ThreadCreate) outboundKind()    {}

// Body is a body ready to send, made only by the builders in this package. Its
// kind is a label for the compiler: what a Body may do is read from the JSON it
// holds, never from its kind.
type Body[K Kind] struct {
	payload []byte
}

// JSON is the exact JSON Discord receives, as a copy.
func (b Body[K]) JSON() []byte { return bytes.Clone(b.payload) }

func newBody[K Kind](payload any) (Body[K], error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return Body[K]{}, err
	}
	return Body[K]{payload: bytes.TrimSuffix(out.Bytes(), []byte("\n"))}, nil
}

type responseShape struct {
	Type  int
	Flags int
}

// shapeOf reads the exact keys Discord reads. Decoding into a struct would match
// keys without regard to case and let a second spelling of type win.
func shapeOf(payload []byte) responseShape {
	var decoded any
	// Anything that is not a response leaves the zero value, which is no type.
	_ = json.Unmarshal(payload, &decoded)
	responseType, _ := lib.AsInt(lib.Field(decoded, "type"))
	flags, _ := lib.AsInt(lib.Field(lib.Field(decoded, "data"), "flags"))
	return responseShape{Type: responseType, Flags: flags}
}

func (s responseShape) isEphemeralFirst() bool {
	return (s.Type == ResponseChannelMessageWithSource || s.Type == ResponseDeferredChannelMessageWithSource) &&
		s.Flags&MessageFlagEphemeral != 0
}

func (s responseShape) isDirect() bool {
	switch s.Type {
	case ResponsePong, ResponseDeferredMessageUpdate, ResponseApplicationCommandAutocompleteResult, ResponseModal:
		return true
	}
	return s.isEphemeralFirst()
}

// SerializeDirectResponse is for the endpoint's HTTP response, which runs no
// managed channel check. It refuses unless the body cannot post anything others
// can see: a pong, an ephemeral first response, autocomplete results, a modal,
// or an acknowledgement that changes nothing. It reads the JSON, never the kind.
func SerializeDirectResponse(response Body[DirectResponse]) ([]byte, error) {
	if !shapeOf(response.payload).isDirect() {
		return nil, bodyError("Refused a response that could post publicly without the managed check")
	}
	return response.payload, nil
}

// ResponseKind is a kind of interaction response.
type ResponseKind interface {
	Kind
	DirectResponse | CheckedResponse
}

// IsEphemeralInitialResponse is true only for a first response that Discord
// shows to the invoking user alone. It reads the JSON, never the kind. Updates
// and follow-ups never qualify.
func IsEphemeralInitialResponse[K ResponseKind](response Body[K]) bool {
	return shapeOf(response.payload).isEphemeralFirst()
}

// Printable ASCII only, so that a custom ID cannot carry hidden or display text.
func isComponentID(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		if value[i] < 0x21 || value[i] > 0x7e {
			return false
		}
	}
	return true
}

func componentID(value string, limit int) (string, error) {
	if !isComponentID(value) || !safetext.IsWithinLimit(value, limit) {
		return "", bodyError("A component ID or value must be 1 to %d printable ASCII characters", limit)
	}
	return value, nil
}

func label(text safetext.PlainText, limit int, field string) (string, error) {
	value := text.String()
	if lib.IsBlank(value) || !safetext.IsWithinLimit(value, limit) {
		return "", bodyError("%s must be 1 to %d characters", field, limit)
	}
	return value, nil
}

// ButtonStyle is a button's colour. The zero value is secondary.
type ButtonStyle int

const (
	ButtonSecondary ButtonStyle = iota
	ButtonPrimary
	ButtonSuccess
	ButtonDanger
)

var buttonStyleWire = [...]int{ButtonSecondary: 2, ButtonPrimary: 1, ButtonSuccess: 3, ButtonDanger: 4}

// TextInputStyle is the height of a text input. The zero value is short.
type TextInputStyle int

const (
	TextInputShort TextInputStyle = iota
	TextInputParagraph
)

var textInputStyleWire = [...]int{TextInputShort: 1, TextInputParagraph: 2}

// Item is a button or a select, which an action row holds.
type Item interface{ isItem() }

// Button is a button made by NewButton. Link buttons are left out on purpose:
// no message should carry a user's URL.
type Button struct{ wire buttonWire }

// Select is a select menu made by one of the select builders.
type Select struct{ wire any }

func (Button) isItem() {}
func (Select) isItem() {}

type buttonWire struct {
	Type     int    `json:"type"`
	Style    int    `json:"style"`
	CustomID string `json:"custom_id"`
	Label    string `json:"label"`
	Disabled bool   `json:"disabled"`
}

// ButtonInput is what a button shows and does.
type ButtonInput struct {
	CustomID string
	Label    safetext.PlainText
	Style    ButtonStyle
	Disabled bool
}

// NewButton builds a button.
func NewButton(input ButtonInput) (Button, error) {
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return Button{}, err
	}
	text, err := label(input.Label, safetext.LimitButtonLabel, "A button label")
	if err != nil {
		return Button{}, err
	}
	if input.Style < 0 || int(input.Style) >= len(buttonStyleWire) {
		return Button{}, bodyError("Unknown button style")
	}
	return Button{wire: buttonWire{
		Type:     ComponentButton,
		Style:    buttonStyleWire[input.Style],
		CustomID: customID,
		Label:    text,
		Disabled: input.Disabled,
	}}, nil
}

// SelectOption is one choice of a string select.
type SelectOption struct {
	Label safetext.PlainText
	Value string
}

type optionWire struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type stringSelectWire struct {
	Type        int          `json:"type"`
	CustomID    string       `json:"custom_id"`
	Placeholder string       `json:"placeholder,omitempty"`
	Options     []optionWire `json:"options"`
}

type channelSelectWire struct {
	Type         int    `json:"type"`
	CustomID     string `json:"custom_id"`
	ChannelTypes []int  `json:"channel_types"`
	Placeholder  string `json:"placeholder,omitempty"`
}

type roleSelectWire struct {
	Type        int    `json:"type"`
	CustomID    string `json:"custom_id"`
	Placeholder string `json:"placeholder,omitempty"`
}

// placeholder is empty when none is given. A given one is never empty.
func placeholder(text *safetext.PlainText) (string, error) {
	if text == nil {
		return "", nil
	}
	return label(*text, safetext.LimitSelectPlaceholder, "A placeholder")
}

// StringSelectInput describes a select of 1 to 25 options. Placeholder may be nil.
type StringSelectInput struct {
	CustomID    string
	Placeholder *safetext.PlainText
	Options     []SelectOption
}

// NewStringSelect builds a select of fixed options.
func NewStringSelect(input StringSelectInput) (Select, error) {
	if len(input.Options) == 0 || len(input.Options) > safetext.LimitSelectOptions {
		return Select{}, bodyError("A select needs 1 to %d options", safetext.LimitSelectOptions)
	}
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return Select{}, err
	}
	hint, err := placeholder(input.Placeholder)
	if err != nil {
		return Select{}, err
	}
	options := make([]optionWire, len(input.Options))
	for i, option := range input.Options {
		text, err := label(option.Label, safetext.LimitSelectOptionLabel, "An option label")
		if err != nil {
			return Select{}, err
		}
		value, err := componentID(option.Value, safetext.LimitSelectOptionValue)
		if err != nil {
			return Select{}, err
		}
		options[i] = optionWire{Label: text, Value: value}
	}
	return Select{wire: stringSelectWire{
		Type:        ComponentStringSelect,
		CustomID:    customID,
		Placeholder: hint,
		Options:     options,
	}}, nil
}

// ChannelSelectInput describes a select of channels of the given types.
type ChannelSelectInput struct {
	CustomID     string
	ChannelTypes []int
	Placeholder  *safetext.PlainText
}

// NewChannelSelect builds a select of channels.
func NewChannelSelect(input ChannelSelectInput) (Select, error) {
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return Select{}, err
	}
	hint, err := placeholder(input.Placeholder)
	if err != nil {
		return Select{}, err
	}
	return Select{wire: channelSelectWire{
		Type:         ComponentChannelSelect,
		CustomID:     customID,
		ChannelTypes: append([]int{}, input.ChannelTypes...),
		Placeholder:  hint,
	}}, nil
}

// RoleSelectInput describes a select of roles.
type RoleSelectInput struct {
	CustomID    string
	Placeholder *safetext.PlainText
}

// NewRoleSelect builds a select of roles.
func NewRoleSelect(input RoleSelectInput) (Select, error) {
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return Select{}, err
	}
	hint, err := placeholder(input.Placeholder)
	if err != nil {
		return Select{}, err
	}
	return Select{wire: roleSelectWire{Type: ComponentRoleSelect, CustomID: customID, Placeholder: hint}}, nil
}

// Row is an action row of a message.
type Row struct{ wire rowWire }

// ModalRow is a row of a modal, holding one text input.
type ModalRow struct{ wire rowWire }

type rowWire struct {
	Type       int   `json:"type"`
	Components []any `json:"components"`
}

// ActionRow holds up to five buttons, or exactly one select.
func ActionRow(items ...Item) (Row, error) {
	components := make([]any, len(items))
	selects := 0
	buttons := 0
	for i, item := range items {
		switch item := item.(type) {
		case Button:
			components[i] = item.wire
			buttons++
		case Select:
			components[i] = item.wire
			selects++
		default:
			return Row{}, bodyError("A row holds 1 to %d buttons or one select", safetext.LimitButtonsPerRow)
		}
	}
	isOneSelect := selects == 1 && len(items) == 1
	isButtons := buttons >= 1 && buttons <= safetext.LimitButtonsPerRow && selects == 0
	if !isOneSelect && !isButtons {
		return Row{}, bodyError("A row holds 1 to %d buttons or one select", safetext.LimitButtonsPerRow)
	}
	return Row{wire: rowWire{Type: ComponentActionRow, Components: components}}, nil
}

type textInputWire struct {
	Type      int    `json:"type"`
	CustomID  string `json:"custom_id"`
	Label     string `json:"label"`
	Style     int    `json:"style"`
	Required  bool   `json:"required"`
	MaxLength int    `json:"max_length,omitempty"`
}

// TextInputInput describes a modal's text input. It is required unless
// Optional is set. A MaxLength of zero leaves the limit to Discord.
type TextInputInput struct {
	CustomID  string
	Label     safetext.PlainText
	Style     TextInputStyle
	Optional  bool
	MaxLength int
}

// NewTextInputRow builds a modal row with one text input.
func NewTextInputRow(input TextInputInput) (ModalRow, error) {
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return ModalRow{}, err
	}
	text, err := label(input.Label, safetext.LimitTextInputLabel, "A text input label")
	if err != nil {
		return ModalRow{}, err
	}
	if input.Style < 0 || int(input.Style) >= len(textInputStyleWire) {
		return ModalRow{}, bodyError("Unknown text input style")
	}
	return ModalRow{wire: rowWire{Type: ComponentActionRow, Components: []any{textInputWire{
		Type:      ComponentTextInput,
		CustomID:  customID,
		Label:     text,
		Style:     textInputStyleWire[input.Style],
		Required:  !input.Optional,
		MaxLength: input.MaxLength,
	}}}}, nil
}

// MessageInput is the text and mentions of a message.
type MessageInput struct {
	Content safetext.SafeText
	// MentionUserIDs are the only users this message may ping. Leave it empty for
	// nobody.
	MentionUserIDs []string
	// MentionRoleIDs are the only roles this message may ping. Left out, it pings
	// none. Each ID must come from the signed guild's config row, and RoleGuildID
	// must name that guild.
	MentionRoleIDs []string
	// RoleGuildID is the guild of MentionRoleIDs, needed with any role. A role
	// whose ID equals it is @everyone, which is always refused.
	RoleGuildID string
	Components  []Row
}

// ThreadInput is a new forum post: a name and its first message.
type ThreadInput struct {
	MessageInput
	Name safetext.PlainText
}

type allowedMentions struct {
	Parse []string `json:"parse"`
	Users []string `json:"users"`
	Roles []string `json:"roles,omitempty"`
}

type messageWire struct {
	Content         string          `json:"content"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
	Flags           int             `json:"flags"`
	Components      *[]rowWire      `json:"components,omitempty"`
}

func notSnowflake(id string) bool { return !lib.IsSnowflake(id) }

// unique keeps the first of each ID.
func unique(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// mentionedRoles are the roles a message may ping. It refuses any role that
// could reach everyone.
func mentionedRoles(roleIDs []string, guildID string) ([]string, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}
	if !lib.IsSnowflake(guildID) {
		return nil, bodyError("A role mention needs the guild it belongs to")
	}
	if slices.ContainsFunc(roleIDs, notSnowflake) {
		return nil, bodyError("Every mentioned role must be a Discord ID")
	}
	if slices.Contains(roleIDs, guildID) {
		return nil, bodyError("A message cannot mention @everyone")
	}
	roles := unique(roleIDs)
	if len(roles) > safetext.LimitMentionedRoles {
		return nil, bodyError("A message can mention at most %d roles, got %d", safetext.LimitMentionedRoles, len(roles))
	}
	return roles, nil
}

func messageFields(input MessageInput, extraFlags int) (messageWire, error) {
	text := input.Content.String()
	if lib.IsBlank(text) || !safetext.IsWithinLimit(text, safetext.LimitContent) {
		return messageWire{}, bodyError("Message content must be 1 to %d characters, got %d", safetext.LimitContent, safetext.TextLength(text))
	}
	if slices.ContainsFunc(input.MentionUserIDs, notSnowflake) {
		return messageWire{}, bodyError("Every mentioned user must be a Discord ID")
	}
	users := unique(input.MentionUserIDs)
	if len(users) > safetext.LimitMentionedUsers {
		return messageWire{}, bodyError("A message can mention at most %d users, got %d", safetext.LimitMentionedUsers, len(users))
	}
	roles, err := mentionedRoles(input.MentionRoleIDs, input.RoleGuildID)
	if err != nil {
		return messageWire{}, err
	}
	if len(input.Components) > safetext.LimitActionRows {
		return messageWire{}, bodyError("A message or modal holds at most %d rows", safetext.LimitActionRows)
	}
	fields := messageWire{
		Content:         text,
		AllowedMentions: allowedMentions{Parse: []string{}, Users: users, Roles: roles},
		Flags:           MessageFlagSuppressEmbeds | extraFlags,
	}
	if input.Components != nil {
		rows := make([]rowWire, len(input.Components))
		for i, row := range input.Components {
			rows[i] = row.wire
		}
		fields.Components = &rows
	}
	return fields, nil
}

// NewChannelMessage builds a new message for a channel or thread.
func NewChannelMessage(input MessageInput) (Body[ChannelMessage], error) {
	fields, err := messageFields(input, 0)
	if err != nil {
		return Body[ChannelMessage]{}, err
	}
	return newBody[ChannelMessage](fields)
}

// NewMessageEdit builds an edit to a channel message or to the original
// interaction reply.
func NewMessageEdit(input MessageInput) (Body[MessageEdit], error) {
	fields, err := messageFields(input, 0)
	if err != nil {
		return Body[MessageEdit]{}, err
	}
	return newBody[MessageEdit](fields)
}

type threadWire struct {
	Name    string      `json:"name"`
	Message messageWire `json:"message"`
}

// NewThreadCreate builds a new forum post, whose first message is nested in the
// thread body.
func NewThreadCreate(input ThreadInput) (Body[ThreadCreate], error) {
	name, err := label(input.Name, safetext.LimitThreadName, "A thread name")
	if err != nil {
		return Body[ThreadCreate]{}, err
	}
	message, err := messageFields(input.MessageInput, 0)
	if err != nil {
		return Body[ThreadCreate]{}, err
	}
	return newBody[ThreadCreate](threadWire{Name: name, Message: message})
}

type responseWire[D any] struct {
	Type int `json:"type"`
	Data *D  `json:"data,omitempty"`
}

func response[K Kind, D any](responseType int, data *D) (Body[K], error) {
	return newBody[K](responseWire[D]{Type: responseType, Data: data})
}

// Pong answers Discord's endpoint check.
func Pong() Body[DirectResponse] {
	return must(response[DirectResponse, struct{}](ResponsePong, nil))
}

// NewInteractionReply is a reply everyone in the channel can see.
func NewInteractionReply(input MessageInput) (Body[CheckedResponse], error) {
	fields, err := messageFields(input, 0)
	if err != nil {
		return Body[CheckedResponse]{}, err
	}
	return response[CheckedResponse](ResponseChannelMessageWithSource, &fields)
}

// NewEphemeralReply is a reply only the invoking user can see.
func NewEphemeralReply(input MessageInput) (Body[DirectResponse], error) {
	fields, err := messageFields(input, MessageFlagEphemeral)
	if err != nil {
		return Body[DirectResponse]{}, err
	}
	return response[DirectResponse](ResponseChannelMessageWithSource, &fields)
}

// DeferredReply acknowledges now. The reply that follows is public.
func DeferredReply() Body[CheckedResponse] {
	return must(response[CheckedResponse, struct{}](ResponseDeferredChannelMessageWithSource, nil))
}

type flagsWire struct {
	Flags int `json:"flags"`
}

// DeferredEphemeralReply acknowledges now. The reply that follows is seen by the
// invoking user alone.
func DeferredEphemeralReply() Body[DirectResponse] {
	return must(response[DirectResponse](ResponseDeferredChannelMessageWithSource, &flagsWire{Flags: MessageFlagEphemeral}))
}

// DeferredUpdate acknowledges a component and changes nothing. Any later edit is
// checked.
func DeferredUpdate() Body[DirectResponse] {
	return must(response[DirectResponse, struct{}](ResponseDeferredMessageUpdate, nil))
}

// NewUpdateMessage replaces the message a component is attached to, which
// others may see.
func NewUpdateMessage(input MessageInput) (Body[CheckedResponse], error) {
	fields, err := messageFields(input, 0)
	if err != nil {
		return Body[CheckedResponse]{}, err
	}
	return response[CheckedResponse](ResponseUpdateMessage, &fields)
}

// AutocompleteChoice is one suggestion of an autocomplete answer.
type AutocompleteChoice struct {
	Name  safetext.PlainText
	Value string
}

type choiceWire struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type choicesWire struct {
	Choices []choiceWire `json:"choices"`
}

// NewAutocompleteResult answers an autocomplete request with up to 25 choices.
func NewAutocompleteResult(choices []AutocompleteChoice) (Body[DirectResponse], error) {
	if len(choices) > safetext.LimitAutocompleteChoices {
		return Body[DirectResponse]{}, bodyError("Autocomplete allows at most %d choices", safetext.LimitAutocompleteChoices)
	}
	wire := make([]choiceWire, len(choices))
	for i, choice := range choices {
		name, err := label(choice.Name, safetext.LimitAutocompleteChoiceName, "A choice name")
		if err != nil {
			return Body[DirectResponse]{}, err
		}
		value, err := componentID(choice.Value, safetext.LimitAutocompleteChoiceValue)
		if err != nil {
			return Body[DirectResponse]{}, err
		}
		wire[i] = choiceWire{Name: name, Value: value}
	}
	return response[DirectResponse](ResponseApplicationCommandAutocompleteResult, &choicesWire{Choices: wire})
}

// ModalInput is a modal with one or more text inputs.
type ModalInput struct {
	CustomID string
	Title    safetext.PlainText
	Rows     []ModalRow
}

type modalWire struct {
	CustomID   string    `json:"custom_id"`
	Title      string    `json:"title"`
	Components []rowWire `json:"components"`
}

// NewModal builds a modal.
func NewModal(input ModalInput) (Body[DirectResponse], error) {
	if len(input.Rows) == 0 {
		return Body[DirectResponse]{}, bodyError("A modal needs at least one text input")
	}
	customID, err := componentID(input.CustomID, safetext.LimitCustomID)
	if err != nil {
		return Body[DirectResponse]{}, err
	}
	title, err := label(input.Title, safetext.LimitModalTitle, "A modal title")
	if err != nil {
		return Body[DirectResponse]{}, err
	}
	if len(input.Rows) > safetext.LimitActionRows {
		return Body[DirectResponse]{}, bodyError("A message or modal holds at most %d rows", safetext.LimitActionRows)
	}
	rows := make([]rowWire, len(input.Rows))
	for i, row := range input.Rows {
		rows[i] = row.wire
	}
	return response[DirectResponse](ResponseModal, &modalWire{CustomID: customID, Title: title, Components: rows})
}

// NewFollowUp builds a further message after the first response. It always goes
// through the managed channel check.
func NewFollowUp(input MessageInput, ephemeral bool) (Body[FollowUp], error) {
	extra := 0
	if ephemeral {
		extra = MessageFlagEphemeral
	}
	fields, err := messageFields(input, extra)
	if err != nil {
		return Body[FollowUp]{}, err
	}
	return newBody[FollowUp](fields)
}

// must is for bodies built from constants, whose encoding cannot fail.
func must[K Kind](body Body[K], err error) Body[K] {
	if err != nil {
		panic(errors.New("discord: encoding a constant body failed: " + err.Error()))
	}
	return body
}
