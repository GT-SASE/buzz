package committee

import (
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// statusNames maps the values of buzz_committee_application.status, which its
// CHECK keeps to these five.
var statusNames = map[string]buzzv1.CommitteeStatus{
	"submitted":    buzzv1.CommitteeStatus_COMMITTEE_STATUS_SUBMITTED,
	"interviewing": buzzv1.CommitteeStatus_COMMITTEE_STATUS_INTERVIEWING,
	"accepted":     buzzv1.CommitteeStatus_COMMITTEE_STATUS_ACCEPTED,
	"declined":     buzzv1.CommitteeStatus_COMMITTEE_STATUS_DECLINED,
	"withdrawn":    buzzv1.CommitteeStatus_COMMITTEE_STATUS_WITHDRAWN,
}

// statusText is the column value of a status the request validated as defined
// and set.
func statusText(s buzzv1.CommitteeStatus) string {
	for name, v := range statusNames {
		if v == s {
			return name
		}
	}
	return ""
}

var committeeEnums = map[string]buzzv1.CommitteeId{
	"events":    buzzv1.CommitteeId_COMMITTEE_ID_EVENTS,
	"marketing": buzzv1.CommitteeId_COMMITTEE_ID_MARKETING,
	"treasury":  buzzv1.CommitteeId_COMMITTEE_ID_TREASURY,
	"website":   buzzv1.CommitteeId_COMMITTEE_ID_WEBSITE,
}

func committeeEnumList(ids []string) []buzzv1.CommitteeId {
	out := make([]buzzv1.CommitteeId, len(ids))
	for i, id := range ids {
		out[i] = committeeEnums[id]
	}
	return out
}

// committeeTexts is the reverse of committeeEnumList for a validated request:
// the committees named, once each, in committeeIDs order, as
// committeeIdsSchema leaves them.
func committeeTexts(ids []buzzv1.CommitteeId) []string {
	var out []string
	for _, text := range committeeIDs {
		if slices.Contains(ids, committeeEnums[text]) {
			out = append(out, text)
		}
	}
	return out
}

// Offered is the committees of a cycle's column that the site knows, in
// committeeIDs order, which is the order the public page lists them. An id
// the site has no committee for is left out.
func Offered(ids []string) []buzzv1.CommitteeId {
	var out []buzzv1.CommitteeId
	for _, id := range committeeIDs {
		if slices.Contains(ids, id) {
			out = append(out, committeeEnums[id])
		}
	}
	return out
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func pgText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func stamp(t pgtype.Timestamptz) *timestamppb.Timestamp {
	if !t.Valid {
		return nil
	}
	return timestamppb.New(t.Time)
}

// application is a row without its officer notes. Every member-facing handler
// builds its answer here, so a notes column cannot reach a member by a query
// that selected it.
func application(r buzz.BuzzCommitteeApplication) *buzzv1.CommitteeApplication {
	return &buzzv1.CommitteeApplication{
		Id:                   r.ID,
		UserId:               r.UserId,
		Cycle:                r.Cycle,
		WantsEvents:          r.WantsEvents,
		WantsMarketing:       r.WantsMarketing,
		WantsTreasury:        r.WantsTreasury,
		WantsWebsite:         r.WantsWebsite,
		DiscordHandle:        r.DiscordHandle,
		EventsWhy:            textPtr(r.EventsWhy),
		EventsCollabs:        textPtr(r.EventsCollabs),
		MarketingWhy:         textPtr(r.MarketingWhy),
		MarketingConnections: textPtr(r.MarketingConnections),
		TreasuryWhy:          textPtr(r.TreasuryWhy),
		WebsiteWhy:           textPtr(r.WebsiteWhy),
		WebsiteLinks:         textPtr(r.WebsiteLinks),
		OtherOrgs:            textPtr(r.OtherOrgs),
		Comments:             textPtr(r.Comments),
		Status:               statusNames[r.Status],
		SubmittedAt:          timestamppb.New(r.SubmittedAt),
		CreatedAt:            timestamppb.New(r.CreatedAt),
		UpdatedAt:            stamp(r.UpdatedAt),
	}
}

// rowOf is an application as an officer reads it.
func rowOf(r buzz.BuzzCommitteeApplication, name pgtype.Text, email string) *buzzv1.CommitteeApplicationRow {
	row := &buzzv1.CommitteeApplicationRow{OfficerNotes: textPtr(r.OfficerNotes), Name: textPtr(name), Email: email}
	return fill(row, application(r))
}

// fill copies the fields of src into dst by name and returns dst. The
// responses repeat the fields of CommitteeApplication beside their own, because
// the tRPC procedures return the row flat; TestFlatResponsesHaveEveryField
// fails when one lacks a field, which fill would panic on.
func fill[T proto.Message](dst T, src proto.Message) T {
	d := dst.ProtoReflect()
	src.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		d.Set(d.Descriptor().Fields().ByName(f.Name()), v)
		return true
	})
	return dst
}

func exportRow(r buzz.ListCommitteeApplicationsRow) *buzzv1.CommitteeExportRow {
	a := r.BuzzCommitteeApplication
	return &buzzv1.CommitteeExportRow{
		Name:                 textPtr(r.Name),
		Email:                r.Email,
		DiscordHandle:        a.DiscordHandle,
		WantsEvents:          a.WantsEvents,
		WantsMarketing:       a.WantsMarketing,
		WantsTreasury:        a.WantsTreasury,
		WantsWebsite:         a.WantsWebsite,
		EventsWhy:            textPtr(a.EventsWhy),
		EventsCollabs:        textPtr(a.EventsCollabs),
		MarketingWhy:         textPtr(a.MarketingWhy),
		MarketingConnections: textPtr(a.MarketingConnections),
		TreasuryWhy:          textPtr(a.TreasuryWhy),
		WebsiteWhy:           textPtr(a.WebsiteWhy),
		WebsiteLinks:         textPtr(a.WebsiteLinks),
		OtherOrgs:            textPtr(a.OtherOrgs),
		Comments:             textPtr(a.Comments),
		Status:               statusNames[a.Status],
		OfficerNotes:         textPtr(a.OfficerNotes),
		SubmittedAt:          timestamppb.New(a.SubmittedAt),
	}
}
