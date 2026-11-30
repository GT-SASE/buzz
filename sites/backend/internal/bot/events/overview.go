package events

import (
	"slices"
	"strconv"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// A name escapes to at most twice its 100 characters. A task line stays short so one
// long task cannot push the others out.
const (
	eventNameLength = 200
	taskTextLength  = 200
)

// FitLines joins fixed lines and as many items as fit in one message. hidden writes the
// closing line, and is given the number left out, so nothing is lost silently. It says
// false for no line.
func FitLines(fixed, items []safetext.SafeText, hidden func(count int) (safetext.SafeText, bool)) safetext.SafeText {
	joined := func(parts []safetext.SafeText) safetext.SafeText {
		text, _ := lines(parts)
		return text
	}
	fits := func(parts []safetext.SafeText) bool {
		return safetext.IsWithinLimit(joined(parts).String(), safetext.LimitContent)
	}
	// closing is the parts followed by the closing line, if there is one.
	closing := func(parts []safetext.SafeText, count int) []safetext.SafeText {
		if line, ok := hidden(count); ok {
			return append(slices.Clone(parts), line)
		}
		return parts
	}

	everything := slices.Concat(fixed, items)
	if all := closing(everything, 0); fits(all) {
		return joined(all)
	}
	// Measured against the closing line for all of them, which is the longest it gets.
	var shown []safetext.SafeText
	for _, item := range items {
		if !fits(closing(slices.Concat(fixed, shown, []safetext.SafeText{item}), len(items))) {
			break
		}
		shown = append(shown, item)
	}
	return joined(closing(slices.Concat(fixed, shown), len(items)-len(shown)))
}

// DateText is a stored date, shown escaped.
func DateText(date string) (safetext.SafeText, error) { return safetext.EscapeUserText(date, 0) }

// EventStatusText is Active or Closed.
func EventStatusText(event bot.DiscordBotEvent) safetext.SafeText {
	if event.Status == bot.DiscordBotEventStatusClosed {
		return lit("Closed")
	}
	return lit("Active")
}

// EventTitle is the event's name, escaped, or a placeholder when nothing visible is left.
func EventTitle(event bot.DiscordBotEvent) safetext.SafeText {
	return escapedName(event.Name, eventNameLength)
}

func eventDateText(event bot.DiscordBotEvent) string {
	return event.EventDate.Time.Format(time.DateOnly)
}

func taskLine(r *renderer, task bot.DiscordBotTask) safetext.SafeText {
	mark := lit("☐")
	if task.Status == bot.DiscordBotTaskStatusDone {
		mark = lit("✅")
	}
	// A description with nothing visible left must not stop the rest of the overview.
	text := escapedName(task.Description, taskTextLength)
	due := r.escape(task.DueDate.Time.Format(time.DateOnly))
	return join(mark, lit(" "), r.userMention(task.AssigneeID), lit(" "), text, lit(" (due "), due, lit(")"))
}

// OverviewTasks is what the renderer needs: a list, and whether the database held more
// than that.
type OverviewTasks struct {
	Rows      []bot.DiscordBotTask
	Truncated bool
}

// RenderOverview is the overview's text. notes are extra lines for the reader, kept
// whatever else has to be cut. Open tasks come first, so the tasks hidden by the limit
// are the done ones.
//
// Given the event's workflow, it also shows the checklist, and on an active event the
// buttons for the steps still open. It always sets Components, so an edit takes away the
// buttons of steps done since, and a closed event, or one drawn with no workflow, is left
// with no buttons at all. A caller whose workflow read failed takes the Components out
// itself, so an active event keeps the buttons it has.
func RenderOverview(event bot.DiscordBotEvent, tasks OverviewTasks, notes []safetext.SafeText, workflow *bot.EventWorkflow) (discord.MessageInput, error) {
	var r renderer
	var open, done []bot.DiscordBotTask
	for _, task := range tasks.Rows {
		if task.Status == bot.DiscordBotTaskStatusOpen {
			open = append(open, task)
		} else {
			done = append(done, task)
		}
	}
	counts := join(lit("Tasks: "), r.escape(strconv.Itoa(len(open))), lit(" open, "), r.escape(strconv.Itoa(len(done))), lit(" done"))
	if tasks.Truncated {
		counts = join(counts, lit(", and more"))
	}
	fixed := []safetext.SafeText{
		join(lit("**"), EventTitle(event), lit("**")),
		join(lit("Date: "), r.note(DateText(eventDateText(event)))),
		join(lit("Status: "), EventStatusText(event)),
		join(lit("Created by "), r.userMention(event.CreatedBy)),
	}
	fixed = append(fixed, notes...)
	if workflow != nil {
		checklist, err := ChecklistLines(workflow)
		if err != nil {
			return discord.MessageInput{}, err
		}
		fixed = append(fixed, checklist...)
	}
	if len(tasks.Rows) == 0 && !tasks.Truncated {
		fixed = append(fixed, lit("No tasks yet."))
	} else {
		fixed = append(fixed, counts)
	}

	items := make([]safetext.SafeText, 0, len(tasks.Rows))
	for _, task := range slices.Concat(open, done) {
		items = append(items, taskLine(&r, task))
	}
	content := FitLines(fixed, items, func(count int) (safetext.SafeText, bool) {
		if count == 0 && !tasks.Truncated {
			return safetext.SafeText{}, false
		}
		shown := r.escape(strconv.Itoa(count))
		if tasks.Truncated {
			return join(lit("…and more than "), shown, lit(" other tasks not shown.")), true
		}
		return join(lit("…and "), shown, lit(" more not shown.")), true
	})
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}

	components := []discord.Row{}
	if workflow != nil && event.Status == bot.DiscordBotEventStatusActive && workflow.EventID == event.ID {
		rows, err := StepButtonRows(workflow)
		if err != nil {
			return discord.MessageInput{}, err
		}
		components = append(components, rows...)
	}
	return discord.MessageInput{Content: content, Components: components}, nil
}
