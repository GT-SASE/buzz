package rpctest

import (
	"testing"
	"time"
)

func TestUntilFreshMinute(t *testing.T) {
	t.Parallel()
	at := func(sec int, ms int) time.Time {
		return time.Date(2026, 11, 30, 12, 7, sec, ms*int(time.Millisecond), time.UTC)
	}
	for name, tc := range map[string]struct {
		now  time.Time
		want time.Duration
	}{
		"the start of a minute":             {at(0, 0), 0},
		"with a margin to spare":            {at(44, 999), 0},
		"exactly the margin left":           {at(45, 0), 0},
		"a moment less than the margin":     {at(45, 1), 14*time.Second + 999*time.Millisecond + 50*time.Millisecond},
		"the last second":                   {at(59, 0), time.Second + 50*time.Millisecond},
		"a millisecond before the boundary": {at(59, 999), time.Millisecond + 50*time.Millisecond},
	} {
		if got := untilFreshMinute(tc.now); got != tc.want {
			t.Errorf("%s: waits %v, want %v", name, got, tc.want)
		}
	}
}
