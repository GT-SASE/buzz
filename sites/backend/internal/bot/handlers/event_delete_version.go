package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// jsString is a string as JavaScript's JSON.stringify writes it: only the quote, the
// backslash and the control characters are escaped. encoding/json also escapes <, > and &,
// and U+2028 and U+2029, which would change the hash of a name that held one.
func jsString(text string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

// deleteVersionText is what a Confirm was shown, as the TypeScript wrote it before it
// hashed it: the event's name, date and status, whether its tasks were cut, and each task
// with the version of its row. Adding a task does not touch the event's row, so the tasks
// count as well as the fields of the event that the prompt describes.
func deleteVersionText(event bot.DiscordBotEvent, tasks events.OverviewTasks) string {
	var out strings.Builder
	out.WriteString("[" + jsString(event.Name) + "," + jsString(eventDay(event)) + "," + jsString(string(event.Status)) + ",")
	out.WriteString(strconv.FormatBool(tasks.Truncated) + ",[")
	for i, task := range tasks.Rows {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString("[" + jsString(task.ID) + "," + jsString(formatVersion(task.UpdatedAt)) + "]")
	}
	out.WriteString("]]")
	return out.String()
}

// deleteVersion is the hash of deleteVersionText, the same the TypeScript's gave, so a
// button either backend drew is understood by the other. testdata/event-delete-version.golden.json
// holds what the TypeScript gives for some events, and keeps this equal to it.
func deleteVersion(event bot.DiscordBotEvent, tasks events.OverviewTasks) string {
	sum := sha256.Sum256([]byte(deleteVersionText(event, tasks)))
	return hex.EncodeToString(sum[:])[:fingerprintLength]
}
