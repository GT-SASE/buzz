package election

// How positions with several seats are counted. The board has not confirmed the
// method, so it is all here. sites/web/src/data/board-seats.ts has the same
// winner rule for the public board, which reads the tables itself.

// Points is what a choice is worth on a position with seats winners, counting
// rank from 0: the first choice is worth seats points, the next one fewer, down
// to 1. With one seat a ballot is one vote.
func Points(seats int32, rank int) int32 {
	return seats - int32(rank) //nolint:gosec // G115: rank is below seats, at most 10.
}

// Standing is a candidate's total on one position.
type Standing struct {
	Total int64
	// Removed is a candidate whose account was removed: they hold nothing.
	Removed bool
}

// Outcome is how a candidate came out. The values are those of the contract's
// CandidateOutcome.
type Outcome int32

const (
	// Lost is no seat: too few points, or none.
	Lost Outcome = iota
	// Won is a seat.
	Won
	// Tied is level with others on the last seat, which the count does not
	// settle.
	Tied
)

// Outcomes is how each candidate came out, in the order given. The seats go to
// the highest totals. Those level across the last seat are Tied. Nobody with no
// points wins. A removed candidate still takes up the seat they won, so nobody
// below moves up, and is never anybody's rival in a tie: the caller gives them
// no seat whatever their Outcome says.
func Outcomes(seats int32, standings []Standing) []Outcome {
	out := make([]Outcome, len(standings))
	for i, c := range standings {
		if c.Total <= 0 {
			continue
		}
		var above, present, level int
		for _, other := range standings {
			if other.Total > c.Total {
				above++
			}
		}
		if above >= int(seats) {
			continue
		}
		for _, other := range standings {
			if other.Total == c.Total {
				level++
			}
		}
		if above+level <= int(seats) {
			out[i] = Won
			continue
		}
		// Level across the last seat. The seats left go to those of them who are
		// still here, and it is a tie only when there are more than fit.
		for _, other := range standings {
			if other.Total == c.Total && !other.Removed {
				present++
			}
		}
		if present <= int(seats)-above {
			out[i] = Won
		} else {
			out[i] = Tied
		}
	}
	return out
}

// Taken is how many of a position's seats its ballots spoke for, those of
// removed candidates among them.
func Taken(seats int32, outcomes []Outcome) int {
	n := 0
	for _, o := range outcomes {
		if o != Lost {
			n++
		}
	}
	return min(n, int(seats))
}
