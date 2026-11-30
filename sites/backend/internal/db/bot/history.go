package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// tracked is a table whose every update keeps the old row in row_versions. The
// database has no triggers, so updateRecorded does what they did around the
// update: the old row is kept, updated_at moves when something changed, a
// deleted row stays deleted, a closed event stays closed, and nothing changes
// under a closed or deleted event. Port of src/db/history.ts.
type tracked struct {
	name string
	// keys name a row, in the order a history row joins them with ":".
	keys []string
	// updatedAt is true for a table with an updated_at column.
	updatedAt bool
}

var (
	tableEvents          = tracked{"events", []string{"id"}, true}
	tableTasks           = tracked{"tasks", []string{"id"}, true}
	tableEventSteps      = tracked{"event_steps", []string{"event_id", "kind"}, true}
	tableEventAssignees  = tracked{"event_step_assignees", []string{"id"}, false}
	tableGuildConfig     = tracked{"guild_config", []string{"guild_id"}, true}
	tableManagedChannels = tracked{"managed_channels", []string{"guild_id", "channel_id"}, true}
	tableSetupDrafts     = tracked{"setup_drafts", []string{"guild_id"}, false}
)

// sqlText is SQL written in the code, never taken from a request. A constant
// converts to it as it is; a string built at run time needs a conversion that
// shows in review.
type sqlText string

// assign is one column of an UPDATE's SET list: a value, bound as a parameter, or
// SQL such as "version + 1".
type assign struct {
	column sqlText
	value  any
	expr   sqlText
}

func set(column sqlText, value any) assign { return assign{column: column, value: value} }

func setExpr(column, expr sqlText) assign { return assign{column: column, expr: expr} }

// row is a row as to_jsonb makes it, which is what a history row holds.
type row map[string]any

func decodeRow(raw []byte) (row, error) {
	var r row
	return r, json.Unmarshal(raw, &r)
}

// id is the text a history row names its row by: the key columns, joined with ":".
func (t tracked) id(r row) string {
	parts := make([]string, len(t.keys))
	for i, key := range t.keys {
		parts[i] = fmt.Sprint(r[key])
	}
	return strings.Join(parts, ":")
}

// sameRow is the same row, apart from updated_at, which a change moves and is not
// itself a change.
func sameRow(before, after row) bool {
	strip := func(r row) row {
		out := make(row, len(r))
		for k, v := range r {
			if k != "updated_at" {
				out[k] = v
			}
		}
		return out
	}
	return reflect.DeepEqual(strip(before), strip(after))
}

// updateRecorded updates the rows of a tracked table that match where, whose
// $1.. are whereArgs, and returns each changed row as T reads it from its JSON
// (the column names are the keys). Nothing matching is an empty list. It
// raises what the table's triggers raised: 42501 for undoing a deletion or
// reopening a closed event, CF410 for a change under a closed or deleted event,
// 22023 for an unknown time zone.
//
// The rows are locked first, in key order, the old version is read under the
// lock, and the history is written after the update, in the same transaction.
// The table, columns and where come from the code that calls this, never from
// a request: only values are bound.
func updateRecorded[T any](ctx context.Context, tx pgx.Tx, t tracked, sets []assign, where sqlText, whereArgs ...any) ([]T, error) {
	changes := func(column sqlText) bool {
		return slices.ContainsFunc(sets, func(a assign) bool { return a.column == column })
	}

	// As an update locks, and in a fixed order, so writers over the same rows queue.
	lock := fmt.Sprintf("SELECT to_jsonb(t) FROM discord_bot.%s t WHERE (%s) ORDER BY %s FOR NO KEY UPDATE", //nolint:gosec // G201: names are the caller's constants.
		t.name, where, strings.Join(t.keys, ", "))
	rows, err := tx.Query(ctx, lock, whereArgs...)
	if err != nil {
		return nil, err
	}
	rawBefore, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	if len(rawBefore) == 0 {
		return nil, nil
	}
	before := make([]row, len(rawBefore))
	for i, raw := range rawBefore {
		if before[i], err = decodeRow(raw); err != nil {
			return nil, err
		}
	}

	if t.name == tableTasks.name && slices.ContainsFunc(sets, func(a assign) bool {
		return slices.Contains([]sqlText{"assignee_id", "description", "due_date", "status"}, a.column)
	}) {
		seen := map[string]bool{}
		for _, r := range before {
			key := fmt.Sprint(r["event_id"]) + ":" + fmt.Sprint(r["guild_id"])
			if !seen[key] {
				seen[key] = true
				if err := requireOpenEvent(ctx, tx, fmt.Sprint(r["event_id"]), fmt.Sprint(r["guild_id"])); err != nil {
					return nil, err
				}
			}
		}
	}
	if t.name == tableGuildConfig.name {
		for _, a := range sets {
			if zone, ok := a.value.(string); ok && a.column == "timezone" && slices.ContainsFunc(before, func(r row) bool { return r["timezone"] != zone }) {
				if err := requireKnownTimezone(ctx, tx, zone); err != nil {
					return nil, err
				}
			}
		}
	}

	// updated_at moves only if something else does, as the trigger decided.
	args := slices.Clone(whereArgs)
	stamp := t.updatedAt && !changes("updated_at")
	var assignments, differs []string
	for _, a := range sets {
		rhs, compared := string(a.expr), string(a.expr)
		if rhs == "" {
			args = append(args, a.value)
			rhs = fmt.Sprintf("$%d", len(args))
			if stamp {
				// Bound again: Postgres types a parameter by its first use, and a column of a
				// domain type such as discord_id compares as its base type.
				args = append(args, a.value)
				compared = fmt.Sprintf("$%d", len(args))
			}
		}
		assignments = append(assignments, string(a.column)+" = "+rhs)
		differs = append(differs, string(a.column)+" IS DISTINCT FROM "+compared)
	}
	if stamp {
		assignments = append(assignments, "updated_at = CASE WHEN "+strings.Join(differs, " OR ")+" THEN now() ELSE updated_at END")
	}

	// Only the rows that were locked and checked above, not one that has started to match since.
	locked := make([]string, len(before))
	for i, r := range before {
		match := make([]string, len(t.keys))
		for j, key := range t.keys {
			args = append(args, r[key])
			match[j] = fmt.Sprintf("%s = $%d", key, len(args))
		}
		locked[i] = "(" + strings.Join(match, " AND ") + ")"
	}

	update := fmt.Sprintf("UPDATE discord_bot.%[1]s SET %[2]s WHERE (%[3]s) AND (%[4]s) RETURNING to_jsonb(%[1]s)", //nolint:gosec // G201: see above.
		t.name, strings.Join(assignments, ", "), where, strings.Join(locked, " OR "))
	rows, err = tx.Query(ctx, update, args...)
	if err != nil {
		return nil, err
	}
	rawAfter, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}

	oldRows := make(map[string]int, len(before))
	for i, r := range before {
		oldRows[t.id(r)] = i
	}
	type version struct {
		RowID  string          `json:"row_id"`
		OldRow json.RawMessage `json:"old_row"`
	}
	var history []version
	changed := make([]T, len(rawAfter))
	for i, raw := range rawAfter {
		if err := json.Unmarshal(raw, &changed[i]); err != nil {
			return nil, err
		}
		after, err := decodeRow(raw)
		if err != nil {
			return nil, err
		}
		index, ok := oldRows[t.id(after)]
		if !ok {
			continue
		}
		old := before[index]
		if (t.name == tableTasks.name || t.name == tableEvents.name) && changes("deleted_at") &&
			old["deleted_at"] != nil && old["deleted_at"] != after["deleted_at"] {
			return nil, raise("42501") // a deleted row stays deleted
		}
		if t.name == tableEvents.name && changes("status") && old["status"] == "closed" && old["status"] != after["status"] {
			return nil, raise("42501") // a closed event stays closed
		}
		if !sameRow(old, after) {
			history = append(history, version{t.id(old), bytes.Clone(rawBefore[index])})
		}
	}
	if len(history) > 0 {
		// One statement for the whole write.
		versions, err := json.Marshal(history)
		if err != nil {
			return nil, err
		}
		if err := New(tx).InsertRowVersions(ctx, InsertRowVersionsParams{SourceTable: t.name, Versions: versions}); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// requireOpenEvent fails as the trigger did if the event a task sits under is
// closed or deleted. It takes the event's row FOR SHARE.
func requireOpenEvent(ctx context.Context, tx pgx.Tx, eventID, guildID string) error {
	event, err := New(tx).GetEventForShare(ctx, GetEventForShareParams{ID: eventID, GuildID: guildID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if event.Status == DiscordBotEventStatusClosed || event.DeletedAt != nil {
		return raise("CF410")
	}
	return nil
}

// requireKnownTimezone fails as the trigger did unless the server knows the
// guild's time zone.
func requireKnownTimezone(ctx context.Context, tx pgx.Tx, zone string) error {
	var name string
	err := tx.QueryRow(ctx, "SELECT name FROM pg_timezone_names WHERE name = $1 LIMIT 1", zone).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return raise("22023")
	}
	return err
}
