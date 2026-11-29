package event

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/series"
)

// twoYears is TWO_YEARS_MS: how far from now an event may start, either way.
const twoYears = 2 * 365.25 * 24 * time.Hour

// What zod says of a string that is too short or too long, which the member
// reads in the form.
func tooSmall(n int) string {
	return "Too small: expected string to have >=" + strconv.Itoa(n) + " characters"
}

func tooBig(n int) string {
	return "Too big: expected string to have <=" + strconv.Itoa(n) + " characters"
}

// form is the form of an event as eventInput reads it: the text trimmed, and the
// start in whole milliseconds, as a JavaScript Date holds it. A nil text is none.
type form struct {
	title       string
	description *string
	location    *string
	startsAt    time.Time
	points      int32
	seats       *int32
}

// parseForm is eventInput, for the rules protovalidate cannot say: zod trims a
// text before it counts it, in code points (zod 4 counts those, so an emoji is one
// where `.length` says two), and the start has to be within two years of now. Every problem is reported, in the order zod reports them.
func parseForm(now time.Time, title string, description, location *string, startsAt *timestamppb.Timestamp, points int32, seats *int32) (form, []rpc.Violation) {
	var vs []rpc.Violation
	f := form{points: points, seats: seats}

	f.title = jstext.Trim(title)
	switch n := utf8.RuneCountInString(f.title); {
	case n < 1:
		vs = append(vs, rpc.Violation{Field: "title", Message: tooSmall(1)})
	case n > 200:
		vs = append(vs, rpc.Violation{Field: "title", Message: tooBig(200)})
	}
	f.description = trimmed(description, 1000, "description", &vs)
	f.location = trimmed(location, 200, "location", &vs)

	f.startsAt = startsAt.AsTime().Truncate(time.Millisecond)
	if t, n := f.startsAt.UnixMilli(), now.UnixMilli(); t < n-twoYears.Milliseconds() || t > n+twoYears.Milliseconds() {
		vs = append(vs, rpc.Violation{Field: "starts_at", Message: "Event start must be within two years of today."})
	}
	return f, vs
}

// trimmed is z.string().trim().max(max).optional().
func trimmed(s *string, max int, field string, vs *[]rpc.Violation) *string {
	if s == nil {
		return nil
	}
	t := jstext.Trim(*s)
	if utf8.RuneCountInString(t) > max {
		*vs = append(*vs, rpc.Violation{Field: field, Message: tooBig(max)})
	}
	return &t
}

// repeat is how a new event repeats.
type repeat struct {
	cadence series.Cadence
	limit   series.Limit
}

// parseRepeat is repeatInput: the date it ends, or how many times, one of the two.
// protovalidate has checked the cadence and the count's range.
func parseRepeat(r *buzzv1.EventRepeat) (*repeat, []rpc.Violation) {
	if r == nil {
		return nil, nil
	}
	if (r.Count == nil) == (r.Until == nil) {
		return nil, []rpc.Violation{{Field: "repeat", Message: "Say how many times it repeats, or the date it ends, not both."}}
	}
	out := &repeat{cadence: series.Weekly}
	if r.Cadence == buzzv1.EventCadence_EVENT_CADENCE_BIWEEKLY {
		out.cadence = series.Biweekly
	}
	if r.Count != nil {
		out.limit = series.Limit{Count: int(*r.Count)}
	} else {
		out.limit = series.Limit{Until: r.Until.AsTime().Truncate(time.Millisecond)}
	}
	return out, nil
}

// emailPattern is zod's z.string().email(): the same text as the regular
// expression in zod/v4/core/regexes.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

// parseEmail is z.string().email(), then trim().toLowerCase(): a valid address
// has no white space to trim and only ASCII to fold.
func parseEmail(s string) (string, []rpc.Violation) {
	if !emailPattern.MatchString(s) {
		return "", []rpc.Violation{{Field: "email", Message: "Invalid email address"}}
	}
	return strings.ToLower(s), nil
}

// scopeOf is scopeInput: one unless the edit says it reaches the later events of
// the series too.
func scopeOf(s buzzv1.EventScope) buzzv1.EventScope {
	if s == buzzv1.EventScope_EVENT_SCOPE_FUTURE {
		return s
	}
	return buzzv1.EventScope_EVENT_SCOPE_ONE
}
