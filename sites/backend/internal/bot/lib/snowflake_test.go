// ports: sites/discord-bot/src/discord/interactions.test.ts, the isSnowflake
// cases. The "a number" row has no Go equivalent: IsSnowflake takes a string.

package lib

import (
	"fmt"
	"strings"
	"testing"
)

func TestIsSnowflake(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		label    string
		value    string
		expected bool
	}{
		{"17 digits", strings.Repeat("1", 17), true},
		{"20 digits", strings.Repeat("1", 20), true},
		{"16 digits", strings.Repeat("1", 16), false},
		{"21 digits", strings.Repeat("1", 21), false},
		{"a leading zero", "0" + strings.Repeat("1", 17), false},
		{"a trailing newline", strings.Repeat("1", 18) + "\n", false},
		// Go only: \d is ASCII in the TypeScript and in Go, and stays so.
		{"Arabic-Indic digits", strings.Repeat("١", 18), false},
		{"an empty string", "", false},
	} {
		t.Run(fmt.Sprintf("reads %s as %t", row.label, row.expected), func(t *testing.T) {
			if got := IsSnowflake(row.value); got != row.expected {
				t.Errorf("got %t", got)
			}
		})
	}
}
