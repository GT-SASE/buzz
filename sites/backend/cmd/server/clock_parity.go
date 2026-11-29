//go:build parity

package main

import "time"

// parityNow is the instant every service reads in a parity build, and the one
// the TypeScript side of a case freezes to (tests/parity/cases/clock.ts keeps
// the two together). It is never in the production binary: that is built
// without the parity tag.
var parityNow = time.Date(2026, 4, 1, 15, 0, 0, 0, time.UTC)

func clock() time.Time { return parityNow }
