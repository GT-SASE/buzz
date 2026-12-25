package election

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// Tally is an election's results as the rows of a spreadsheet.
type Tally struct {
	Title, Year string
	// Rows are the header, then a row for each approved candidate and a turnout
	// row for each position. A cell is a string, or an int32 for a count.
	Rows [][]any
}

// tallyHeader is the first row of a tally.
var tallyHeader = []any{"Election", "School year", "Position", "Candidate", "Email", "Votes", "Share of ballots"}

// TallyRows is tallyRows of packages/api/src/election-flow.ts: one row per
// approved candidate, with the ballots that name them and their share of that
// position's ballots, and a turnout row for each position. A position with
// several seats gives points instead, in a last column, and leaves those two
// empty: counts beside points would tell how people were ranked, which the
// published results do not. Only counts, never a voter: the ballots are counted
// by candidate and the voters by position, in statements that name one table
// each. It answers once voting is closed.
func (f *Flow) TallyRows(ctx context.Context, electionID string) (Tally, error) {
	e, err := f.q.ElectionGet(ctx, electionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tally{}, NotFound("Election")
	}
	if err != nil {
		return Tally{}, err
	}
	if p := Phase(e.Phase); p != Closed && p != Published {
		return Tally{}, BadRequest("The tally can be exported once voting is closed.")
	}

	positions, err := f.q.ElectionTallyPositions(ctx, electionID)
	if err != nil {
		return Tally{}, err
	}
	candidates, err := f.q.ElectionTallyCandidates(ctx, electionID)
	if err != nil {
		return Tally{}, err
	}
	ballots, err := f.q.ElectionTallyBallots(ctx, electionID)
	if err != nil {
		return Tally{}, err
	}
	voters, err := f.q.ElectionTallyTurnout(ctx, electionID)
	if err != nil {
		return Tally{}, err
	}
	eligible, err := f.q.ElectionRollSize(ctx, electionID)
	if err != nil {
		return Tally{}, err
	}

	votes, points := make(map[string]int32, len(ballots)), make(map[string]int32, len(ballots))
	for _, b := range ballots {
		votes[b.CandidateId], points[b.CandidateId] = b.Votes, b.Points
	}
	turnout := make(map[string]int32, len(voters))
	for _, v := range voters {
		turnout[v.PositionId] = v.Voters
	}

	header := tallyHeader
	ranked := slices.ContainsFunc(positions, func(p buzz.ElectionTallyPositionsRow) bool { return p.Seats > 1 })
	if ranked {
		header = append(slices.Clone(header), "Points")
	}
	rows := [][]any{header}
	add := func(row []any, last any) {
		if ranked {
			row = append(row, last)
		}
		rows = append(rows, row)
	}
	for _, p := range positions {
		var total int32
		for _, c := range candidates {
			if c.PositionId == p.ID {
				total += votes[c.ID]
			}
		}
		for _, c := range candidates {
			if c.PositionId != p.ID {
				continue
			}
			var count, part, worth any = votes[c.ID], share(votes[c.ID], total), ""
			if p.Seats > 1 {
				count, part, worth = "", "", points[c.ID]
			}
			add([]any{e.Title, e.Year, p.Title, c.Name.String, c.Email, count, part}, worth)
		}
		add([]any{e.Title, e.Year, p.Title, "Ballots cast", "of " + strconv.Itoa(int(eligible)) + " eligible voters", turnout[p.ID], ""}, "")
	}
	return Tally{Title: e.Title, Year: e.Year, Rows: rows}, nil
}

// share is a candidate's part of a position's ballots as the TypeScript writes
// it: `Math.round((n / total) * 1000) / 10`, to a tenth of a percent.
func share(n, total int32) string {
	if total == 0 {
		return "0%"
	}
	rounded := math.Floor(float64(n)/float64(total)*1000 + 0.5)
	return strconv.FormatFloat(rounded/10, 'f', -1, 64) + "%"
}
