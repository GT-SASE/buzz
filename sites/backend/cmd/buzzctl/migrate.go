package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
)

// migrateURL is the database a migration runs on, pointed at its direct endpoint:
// DATABASE_URL_UNPOOLED when it is set, else DATABASE_URL, which is the pooled
// connection string on Vercel. A Neon pooled host is mapped to its direct one
// (db.DirectURL); any other pooler is refused.
func migrateURL(getenv func(string) string) (string, error) {
	raw := cmp.Or(getenv("DATABASE_URL_UNPOOLED"), getenv("DATABASE_URL"))
	if raw == "" {
		return "", errors.New("DATABASE_URL is not set")
	}
	return db.DirectURL(raw)
}

// migrateCommand is `buzzctl migrate up|adopt buzz|bot`, on the database of
// migrateURL: the owner's connection string, and a throwaway database only when it
// is one. `adopt` also needs pg_dump, from PG_DUMP or the PATH, of the server's
// major version.
func migrateCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New(usage)
	}
	set, ok := migrate.Lookup(args[1])
	if !ok || (args[0] != "up" && args[0] != "adopt") {
		return errors.New(usage)
	}
	url, err := migrateURL(os.Getenv)
	if err != nil {
		return err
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
