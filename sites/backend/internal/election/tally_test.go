package election

import "testing"

func TestShareIsMathRoundOfATenthOfAPercent(t *testing.T) {
	// ports: tallyRows of election-flow.ts: `${Math.round((n / total) * 1000) / 10}%`
	for _, tc := range []struct {
		n, total int32
		want     string
	}{
		{0, 0, "0%"},
		{0, 5, "0%"},
		{1, 1, "100%"},
		{1, 2, "50%"},
		{1, 3, "33.3%"},
		{2, 3, "66.7%"},
		{1, 6, "16.7%"},
		{5, 6, "83.3%"},
		{1, 8, "12.5%"},
		// 62.5 rounds up, as Math.round does, where a round-half-even would not.
		{1, 16, "6.3%"},
		{3, 16, "18.8%"},
		{1, 7, "14.3%"},
		{12, 1000, "1.2%"},
		{999, 1000, "99.9%"},
	} {
		if got := share(tc.n, tc.total); got != tc.want {
			t.Errorf("share(%d, %d) = %q, want %q", tc.n, tc.total, got, tc.want)
		}
	}
}
