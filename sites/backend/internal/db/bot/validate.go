package bot

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Checks made before any query. A failure means no request is sent, and the
// caller can refuse politely: Postgres would refuse NUL characters and invalid
// UTF-8 with an error. Port of the parts of src/db/validate.ts that this
// package uses.

// maxTimezoneLength is the longest time zone name stored.
const maxTimezoneLength = 64

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isUUID(value string) bool { return uuidPattern.MatchString(value) }

// isStoredText is text for a column: non-blank, within max UTF-16 code units, and
// storable. The database counts code points, but Discord's limits are stricter
// for astral characters, and text that fits here always fits the column.
func isStoredText(value string, limit int) bool {
	return len(utf16.Encode([]rune(value))) <= limit &&
		strings.TrimSpace(value) != "" &&
		!strings.ContainsRune(value, 0) &&
		utf8.ValidString(value)
}

// Capped is the rows of a read that asked for one more than its cap. The extra
// row only shows there are more.
type Capped[T any] struct {
	Rows []T
	// Truncated is true if the database held more rows than the cap, so Rows is
	// not all of them.
	Truncated bool
}

func capped[T any](rows []T, limit int) Capped[T] {
	if len(rows) > limit {
		return Capped[T]{Rows: rows[:limit], Truncated: true}
	}
	return Capped[T]{Rows: rows}
}

// optional is a read by key: nil when there is no row, which is not a failure.
func optional[T any](value T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // absent is a result, not an error.
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// IsStoredText is isStoredText for a caller that checks text before it goes to a
// write: non-blank, within limit UTF-16 code units, and storable.
func IsStoredText(value string, limit int) bool { return isStoredText(value, limit) }
