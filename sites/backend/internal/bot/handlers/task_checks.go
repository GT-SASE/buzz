package handlers

import (
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// Checks on what an officer typed for a task. A failure is a message for them, and it
// stops before any query, so bad text reaches neither the database nor Discord.
//
// ports: sites/discord-bot/src/tasks/checks.ts.

// maxDateInputLength is the longest date form, 2026-11-15, and the most the date
// options let anyone type.
const maxDateInputLength = 10

// checked is a value that passed its check, or the message that says why it did not.
type checked[T any] struct {
	value   T
	problem safetext.SafeText
	failed  bool
}

func passed[T any](value T) checked[T] { return checked[T]{value: value} }

func refused[T any](problem safetext.SafeText) checked[T] {
	return checked[T]{problem: problem, failed: true}
}

var (
	needsDescription  = lit("A task needs a description.")
	cannotSave        = lit("That description can't be saved. Please retype it.")
	nothingVisible    = lit("That description has nothing visible in it. Please retype it.")
	noInvitesOrLinks  = lit("A task description can't hold server invites or masked links, because the bot pings people with it. A plain URL is fine, and shows as text.")
	enterDueDate      = lit("Enter the due date as YYYY-MM-DD or MM/DD.")
	notARealDate      = lit("That due date is not a real date.")
	dueDateInThePast  = lit("The due date can't be in the past.")
	notAMember        = lit("That person isn't a member of this server.")
	noTasksForBots    = lit("Tasks can't be assigned to bots.")
	descriptionLimit  = escapedName("1000", 10)
	tooLongPrefix     = lit("That description is too long. The limit is ")
	tooLongSuffix     = lit(" characters.")
	taskDescriptionOK = bot.MaxTaskDescriptionLength
)

// checkDescription is the description as typed, without surrounding space: it is
// escaped whenever it is shown.
func checkDescription(raw string, present bool) checked[string] {
	if !present {
		return refused[string](needsDescription)
	}
	text := jstext.Trim(raw)
	if safetext.TextLength(text) > taskDescriptionOK {
		return refused[string](join(tooLongPrefix, descriptionLimit, tooLongSuffix))
	}
	if !bot.IsStoredText(text, taskDescriptionOK) {
		return refused[string](cannotSave)
	}
	if _, err := safetext.EscapeUserText(text, taskDescriptionOK); err != nil {
		return refused[string](nothingVisible)
	}
	if safetext.ContainsInviteOrMaskedLink(text) {
		return refused[string](noInvitesOrLinks)
	}
	return passed(text)
}

// checkDueDate reads the date in the guild's own today, so a date entered late in the
// evening reads as it should. An unusable time zone is the guild's fault, not the
// officer's, and is returned as an error.
func checkDueDate(fc *FinishContext, raw string, present bool) (checked[string], error) {
	if !present || safetext.TextLength(raw) > maxDateInputLength || fc.Config == nil {
		return refused[string](enterDueDate), nil
	}
	today, err := lib.TodayInZone(fc.Now(), fc.Config.Timezone)
	if err != nil {
		return checked[string]{}, err
	}
	parsed, err := lib.ParseDateInput(raw, lib.DateParseOptions{Today: today, RejectPast: true})
	if err != nil {
		return checked[string]{}, err
	}
	if parsed.OK {
		return passed(string(parsed.Date)), nil
	}
	switch parsed.Error {
	case lib.DateInvalidDate:
		return refused[string](notARealDate), nil
	case lib.DatePast:
		return refused[string](dueDateInThePast), nil
	default:
		return refused[string](enterDueDate), nil
	}
}

// checkPerson reads the person from `resolved`, so never from anything the actor typed.
func checkPerson(payload discord.GuildInteraction, id string, present bool) checked[string] {
	if !present {
		return refused[string](notAMember)
	}
	person, ok := discord.ResolvedPersonOf(payload.Raw(), id)
	if !ok || !person.IsMember {
		return refused[string](notAMember)
	}
	if person.IsBot {
		return refused[string](noTasksForBots)
	}
	return passed(person.ID)
}

// personOption is the user option by name, and whether the command had one.
func personOption(payload discord.GuildInteraction, name string) (string, bool) {
	id, ok := discord.CommandOptionValue(payload.Raw(), name, discord.OptionUser).(string)
	return id, ok
}
