// Command buzzctl is the operator's tool for the backend: schema dump, and discord
// register.
package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const usage = "usage: buzzctl schema dump | buzzctl discord register <guild-id> [<guild-id>...] | buzzctl discord register --print"

// header marks the dumps as derived. sqlc and the test databases read them.
const header = "-- Derived by `buzzctl schema dump` from the Drizzle migrations. Do not edit.\n"

// dumps are the files `schema dump` writes. buzz owns the public schema, which
// is dumped by leaving the others out: --schema=public would add a CREATE
// SCHEMA that fails on a database that already has one. The bot's dump keeps
// its grants and policies; the migration ledger is the migrator's, not the
// schema's.
var dumps = []struct {
	file string
	args []string
}{
	{"buzz.sql", []string{"--exclude-schema=drizzle", "--exclude-schema=discord_bot", "--no-privileges"}},
	{"bot.sql", []string{"--schema=discord_bot", "--exclude-table=discord_bot.drizzle_migrations*"}},
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "buzzctl:", err)
		os.Exit(1)
	}
}

// run writes db/schema/{buzz,bot}.sql, relative to sites/backend, from the
// database in DATABASE_URL, which must already hold both Drizzle migrators'
// work. pg_dump comes from PG_DUMP, split on spaces so CI can run it inside its
// Postgres 17 container (`docker exec -e PGPASSWORD <id> pg_dump`), and
// defaults to the one on PATH. Dump with the major version CI uses, 17.
func run(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "discord" {
		return discord(ctx, args[1:], os.Stdout)
	}
	if len(args) != 2 || args[0] != "schema" || args[1] != "dump" {
		return errors.New(usage)
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	pgDump := strings.Fields(cmp.Or(os.Getenv("PG_DUMP"), "pg_dump"))

	for _, d := range dumps {
		cmd, err := dumpCommand(ctx, pgDump, url, d.args)
		if err != nil {
			return err
		}
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("pg_dump for %s: %w", d.file, err)
		}
		path := filepath.Join("db", "schema", d.file)
		if err := os.WriteFile(path, normalize(stdout.Bytes()), 0o600); err != nil {
			return err
		}
		fmt.Println("wrote", path)
	}
	return nil
}

// dumpCommand is pg_dump for one file. The password never reaches an argument
// list, which any local user can read in the process table: it moves from the
// URL to PGPASSWORD in the command's environment.
func dumpCommand(ctx context.Context, pgDump []string, rawURL string, args []string) (*exec.Cmd, error) {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not a valid URL")
	}
	password, hasPassword := "", false
	if u.User != nil {
		password, hasPassword = u.User.Password()
		u.User = neturl.User(u.User.Username())
	}
	argv := slices.Concat(pgDump[1:], []string{"--schema-only", "--no-owner", "--no-tablespaces"}, args, []string{"--dbname=" + u.String()})
	cmd := exec.CommandContext(ctx, pgDump[0], argv...) //nolint:gosec // G204: the operator chooses the pg_dump command.
	if hasPassword {
		cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	}
	return cmd, nil
}

// normalize drops what changes between pg_dump runs of the same schema: the
// server and client versions, the random key of the \restrict and \unrestrict
// lines that 17.6 and later write, CRLF line ends, and the blank lines that
// are left behind. It prepends header.
func normalize(dump []byte) []byte {
	var out strings.Builder
	out.WriteString(header)
	blank := true
	for _, line := range strings.Split(strings.ReplaceAll(string(dump), "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, `\restrict `), strings.HasPrefix(line, `\unrestrict `),
			strings.HasPrefix(line, "-- Dumped from database version"), strings.HasPrefix(line, "-- Dumped by pg_dump version"):
			continue
		case line == "":
			if blank {
				continue
			}
			blank = true
		default:
			blank = false
		}
		out.WriteString(line + "\n")
	}
	return []byte(strings.TrimRight(out.String(), "\n") + "\n")
}
