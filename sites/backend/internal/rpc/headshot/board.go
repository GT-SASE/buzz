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

// post is one position of an election as its ballots filled it.
type post struct {
	// seats is its holder, several who tie, or one open seat.
	seats []seat
	// officer is whether a holder still has officer access.
	officer bool
	// won is whether anyone got a ballot, their account still there or not.
	won bool
	// election indexes the election in the list BoardElections gave.
	election int
}

// boardFromResults is the board as the published elections decided it, the same
// rule as sites/web/src/data/board-seats.ts. It starts from the main election
// (BoardElections) and applies each later one, oldest first. A title keeps as
// many seats as the main election gave it, or more if a later one has more. The
// seats a later election fills come first, then the earlier holders of that
// title in order, those who still have officer access before those who do not.
// The main election's titles come first, in its order.
//
// A position goes to the approved candidate with the most ballots (everyone tied
// at the top shares the seat), with their name and photo. One nobody voted in is
// an open seat, and in a later election replaces no one. One whose winner's
// account was removed is open too: neither the runner-up nor the holder they
// replaced takes it.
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

	board, size := map[string][]post{}, map[string]int{}
	var order []string
	// Oldest first, the main election, so that each later one takes over from
	// what stands.
	for i := len(recent) - 1; i >= 0; i-- {
		here := map[string][]post{}
		var titles []string
		for _, p := range positions {
			if p.ElectionID != recent[i].ID {
				continue
			}
			title := strings.ToLower(strings.TrimSpace(p.Title))
			if here[title] == nil {
				titles = append(titles, title)
			}
			filled := positionPost(p, candidates)
			filled.election = i
			here[title] = append(here[title], filled)
		}
		for _, title := range titles {
			standing := board[title]
			size[title] = max(size[title], len(here[title]))
			if standing == nil {
				order = append(order, title)
				board[title] = here[title]
				continue
			}
			// The seats this one fills: those it has a holder for, and those whose
			// winner was removed, which are listed after the held ones.
			var next, open []post
			for _, p := range here[title] {
				switch {
				case !p.won:
				case p.seats[0].userID == "":
					open = append(open, p)
				default:
					next = append(next, p)
				}
			}
			if len(next)+len(open) == 0 {
				continue
			}
			left := size[title] - len(next) - len(open)
			for _, officer := range []bool{true, false} {
				for _, p := range standing {
					if left > 0 && p.officer == officer && p.seats[0].userID != "" {
						next = append(next, p)
						left--
					}
				}
			}
			board[title] = append(next, open...)
		}
	}

	seats = []seat{}
	decided := make([]bool, len(recent))
	for _, title := range order {
		for _, p := range board[title] {
			decided[p.election] = true
			seats = append(seats, p.seats...)
		}
		for range size[title] - len(board[title]) {
			seats = append(seats, seat{role: board[title][0].seats[0].role})
		}
	}
	for i, e := range recent {
		if decided[i] {
			elections = append(elections, e.Title+" ("+e.Year+")")
		}
	}
	return seats, elections, nil
}

// positionPost is one position as its ballots filled it.
func positionPost(p buzz.BoardPositionsRow, candidates []buzz.BoardCandidatesRow) post {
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
	out := post{won: top > 0}
	for _, c := range won {
		s := seat{role: p.Title, name: "Officer", userID: c.UserID, photoVersion: c.PhotoVersion.String, tied: len(won) > 1}
		if c.Name.Valid {
			s.name = c.Name.String
		}
		out.seats = append(out.seats, s)
		out.officer = out.officer || c.Officer
	}
	if len(won) == 0 {
		out.seats = []seat{{role: p.Title}}
	}
	return out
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
