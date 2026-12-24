package member

import (
	"context"
	"maps"
	"slices"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Handover is what a super admin reads when officers change: who has access, and
// who won a seat and does not. It reads only; SetRole is the one writer.
func (s *Service) Handover(ctx context.Context, _ *connect.Request[buzzv1.MemberServiceHandoverRequest]) (*connect.Response[buzzv1.MemberServiceHandoverResponse], error) {
	// The winners are whoever the public board seats.
	seats, published, err := headshot.PublicBoard(ctx, s.q)
	if err != nil {
		return nil, err
	}
	won := map[string][]string{}
	for _, seat := range seats {
		if seat.UserID != "" {
			won[seat.UserID] = append(won[seat.UserID], seat.Position)
		}
	}
	rows, err := s.q.HandoverPeople(ctx, slices.Collect(maps.Keys(won)))
	if err != nil {
		return nil, err
	}

	// A school year starts on July 25th, and a class of that year or earlier has
	// left by then.
	over := terms.SchoolYearStart(s.now()).Year()
	res := &buzzv1.MemberServiceHandoverResponse{ResultsPublished: published, People: make([]*buzzv1.HandoverPerson, len(rows))}
	for i, r := range rows {
		p := &buzzv1.HandoverPerson{Id: r.ID, Email: r.Email, Role: roleOf(r.Role), Seats: won[r.ID]}
		if r.Name.Valid {
			p.Name = &r.Name.String
		}
		if r.GraduationYear.Valid {
			y := int32(r.GraduationYear.Int16)
			p.GraduationYear, p.GraduationPassed = &y, int(y) <= over
		}
		if r.LastCheckInAt.Valid {
			p.LastCheckInAt = jstime.Timestamp(r.LastCheckInAt.Time)
		}
		res.People[i] = p
	}
	return connect.NewResponse(res), nil
}
