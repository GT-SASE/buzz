package public

import (
	"context"
	"slices"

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

// readBoard is the board, read once per ttl for Board and Seated together.
func (s *Service) readBoard(ctx context.Context) (board, error) {
	return s.board.get(ctx, func(ctx context.Context) (board, error) {
		seats, published, err := headshot.PublicBoard(ctx, s.q)
		return board{seats: seats, published: published}, err
	})
}

// Seated reports whether userID holds a seat on the board Board lists. The photo
// route asks it before it serves a photo, so an upload of someone who is not on
// the board is not reachable by guessing an id, and it asks for every photo of a
// page of them, which this answers from the one read of the board. An error,
// including a database that has no election tables yet, is returned and not read
// as an empty board: the route answers an unreadable board as it answers a failed
// query.
func (s *Service) Seated(ctx context.Context, userID string) (bool, error) {
	b, err := s.readBoard(ctx)
	if err != nil {
		return false, err
	}
	// An open seat has no holder, so an empty id matches nothing but it.
	return userID != "" && slices.ContainsFunc(b.seats, func(seat headshot.PublicSeat) bool { return seat.UserID == userID }), nil
}

// Board is getBoard (data/board.ts): who sits on the board, as the latest
// published election decided it. The headshot is the member's own upload, at the
// address the photo route serves (which holds the member's id, as it did). When no
// election has been published the answer says so and the page lists its own
// people. A database error is an error: the web shows that list for it, as it
// did, but decides itself.
func (s *Service) Board(ctx context.Context, _ *connect.Request[buzzv1.PublicServiceBoardRequest]) (*connect.Response[buzzv1.PublicServiceBoardResponse], error) {
	b, err := s.readBoard(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.PublicServiceBoardResponse{Published: b.published, Seats: make([]*buzzv1.PublicServiceBoardResponse_Seat, len(b.seats))}
	for i, seat := range b.seats {
		res.Seats[i] = &buzzv1.PublicServiceBoardResponse_Seat{Position: seat.Position, Name: seat.Name, PhotoUrl: seat.PhotoURL}
	}
	return connect.NewResponse(res), nil
}
