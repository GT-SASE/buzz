//go:build !parity

package main

import "time"

// clock is where a service that reads the time reads it: the real one.
// clock_parity.go is the other build, which the parity harness uses.
func clock() time.Time { return time.Now() }
