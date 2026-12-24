package headshot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// seat is one holder of a seat on the board, or an open seat when userID is
// empty. It is BoardSeat in packages/api/src/board.ts.
type seat struct {
	role string
	// name is "Officer" for a holder whose account has no name.
	name   string
	userID string
	// photoVersion is the etag of the stored photo, empty when there is none.
	photoVersion string
	// tied is a holder who shares the most votes with someone.
	tied bool
}

// boardFromResults is the board as the latest published election decided it:
// for each position, the approved candidate with the most ballots (everyone
// tied at the top shares the seat), with their name and photo. A position
// nobody voted in is an open seat, and so is one whose winner's account was
// removed: the runner-up does not take it. It returns nil when no election has been
// published, and a slice that is not nil (empty for an election with no
// positions) when one has.
func boardFromResults(ctx context.Context, q *buzz.Queries) ([]seat, error) {
	electionID, err := q.LatestPublishedElection(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return electionSeats(ctx, q, electionID)
}

// electionSeats is the seats one election's ballots filled, in the order of its
// positions.
func electionSeats(ctx context.Context, q *buzz.Queries, electionID string) ([]seat, error) {
	positions, err := q.BoardPositions(ctx, electionID)
	if err != nil {
		return nil, err
	}
	candidates, err := q.BoardCandidates(ctx, electionID)
	if err != nil {
		return nil, err
	}

	seats := []seat{}
	for _, p := range positions {
		var here []buzz.BoardCandidatesRow
		var top int64
		for _, c := range candidates {
			if c.PositionID == p.ID {
				here = append(here, c)
				top = max(top, c.Votes)
			}
		}
		if top == 0 {
			seats = append(seats, seat{role: p.Title})
			continue
		}
		held, winners := len(seats), 0
		for _, c := range here {
			if c.Votes == top {
				winners++
			}
		}
		for _, c := range here {
			if c.Votes != top || c.Removed {
				continue
			}
			s := seat{role: p.Title, name: "Officer", userID: c.UserID, photoVersion: c.PhotoVersion.String, tied: winners > 1}
			if c.Name.Valid {
				s.name = c.Name.String
			}
			seats = append(seats, s)
		}
		if len(seats) == held {
			seats = append(seats, seat{role: p.Title})
		}
	}
	return seats, nil
}

// PublicSeat is a seat as the public board page lists it: no more than the page
// shows. The one place an account id appears in what the page gets is the photo's
// address, as it did.
type PublicSeat struct {
	Position string
	// Name is empty for an open seat.
	Name string
	// UserID is the holder's account id, empty for an open seat. It is for the
	// photo route's check of who holds a seat, and never goes on the wire as it is.
	UserID string
	// PhotoURL is empty when the holder has no uploaded headshot.
	PhotoURL string
}

// PublicBoard is fetchBoard (sites/web/src/data/board.ts): the board as the
// latest published election decided it, with only the member's own uploaded
// headshot (never an account avatar). published is false when no election has
// been published, and the page then lists its own people.
func PublicBoard(ctx context.Context, q *buzz.Queries) (seats []PublicSeat, published bool, err error) {
	all, err := boardFromResults(ctx, q)
	if err != nil || all == nil {
		return nil, false, err
	}
	for _, s := range all {
		out := PublicSeat{Position: s.role, Name: s.name, UserID: s.userID}
		if s.userID != "" && s.photoVersion != "" {
			out.PhotoURL = photoURL(s.userID, s.photoVersion)
		}
		seats = append(seats, out)
	}
	return seats, true, nil
}

// photoURL is headshotUrl: the public address of a member's photo. The version
// changes with the image, so it can be cached for good.
func photoURL(userID, version string) string {
	return "/board/photo/" + encodeURIComponent(userID) + "?v=" + version
}

// encodeURIComponent is the JavaScript function of that name. net/url has no
// equivalent: QueryEscape turns a space into "+" and escapes !'()*, and
// PathEscape leaves $&+=:@ alone.
func encodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// YearSeat is a position of a school year's board, for the officer handover.
type YearSeat struct {
	Position string
	// UserID is empty for a seat nobody holds.
	UserID string
	Tied   bool
}

// YearBoard is the board of the latest school year that has published results:
// each position as the newest election that has it decided it, so that a special
// election covers only its own seats. elections are that year's titles, newest
// first, and empty when nothing has been published.
func YearBoard(ctx context.Context, q *buzz.Queries) (year string, elections []string, seats []YearSeat, err error) {
	rows, err := q.LatestYearElections(ctx)
	if err != nil {
		return "", nil, nil, err
	}
	decided := map[string]bool{}
	for _, e := range rows {
		year, elections = e.Year, append(elections, e.Title)
		here, err := electionSeats(ctx, q, e.ID)
		if err != nil {
			return "", nil, nil, err
		}
		var titles []string
		for _, s := range here {
			title := strings.ToLower(strings.TrimSpace(s.role))
			if decided[title] {
				continue
			}
			titles = append(titles, title)
			seats = append(seats, YearSeat{Position: s.role, UserID: s.userID, Tied: s.tied})
		}
		// Marked after the election, which may hold one title in several seats.
		for _, title := range titles {
			decided[title] = true
		}
	}
	return year, elections, seats, nil
}
