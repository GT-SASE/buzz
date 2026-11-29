package db

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsUndefinedTable walks the cause chain, as pg-errors.ts does, so a driver
// error that a caller wrapped is still found.
func TestIsUndefinedTable(t *testing.T) {
	t.Parallel()
	missing := &pgconn.PgError{Code: "42P01"}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"the error":           {missing, true},
		"wrapped":             {fmt.Errorf("resume: %w", missing), true},
		"another SQLSTATE":    {&pgconn.PgError{Code: "23505"}, false},
		"not a driver error":  {errors.New("42P01"), false},
		"no error":            {nil, false},
		"joined with another": {errors.Join(errors.New("x"), missing), true},
	} {
		if got := IsUndefinedTable(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
