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
}

// boardFromResults is the board as the latest published election decided it:
// for each position, the approved candidate with the most ballots (everyone
// tied at the top shares the seat), with their name and photo. A position
// nobody voted in is an open seat. It returns nothing when no election has been
// published.
func boardFromResults(ctx context.Context, q *buzz.Queries) ([]seat, error) {
	electionID, err := q.LatestPublishedElection(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	positions, err := q.BoardPositions(ctx, electionID)
	if err != nil {
		return nil, err
	}
	candidates, err := q.BoardCandidates(ctx, electionID)
	if err != nil {
		return nil, err
	}

	var seats []seat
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
		for _, c := range here {
			if c.Votes != top {
				continue
			}
			s := seat{role: p.Title, name: "Officer", userID: c.UserID, photoVersion: c.PhotoVersion.String}
			if c.Name.Valid {
				s.name = c.Name.String
			}
			seats = append(seats, s)
		}
	}
	return seats, nil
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
