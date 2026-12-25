package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/db/migrations"
)

// The tables come from the baseline migrations, which are a pg_dump of what the
// Drizzle migrations made, so nothing here boots a database. Of the buzz migrations
// after the baseline only the DROP TABLE, CREATE INDEX and DROP INDEX statements are
// read: a table one drops is not listed, and an index one creates or drops is, or is not,
// among the table's others. Anything else a later migration does to a table has to be
// read here too.
const (
	buzzSchemaFile = "sites/backend/db/migrations/buzz/00001_baseline.sql"
	botSchemaFile  = "sites/backend/db/migrations/bot/00001_baseline.sql"
)

type dbColumn struct {
	name, typ, def    string
	notNull, identity bool
}

type dbConstraint struct{ name, def string }

type dbTable struct {
	schema, name string
	line         int
	cols         []dbColumn
	constraints  []dbConstraint
	indexes      []dbIndex
}

type dbIndex struct {
	name, def string
	unique    bool
}

type dbEnum struct {
	schema, name string
	values       []string
}

type dbDomain struct{ schema, name, typ string }

// dbObjects is what a dump creates, in the order it creates it.
type dbObjects struct {
	tables  []*dbTable
	enums   []dbEnum
	domains []dbDomain
}

var (
	reCreateTable = regexp.MustCompile(`^CREATE TABLE (\S+) \(`)
	reCreateType  = regexp.MustCompile(`^CREATE TYPE (\S+) AS ENUM \((.*)\);$`)
	reDomain      = regexp.MustCompile(`^CREATE DOMAIN (\S+) AS (\S+)`)
	reAddConstr   = regexp.MustCompile(`^ALTER TABLE ONLY (\S+) ADD CONSTRAINT (\S+) (.*);$`)
	reDropIndex   = regexp.MustCompile(`^DROP INDEX (?:IF EXISTS )?(\S+);$`)
	reIdentity    = regexp.MustCompile(`^ALTER TABLE (\S+) ALTER COLUMN (\S+) ADD GENERATED`)
	reIndex       = regexp.MustCompile(`^CREATE (UNIQUE )?INDEX (?:IF NOT EXISTS )?(\S+) ON (\S+) USING (.*);$`)
	spaces        = regexp.MustCompile(`\s+`)
)

func unquote(s string) string { return strings.ReplaceAll(s, `"`, "") }

// splitName is "schema.name" as (schema, name). A bare name is in public, as
// Postgres resolves it, so a later migration need not qualify its names.
func splitName(qualified string) (string, string) {
	schema, name, ok := strings.Cut(unquote(qualified), ".")
	if !ok {
		return "public", schema
	}
	return schema, name
}

// tableKey is the byName key of a possibly unqualified table name.
func tableKey(raw string) string {
	schema, name := splitName(raw)
	return schema + "." + name
}

// parseDump reads the statements of a pg_dump --schema-only file that describe
// tables, their keys and indexes, enums and domains. Anything else is ignored.
func parseDump(sql string) dbObjects {
	var objs dbObjects
	byName := map[string]*dbTable{}
	var stmt []string
	start := 0
	for i, raw := range strings.Split(sql, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if len(stmt) == 0 {
			if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "--") {
				continue
			}
			start = i + 1
		}
		stmt = append(stmt, line)
		if !strings.HasSuffix(line, ";") {
			continue
		}
		objs.add(stmt, start, byName)
		stmt = stmt[:0]
	}
	return objs
}

func (o *dbObjects) add(stmt []string, line int, byName map[string]*dbTable) {
	flat := strings.TrimSpace(spaces.ReplaceAllString(strings.Join(stmt, " "), " "))
	switch {
	case reCreateTable.MatchString(flat):
		schema, name := splitName(reCreateTable.FindStringSubmatch(flat)[1])
		t := &dbTable{schema: schema, name: name, line: line}
		// A dump writes one column a line between the first line and `);`. A table
		// on one line has no columns that can be read.
		for _, body := range stmt[1:max(1, len(stmt)-1)] {
			body = strings.TrimSuffix(strings.TrimSpace(body), ",")
			if rest, ok := strings.CutPrefix(body, "CONSTRAINT "); ok {
				cname, def, _ := strings.Cut(rest, " ")
				t.constraints = append(t.constraints, dbConstraint{unquote(cname), def})
				continue
			}
			t.cols = append(t.cols, parseColumn(body))
		}
		o.tables = append(o.tables, t)
		byName[schema+"."+name] = t
	case reCreateType.MatchString(flat):
		m := reCreateType.FindStringSubmatch(flat)
		schema, name := splitName(m[1])
		var values []string
		for v := range strings.SplitSeq(m[2], ",") {
			values = append(values, strings.Trim(strings.TrimSpace(v), "'"))
		}
		o.enums = append(o.enums, dbEnum{schema, name, values})
	case reDomain.MatchString(flat):
		m := reDomain.FindStringSubmatch(flat)
		schema, name := splitName(m[1])
		o.domains = append(o.domains, dbDomain{schema, name, strings.TrimSuffix(m[2], ";")})
	case reAddConstr.MatchString(flat):
		m := reAddConstr.FindStringSubmatch(flat)
		if t := byName[tableKey(m[1])]; t != nil {
			t.constraints = append(t.constraints, dbConstraint{unquote(m[2]), m[3]})
		}
	case reIdentity.MatchString(flat):
		m := reIdentity.FindStringSubmatch(flat)
		if t := byName[tableKey(m[1])]; t != nil {
			for i := range t.cols {
				if t.cols[i].name == unquote(m[2]) {
					t.cols[i].identity = true
				}
			}
		}
	case reDropIndex.MatchString(flat):
		_, name := splitName(reDropIndex.FindStringSubmatch(flat)[1])
		for _, t := range o.tables {
			t.indexes = slices.DeleteFunc(t.indexes, func(i dbIndex) bool { return i.name == name })
		}
	case reIndex.MatchString(flat):
		m := reIndex.FindStringSubmatch(flat)
		if t := byName[tableKey(m[3])]; t != nil {
			t.indexes = append(t.indexes, dbIndex{unquote(m[2]), strings.TrimSuffix(flat, ";"), m[1] != ""})
		}
	}
}

// parseColumn reads `name type [DEFAULT expr] [NOT NULL]`.
func parseColumn(body string) dbColumn {
	name, rest, _ := strings.Cut(body, " ")
	c := dbColumn{name: unquote(name)}
	if r, ok := strings.CutSuffix(rest, " NOT NULL"); ok {
		c.notNull, rest = true, r
	}
	c.typ, c.def, _ = strings.Cut(rest, " DEFAULT ")
	return c
}

// keyColumns is the columns of each of the table's constraints of one kind,
// "PRIMARY KEY" or "UNIQUE".
func (t *dbTable) keyColumns(kind string) [][]string {
	var out [][]string
	for _, c := range t.constraints {
		if cols, ok := strings.CutPrefix(c.def, kind+" ("); ok {
			cols, _, _ = strings.Cut(cols, ")")
			out = append(out, strings.Split(unquote(strings.ReplaceAll(cols, ", ", ",")), ","))
		}
	}
	return out
}

var reForeign = regexp.MustCompile(`^FOREIGN KEY \((.+?)\) REFERENCES (\S+?)\((.+?)\)(.*)$`)

// buzzDetail is a table of the buzz database: the columns with `primary`,
// `notNull` and `default`, then the keys and indexes by their columns.
func (t *dbTable) buzzDetail(file string) string {
	pk := map[string]bool{}
	for _, cols := range t.keyColumns("PRIMARY KEY") {
		for _, c := range cols {
			pk[c] = true
		}
	}
	lines := []string{fmt.Sprintf("%s  (%s:%d)", t.name, file, t.line)}
	for _, c := range t.cols {
		var flags []string
		if pk[c.name] {
			flags = append(flags, "primary")
		}
		if c.notNull {
			flags = append(flags, "notNull")
		}
		if c.def != "" {
			flags = append(flags, "default")
		}
		line := "  " + c.name + "  " + strings.Replace(c.typ, "character varying", "varchar", 1)
		if len(flags) > 0 {
			line += "  " + strings.Join(flags, " ")
		}
		lines = append(lines, line)
	}
	for _, cols := range t.keyColumns("PRIMARY KEY") {
		lines = append(lines, "  PK ("+strings.Join(cols, ", ")+")")
	}
	for _, c := range t.constraints {
		if m := reForeign.FindStringSubmatch(c.def); m != nil {
			line := fmt.Sprintf("  FK (%s) -> %s(%s)", unquote(m[1]), strings.TrimPrefix(unquote(m[2]), "public."), unquote(m[3]))
			for _, rule := range []string{"DELETE", "UPDATE"} {
				if _, after, ok := strings.Cut(m[4], " ON "+rule+" "); ok {
					action, _, _ := strings.Cut(after, " ON ")
					if action = strings.ToLower(action); action != "no action" {
						line += " on" + rule[:1] + strings.ToLower(rule[1:]) + "=" + action
					}
				}
			}
			lines = append(lines, line)
		}
	}
	for _, cols := range t.keyColumns("UNIQUE") {
		lines = append(lines, "  UNIQUE ("+strings.Join(cols, ", ")+")")
	}
	for _, i := range t.indexes {
		_, after, _ := strings.Cut(i.def, " USING ")
		_, cols, _ := strings.Cut(after, " ")
		cols, _, _ = strings.Cut(cols, ") WHERE ")
		kind := "INDEX"
		if i.unique {
			kind = "UNIQUE INDEX"
		}
		lines = append(lines, fmt.Sprintf("  %s %s: %s", kind, i.name, unquote(strings.TrimSuffix(cols, ")")+")")))
	}
	for _, c := range t.constraints {
		if strings.HasPrefix(c.def, "CHECK ") {
			lines = append(lines, "  CHECK "+c.name)
		}
	}
	return strings.Join(lines, "\n")
}

// botDetail is a table of another schema, the way PGlite's catalogs described
// it: each column with its type, `notNull`, `default <expr>` and `identity`,
// then each constraint and each index that no constraint made.
func (t *dbTable) botDetail() string {
	lines := []string{fmt.Sprintf("table %s.%s", t.schema, t.name)}
	for _, c := range t.cols {
		var flags []string
		if c.notNull {
			flags = append(flags, "notNull")
		}
		if c.def != "" {
			flags = append(flags, "default "+c.def)
		}
		if c.identity {
			flags = append(flags, "identity")
		}
		line := "  " + c.name + "  " + c.typ
		if len(flags) > 0 {
			line += "  " + strings.Join(flags, " ")
		}
		lines = append(lines, line)
	}
	// By kind (check, foreign key, primary key, unique), then name: the order
	// of `ORDER BY contype, conname`.
	kindOrder := func(def string) int {
		switch {
		case strings.HasPrefix(def, "CHECK "):
			return 0
		case strings.HasPrefix(def, "FOREIGN KEY "):
			return 1
		case strings.HasPrefix(def, "PRIMARY KEY "):
			return 2
		}
		return 3
	}
	cs := slices.Clone(t.constraints)
	slices.SortStableFunc(cs, func(a, b dbConstraint) int {
		if d := kindOrder(a.def) - kindOrder(b.def); d != 0 {
			return d
		}
		return strings.Compare(a.name, b.name)
	})
	for _, c := range cs {
		lines = append(lines, "  CONSTRAINT "+c.name+": "+c.def)
	}
	for _, i := range t.indexes {
		lines = append(lines, "  "+i.def)
	}
	return strings.Join(lines, "\n")
}

// reDropTable is a DROP TABLE statement at the start of a line, up to its `;`.
var reDropTable = regexp.MustCompile(`(?im)^[ 	]*DROP TABLE (?:IF EXISTS )?([^;]+);`)

// laterBuzzUps is the path and the Up section of each buzz migration after the
// baseline, in version order. A Down section is not part of what a migration does.
// An Up section starts its file, so its line numbers are the file's.
func (r repo) laterBuzzUps() (files, ups []string, err error) {
	dir := strings.Split(path.Dir(buzzSchemaFile), "/")
	for _, name := range r.list(dir...) {
		if !strings.HasSuffix(name, ".sql") || name == path.Base(buzzSchemaFile) {
			continue
		}
		text, err := r.read(append(slices.Clone(dir), name)...)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, path.Dir(buzzSchemaFile)+"/"+name)
		ups = append(ups, migrations.Up(text))
	}
	return files, ups, nil
}

// droppedBuzzTables is the tables, as "schema.name", that the given Up sections of the
// buzz migrations after the baseline drop. A commented line drops nothing.
func droppedBuzzTables(ups []string) []string {
	var dropped []string
	for _, up := range ups {
		for _, m := range reDropTable.FindAllStringSubmatch(up, -1) {
			list := strings.Fields(m[1])
			if n := len(list); n > 0 && (strings.EqualFold(list[n-1], "CASCADE") || strings.EqualFold(list[n-1], "RESTRICT")) {
				list = list[:n-1]
			}
			for table := range strings.SplitSeq(strings.Join(list, " "), ",") {
				table = unquote(strings.TrimSpace(table))
				if !strings.Contains(table, ".") {
					table = "public." + table
				}
				dropped = append(dropped, table)
			}
		}
	}
	return dropped
}

// tables is the buzz database's tables, then the bot's tables, enums and
// domains, from the baseline migrations and the buzz migrations after it.
func (r repo) tables() ([]entry, error) {
	var out []entry
	buzz, err := r.read(strings.Split(buzzSchemaFile, "/")...)
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}
	files, ups, err := r.laterBuzzUps()
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}
	dropped := droppedBuzzTables(ups)
	// The later files follow the baseline, so a CREATE INDEX of a later file joins
	// its table's indexes. The baseline's line numbers are its own; a table a later
	// file creates has that many lines to take off, and is in that file.
	texts := append([]string{buzz}, ups...)
	for _, t := range parseDump(strings.Join(texts, "\n")).tables {
		if slices.Contains(dropped, t.schema+"."+t.name) {
			continue
		}
		file := buzzSchemaFile
		for i, text := range texts[:len(ups)] {
			lines := strings.Count(text, "\n") + 1
			if t.line <= lines {
				break
			}
			t.line -= lines
			file = files[i]
		}
		out = append(out, entry{t.name, t.name, t.buzzDetail(file)})
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.name, b.name) })

	bot, err := r.read(strings.Split(botSchemaFile, "/")...)
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}
	objs := parseDump(bot)
	var botEntries []entry
	add := func(name, detail string) {
		first, _, _ := strings.Cut(detail, "\n")
		botEntries = append(botEntries, entry{name, first, detail})
	}
	for _, t := range objs.tables {
		add(t.schema+"."+t.name, t.botDetail())
	}
	for _, e := range objs.enums {
		add(e.schema+"."+e.name, fmt.Sprintf("enum %s.%s: %s", e.schema, e.name, strings.Join(e.values, ", ")))
	}
	for _, d := range objs.domains {
		add(d.schema+"."+d.name, fmt.Sprintf("domain %s.%s: %s", d.schema, d.name, d.typ))
	}
	slices.SortStableFunc(botEntries, func(a, b entry) int {
		sa, _, _ := strings.Cut(a.name, ".")
		sb, _, _ := strings.Cut(b.name, ".")
		return strings.Compare(sa, sb)
	})
	return append(out, botEntries...), nil
}
