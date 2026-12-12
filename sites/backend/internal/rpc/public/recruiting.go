package public

import (
	"context"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/committee"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// recentCycles is how many of the newest cycles fetchRecentCycles reads.
const recentCycles = 4

// Recruiting is getCommitteeRecruiting (data/committee-recruiting.ts): the cycle
// members apply to now (committee.CurrentCycle over the newest few cycles, at
// this server's clock), or nothing when officers have not opened one. Whether it
// is still open is the caller's to say per request: the answer is the close
// instant, and a kept copy of it still closes on time.
func (s *Service) Recruiting(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceRecruitingRequest]) (*connect.Response[buzzv1.PublicServiceRecruitingResponse], error) {
	rows, err := s.cycles.get(ctx, func(ctx context.Context) ([]buzz.PublicRecentCommitteeCyclesRow, error) {
		return s.q.PublicRecentCommitteeCycles(ctx, recentCycles)
	})
	if err != nil {
		return nil, err
	}
	cycles := make([]buzz.BuzzCommitteeCycle, len(rows))
	for i, r := range rows {
		cycles[i] = buzz.BuzzCommitteeCycle{ID: r.ID, CreatedAt: r.CreatedAt, ClosesAt: r.ClosesAt, Committees: r.Committees}
	}
	res := &buzzv1.PublicServiceRecruitingResponse{}
	if c := committee.CurrentCycle(cycles, s.now()); c != nil {
		res.Cycle = &buzzv1.PublicServiceRecruitingResponse_Cycle{
			Id:         c.ID,
			Label:      terms.SemesterLabel(c.ID),
			ClosesAt:   jstime.Timestamp(c.ClosesAt),
			Committees: committee.Offered(c.Committees),
		}
	}
	return connect.NewResponse(res), nil
}

// board is what one read of the board found.
type board struct {
	seats     []headshot.PublicSeat
	published bool
}

// Board is getBoard (data/board.ts): who sits on the board, as the latest
// published election decided it. The headshot is the member's own upload, at the
// address the photo route serves (which holds the member's id, as it did). When no
// election has been published the answer says so and the page lists its own
// people. A database error is an error, and the web throws on it too, so the
// page it last rendered stays up rather than the hand-written list.
func (s *Service) Board(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceBoardRequest]) (*connect.Response[buzzv1.PublicServiceBoardResponse], error) {
	b, err := s.board.get(ctx, func(ctx context.Context) (board, error) {
		seats, published, err := headshot.PublicBoard(ctx, s.q)
		return board{seats: seats, published: published}, err
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServiceBoardResponse{Published: b.published, Seats: make([]*buzzv1.PublicServiceBoardResponse_Seat, len(b.seats))}
	for i, seat := range b.seats {
		res.Seats[i] = &buzzv1.PublicServiceBoardResponse_Seat{Position: seat.Position, Name: seat.Name, PhotoUrl: seat.PhotoURL}
	}
	return connect.NewResponse(res), nil
}
