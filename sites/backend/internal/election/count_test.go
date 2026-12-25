package election_test

import (
	"slices"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/election"
)

func TestPoints(t *testing.T) {
	for rank, want := range []int32{3, 2, 1} {
		if got := election.Points(3, rank); got != want {
			t.Errorf("Points(3, %d) = %d, want %d", rank, got, want)
		}
	}
	if got := election.Points(1, 0); got != 1 {
		t.Errorf("Points(1, 0) = %d, want one vote", got)
	}
}

func TestOutcomes(t *testing.T) {
	const (
		lost = election.Lost
		won  = election.Won
		tied = election.Tied
	)
	at := func(total int64) election.Standing { return election.Standing{Total: total} }
	gone := func(total int64) election.Standing { return election.Standing{Total: total, Removed: true} }
	for _, tc := range []struct {
		name  string
		seats int32
		in    []election.Standing
		want  []election.Outcome
		taken int
	}{
		{"three win", 3, []election.Standing{at(9), at(2), at(7), at(5)}, []election.Outcome{won, lost, won, won}, 3},
		{"fewer candidates than seats", 3, []election.Standing{at(4), at(1)}, []election.Outcome{won, won}, 2},
		{"nobody voted", 3, []election.Standing{at(0), at(0)}, []election.Outcome{lost, lost}, 0},
		{"a tie inside the winners is no tie", 3, []election.Standing{at(8), at(8), at(5), at(1)}, []election.Outcome{won, won, won, lost}, 3},
		{"a tie across the last seat", 3, []election.Standing{at(9), at(8), at(4), at(4), at(1)}, []election.Outcome{won, won, tied, tied, lost}, 3},
		{"everyone level", 2, []election.Standing{at(3), at(3), at(3)}, []election.Outcome{tied, tied, tied}, 2},
		{"one seat, one leader", 1, []election.Standing{at(2), at(1)}, []election.Outcome{won, lost}, 1},
		{"one seat, a tie", 1, []election.Standing{at(2), at(2), at(1)}, []election.Outcome{tied, tied, lost}, 1},
		{"a removed winner keeps the runner-up out", 1, []election.Standing{gone(3), at(2)}, []election.Outcome{won, lost}, 1},
		{"a removed account is nobody's rival", 1, []election.Standing{at(3), gone(3)}, []election.Outcome{won, won}, 1},
		{"one left for the last seat", 3, []election.Standing{at(9), at(8), at(4), gone(4)}, []election.Outcome{won, won, won, won}, 3},
	} {
		got := election.Outcomes(tc.seats, tc.in)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		if n := election.Taken(tc.seats, got); n != tc.taken {
			t.Errorf("%s: %d seats taken, want %d", tc.name, n, tc.taken)
		}
	}
}
