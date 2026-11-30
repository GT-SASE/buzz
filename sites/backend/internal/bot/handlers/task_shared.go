package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// What the /task subcommands share: reading their options, finding the row they
// name and rendering a task. Every value read here came from a signed payload but
// is still hostile text or an unchecked ID, so nothing leaves without a check or an
// escape.
//
// ports: sites/discord-bot/src/tasks/shared.ts.

const (
	// taskTextShown is as much of a task's text as a reply or a post shows: the rest of
	// the message must still fit.
	taskTextShown = 1500
	shortIDLength = 8
	// pickerTextLength is how much of a task's text a picker shows after its ID and date.
	pickerTextLength = 70
	// fingerprintLength is short because it travels in a custom_id, and is only ever
	// compared with a fresh one.
	fingerprintLength = 16
)

var (
	// pickFromList is for text that names no row. It matched nothing by ID, so it
	// reveals nothing.
	pickFromList = lit("Pick a choice from the list, or enter the whole short ID the bot shows.")
	// noEvent is for a command that named no event and was not run in an event's post.
	noEvent     = lit("Run this in an event's post, or choose the event in the event option.")
	eventClosed = lit("This task's event is closed or deleted, so the task can't be changed.")

	postNotUpdated = lit("The change is saved, but I couldn't update the task list in the event's post, so it's out of date. If AutoMod may have refused a task's wording, that task needs editing. Otherwise the next change tries again.")

	shortIDPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)
	idPrefix       = regexp.MustCompile(`^[0-9a-f]{1,8}$`)
)

// reply is a message that pings nobody.
func reply(content safetext.SafeText) discord.MessageInput {
	return discord.MessageInput{Content: content}
}

// optionalText is a line that may not be there.
type optionalText struct {
	text safetext.SafeText
	ok   bool
}

func some(text safetext.SafeText) optionalText { return optionalText{text, true} }

// replyWithNotes is a reply with any extra lines the officer needs, one to a line.
func replyWithNotes(content safetext.SafeText, notes ...optionalText) discord.MessageInput {
	items := []safetext.SafeText{content}
	for _, note := range notes {
		if note.ok {
			items = append(items, note.text)
		}
	}
	text, _ := lines(items)
	return reply(text)
}

// stringOption is a string option by name, and whether the command had one.
func stringOption(payload discord.GuildInteraction, name string) (string, bool) {
	value, ok := discord.CommandOptionValue(payload.Raw(), name, discord.OptionString).(string)
	return value, ok
}

// formatVersion is the text the TypeScript hashed: Postgres's text for a timestamptz in
// UTC, in ISO form (isoTimestamp in db/parsers.ts), so the same task has the same
// fingerprint in either backend. Trailing zeros of the fraction are dropped, as
// Postgres drops them.
func formatVersion(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.999999") + "+00:00"
}

// versionFingerprint names one version of a row, for a button that must act on the
// version it showed.
func versionFingerprint(updatedAt time.Time) string {
	sum := sha256.Sum256([]byte(formatVersion(updatedAt)))
	return hex.EncodeToString(sum[:])[:fingerprintLength]
}

// typedShortID is the bot's whole short ID, as someone might copy it. A shorter start
// is not enough.
func typedShortID(raw string) (string, bool) {
	id := strings.ToLower(strings.TrimSpace(raw))
	return id, shortIDPattern.MatchString(id)
}

// onlyID is the one row a search found, and not a guess between several.
func onlyID[T any](rows []T, err error, id func(T) string) (string, error) {
	if err != nil || len(rows) != 1 {
		return "", err
	}
	return id(rows[0]), nil
}

func isOfficer(fc *FinishContext) bool { return lib.IsOfficer(fc.Actor, authConfig(fc.Config)) }

// chosenTaskID is the task an option names. Discord can submit what was typed rather
// than a choice, so a whole short ID counts if it finds one row among those this actor
// could pick. Anything else with no ID in it gives "", for pickFromList. The result is
// only a name for a row: authorizedTask still decides.
func chosenTaskID(ctx context.Context, fc *FinishContext, raw string, orDone bool) (string, error) {
	if uuidPattern.MatchString(raw) {
		return raw, nil
	}
	prefix, ok := typedShortID(raw)
	if !ok {
		return "", nil
	}
	guildID := fc.Actor.GuildID
	taskID := func(c bot.TaskChoice) string { return c.ID }
	if !isOfficer(fc) {
		rows, err := fc.DB.SearchOwnOpenTasksByIDPrefix(ctx, guildID, fc.Actor.UserID, prefix)
		return onlyID(rows, err, taskID)
	}
	if orDone {
		rows, err := fc.DB.SearchLiveTasksByIDPrefix(ctx, guildID, prefix)
		return onlyID(rows, err, taskID)
	}
	rows, err := fc.DB.SearchOpenTasksByIDPrefix(ctx, guildID, prefix)
	return onlyID(rows, err, taskID)
}

// chosenEventID is the same for an event: among those that can take tasks, or with
// orClosed, any live one.
func chosenEventID(ctx context.Context, fc *FinishContext, raw string, orClosed bool) (string, error) {
	if uuidPattern.MatchString(raw) {
		return raw, nil
	}
	prefix, ok := typedShortID(raw)
	if !ok {
		return "", nil
	}
	eventID := func(c bot.EventChoice) string { return c.ID }
	if orClosed {
		rows, err := fc.DB.SearchEventsByIDPrefix(ctx, fc.Actor.GuildID, prefix)
		return onlyID(rows, err, eventID)
	}
	rows, err := fc.DB.SearchOpenEventsByIDPrefix(ctx, fc.Actor.GuildID, prefix)
	return onlyID(rows, err, eventID)
}

// eventChoiceKind is what chooseEvent found.
type eventChoiceKind int

const (
	// chosenEvent: the event, which this actor may use.
	chosenEvent eventChoiceKind = iota
	// chosenNone: no event was named, and the command is not in an event's post.
	chosenNone
	// chosenRefused: a named event that this actor can't use. It gets the fixed refusal.
	chosenRefused
	// chosenTyped: typed text that names no event by ID.
	chosenTyped
)

type chosen struct {
	kind  eventChoiceKind
	event bot.DiscordBotEvent
}

// isInvalid is whether err is a refusal before any query, which a caller reads as no
// such row.
func isInvalid(err error) bool {
	var failure *bot.Error
	return errors.As(err, &failure) && failure.Category == bot.InvalidInput
}

// chooseEvent is the event a command names in its `event` option, or else the post it
// was run in, if this actor may do the action to it. A named value is never trusted. It
// is a row reference, loaded with the signed guild. Having named nothing, somewhere that
// is no event's post, is only a wrong place to ask.
func chooseEvent(ctx context.Context, fc *FinishContext, action lib.Action, orClosed bool) (chosen, error) {
	guildID := fc.Actor.GuildID
	option, named := stringOption(fc.Payload, "event")
	if !named && !discord.IsThreadChannelType(fc.Verified.ChannelType()) {
		return chosen{kind: chosenNone}, nil
	}
	eventID := ""
	if named {
		var err error
		if eventID, err = chosenEventID(ctx, fc, option, orClosed); err != nil {
			return chosen{}, err
		}
		if eventID == "" {
			return chosen{kind: chosenTyped}, nil
		}
	}
	var event *bot.DiscordBotEvent
	var err error
	if named {
		event, err = fc.DB.GetEvent(ctx, guildID, eventID)
	} else {
		event, err = fc.DB.FindEventByThread(ctx, guildID, fc.Verified.ChannelID())
	}
	switch {
	case isInvalid(err):
		return chosen{kind: chosenRefused}, nil
	case err != nil:
		return chosen{}, err
	case event == nil && !named:
		// A thread is just not an event's post, but a named event ought to exist.
		return chosen{kind: chosenNone}, nil
	case event == nil:
		return chosen{kind: chosenRefused}, nil
	}
	resource := &lib.EventResource{GuildID: event.GuildID, Live: event.DeletedAt == nil}
	if !lib.Authorize(action, fc.Actor, authConfig(fc.Config), resource).Allowed() {
		return chosen{kind: chosenRefused}, nil
	}
	return chosen{kind: chosenEvent, event: *event}, nil
}

// authorizedTask is the live task a value names, if this actor may do this to it. The
// value is read again whoever offered it. Absent, deleted, another guild's, malformed
// and forbidden all give nil, and the caller shows refusedText for every one of them.
func authorizedTask(ctx context.Context, fc *FinishContext, action lib.Action, taskID string) (*bot.Task, error) {
	if taskID == "" {
		return nil, nil
	}
	task, err := fc.DB.GetTask(ctx, fc.Actor.GuildID, taskID)
	if isInvalid(err) || err == nil && task == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	resource := &lib.TaskResource{
		EventResource: lib.EventResource{GuildID: task.GuildID, Live: task.DeletedAt == nil},
		AssigneeID:    task.AssigneeID,
	}
	if !lib.Authorize(action, fc.Actor, authConfig(fc.Config), resource).Allowed() {
		return nil, nil
	}
	return task, nil
}

// openEventOf is the task's event, if tasks on it can still change.
func openEventOf(ctx context.Context, fc *FinishContext, task *bot.Task) (*bot.DiscordBotEvent, error) {
	event, err := fc.DB.GetEvent(ctx, fc.Actor.GuildID, task.EventID)
	if err != nil || event == nil || event.Status != bot.DiscordBotEventStatusActive {
		return nil, err
	}
	return event, nil
}

// refreshAfterChange redraws the event's post after a task changes. A task's change is
// already saved, so a failed redraw must not undo its reply: it adds a line instead,
// unless the event has no post to be out of date.
func refreshAfterChange(ctx context.Context, fc *FinishContext, event bot.DiscordBotEvent) optionalText {
	current := func() (current bool) {
		defer func() {
			if recovered := recover(); recovered != nil {
				fc.Log.Error("overview refresh failed", "detail", fmt.Sprintf("panic: %T", recovered))
				current = false
			}
		}()
		return fc.Posts.RefreshOverview(ctx, fc, event)
	}()
	if current || event.ThreadStatus != bot.DiscordBotThreadStatusActive {
		return optionalText{}
	}
	return some(postNotUpdated)
}

// The parts of a task a reply shows. Each is cleaned, and a name with nothing visible
// left shows as a placeholder.

func taskText(description string) safetext.SafeText { return escapedName(description, taskTextShown) }

func shownTaskID(taskID string) safetext.SafeText { return escapedName(taskID[:shortIDLength], 20) }

func shownDate(date string) safetext.SafeText { return escapedName(date, 20) }

// pickerLabel shows the start (the ID and date, which are fixed) first, then as much of
// the text as fits. The start has letters and digits, so a label can always be made. It
// tells apart two rows with lookalike text, and the text is cut before cleaning so that
// the cut cannot leave half a character behind.
func pickerLabel(start, text string) safetext.PlainText {
	label, err := safetext.PlainLabel(start+" "+jstext.Prefix(text, pickerTextLength), safetext.LimitAutocompleteChoiceName)
	if err != nil {
		// The start alone always makes one; a failure is the text's, not the start's.
		label, _ = safetext.PlainLabel(start, safetext.LimitAutocompleteChoiceName)
	}
	return label
}

func taskChoice(task bot.TaskChoice) discord.AutocompleteChoice {
	state := ""
	if task.Status == bot.DiscordBotTaskStatusDone {
		state = "done, "
	}
	return discord.AutocompleteChoice{
		Name:  pickerLabel(task.ID[:shortIDLength]+" "+state+"due "+task.DueDate, task.Description),
		Value: task.ID,
	}
}

func eventChoice(event bot.EventChoice) discord.AutocompleteChoice {
	return discord.AutocompleteChoice{
		Name:  pickerLabel(event.ID[:shortIDLength]+" on "+event.EventDate, event.Name),
		Value: event.ID,
	}
}
