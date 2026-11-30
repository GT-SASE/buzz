// ports: sites/discord-bot/src/discord/interactions.test.ts, the parseActor
// cases that are about the permission bits. ParseActor itself is in package
// discord.

package lib

import (
	"fmt"
	"math/big"
	"strings"
	"testing"
)

func TestParsePermissions(t *testing.T) {
	t.Parallel()

	administrator := big.NewInt(8)
	high := new(big.Int).Lsh(big.NewInt(1), 60)

	for _, row := range []struct {
		label    string
		bits     *big.Int
		expected bool
	}{
		{"only Administrator", administrator, true},
		{"Administrator with a bit above 2^53", new(big.Int).Or(high, administrator), true},
		// As a float this rounds up to 2^54 + 8, which has the Administrator bit.
		{"2^54 + 7, which rounds onto the bit", new(big.Int).Or(Perm(54), big.NewInt(7)), false},
	} {
		t.Run(fmt.Sprintf("reads the Administrator bit from %s", row.label), func(t *testing.T) {
			parsed := ParsePermissions(row.bits.String())
			if parsed == nil || parsed.Cmp(row.bits) != 0 {
				t.Fatalf("parsed %v", parsed)
			}
			if got := HasPermission(parsed, PermAdministrator()); got != row.expected {
				t.Errorf("got %t", got)
			}
		})
	}

	for _, row := range []struct {
		label string
		value any
	}{
		{"missing permissions", nil},
		// big.Int would read "" as an error and "0x8" as 8 with base 0.
		{"empty permissions", ""},
		{"hex permissions, which BigInt accepts", "0x8"},
		{"negative permissions", "-8"},
		{"permissions as a JSON number", float64(8)},
		{"padded permissions", " 8 "},
		{"a leading zero", "08"},
		{"a trailing newline", "8\n"},
		{"Arabic-Indic digits", "٨"},
		{"39 digits and one more", strings.Repeat("1", 40)},
	} {
		t.Run("refuses "+row.label, func(t *testing.T) {
			if got := ParsePermissions(row.value); got != nil {
				t.Errorf("got %v", got)
			}
		})
	}

	t.Run("keeps 39 digits, past 128 bits", func(t *testing.T) {
		text := strings.Repeat("9", 39)
		got := ParsePermissions(text)
		if got == nil || got.String() != text {
			t.Errorf("got %v", got)
		}
	})

	t.Run("reads zero", func(t *testing.T) {
		if got := ParsePermissions("0"); got == nil || got.Sign() != 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestPermissionBits(t *testing.T) {
	t.Parallel()

	t.Run("Perm is one bit, and PermAdministrator is bit 3", func(t *testing.T) {
		if Perm(10).Cmp(big.NewInt(1024)) != 0 || PermAdministrator().Cmp(big.NewInt(8)) != 0 {
			t.Errorf("Perm(10) = %v, PermAdministrator = %v", Perm(10), PermAdministrator())
		}
	})

	t.Run("hands out a new value each time", func(t *testing.T) {
		PermAdministrator().SetInt64(0)
		Perm(3).SetInt64(0)
		if PermAdministrator().Int64() != 8 || Perm(3).Int64() != 8 {
			t.Error("a shared value was changed")
		}
	})

	t.Run("HasPermission needs every bit", func(t *testing.T) {
		both := new(big.Int).Or(Perm(10), Perm(11))
		if !HasPermission(both, Perm(10)) || !HasPermission(both, Perm(11)) || !HasPermission(both, both) {
			t.Error("a held bit was refused")
		}
		if HasPermission(Perm(10), both) || HasPermission(Perm(10), Perm(11)) {
			t.Error("a missing bit was allowed")
		}
		if HasPermission(nil, Perm(3)) || HasPermission(Perm(3), nil) {
			t.Error("nil was allowed")
		}
	})
}
