package member

import (
	"context"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Handover is what a super admin reads when officers change: who has access, and
// who won a seat and does not. It reads only; SetRole is the one writer.
func (s *Service) Handover(ctx context.Context, _ *connect.Request[buzzv1.MemberServiceHandoverRequest]) (*connect.Response[buzzv1.MemberServiceHandoverResponse], error) {
	year, elections, seats, err := headshot.YearBoard(ctx, s.q)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.MemberServiceHandoverResponse{ResultsPublished: len(elections) > 0, Year: year, ElectionTitles: elections}
	won, tied := map[string][]string{}, map[string][]string{}
	var winners []string
	for _, seat := range seats {
		if seat.UserID == "" {
			res.OpenSeats = append(res.OpenSeats, seat.Position)
			continue
		}
		winners = append(winners, seat.UserID)
		if seat.Tied {
			tied[seat.UserID] = append(tied[seat.UserID], seat.Position)
		} else {
			won[seat.UserID] = append(won[seat.UserID], seat.Position)
		}
	}
	rows, err := s.q.HandoverPeople(ctx, winners)
	if err != nil {
		return nil, err
	}

	thisYear := s.now().In(terms.Atlanta()).Year()
	res.People = make([]*buzzv1.HandoverPerson, len(rows))
	for i, r := range rows {
		p := &buzzv1.HandoverPerson{Id: r.ID, Email: r.Email, Role: roleOf(r.Role), Seats: won[r.ID], TiedSeats: tied[r.ID]}
		if r.Name.Valid {
			p.Name = &r.Name.String
		}
		if r.GraduationYear.Valid {
			y := int32(r.GraduationYear.Int16)
			p.GraduationYear, p.GraduationPassed, p.GraduatesThisYear = &y, int(y) < thisYear, int(y) == thisYear
		}
		if r.LastCheckInAt.Valid {
			p.LastCheckInAt = jstime.Timestamp(r.LastCheckInAt.Time)
		}
		res.People[i] = p
	}
	return connect.NewResponse(res), nil
}
