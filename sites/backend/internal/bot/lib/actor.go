package lib

import (
	"math/big"
	"regexp"
)

// Actor is the member on a verified interaction, as authorization works from
// it. Build one for each interaction and do not keep it, so that a role removed
// since a panel opened counts from the next click.
type Actor struct {
	UserID          string
	GuildID         string
	RoleIDs         map[string]struct{}
	IsAdministrator bool
}

// A plain big.Int conversion would accept "", " 8 " and "0x8". The length limit
// covers 128 bits and keeps the conversion cheap.
var permissionsText = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,38})$`)

// ParsePermissions reads a Discord permission bit set, which Discord sends as a
// decimal string, or returns nil if v is anything else. Permission bits go past
// 2^53, where a float rounds and can make the Administrator bit look set, and
// the text allows more than 64 bits, so the value stays a big.Int from string to
// mask. Each call returns a new value.
func ParsePermissions(v any) *big.Int {
	text, ok := v.(string)
	if !ok || !permissionsText.MatchString(text) {
		return nil
	}
	permissions, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return nil
	}
	return permissions
}

// Perm is the permission bit 1<<bit, as a new value. The wire constants, such
// as ViewChannel at 10, live with the Discord payloads.
func Perm(bit uint) *big.Int {
	return new(big.Int).Lsh(big.NewInt(1), bit)
}

// PermAdministrator is the Administrator bit, as a new value.
func PermAdministrator() *big.Int {
	return Perm(3)
}

// HasPermission says whether every bit of bit is set in permissions. A nil
// permissions, from a failed ParsePermissions, holds nothing.
func HasPermission(permissions, bit *big.Int) bool {
	if permissions == nil || bit == nil {
		return false
	}
	return new(big.Int).And(permissions, bit).Cmp(bit) == 0
}
