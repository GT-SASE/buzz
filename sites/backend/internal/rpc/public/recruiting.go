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
// query. The answer is up to ttl old, and the read it comes from has limits of its
// own, a wait for its slot (fixedWait) and then queryTimeout for its query, 7 s
// together; SeatedNow is the answer to ask for when either matters.
func (s *Service) Seated(ctx context.Context, userID string) (bool, error) {
	b, err := s.readBoard(ctx)
	if err != nil {
		return false, err
	}
	return holds(b.seats, userID), nil
}

// SeatedNow is Seated from a read of the board made for userID, not read from the
// shared answer, which is up to ttl old and has a deadline of its own. The photo
// route asks it when the shared answer is no, or an error, for a photo that is
// stored, so that a seat given since that read, or a read that was slow, does not
// turn a photo away. The read takes a place of the lookups, like any read of an id
// the caller chose, and is refused (IsBusy) when none comes free in time. As any
// memo read does, it runs on a context of its own under queryTimeout, and the
// caller waits for it only while ctx lasts. A yes is not kept, as it was not
// before; a no is kept for a tenth of ttl, so that an id a caller asks for over
// and over, with a new query string each time, is one read of the board and not
// three queries a request. A seat given within that time to someone whose photo
// was just refused shows when it ends.
func (s *Service) SeatedNow(ctx context.Context, userID string) (bool, error) {
	return s.recent.get(ctx, userID, func(ctx context.Context) (bool, error) {
		seats, _, err := headshot.PublicBoard(ctx, s.q)
		if err != nil {
			return false, err
		}
		return holds(seats, userID), nil
	})
}

// holds is whether userID is the holder of one of seats. An open seat has no
// holder, so an empty id matches nothing but it.
func holds(seats []headshot.PublicSeat, userID string) bool {
	return userID != "" && slices.ContainsFunc(seats, func(seat headshot.PublicSeat) bool { return seat.UserID == userID })
}

// Board is getBoard (data/board.ts): who sits on the board, as the latest
// published election decided it. The headshot is the member's own upload, at the
// address the photo route serves (which holds the member's id, as it did). When no
// election has been published the answer says so and the page lists its own
// people. A database error is an error, and the web throws on it too, so the
// page it last rendered stays up rather than the hand-written list.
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
