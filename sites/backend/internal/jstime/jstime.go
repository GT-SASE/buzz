// Package jstime holds an instant the way the TypeScript backend does: in whole
// milliseconds. A JavaScript Date has no finer unit, so a figure bound to
// `new Date()` and a timestamptz read back into one both drop the rest. A Go
// service that kept the nanoseconds would bind a different instant than the
// TypeScript one, and answer a Timestamp that protobuf-es turns into a Date
// one millisecond later (it rounds up).
package jstime

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

// Millis is t cut down to whole milliseconds, in UTC.
func Millis(t time.Time) time.Time {
	return t.UTC().Truncate(time.Millisecond)
}

// Timestamp is t as a protobuf Timestamp in whole milliseconds.
func Timestamp(t time.Time) *timestamppb.Timestamp {
	return timestamppb.New(Millis(t))
}
