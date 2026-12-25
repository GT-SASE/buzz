package headshot

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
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
	// tied is a holder level with someone on the last seat.
	tied bool
}

// boardFromResults is the board as the published elections decided it, the same
// rule as sites/web/src/data/board-seats.ts. It starts from the main election
// (BoardElections) and applies each later one, oldest first. Its titles come
// first, in its order.
//
// A position's seats go to the approved candidates with the most points (their
// ballots, where there is one seat), by flow.Outcomes, with their name and
// photo. Those level across the last seat are all listed, as tied. A seat
// nobody won is open, and so is one whose winner's account was removed: the
// runner-up does not take it.
//
// A title with one seat is as the newest election that has it decided it, so a
// special election replaces only its own titles. A title with several keeps as
// many as the most any election gave it: a later election's winners come first,
// then the earlier holders. Of those, the ones who no longer have officer
// access give way first, then the ones tied for the last seat. A later election
// nobody voted in replaces nobody.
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

	board := map[string]*titleSeats{}
	// The main election's titles, then any others, the newest election's first.
	var main, others []string
	for i := len(recent) - 1; i >= 0; i-- {
		here, titles := electionSeats(i, recent[i].ID, positions, candidates)
		var added []string
		for _, key := range titles {
			if before := board[key]; before != nil {
				before.apply(here[key])
				continue
			}
			board[key] = here[key]
			added = append(added, key)
		}
		if i == len(recent)-1 {
			main = added
		} else {
			others = append(added, others...)
		}
	}

	seats = []seat{}
	decided := make([]bool, len(recent))
	for _, key := range append(main, others...) {
		t := board[key]
		for _, h := range t.holders {
			decided[h.election] = true
			seats = append(seats, h.seat)
		}
		for range t.seats - len(t.holders) {
			decided[t.newest] = true
			seats = append(seats, seat{role: t.role})
		}
	}
	for i, e := range recent {
		if decided[i] {
			elections = append(elections, e.Title+" ("+e.Year+")")
		}
	}
	return seats, elections, nil
}

// holder is someone who holds a seat.
type holder struct {
	seat
	// officer is whether they still have officer access.
	officer bool
	// election indexes the election they won, in the list BoardElections gave.
	election int
}

// titleSeats is the seats of one title.
type titleSeats struct {
	role  string
	seats int
	// holders are the people, without the open seats. Those tied for the last
	// seat can make them more than seats.
	holders []holder
	// taken is how many seats the ballots of one election spoke for.
	taken int
	// newest indexes the election that last decided the title.
	newest int
}

// apply takes a later election's seats of the same title.
func (t *titleSeats) apply(later *titleSeats) {
	t.seats = max(t.seats, later.seats)
	if t.seats > 1 {
		if later.taken == 0 {
			return
		}
		// Stable, so equals keep their order.
		slices.SortStableFunc(t.holders, func(a, b holder) int { return cmp.Compare(givesWay(a), givesWay(b)) })
		kept := slices.DeleteFunc(t.holders, func(h holder) bool {
			return slices.ContainsFunc(later.holders, func(n holder) bool { return n.userID == h.userID })
		})
		later.holders = append(later.holders, kept[:min(len(kept), t.seats-later.taken)]...)
	}
	t.role, t.holders, t.newest = later.role, later.holders, later.newest
}

// givesWay ranks a holder for losing their seat to a later winner: the higher,
// the sooner. Officer access counts for more than a tie, because giving it is
// how officers settle one.
func givesWay(h holder) int {
	n := 0
	if !h.officer {
		n = 2
	}
	if h.tied {
		n++
	}
	return n
}

// electionSeats is one election's seats by title, and the titles in its order.
// One election may hold a title in several positions.
func electionSeats(index int, id string, positions []buzz.BoardPositionsRow, candidates []buzz.BoardCandidatesRow) (map[string]*titleSeats, []string) {
	out := map[string]*titleSeats{}
	var titles []string
	for _, p := range positions {
		if p.ElectionID != id {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(p.Title))
		t := out[key]
		if t == nil {
			t = &titleSeats{role: p.Title, newest: index}
			out[key] = t
			titles = append(titles, key)
		}
		var here []buzz.BoardCandidatesRow
		var standings []flow.Standing
		for _, c := range candidates {
			if c.PositionID == p.ID {
				here = append(here, c)
				standings = append(standings, flow.Standing{Total: c.Votes, Removed: c.Removed})
			}
		}
		outcomes := flow.Outcomes(p.Seats, standings)
		t.seats += int(p.Seats)
		t.taken += flow.Taken(p.Seats, outcomes)

		var won []int
		for i, o := range outcomes {
			if o != flow.Lost && !here[i].Removed {
				won = append(won, i)
			}
		}
		// Most points first; the query's order, by name, among equals.
		slices.SortStableFunc(won, func(a, b int) int { return cmp.Compare(here[b].Votes, here[a].Votes) })
		for _, i := range won {
			c := here[i]
			h := holder{
				seat:    seat{role: p.Title, name: "Officer", userID: c.UserID, photoVersion: c.PhotoVersion.String, tied: outcomes[i] == flow.Tied},
				officer: c.Officer, election: index,
			}
			if c.Name.Valid {
				h.name = c.Name.String
			}
			t.holders = append(t.holders, h)
		}
	}
	return out, titles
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
