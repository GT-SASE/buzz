package migrate

// Canon and Diff are what Adopt compares a database with the baseline by, for
// the tests that read a real dump.
var (
	Canon = canon
	Diff  = diff
)
