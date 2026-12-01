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

	// createTable("page_version", ...) in packages/db/src/schema.ts, and where a
	// column of it ends: at the next column, or at the end of the table.
	tableDef   = regexp.MustCompile(`createTable\(\s*"(\w+)"`)
	nextColumn = regexp.MustCompile(`\n {2,4}(?:\w+:|\}\))`)
)

// onUpdateTables are the tables whose Drizzle "updatedAt" has $onUpdate. Not
// every updatedAt does (buzz_page_version's is set by hand), and the migrations, which
// says nothing of it, cannot tell them apart.
func onUpdateTables(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("../../../../packages/db/src/schema.ts")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	defs := tableDef.FindAllStringSubmatchIndex(src, -1)
	tables := map[string]bool{}
	for i, d := range defs {
		end := len(src)
		if i+1 < len(defs) {
			end = defs[i+1][0]
		}
		_, col, ok := strings.Cut(src[d[1]:end], "updatedAt:")
		if !ok {
			continue
		}
		if loc := nextColumn.FindStringIndex(col); loc != nil {
			col = col[:loc[0]]
		}
		if strings.Contains(col, "$onUpdate") {
			tables["buzz_"+src[d[2]:d[3]]] = true
		}
	}
	if len(tables) < 5 {
		t.Fatalf("found $onUpdate on %d tables of schema.ts: the check reads nothing", len(tables))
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

// Drizzle's $onUpdate puts the time in "updatedAt" on every UPDATE, and on an
// INSERT too when the column has no default of its own. It has no SQL form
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
						t.Errorf("%s: %s inserts into %s without \"updatedAt\", which Drizzle fills", f, name, m[1])
					}
				}
			}
		}
	}
	if updates == 0 || inserts == 0 {
		t.Fatalf("found %d UPDATEs and %d INSERTs of tables with an updatedAt column: the check reads nothing", updates, inserts)
	}
}
