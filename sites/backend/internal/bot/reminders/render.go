package reminders

import (
	"errors"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// The one renderer for reminder messages. Everything stored reaches a message through
// SafeText here, and a person is only ever shown as a mention of their ID, because any
// member controls their own nickname.
//
// A reminder can go out late, after a missed run or a moved deadline, so each line
// states the real date and the days left, never what the reminder's kind implies.
//
// Each task gets a Mark done button on the message where its text ends, and a message
// holds at most five rows of buttons, so it also holds at most five tasks.

const (
	maxEventName = 200
	// Stored text is shorter than this, so it only stops a row that got past the checks
	// from filling a run's messages.
	maxDescription = 8000

	markDonePrefix = "task.done"
	// labelTextLength leaves room for the words before it within Discord's limit of 80.
	labelTextLength = 60
)

var lit = safetext.Lit

var errNotTaskID = errors.New("reminders: a Mark done button needs a task ID")

// number is a count as text. A count is digits, so it has nothing to escape.
func number(n int) safetext.SafeText { return mustText(safetext.EscapeUserText(strconv.Itoa(n), 0)) }

// mediumDate is a date as Intl's en-US medium style shows it: Nov 15, 2026.
func mediumDate(date lib.DateOnly) safetext.SafeText {
	t, _ := time.Parse(time.DateOnly, string(date))
	return mustText(safetext.EscapeUserText(t.Format("Jan 2, 2006"), 0))
}

// mustText is a text that cannot fail: built from digits and a date format.
func mustText(t safetext.SafeText, err error) safetext.SafeText {
	if err != nil {
		panic(err)
	}
	return t
}

func dayCount(days int) safetext.SafeText {
	if days == 1 {
		return safetext.Safe(number(days), lit(" day"))
	}
	return safetext.Safe(number(days), lit(" days"))
}

// RenderDue is the date and days left, worked out from the due date and never from a kind.
func RenderDue(today, dueDate lib.DateOnly) safetext.SafeText {
	days := lib.DaysBetween(today, dueDate)
	date := mediumDate(dueDate)
	switch {
	case days == 0:
		return safetext.Safe(lit("due today, "), date)
	case days > 0:
		return safetext.Safe(lit("due "), date, lit(", "), dayCount(days), lit(" left"))
	}
	return safetext.Safe(lit("was due "), date, lit(", "), dayCount(-days), lit(" ago"))
}

// buttonLabel names the task on its button, since a message with several tasks has
// several buttons. A label is shown literally, so it keeps only harmless characters.
// Text with nothing usable in it gets the plain label.
func buttonLabel(description string) safetext.PlainText {
	fallback := safetext.PlainLit("✅ Mark done")
	shown := ""
	// By code point, so a character is never cut in half.
	for _, r := range description {
		if safetext.TextLength(shown+string(r)) > labelTextLength {
			break
		}
		shown += string(r)
	}
	text, err := safetext.PlainLabel(shown, 0)
	if err != nil {
		return fallback
	}
	label, err := safetext.PlainLabel("✅ Done - "+text.String(), safetext.LimitButtonLabel)
	if err != nil {
		return fallback
	}
	return label
}

// MarkDoneRow is the Mark done button of a task, alone in its row. It fails if the ID
// is not a task ID. The button's custom_id holds only that ID, which names a row and
// grants nothing: whoever clicks is checked against the row when they do.
func MarkDoneRow(taskID, description string) (discord.Row, error) {
	if !isUUID(taskID) {
		return discord.Row{}, errNotTaskID
	}
	button, err := discord.NewButton(discord.ButtonInput{
		CustomID: markDonePrefix + ":" + taskID,
		Label:    buttonLabel(description),
		Style:    discord.ButtonSuccess,
	})
	if err != nil {
		return discord.Row{}, err
	}
	return discord.ActionRow(button)
}

// LineInput is one task to remind about.
type LineInput struct {
	TaskID, AssigneeID, Description string
	DueDate, Today                  lib.DateOnly
}

// RenderedLine is a task's line and button.
type RenderedLine struct {
	Line safetext.ChunkLine
	// Row is the task's Mark done button.
	Row discord.Row
	// UsedStandIn is set when the stored text had nothing visible, so a stand-in was shown.
	UsedStandIn bool
}

// RenderReminderLine is a task's line. Text with nothing visible still gets its
// reminder: only the date is known.
func RenderReminderLine(in LineInput) (RenderedLine, error) {
	text, err := safetext.TruncateUserText(in.Description, maxDescription)
	usedStandIn := err != nil
	shown := text
	if usedStandIn {
		shown = lit("(a task with no readable description)")
	}
	mention, err := safetext.UserMention(in.AssigneeID)
	if err != nil {
		return RenderedLine{}, err
	}
	row, err := MarkDoneRow(in.TaskID, in.Description)
	if err != nil {
		return RenderedLine{}, err
	}
	return RenderedLine{
		Line: safetext.ChunkLine{
			Text:           safetext.Safe(mention, lit(" "), shown, lit(": "), RenderDue(in.Today, in.DueDate)),
			MentionUserIDs: []string{in.AssigneeID},
		},
		Row:         row,
		UsedStandIn: usedStandIn,
	}, nil
}

// RenderEventHeader is the line that names the event above its reminders.
func RenderEventHeader(eventName string) safetext.ChunkLine {
	name, err := safetext.TruncateUserText(eventName, maxEventName)
	if err != nil {
		return safetext.ChunkLine{Text: lit("**Task reminders**")}
	}
	return safetext.ChunkLine{Text: safetext.Safe(lit("**Task reminders: "), name, lit("**"))}
}

func joinedLength(lines []safetext.ChunkLine) int {
	total := 0
	for i, line := range lines {
		total += safetext.TextLength(line.Text.String())
		if i > 0 {
			total++
		}
	}
	return total
}

func fitsOneMessage(lines []safetext.ChunkLine) bool {
	users := map[string]struct{}{}
	for _, line := range lines {
		for _, id := range line.MentionUserIDs {
			users[id] = struct{}{}
		}
	}
	return joinedLength(lines) <= safetext.LimitContent && len(users) <= safetext.LimitMentionedUsers
}

// RenderMessages are the messages for an event's header and lines. A line too long for
// one message is joined to the header, so the split does not leave the header alone in
// a message.
func RenderMessages(header safetext.ChunkLine, lines []safetext.ChunkLine) ([]safetext.Chunk, error) {
	if len(lines) == 1 && !fitsOneMessage([]safetext.ChunkLine{header, lines[0]}) {
		return safetext.ChunkMessages([]safetext.ChunkLine{{
			Text:           safetext.Safe(header.Text, lit(" "), lines[0].Text),
			MentionUserIDs: lines[0].MentionUserIDs,
		}}, safetext.ChunkLimits{})
	}
	return safetext.ChunkMessages(append([]safetext.ChunkLine{header}, lines...), safetext.ChunkLimits{})
}

// maxTasksPerMessage: one row of buttons per task, and a message holds this many rows.
const maxTasksPerMessage = safetext.LimitActionRows

// Batch is some of an event's items and the messages that carry them.
type Batch[T any] struct {
	Items    []T
	Messages []safetext.Chunk
}

// PackBatches packs an event's items into batches, in order. A batch is either several
// items in one message or one item too long for a message, so a send's result always
// says what happened to each item, and one long task cannot hold back the others.
func PackBatches[T any](header safetext.ChunkLine, items []T, lineOf func(T) safetext.ChunkLine) ([]Batch[T], error) {
	var batches []Batch[T]
	var current []T
	linesOf := func(items []T) []safetext.ChunkLine {
		lines := make([]safetext.ChunkLine, len(items))
		for i, item := range items {
			lines[i] = lineOf(item)
		}
		return lines
	}
	flush := func() error {
		if len(current) == 0 {
			return nil
		}
		messages, err := RenderMessages(header, linesOf(current))
		if err != nil {
			return err
		}
		batches = append(batches, Batch[T]{Items: current, Messages: messages})
		current = nil
		return nil
	}
	for _, item := range items {
		with := append([]safetext.ChunkLine{header}, linesOf(current)...)
		if len(current) >= maxTasksPerMessage || !fitsOneMessage(append(with, lineOf(item))) {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		current = append(current, item)
	}
	return batches, flush()
}

func isUUID(s string) bool {
	if len(s) != 36 || !utf8.ValidString(s) {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}
