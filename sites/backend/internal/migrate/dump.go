package migrate

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
)

// Dumper reads the schema of a database as a pg_dump would write it, narrowed by
// args. Adopt reads the database through one.
type Dumper interface {
	Schema(ctx context.Context, args []string) ([]byte, error)
}

// PgDump runs pg_dump against one database. The command comes from PG_DUMP,
// split on spaces so CI can run it inside its Postgres 18 container
// (`docker exec -e PGPASSWORD <id> pg_dump`), and defaults to the one on PATH.
// Use the major version of the server: that is how a dump of the same schema
// reads the same.
type PgDump struct {
	command []string
	url     string
}

// NewPgDump is a PgDump for rawURL that runs PG_DUMP, or pg_dump.
func NewPgDump(rawURL string) PgDump {
	return PgDump{command: strings.Fields(cmp.Or(os.Getenv("PG_DUMP"), "pg_dump")), url: rawURL}
}

// Schema is a read-only `pg_dump --schema-only` of the database, narrowed by args.
func (d PgDump) Schema(ctx context.Context, args []string) ([]byte, error) {
	cmd, err := dumpCommand(ctx, d.command, d.url, args)
	if err != nil {
		return nil, err
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pg_dump: %w", err)
	}
	return stdout.Bytes(), nil
}

// dumpCommand is pg_dump for one dump. The password never reaches an argument
// list, which any local user can read in the process table: it moves from the
// URL to PGPASSWORD in the command's environment. A remote host is reached over TLS
// that checks the certificate, as the pgx connection to it is (db.MigrationConfig):
// libpq reads `sslmode=require` as encrypt without checking, so that becomes
// verify-full against the system roots, and verify-ca and verify-full stay as given.
// A root certificate named in the URL or in PGSSLROOTCERT is used instead of the
// system roots, which libpq builds for Windows do not find.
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
	if !db.IsLocalHost(u.Hostname()) {
		q := u.Query()
		if mode := q.Get("sslmode"); mode != "verify-ca" && mode != "verify-full" {
			q.Set("sslmode", "verify-full")
		}
		if !q.Has("sslrootcert") && os.Getenv("PGSSLROOTCERT") == "" {
			q.Set("sslrootcert", "system")
		}
		u.RawQuery = q.Encode()
	}
	argv := slices.Concat(pgDump[1:], []string{"--schema-only", "--no-owner", "--no-tablespaces"}, args, []string{"--dbname=" + u.String()})
	cmd := exec.CommandContext(ctx, pgDump[0], argv...) //nolint:gosec // G204: the operator chooses the pg_dump command.
	if hasPassword {
		cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	}
	return cmd, nil
}

// The settings a dump begins with, which say how to read it, and the extensions the
// server has installed (a Neon project has a few, and no table here depends on
// them). Neither is part of the schema.
var reSetting = regexp.MustCompile(`^(SET [a-z_.]+ = .*;|SELECT pg_catalog\.set_config\('search_path', '', false\);|CREATE EXTENSION .*;|COMMENT ON EXTENSION .*;)$`)

// Neon stamps each column of its own with an attribute option, pg_attver, which a
// dump writes as one ALTER per column. It is the platform's, not the schema's: a
// column whose only option is that one says the same as a column with none.
var reNeonAttver = regexp.MustCompile(`^ALTER TABLE ONLY [^ ]+ ALTER COLUMN (?:"[^"]+"|[^ ]+) SET \(pg_attver=[0-9]+\);$`)

// canon is the schema a dump makes, one statement line a string, so that two
// dumps of databases with the same schema compare equal. It drops what says
// nothing about the schema: comments, blank lines, the dump's session settings and
// `\restrict` keys, the extensions the server has installed, and Neon's pg_attver.
// The columns and constraints of a CREATE TABLE are compared as a set, without
// their trailing commas: a column added again sits last in a table that has lived
// longer, and its place says nothing a query here reads, as sqlc names every column.
func canon(dump string) []string {
	var out []string
	body := -1 // where the open CREATE TABLE's lines start in out, or -1
	for line := range strings.SplitSeq(strings.ReplaceAll(dump, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t")
		switch {
		case strings.TrimSpace(line) == "", strings.HasPrefix(strings.TrimSpace(line), "--"),
			strings.HasPrefix(line, `\restrict `), strings.HasPrefix(line, `\unrestrict `),
			reSetting.MatchString(line), reNeonAttver.MatchString(line):
		case body >= 0 && strings.HasPrefix(line, ")"):
			slices.Sort(out[body:])
			out = append(out, line)
			body = -1
		case body >= 0:
			out = append(out, strings.TrimSuffix(line, ","))
		default:
			out = append(out, line)
			if strings.HasPrefix(line, "CREATE TABLE ") && strings.HasSuffix(line, " (") {
				body = len(out)
			}
		}
	}
	return out
}

// diff is the lines that differ between want and got, as a unified listing
// (`-` only in want, `+` only in got) with one line of context, cut at limit
// changed lines. It reads the longest common subsequence, which is cheap at the
// size of a schema.
func diff(want, got []string, limit int) string {
	// lcs[i][j] is the length of the common subsequence of want[i:] and got[j:].
	lcs := make([][]int, len(want)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(got)+1)
	}
	for i := len(want) - 1; i >= 0; i-- {
		for j := len(got) - 1; j >= 0; j-- {
			if want[i] == got[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out strings.Builder
	changed := 0
	emit := func(prefix, line string) bool {
		if changed == limit {
			out.WriteString("... and more\n")
			return false
		}
		changed++
		out.WriteString(prefix + line + "\n")
		return true
	}
	for i, j := 0, 0; i < len(want) || j < len(got); {
		switch {
		case i < len(want) && j < len(got) && want[i] == got[j]:
			i, j = i+1, j+1
		case j < len(got) && (i == len(want) || lcs[i][j+1] >= lcs[i+1][j]):
			if !emit("+ ", got[j]) {
				return out.String()
			}
			j++
		default:
			if !emit("- ", want[i]) {
				return out.String()
			}
			i++
		}
	}
	return out.String()
}
