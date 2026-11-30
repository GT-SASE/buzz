// ports: tests/integration/events-v2b.integration.test.ts (the rotating code:
// "refuses the old static code and another event's code", the stale window and
// the typed code), tests/api/event-router.test.ts "normalizeCode (through
// event.checkIn)", and the rate limit and the open flag of event.peek.
package event

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func codesFor(t *testing.T) checkincode.Codes {
	t.Helper()
	c, err := checkincode.New(authSecret)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// live is the code the projector shows for the event at the given time.
func live(t *testing.T, id, key string, at time.Time) string {
	t.Helper()
	return codesFor(t).For(id, key, at)
}

func peek(c buzzv1connect.EventServiceClient, code string) (*buzzv1.EventPeek, error) {
	res, err := c.Peek(context.Background(), req(&buzzv1.EventServicePeekRequest{Code: code}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Event, nil
}

func mustPeek(t *testing.T, c buzzv1connect.EventServiceClient, code string) *buzzv1.EventPeek {
	t.Helper()
	got, err := peek(c, code)
	if err != nil {
		t.Fatalf("peek %q: %v", code, err)
	}
	return got
}

// peekDesk has an open event with the key SASEGT26 and one other event.
func peekDesk(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.event(spec{id: "gbm", title: "GBM 4", key: "SASEGT26", startsAt: clock.Add(-hour), location: "Klaus 1456", points: 12})
	f.event(spec{id: "other", key: "QWER5678", startsAt: clock.Add(-hour)})
	return f
}

func TestPeekNamesTheEventTheCodeBelongsToWithoutItsKey(t *testing.T) {
	f := peekDesk(t)
	got := mustPeek(t, f.as("ada"), live(t, "gbm", "SASEGT26", clock))
	if got == nil || got.Title != "GBM 4" || got.GetLocation() != "Klaus 1456" || got.PointsValue != 12 ||
		!got.CheckInOpen || !got.StartsAt.AsTime().Equal(clock.Add(-hour)) {
		t.Errorf("peek = %v", got)
	}
	// A peek writes nothing but the token it took.
	if n := f.count(`SELECT count(*) FROM buzz_event_check_in`); n != 0 {
		t.Errorf("%d check-ins after a peek", n)
	}
}

// ports: event-router "uppercases and strips separators before the lookup", and
// events-v2b "typed with spaces and dashes, in lower case, the code still reads".
func TestPeekUppercasesAndStripsSeparatorsBeforeTheLookup(t *testing.T) {
	f := peekDesk(t)
	code := live(t, "gbm", "SASEGT26", clock)
	typed := strings.ToLower(code[:4] + "-" + code[4:8] + " " + code[8:12] + "-" + code[12:])
	if got := mustPeek(t, f.as("ada"), typed); got == nil || got.Title != "GBM 4" {
		t.Errorf("peek %q = %v", typed, got)
	}
	if got := mustPeek(t, f.as("ada"), "  sase-gt 26 abcd-2345 "); got != nil {
		t.Errorf("a wrong MAC read as %v", got)
	}
}

func TestPeekAcceptsTheCodeOfTheWindowBeforeButNotTheOneBeforeThat(t *testing.T) {
	f := peekDesk(t)
	win := checkincode.Window
	shown := live(t, "gbm", "SASEGT26", clock)
	ada := f.as("ada")

	for _, c := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"its own window", clock, true},
		{"the next window", checkincode.WindowEnd(clock), true},
		{"the one after that", checkincode.WindowEnd(clock).Add(win), false},
	} {
		f.svc.clock = func() time.Time { return c.at }
		if got := mustPeek(t, ada, shown); (got != nil) != c.want {
			t.Errorf("%s: peek = %v, want found %v", c.name, got, c.want)
		}
		f.exec(`DELETE FROM buzz_rate_limit`)
	}
}

// ports: events-v2b "refuses the old static code and another event's code".
func TestPeekRefusesTheStaticKeyAnotherEventsCodeAGuessAndAShortCode(t *testing.T) {
	f := peekDesk(t)
	ada := f.as("ada")
	other := live(t, "other", "QWER5678", clock)
	for name, code := range map[string]string{
		"the bare stored key":    "SASEGT26",
		"the key and no MAC":     "SASEGT26 ",
		"right key, other MAC":   "SASEGT26" + other[8:],
		"a guess at the MAC":     "SASEGT2622222222",
		"a MAC cut short":        live(t, "gbm", "SASEGT26", clock)[:15],
		"a key nobody holds":     "ZZZZ2345" + live(t, "gbm", "SASEGT26", clock)[8:],
		"nine characters of 2s":  "222222222",
		"four characters":        "ABCD",
		"only separators":        "----    ----",
		"the key twice":          "SASEGT26SASEGT26",
		"upper case non-letters": "SASEGT26ÀÉÎÕÜÑÇÆ",
	} {
		f.exec(`DELETE FROM buzz_rate_limit`) // twelve peeks is over the limit of ten a minute
		if got, err := peek(ada, code); err != nil || got != nil {
			t.Errorf("%s (%q): peek = %v, %v; want an unset event", name, code, got, err)
		}
	}
}

func TestPeekRefusesAnotherEventsCodeEvenWithTheRightKeyForTheEventItNames(t *testing.T) {
	f := peekDesk(t)
	// other's MAC under gbm's key.
	crossed := "SASEGT26" + live(t, "other", "QWER5678", clock)[8:]
	if got := mustPeek(t, f.as("ada"), crossed); got != nil {
		t.Errorf("peek = %v", got)
	}
	if got := mustPeek(t, f.as("ada"), live(t, "other", "QWER5678", clock)); got == nil || got.Title != "Event other" {
		t.Errorf("the other event's own code names it, got %v", got)
	}
}

func TestPeekSaysWhetherCheckInIsOpenForAnEventItFound(t *testing.T) {
	f := setup(t)
	for _, c := range []struct {
		spec
		want bool
	}{
		{spec{id: "open", key: "OPEN2345", startsAt: clock.Add(-hour)}, true},
		{spec{id: "off", key: "OFFF2345", startsAt: clock.Add(-hour), disabled: true}, false},
		{spec{id: "archived", key: "ARCH2345", startsAt: clock.Add(-hour), archived: true}, false},
		{spec{id: "early", key: "EARL2345", startsAt: clock.Add(3 * hour)}, false},
		{spec{id: "grace", key: "GRAC2345", startsAt: clock.Add(2 * hour)}, true},
		{spec{id: "stale", key: "STAL2345", startsAt: clock.Add(-25 * hour)}, false},
		{spec{id: "late", key: "LATE2345", startsAt: clock.Add(-day)}, true},
	} {
		f.event(c.spec)
		if got := mustPeek(t, f.as("ada"), live(t, c.id, c.key, clock)); got == nil || got.CheckInOpen != c.want {
			t.Errorf("%s: peek = %v, want checkInOpen %v", c.id, got, c.want)
		}
		f.exec(`DELETE FROM buzz_rate_limit`)
	}
}

// ports: "event.peek ... rate limited so it cannot be used to guess codes"
func TestPeekTakesOneOfTheCallersTenTokensAMinuteUnderTheCheckInKey(t *testing.T) {
	f := peekDesk(t)
	rpctest.FreshMinute(t)
	code := live(t, "gbm", "SASEGT26", clock)
	mustPeek(t, f.as("ada"), code)
	mustPeek(t, f.as("ada"), "not a code at all")
	if n := f.count(`SELECT sum(count)::int FROM buzz_rate_limit WHERE key = 'check-in-peek:ada'`); n != 2 {
		t.Fatalf("count = %d under check-in-peek:ada, want 2: every peek takes one, found or not", n)
	}
	f.exec(`UPDATE buzz_rate_limit SET count = 10 WHERE key = 'check-in-peek:ada'`)

	_, err := peek(f.as("ada"), code)
	rpctest.Refused(t, "the eleventh peek", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if got := mustPeek(t, f.as("bob"), code); got == nil {
		t.Error("bob has tokens of his own")
	}
}

func TestPeekChecksTheLengthInCodePointsBeforeItTakesAToken(t *testing.T) {
	f := peekDesk(t)
	ada := f.as("ada")
	for name, code := range map[string]string{"3 characters": "abc", "empty": "", "33 characters": strings.Repeat("a", 33), "33 emoji": strings.Repeat("😀", 33), "3 emoji": strings.Repeat("😀", 3)} {
		_, err := peek(ada, code)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v, want invalid_argument", name, err)
		}
	}
	if n := f.count(`SELECT count(*) FROM buzz_rate_limit`); n != 0 {
		t.Errorf("%d rate limit rows: a refused input must not spend a token", n)
	}
	// An emoji is one code point, as zod counts, though two UTF-16 units: four
	// of them are long enough, and 32 are not too long, and each is an unset event.
	for name, code := range map[string]string{"4 characters": "abcd", "4 emoji": "😀😀😀😀", "32 characters": strings.Repeat("a", 32), "32 emoji": strings.Repeat("😀", 32)} {
		if got, err := peek(ada, code); err != nil || got != nil {
			t.Errorf("%s: peek = %v, %v; want an unset event", name, got, err)
		}
	}
}

// Fail closed: with no AUTH_SECRET a constant key would make every code
// forgeable. Nothing is refused for it until a code names an event.
func TestPeekFailsClosedWithoutAuthSecret(t *testing.T) {
	f := peekDesk(t)
	code := live(t, "gbm", "SASEGT26", clock)
	f.svc.authSecret = func() string { return "" }

	_, err := peek(f.as("ada"), code)
	rpctest.Refused(t, "peek", err, connect.CodeInternal, "Check-in is not configured on this deployment.")
	if got, err := peek(f.as("ada"), "ZZZZ2345ZZZZ2345"); err != nil || got != nil {
		t.Errorf("a key nobody holds is an unset event, got %v, %v", got, err)
	}
}

func TestPeekIsForSignedInMembers(t *testing.T) {
	f := peekDesk(t)
	_, err := peek(f.anonymous(), live(t, "gbm", "SASEGT26", clock))
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
	if got := mustPeek(t, f.as("officer"), live(t, "gbm", "SASEGT26", clock)); got == nil {
		t.Error("an officer is a member too")
	}
}
