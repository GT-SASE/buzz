package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/migrate"
)

// migrateURL is the database a migration runs on, pointed at its direct endpoint:
// DATABASE_URL_UNPOOLED when it is set, else DATABASE_URL, which is the pooled
// connection string on Vercel. A Neon pooled host is mapped to its direct one
// (db.DirectURL); any other pooler is refused. When both are set they have to name
// the same database once mapped (same host, database and user): a migration run on
// the wrong one of two is not a mistake to find out about afterwards.
func migrateURL(getenv func(string) string) (string, error) {
	unpooled, pooled := getenv("DATABASE_URL_UNPOOLED"), getenv("DATABASE_URL")
	raw := cmp.Or(unpooled, pooled)
	if raw == "" {
		return "", errors.New("DATABASE_URL is not set")
	}
	direct, err := db.DirectURL(raw)
	if err != nil {
		return "", err
	}
	if unpooled != "" && pooled != "" {
		// A pooler that cannot be mapped is some other provider's, whose host differs
		// from its direct one by design: there is nothing to compare it with.
		if other, err := db.DirectURL(pooled); err == nil {
			if differs := targetDiffers(direct, other); len(differs) > 0 {
				return "", fmt.Errorf("DATABASE_URL_UNPOOLED and DATABASE_URL name different databases (they differ in %s): %s and %s; unset the one that is wrong",
					strings.Join(differs, ", "), target(direct), target(other))
			}
		}
	}
	return direct, nil
}

// target is where a connection string goes, host and database, with no user and no
// password: what a migration prints before it runs.
func target(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "(an address that cannot be read)"
	}
	return u.Host + u.Path
}

// targetDiffers names what two connection strings point at differently: their host,
// database or user. A string that cannot be read differs in all three.
func targetDiffers(a, b string) []string {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return []string{"host", "database", "user"}
	}
	var out []string
	if ua.Host != ub.Host {
		out = append(out, "host")
	}
	if ua.Path != ub.Path {
		out = append(out, "database")
	}
	if ua.User.Username() != ub.User.Username() {
		out = append(out, "user")
	}
	return out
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
	dbURL, err := migrateURL(os.Getenv)
	if err != nil {
		return err
	}
	conn, err := migrate.Open(dbURL, "")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintln(out, set.Name+": migrating", target(dbURL)); err != nil {
		return err
	}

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
	adopted, err := migrate.Adopt(ctx, conn, set, migrate.NewPgDump(dbURL))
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
