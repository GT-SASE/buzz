// Package testsupport holds fixtures shared by the bot's tests. Only test files import it.
package testsupport

import (
	"math/rand/v2"
	"strconv"
	"sync/atomic"
)

var nextID atomic.Uint64

func init() {
	// The IDs need to differ between runs, not to be unguessable.
	nextID.Store(300_000_000_000_000_000 + rand.Uint64N(1_000_000_000)*1000) //nolint:gosec
}

// NumberedID is a placeholder Discord ID that is the same every time for the same n.
func NumberedID(n uint64) string {
	return strconv.FormatUint(100_000_000_000_000_000+n, 10)
}

// FakeID is a new placeholder Discord ID. They start from a random point, so runs
// against a long-lived database do not reuse them.
func FakeID() string {
	return strconv.FormatUint(nextID.Add(1), 10)
}
