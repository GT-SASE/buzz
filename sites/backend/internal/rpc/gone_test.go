package rpc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Gone is the rule the Mux logs a caller that left by, for a route that has no
// Mux: a cancellation early in a request whose own context was canceled. A late
// one is slow work, a cancellation with the caller still waiting is a bug, and a
// deadline is the call running out of time: none of them is the caller leaving.
func TestGoneIsOnlyACallerThatLeftEarly(t *testing.T) {
	left, hangUp := context.WithCancel(t.Context())
	hangUp()
	past, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	canceled := fmt.Errorf("query: %w", context.Canceled)

	for name, tc := range map[string]struct {
		ctx  context.Context
		err  error
		ran  time.Duration
		want bool
	}{
		"left as a navigation does":            {left, canceled, time.Millisecond, true},
		"left after the threshold":             {left, canceled, goneWithin, false},
		"canceled while the caller waits":      {t.Context(), canceled, time.Millisecond, false},
		"a deadline that passed":               {past, fmt.Errorf("query: %w", context.DeadlineExceeded), time.Millisecond, false},
		"a deadline when the caller left":      {left, fmt.Errorf("query: %w", context.DeadlineExceeded), time.Millisecond, false},
		"another failure of a caller who left": {left, errors.New("connection refused"), time.Millisecond, false},
	} {
		if got := Gone(tc.ctx, tc.err, tc.ran); got != tc.want {
			t.Errorf("%s: Gone = %v, want %v", name, got, tc.want)
		}
	}
}
