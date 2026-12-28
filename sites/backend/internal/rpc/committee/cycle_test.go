package committee

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"buf.build/go/protovalidate"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// ports: tests/api/committee.test.ts "currentCommitteeCycle"
func TestCurrentCommitteeCycle(t *testing.T) {
	fall := buzz.BuzzCommitteeCycle{ID: "fall-2026", CreatedAt: at("2026-08-15T16:00:00Z"), ClosesAt: at("2026-09-10T04:00:00Z")}
	// Opened on December 20 for spring: the id is spring even though the clock
	// still reads fall that day.
	spring := buzz.BuzzCommitteeCycle{ID: "spring-2027", CreatedAt: at("2026-12-20T17:00:00Z"), ClosesAt: at("2027-01-31T05:00:00Z")}

	id := func(c *buzz.BuzzCommitteeCycle) string {
		if c == nil {
			return "none"
		}
		return c.ID
	}

	t.Run("finds a spring cycle opened in December on both sides of January 1", func(t *testing.T) {
		for _, now := range []string{"2026-12-21T17:00:00Z", "2027-01-02T17:00:00Z"} {
			if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{fall, spring}, at(now))); got != "spring-2027" {
				t.Errorf("at %s: got %s, want spring-2027", now, got)
			}
		}
	})

	t.Run("prefers the newest cycle when two are open", func(t *testing.T) {
		lateFall := fall
		lateFall.ClosesAt = at("2027-01-15T05:00:00Z")
		if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{lateFall, spring}, at("2026-12-21T17:00:00Z"))); got != "spring-2027" {
			t.Errorf("got %s, want spring-2027", got)
		}
	})

	t.Run("falls back to this semester's closed cycle, then to none", func(t *testing.T) {
		if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{fall, spring}, at("2026-10-01T12:00:00Z"))); got != "fall-2026" {
			t.Errorf("got %s, want fall-2026", got)
		}
		if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{fall}, at("2027-02-01T12:00:00Z"))); got != "none" {
			t.Errorf("got %s, want none", got)
		}
	})

	t.Run("keeps a next semester's cycle that closed before the semester started", func(t *testing.T) {
		early := spring
		early.ClosesAt = at("2026-12-28T05:00:00Z")
		if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{fall, early}, at("2026-12-29T17:00:00Z"))); got != "spring-2027" {
			t.Errorf("got %s, want spring-2027", got)
		}
	})

	t.Run("a cycle not yet created is not open", func(t *testing.T) {
		if got := id(CurrentCycle([]buzz.BuzzCommitteeCycle{spring}, at("2026-12-19T17:00:00Z"))); got != "none" {
			t.Errorf("got %s, want none", got)
		}
	})
}

// ports: tests/api/committee.test.ts "isCommitteeCycleOpen"
func TestIsCommitteeCycleOpen(t *testing.T) {
	closesAt := at("2026-09-10T04:00:00Z")
	t.Run("is open before the close instant", func(t *testing.T) {
		if !isCycleOpen(closesAt, at("2026-09-09T15:00:00Z")) || !isCycleOpen(closesAt, closesAt.Add(-time.Millisecond)) {
			t.Error("closed before the close instant")
		}
	})
	t.Run("closes at the close instant, exclusive", func(t *testing.T) {
		if isCycleOpen(closesAt, closesAt) {
			t.Error("open at the close instant")
		}
	})
}

// ports: tests/api/committee.test.ts "isCommitteeApplicationLocked"
func TestIsCommitteeApplicationLocked(t *testing.T) {
	for status, want := range map[string]bool{
		"submitted": false, "withdrawn": false, "interviewing": true, "accepted": true, "declined": true,
	} {
		if got := isLocked(status); got != want {
			t.Errorf("isLocked(%q) = %v, want %v", status, got, want)
		}
	}
}

func str(s string) *string { return &s }

// ports: tests/api/committee.test.ts "committeeApplySchema"
func TestCommitteeApplySchema(t *testing.T) {
	base := func() *buzzv1.CommitteeServiceSubmitRequest {
		return &buzzv1.CommitteeServiceSubmitRequest{
			DiscordHandle: "samanyu",
			WantsTreasury: true,
			TreasuryWhy:   str("I want to learn the SGA bills process."),
		}
	}

	t.Run("accepts a treasury-only application", func(t *testing.T) {
		a, err := parseApply(base())
		if err != nil {
			t.Fatal(err)
		}
		if !a.picks[2] || a.eventsWhy != nil {
			t.Errorf("got %+v", a)
		}
	})

	t.Run("refuses an application with no committee", func(t *testing.T) {
		m := base()
		m.WantsTreasury, m.TreasuryWhy = false, nil
		wantViolations(t, m, "wants_events: Pick at least one committee.")
	})

	t.Run("requires a why for each selected committee", func(t *testing.T) {
		m := base()
		m.WantsEvents, m.WantsMarketing, m.WantsWebsite = true, true, true
		wantViolations(t, m,
			"events_why: Tell us why you want Events, and what you would run.",
			"marketing_why: Tell us why you want Marketing.",
			"website_why: Tell us why you want the website team.",
		)
	})

	t.Run("drops answers for committees they did not pick", func(t *testing.T) {
		m := base()
		m.EventsWhy, m.EventsCollabs, m.WebsiteLinks = str("should not stick"), str("nor this"), str("nor this")
		a, err := parseApply(m)
		if err != nil {
			t.Fatal(err)
		}
		if a.eventsWhy != nil || a.eventsCollabs != nil || a.websiteLinks != nil {
			t.Errorf("kept answers of committees not picked: %+v", a)
		}
		if a.treasuryWhy == nil || *a.treasuryWhy != "I want to learn the SGA bills process." {
			t.Errorf("treasuryWhy = %v", a.treasuryWhy)
		}
	})

	t.Run("keeps the answers that are not a committee's", func(t *testing.T) {
		m := base()
		m.OtherOrgs, m.Comments = str("  SGA  "), str("   ")
		a, err := parseApply(m)
		if err != nil {
			t.Fatal(err)
		}
		if a.otherOrgs == nil || *a.otherOrgs != "SGA" || a.comments != nil {
			t.Errorf("otherOrgs = %v, comments = %v, want SGA and none", a.otherOrgs, a.comments)
		}
	})

	t.Run("counts length after trimming, in code points", func(t *testing.T) {
		m := base()
		// 80 characters plus padding is the limit met, not passed.
		m.DiscordHandle = spaces(5) + stringOf("h", 80) + spaces(5)
		if _, err := parseApply(m); err != nil {
			t.Errorf("80 characters with padding: %v", err)
		}
		m.DiscordHandle = stringOf("h", 81)
		wantViolations(t, m, "discord_handle: Too big: expected string to have <=80 characters")
		// U+1F600 is one code point, though two UTF-16 units: 80 of them are
		// within the limit and 81 are not.
		m.DiscordHandle = stringOf("\U0001F600", 80)
		if _, err := parseApply(m); err != nil {
			t.Errorf("80 emoji: %v", err)
		}
		m.DiscordHandle = stringOf("\U0001F600", 81)
		wantViolations(t, m, "discord_handle: Too big: expected string to have <=80 characters")
		// An answer is counted the same way: 2000 emoji, not 1000.
		m = base()
		m.TreasuryWhy = str(stringOf("\U0001F600", 2000))
		if _, err := parseApply(m); err != nil {
			t.Errorf("2000 emoji in an answer: %v", err)
		}
		m.TreasuryWhy = str(stringOf("\U0001F600", 2001))
		wantViolations(t, m, "treasury_why: Too big: expected string to have <=2000 characters")
		m = base()
		m.DiscordHandle = " " + string(rune(0xa0)) + string(rune(0xfeff)) + " "
		wantViolations(t, m, "discord_handle: Too small: expected string to have >=1 characters")
	})

	t.Run("reports every limit at once, in the order of the schema", func(t *testing.T) {
		m := base()
		m.DiscordHandle = ""
		m.TreasuryWhy = str(stringOf("w", 2001))
		m.Comments = str(stringOf("c", 1001))
		wantViolations(t, m,
			"discord_handle: Too small: expected string to have >=1 characters",
			"treasury_why: Too big: expected string to have <=2000 characters",
			"comments: Too big: expected string to have <=1000 characters",
		)
	})
}

func stringOf(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for range n {
		out = append(out, s...)
	}
	return string(out)
}

func spaces(n int) string { return stringOf(" ", n) }

// wantViolations expects parseApply to refuse m with exactly these violations,
// "field: message", in this order.
func wantViolations(t *testing.T, m *buzzv1.CommitteeServiceSubmitRequest, want ...string) {
	t.Helper()
	_, err := parseApply(m)
	ve := violationsOf(t, err)
	if !reflect.DeepEqual(ve, want) {
		t.Errorf("violations = %q, want %q", ve, want)
	}
}

func violationsOf(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		t.Fatal("no error, want InvalidArgument")
	}
	var ve *protovalidate.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error %v is not a validation error", err)
	}
	var out []string
	for _, v := range ve.Violations {
		out = append(out, protovalidate.FieldPathString(v.Proto.GetField())+": "+v.Proto.GetMessage())
	}
	return out
}

// ports: tests/api/committee.test.ts "closedCommitteePicks"
func TestClosedCommitteePicks(t *testing.T) {
	in := picks{true, false, false, true} // events and website
	t.Run("flags picks the cycle is not taking", func(t *testing.T) {
		if got := closedPicks(in, []string{"website"}, nil); !slices.Equal(got, []string{"events"}) {
			t.Errorf("got %v, want [events]", got)
		}
		if got := closedPicks(in, []string{"events", "website"}, nil); len(got) != 0 {
			t.Errorf("got %v, want none", got)
		}
	})
	t.Run("keeps a pick the member already saved", func(t *testing.T) {
		if got := closedPicks(in, []string{"website"}, &picks{true}); len(got) != 0 {
			t.Errorf("got %v, want none", got)
		}
	})
}

// ports: tests/api/committee.test.ts "committeeIdsSchema"
func TestCommitteeIDList(t *testing.T) {
	t.Run("dedupes into canonical order", func(t *testing.T) {
		got := committeeTexts([]buzzv1.CommitteeId{
			buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE, buzzv1.CommitteeId_COMMITTEE_ID_EVENTS, buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE,
		})
		if !slices.Equal(got, []string{"events", "website"}) {
			t.Errorf("got %v, want [events website]", got)
		}
	})

	t.Run("needs at least one known committee", func(t *testing.T) {
		for name, ids := range map[string][]buzzv1.CommitteeId{
			"none":        nil,
			"unspecified": {buzzv1.CommitteeId_COMMITTEE_ID_UNSPECIFIED},
			"not defined": {buzzv1.CommitteeId(99)},
		} {
			err := protovalidate.Validate(&buzzv1.CommitteeIdList{Ids: ids})
			if err == nil {
				t.Errorf("%s: accepted", name)
			}
		}
		if err := protovalidate.Validate(&buzzv1.CommitteeIdList{Ids: []buzzv1.CommitteeId{buzzv1.CommitteeId_COMMITTEE_ID_EVENTS}}); err != nil {
			t.Errorf("one committee: %v", err)
		}
		var ve *protovalidate.ValidationError
		err := protovalidate.Validate(&buzzv1.CommitteeIdList{})
		if !errors.As(err, &ve) || ve.Violations[0].Proto.GetMessage() != "Open at least one committee." {
			t.Errorf("empty list: %v, want the message of committeeIdsSchema", err)
		}
	})
}
