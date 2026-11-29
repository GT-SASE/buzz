package mentorship

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// The database holds a role and a status as lowercase text ("mentor",
// "interested"), and the proto enums name them with these prefixes.
const (
	rolePrefix   = "MENTORSHIP_ROLE_"
	statusPrefix = "MENTORSHIP_STATUS_"
)

func roleOf(s string) buzzv1.MentorshipRole {
	return buzzv1.MentorshipRole(buzzv1.MentorshipRole_value[rolePrefix+strings.ToUpper(s)])
}

func statusOf(s string) buzzv1.MentorshipStatus {
	return buzzv1.MentorshipStatus(buzzv1.MentorshipStatus_value[statusPrefix+strings.ToUpper(s)])
}

// text is a nullable column as an optional field: unset for NULL.
func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// instant is a nullable timestamp as an unset message for NULL.
func instant(t pgtype.Timestamptz) *timestamppb.Timestamp {
	if !t.Valid {
		return nil
	}
	return timestamppb.New(t.Time)
}

func signup(r buzz.BuzzMentorshipEnrollment) *buzzv1.MentorshipSignup {
	return &buzzv1.MentorshipSignup{
		UserId:     r.UserId,
		Year:       r.Year,
		Role:       roleOf(r.Role),
		Status:     statusOf(r.Status),
		Note:       text(r.Note),
		Points:     r.Points,
		EnrolledAt: instant(r.EnrolledAt),
		CreatedAt:  timestamppb.New(r.CreatedAt),
		UpdatedAt:  instant(r.UpdatedAt),
	}
}
