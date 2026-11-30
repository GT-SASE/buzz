package bot

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

// What the task commands read: tasks and events for a picker, and the event a
// command names or runs in. A keystroke is one request, so each read is capped and
// indexed, and none writes. A list here is only a suggestion: whatever is finally
// submitted is loaded and authorized again.

const (
	// autocompleteChoices is how many choices Discord takes in one answer.
	autocompleteChoices = 25
	// maxSearchLength is the longest search term used, in code points. Longer input
	// is cut to this.
	maxSearchLength = 100
)

// searchPattern is a pattern for ILIKE that matches the term literally anywhere in
// the column. Every %, _ and backslash in the term is escaped, backslash being the
// default escape character of LIKE. The pattern is sent as a parameter like any
// other value.
func searchPattern(term string) pgtype.Text {
	var b strings.Builder
	n := 0
	// Ranging over a string goes by code point, so this never splits a character.
	for _, r := range term {
		if n == maxSearchLength {
			break
		}
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
		n++
	}
	return pgtype.Text{String: "%" + b.String() + "%", Valid: true}
}

// isSearchTerm is text the database will take: no NUL and valid UTF-8.
func isSearchTerm(term string) bool {
	return !strings.ContainsRune(term, 0) && utf8.ValidString(term)
}

// isIDPrefix is the start of a UUID's first group, as the bot shows them: up to 8
// lowercase hex digits.
func isIDPrefix(value string) bool {
	if value == "" || len(value) > 8 {
		return false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// idPrefixRange is the first and last UUID starting with a prefix that isIDPrefix
// has accepted.
func idPrefixRange(prefix string) (low, high pgtype.UUID) {
	if err := low.Scan(prefix + strings.Repeat("0", 8-len(prefix)) + "-0000-0000-0000-000000000000"); err != nil {
		panic("bot: " + err.Error()) // the prefix was checked, so this is a bug
	}
	if err := high.Scan(prefix + strings.Repeat("f", 8-len(prefix)) + "-ffff-ffff-ffff-ffffffffffff"); err != nil {
		panic("bot: " + err.Error())
	}
	return low, high
}

// TaskChoice is a task as a picker offers it. DueDate is YYYY-MM-DD.
type TaskChoice struct {
	ID          string
	Description string
	DueDate     string
	Status      DiscordBotTaskStatus
}

// EventChoice is an event as a picker offers it. EventDate is YYYY-MM-DD.
type EventChoice struct {
	ID        string
	Name      string
	EventDate string
	Status    DiscordBotEventStatus
}

func (s *Store) searchTasks(ctx context.Context, p SearchTasksParams) ([]TaskChoice, error) {
	p.RowLimit = autocompleteChoices
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]SearchTasksRow, error) {
		return q.SearchTasks(ctx, p)
	})
	choices := make([]TaskChoice, len(rows))
	for i, r := range rows {
		choices[i] = TaskChoice{ID: r.ID, Description: r.Description, DueDate: dateText(r.DueDate), Status: r.Status}
	}
	return choices, err
}

// SearchOpenTasks is autocomplete across a guild's open tasks on open events, for
// officers.
func (s *Store) SearchOpenTasks(ctx context.Context, guildID, term string) ([]TaskChoice, error) {
	if !isSearchTerm(term) {
		return nil, fail(InvalidInput, "")
	}
	return s.searchTasks(ctx, SearchTasksParams{GuildID: guildID, OpenOnly: true, Pattern: searchPattern(term), Sort: "due"})
}

// SearchLiveTasks is autocomplete for /task delete: done tasks count towards an
// event's limit, so they can be picked as well. Open ones come first, as the likelier
// choice.
func (s *Store) SearchLiveTasks(ctx context.Context, guildID, term string) ([]TaskChoice, error) {
	if !isSearchTerm(term) {
		return nil, fail(InvalidInput, "")
	}
	return s.searchTasks(ctx, SearchTasksParams{GuildID: guildID, Pattern: searchPattern(term), Sort: "status"})
}

// SearchOwnOpenTasks is autocomplete across one member's own open tasks on open
// events.
func (s *Store) SearchOwnOpenTasks(ctx context.Context, guildID, assigneeID, term string) ([]TaskChoice, error) {
	if !isSearchTerm(term) {
		return nil, fail(InvalidInput, "")
	}
	return s.searchTasks(ctx, SearchTasksParams{
		GuildID: guildID, OpenOnly: true, AssigneeID: pgtype.Text{String: assigneeID, Valid: true},
		Pattern: searchPattern(term), Sort: "due",
	})
}

func (s *Store) searchTasksByIDPrefix(ctx context.Context, p SearchTasksParams, prefix string) ([]TaskChoice, error) {
	if !isIDPrefix(prefix) {
		return nil, fail(InvalidInput, "")
	}
	p.Low, p.High = idPrefixRange(prefix)
	p.Sort = "id"
	return s.searchTasks(ctx, p)
}

// SearchLiveTasksByIDPrefix is the same by the start of a task's ID, across live
// tasks of any status.
func (s *Store) SearchLiveTasksByIDPrefix(ctx context.Context, guildID, prefix string) ([]TaskChoice, error) {
	return s.searchTasksByIDPrefix(ctx, SearchTasksParams{GuildID: guildID}, prefix)
}

// SearchOpenTasksByIDPrefix is autocomplete by the start of a task's ID, across a
// guild's open tasks on open events.
func (s *Store) SearchOpenTasksByIDPrefix(ctx context.Context, guildID, prefix string) ([]TaskChoice, error) {
	return s.searchTasksByIDPrefix(ctx, SearchTasksParams{GuildID: guildID, OpenOnly: true}, prefix)
}

// SearchOwnOpenTasksByIDPrefix is autocomplete by the start of a task's ID, across
// one member's own open tasks.
func (s *Store) SearchOwnOpenTasksByIDPrefix(ctx context.Context, guildID, assigneeID, prefix string) ([]TaskChoice, error) {
	return s.searchTasksByIDPrefix(ctx, SearchTasksParams{
		GuildID: guildID, OpenOnly: true, AssigneeID: pgtype.Text{String: assigneeID, Valid: true},
	}, prefix)
}

// GetEvent is nil for an ID that is not a live event in this guild.
func (s *Store) GetEvent(ctx context.Context, guildID, eventID string) (*DiscordBotEvent, error) {
	if !isSnowflake(guildID) || !isUUID(eventID) {
		return nil, fail(InvalidInput, "")
	}
	return read(ctx, s, func(ctx context.Context, q *Queries) (*DiscordBotEvent, error) {
		return optional(q.GetEvent(ctx, GetEventParams{ID: eventID, GuildID: guildID}))
	})
}

// FindEventByThread is the live event a thread belongs to in this guild, open or
// closed, or nil.
func (s *Store) FindEventByThread(ctx context.Context, guildID, threadID string) (*DiscordBotEvent, error) {
	return read(ctx, s, func(ctx context.Context, q *Queries) (*DiscordBotEvent, error) {
		return optional(q.FindEventByThread(ctx, FindEventByThreadParams{ThreadID: &threadID, GuildID: guildID}))
	})
}

func (s *Store) searchEvents(ctx context.Context, p SearchEventsParams) ([]EventChoice, error) {
	p.RowLimit = autocompleteChoices
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]SearchEventsRow, error) {
		return q.SearchEvents(ctx, p)
	})
	choices := make([]EventChoice, len(rows))
	for i, r := range rows {
		choices[i] = EventChoice{ID: r.ID, Name: r.Name, EventDate: dateText(r.EventDate), Status: r.Status}
	}
	return choices, err
}

// SearchOpenEvents is autocomplete across the events a task can still be added to,
// latest date first. Nothing closes a past event by itself, so the oldest first
// would crowd out the current ones.
func (s *Store) SearchOpenEvents(ctx context.Context, guildID, term string) ([]EventChoice, error) {
	if !isSearchTerm(term) {
		return nil, fail(InvalidInput, "")
	}
	return s.searchEvents(ctx, SearchEventsParams{GuildID: guildID, OpenOnly: true, Pattern: searchPattern(term), Sort: "date"})
}

// SearchEvents is autocomplete on an event's name across live events of any status,
// active ones first and then the latest dates. The term only ever matches literally.
//
// ports: events.ts searchEvents.
func (s *Store) SearchEvents(ctx context.Context, guildID, term string) ([]EventChoice, error) {
	if !isSearchTerm(term) {
		return nil, fail(InvalidInput, "")
	}
	return s.searchEvents(ctx, SearchEventsParams{GuildID: guildID, Pattern: searchPattern(term), Sort: "status"})
}

// SearchOpenEventsByIDPrefix is autocomplete by the start of an event's ID, across
// events that can take tasks.
func (s *Store) SearchOpenEventsByIDPrefix(ctx context.Context, guildID, prefix string) ([]EventChoice, error) {
	return s.searchEventsByIDPrefix(ctx, SearchEventsParams{GuildID: guildID, OpenOnly: true}, prefix)
}

// SearchEventsByIDPrefix is autocomplete by the start of an event's ID, across live
// events of any status.
func (s *Store) SearchEventsByIDPrefix(ctx context.Context, guildID, prefix string) ([]EventChoice, error) {
	return s.searchEventsByIDPrefix(ctx, SearchEventsParams{GuildID: guildID}, prefix)
}

func (s *Store) searchEventsByIDPrefix(ctx context.Context, p SearchEventsParams, prefix string) ([]EventChoice, error) {
	if !isIDPrefix(prefix) {
		return nil, fail(InvalidInput, "")
	}
	p.Low, p.High = idPrefixRange(prefix)
	p.Sort = "id"
	return s.searchEvents(ctx, p)
}
