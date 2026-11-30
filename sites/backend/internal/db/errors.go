package db

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsUndefinedTable reports a missing relation (SQLSTATE 42P01), usually a
// migration that has not run. It is pg-errors.ts isUndefinedTable.
func IsUndefinedTable(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "42P01"
}
