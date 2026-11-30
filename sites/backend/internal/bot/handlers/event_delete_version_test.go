package handlers

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/events"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// The TypeScript hashes JSON.stringify of the event's name, date and status, whether its
// tasks were cut, and each task with its version, so a Confirm button shown by one backend
// and clicked in the other matches only if Go writes the same JSON and hashes it the same.
// The golden file holds what the TypeScript's own deleteVersion gives for events whose names
// JSON.stringify and encoding/json write differently, and for task versions of different
// lengths; sites/discord-bot/scripts/event-delete-version-golden.test.ts keeps it equal to
// the bot.
//
// ports: sites/discord-bot/src/handlers/event.ts deleteVersion, db/parsers.ts isoTimestamp
func TestDeleteVersionMatchesTheTypeScriptBot(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/event-delete-version.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Label     string
		Name      string
		EventDate string `json:"event_date"`
		Status    string
		Truncated bool
		Tasks     []struct{ ID, Postgres string }
		// Fingerprint is what the TypeScript gave.
		Fingerprint string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatalf("%d cases in the golden file", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.Label, func(t *testing.T) {
			t.Parallel()
			day, err := time.Parse(time.DateOnly, tc.EventDate)
			if err != nil {
				t.Fatal(err)
			}
			event := bot.DiscordBotEvent{Name: tc.Name, EventDate: pgtype.Date{Time: day, Valid: true}, Status: bot.DiscordBotEventStatus(tc.Status)}
			shown := events.OverviewTasks{Truncated: tc.Truncated}
			for _, task := range tc.Tasks {
				at, err := time.Parse("2006-01-02 15:04:05.999999999-07", task.Postgres)
				if err != nil {
					t.Fatal(err)
				}
				shown.Rows = append(shown.Rows, bot.DiscordBotTask{ID: task.ID, UpdatedAt: at})
			}
			requireEqual(t, deleteVersion(event, shown), tc.Fingerprint)
		})
	}
}

// ports: JSON.stringify, as far as deleteVersionText uses it
func TestJSStringWritesWhatJSONStringifyWrites(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"plain":              `"plain"`,
		`say "hi" \ bye`:     `"say \"hi\" \\ bye"`,
		"a&b <c> d":          `"a&b <c> d"`,
		"line\nbreak\ttab\r": `"line\nbreak\ttab\r"`,
		"\x01\x1f\x08\x0c":   `"\u0001\u001f\b\f"`,
		"Café ☕ 😀":           `"Café ☕ 😀"`,
		"\x7f":               "\"\x7f\"",
		"":                   `""`,
	} {
		requireEqual(t, jsString(in), want)
	}
	// U+2028 and U+2029 stay as they are, where encoding/json writes them as escapes.
	separators := string(rune(0x2028)) + string(rune(0x2029))
	requireEqual(t, jsString(separators), `"`+separators+`"`)
}
