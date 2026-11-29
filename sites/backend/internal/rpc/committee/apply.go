package committee

import (
	"strconv"
	"unicode/utf16"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// violation is one failed rule: the proto field and the message the member
// reads, the zod issue of committeeApplySchema it ports.
type violation struct{ field, message string }

// invalid is the InvalidArgument protovalidate would have answered with, for the
// rules it cannot say: the web counts these limits after trimming, in UTF-16
// units, and checks fields against each other. The error carries the same
// buf.validate.Violations detail, so a client reads it the same way.
func invalid(vs []violation) error {
	ve := &protovalidate.ValidationError{}
	for _, v := range vs {
		ve.Violations = append(ve.Violations, &protovalidate.Violation{Proto: &validate.Violation{
			Field:   &validate.FieldPath{Elements: []*validate.FieldPathElement{{FieldName: proto.String(v.field)}}},
			Message: proto.String(v.message),
		}})
	}
	err := connect.NewError(connect.CodeInvalidArgument, ve)
	if detail, derr := connect.NewErrorDetail(ve.ToProto()); derr == nil {
		err.AddDetail(detail)
	}
	return err
}

// units is string.length in JavaScript: UTF-16 code units, which is what the
// limits count.
func units(s string) int { return len(utf16.Encode([]rune(s))) }

func tooBig(field string, max int) violation {
	return violation{field, "Too big: expected string to have <=" + strconv.Itoa(max) + " characters"}
}

// text trims s as zod's .trim() does and reports whether it is within max. A
// nil s is absent. An empty result is returned as nil: the column is NULL, not "".
func text(field string, s *string, max int, vs *[]violation) *string {
	if s == nil {
		return nil
	}
	t := jstext.Trim(*s)
	if units(t) > max {
		*vs = append(*vs, tooBig(field, max))
	}
	if t == "" {
		return nil
	}
	return &t
}

// apply is a submitted application after committeeApplySchema: trimmed, empty
// answers gone, and every committee's answer kept only if it was picked.
type apply struct {
	handle string
	picks  picks
	// The answers in the order of the columns they fill; nil is NULL.
	eventsWhy, eventsCollabs, marketingWhy, marketingConnections *string
	treasuryWhy, websiteWhy, websiteLinks, otherOrgs, comments   *string
}

// parseApply ports committeeApplySchema and committeeAnswerFields. It reports
// every violation at once, in the order zod does: each field in schema order,
// then the cross-field rules.
func parseApply(m *buzzv1.CommitteeServiceSubmitRequest) (apply, error) {
	var vs []violation
	a := apply{
		picks: picks{m.WantsEvents, m.WantsMarketing, m.WantsTreasury, m.WantsWebsite},
	}

	a.handle = jstext.Trim(m.DiscordHandle)
	switch n := units(a.handle); {
	case n < 1:
		vs = append(vs, violation{"discord_handle", "Too small: expected string to have >=1 characters"})
	case n > 80:
		vs = append(vs, tooBig("discord_handle", 80))
	}

	eventsWhy := text("events_why", m.EventsWhy, 2000, &vs)
	eventsCollabs := text("events_collabs", m.EventsCollabs, 1000, &vs)
	marketingWhy := text("marketing_why", m.MarketingWhy, 2000, &vs)
	marketingConnections := text("marketing_connections", m.MarketingConnections, 1000, &vs)
	treasuryWhy := text("treasury_why", m.TreasuryWhy, 2000, &vs)
	websiteWhy := text("website_why", m.WebsiteWhy, 2000, &vs)
	websiteLinks := text("website_links", m.WebsiteLinks, 1000, &vs)
	a.otherOrgs = text("other_orgs", m.OtherOrgs, 1000, &vs)
	a.comments = text("comments", m.Comments, 1000, &vs)

	if a.picks == (picks{}) {
		vs = append(vs, violation{"wants_events", "Pick at least one committee."})
	}
	if m.WantsEvents && eventsWhy == nil {
		vs = append(vs, violation{"events_why", "Tell us why you want Events, and what you would run."})
	}
	if m.WantsMarketing && marketingWhy == nil {
		vs = append(vs, violation{"marketing_why", "Tell us why you want Marketing."})
	}
	if m.WantsTreasury && treasuryWhy == nil {
		vs = append(vs, violation{"treasury_why", "Tell us why you want Treasury."})
	}
	if m.WantsWebsite && websiteWhy == nil {
		vs = append(vs, violation{"website_why", "Tell us why you want the website team."})
	}
	if len(vs) > 0 {
		return apply{}, invalid(vs)
	}

	// An answer belongs to the committee it answers for: one for a committee
	// that was not picked is dropped, not stored.
	if m.WantsEvents {
		a.eventsWhy, a.eventsCollabs = eventsWhy, eventsCollabs
	}
	if m.WantsMarketing {
		a.marketingWhy, a.marketingConnections = marketingWhy, marketingConnections
	}
	if m.WantsTreasury {
		a.treasuryWhy = treasuryWhy
	}
	if m.WantsWebsite {
		a.websiteWhy, a.websiteLinks = websiteWhy, websiteLinks
	}
	return a, nil
}

// parseNotes is setNotes' officerNotes: trimmed, at most 4000, empty meaning none.
func parseNotes(s *string) (*string, error) {
	var vs []violation
	notes := text("officer_notes", s, 4000, &vs)
	if len(vs) > 0 {
		return nil, invalid(vs)
	}
	return notes, nil
}
