package headshot

import (
	"context"
	"fmt"
	"strings"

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

// boardFromResults is the board as the published elections decided it, the same
// rule as sites/web/src/data/board-seats.ts. The main election is merged with
// those published after it (BoardElections): each position, by its title, is as
// the newest election that has it decided it, so a special election replaces
// only its own seats. The main election's positions come first, in its order.
//
// A position goes to the approved candidate with the most ballots (everyone tied
// at the top shares the seat), with their name and photo. One nobody voted in is
// an open seat, and so is one whose winner's account was removed: the runner-up
// does not take it.
//
// seats is nil when no election has been published, and not nil (empty for
// elections with no positions) when one has. elections are those that decided a
// seat, newest first, each as "Title (2026-2027)".
func boardFromResults(ctx context.Context, q *buzz.Queries) (seats []seat, elections []string, err error) {
	recent, err := q.BoardElections(ctx)
	if err != nil || len(recent) == 0 {
		return nil, nil, err
	}
	ids := make([]string, len(recent))
	for i, e := range recent {
		ids[i] = e.ID
	}
	positions, err := q.BoardPositions(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	candidates, err := q.BoardCandidates(ctx, ids)
	if err != nil {
		return nil, nil, err
	}

	decided := map[string][]seat{}
	// The titles of the oldest of these, the main election, end up in first.
	var first, found []string
	for _, e := range recent {
		here := map[string][]seat{}
		var titles []string
		for _, p := range positions {
			if p.ElectionID != e.ID {
				continue
			}
			title := strings.ToLower(strings.TrimSpace(p.Title))
			if here[title] == nil {
				titles = append(titles, title)
			}
			// Appended: one election may hold a title in several seats.
			here[title] = append(here[title], positionSeats(p, candidates)...)
		}
		first = titles
		contributed := false
		for _, title := range titles {
			if decided[title] == nil {
				decided[title], contributed = here[title], true
				found = append(found, title)
			}
		}
		if contributed {
			elections = append(elections, e.Title+" ("+e.Year+")")
		}
	}

	seats = []seat{}
	for _, title := range append(first, found...) {
		seats = append(seats, decided[title]...)
		// found repeats the titles of first.
		delete(decided, title)
	}
	return seats, elections, nil
}

// positionSeats is the seat or seats one position's ballots filled.
func positionSeats(p buzz.BoardPositionsRow, candidates []buzz.BoardCandidatesRow) []seat {
	var top int64
	for _, c := range candidates {
		if c.PositionID == p.ID {
			top = max(top, c.Votes)
		}
	}
	// The winners whose account still exists. One who was removed holds nothing,
	// so nobody is tied with them.
	var won []buzz.BoardCandidatesRow
	for _, c := range candidates {
		if c.PositionID == p.ID && c.Votes == top && top > 0 && !c.Removed {
			won = append(won, c)
		}
	}
	if len(won) == 0 {
		return []seat{{role: p.Title}}
	}
	seats := make([]seat, len(won))
	for i, c := range won {
		seats[i] = seat{role: p.Title, name: "Officer", userID: c.UserID, photoVersion: c.PhotoVersion.String, tied: len(won) > 1}
		if c.Name.Valid {
			seats[i].name = c.Name.String
		}
	}
	return seats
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
// published elections decided it, with only the member's own uploaded
// headshot (never an account avatar). published is false when no election has
// been published, and the page then lists its own people.
func PublicBoard(ctx context.Context, q *buzz.Queries) (seats []PublicSeat, published bool, err error) {
	all, _, err := boardFromResults(ctx, q)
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

// ResultSeat is a position of the board, for the officer handover.
type ResultSeat struct {
	Position string
	// UserID is empty for a seat nobody holds.
	UserID string
	Tied   bool
}

// Results is the board as boardFromResults has it, with the elections that
// decided it. Both are empty when nothing has been published.
func Results(ctx context.Context, q *buzz.Queries) (elections []string, seats []ResultSeat, err error) {
	all, elections, err := boardFromResults(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range all {
		seats = append(seats, ResultSeat{Position: s.role, UserID: s.userID, Tied: s.tied})
	}
	return elections, seats, nil
}
