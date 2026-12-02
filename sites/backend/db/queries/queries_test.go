package queries_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
)

var (
	comment = regexp.MustCompile(`(?m)--.*$`)
	// UPDATE <table> SET ..., and INSERT INTO <table> ... ON CONFLICT ... DO UPDATE SET ....
	update = regexp.MustCompile(`(?is)\bUPDATE\s+(\w+)\s+SET\b(.*)`)
	upsert = regexp.MustCompile(`(?is)\bINSERT\s+INTO\s+(\w+)\b.*?\bDO\s+UPDATE\s+SET\b(.*)`)
	// "updatedAt" = now(), or = $n where the query is given one clock reading.
	stamp = regexp.MustCompile(`(?i)"updatedAt"\s*=\s*(now\(\)|\$\d+)`)
	where = regexp.MustCompile(`(?i)\bWHERE\b`)
	// INSERT INTO <table> (<columns>).
	insert = regexp.MustCompile(`(?is)\bINSERT\s+INTO\s+(\w+)\s*\((.*?)\)\s*(?:VALUES|SELECT)\b`)

	// CREATE TABLE public.<table> (, in the buzz migrations.
	createTable = regexp.MustCompile(`CREATE TABLE public\.(\w+) \(`)
)

// handStamped are the tables with an "updatedAt" column that the writes do not
// keep on every UPDATE: buzz_page_version's is set by hand, and the others only
// have the default of the column. Every other table with the column is stamped
// by each UPDATE, as the TypeScript ORM stamped it (Drizzle's $onUpdate).
var handStamped = map[string]bool{
	"buzz_board_photo":             true,
	"buzz_leaderboard_preference":  true,
	"buzz_member_profile":          true,
	"buzz_notification_preference": true,
	"buzz_page_version":            true,
}

// onUpdateTables are the tables whose "updatedAt" every write keeps: each buzz
// table of the migrations that has the column, except handStamped.
func onUpdateTables(t *testing.T) map[string]bool {
	t.Helper()
	tables := map[string]bool{}
	for _, m := range createTable.FindAllStringSubmatch(migrations.BuzzSQL, -1) {
		if updatedAtOf(m[1]) != "" && !handStamped[m[1]] {
			tables[m[1]] = true
		}
	}
	for table := range handStamped {
		if updatedAtOf(table) == "" {
			t.Errorf("%s is exempt from the \"updatedAt\" check but has no such column: drop it from handStamped", table)
		}
	}
	if len(tables) < 5 {
		t.Fatalf("found \"updatedAt\" kept on %d tables of the buzz migrations: the check reads nothing", len(tables))
	}
	return tables
}

// updatedAtOf is the line of "updatedAt" in the table of the buzz migrations, or "" when
// the table has none.
func updatedAtOf(table string) string {
	_, rest, ok := strings.Cut(migrations.BuzzSQL, "CREATE TABLE public."+table+" (")
	if !ok {
		return ""
	}
	def, _, _ := strings.Cut(rest, "\n);")
	for _, line := range strings.Split(def, "\n") {
		if strings.Contains(line, `"updatedAt"`) {
			return line
		}
	}
	return ""
}

// The TypeScript ORM's $onUpdate put the time in "updatedAt" on every UPDATE, and
// on an INSERT too when the column has no default of its own. It has no SQL form
// without a trigger, which the house rules forbid. A writer in Go would leave
// the column stale or empty, so every UPDATE of a table whose column has it
// sets the column, and so does every INSERT where the column can be NULL.
func TestEveryUpdateSetsUpdatedAt(t *testing.T) {
	onUpdate := onUpdateTables(t)
	queries := os.DirFS("buzz")
	files, err := fs.Glob(queries, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no query files: %v", err)
	}
	updates, inserts := 0, 0
	for _, f := range files {
		b, err := fs.ReadFile(queries, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range strings.Split(string(b), "-- name: ")[1:] {
			name, body, _ := strings.Cut(q, "\n")
			name, _, _ = strings.Cut(name, " ")
			body = comment.ReplaceAllString(body, "")
			for _, re := range []*regexp.Regexp{update, upsert} {
				m := re.FindStringSubmatch(body)
				if m == nil || !onUpdate[m[1]] || updatedAtOf(m[1]) == "" {
					continue
				}
				updates++
				// Only the SET list counts: a WHERE on the column sets nothing.
				if !stamp.MatchString(where.Split(m[2], 2)[0]) {
					t.Errorf("%s: %s updates %s without setting \"updatedAt\"", f, name, m[1])
				}
			}
			// A column that is NOT NULL has a default of its own (now()).
			if m := insert.FindStringSubmatch(body); m != nil && onUpdate[m[1]] {
				if line := updatedAtOf(m[1]); line != "" && !strings.Contains(line, "NOT NULL") {
					inserts++
					if !strings.Contains(m[2], `"updatedAt"`) {
						t.Errorf("%s: %s inserts into %s without \"updatedAt\", which the TypeScript ORM filled", f, name, m[1])
					}
				}
			}
		}
	}
	if updates == 0 || inserts == 0 {
		t.Fatalf("found %d UPDATEs and %d INSERTs of tables with an updatedAt column: the check reads nothing", updates, inserts)
	}
}
