package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
)

// migrateCommand is `buzzctl migrate up|adopt buzz|bot`, on the database in
// DATABASE_URL: the owner's direct connection string, never a pooler's, and for
// a throwaway database only when it is one. `adopt` also needs pg_dump, from
// PG_DUMP or the PATH, of the server's major version.
func migrateCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New(usage)
	}
	set, ok := migrate.Lookup(args[1])
	if !ok || (args[0] != "up" && args[0] != "adopt") {
		return errors.New(usage)
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	conn, err := migrate.Open(url, "")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if args[0] == "up" {
		results, err := migrate.Up(ctx, conn, set)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			_, err = fmt.Fprintf(out, "%s: no pending migrations\n", set.Name)
			return err
		}
		_, err = fmt.Fprint(out, migrate.Applied(results))
		return err
	}
	adopted, err := migrate.Adopt(ctx, conn, set, migrate.NewPgDump(url))
	if err != nil {
		return err
	}
	if !adopted {
		_, err = fmt.Fprintf(out, "%s: the baseline is already recorded, nothing changed\n", set.Name)
		return err
	}
	_, err = fmt.Fprintf(out, "%s: the schema is the one the Drizzle migrations left; recorded version %d in %s\n", set.Name, set.Baseline, set.Ledger)
	return err
}
