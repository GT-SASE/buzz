// ports: tests/mcp/mcp-introspection.test.ts and the `find` tests in it
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
)

// thisRepo is the checkout the tests run in.
func thisRepo(t *testing.T) repo {
	t.Helper()
	root, err := findRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	return repo{root}
}

func detail(t *testing.T, entries []entry, name string) string {
	t.Helper()
	for _, e := range entries {
		if e.name == name {
			return e.detail
		}
	}
	t.Fatalf("no entry %q", name)
	return ""
}

const sampleDump = `--
-- A dump, as buzzctl writes it.
--

CREATE SCHEMA discord_bot;

CREATE DOMAIN discord_bot.discord_id AS text
	CONSTRAINT discord_id_check CHECK ((VALUE ~ '^[0-9]+$'::text));

CREATE TYPE discord_bot.state AS ENUM (
    'open',
    'done'
);

CREATE TABLE public.buzz_thing (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "ownerId" character varying(255) NOT NULL,
    note text,
    CONSTRAINT buzz_thing_note_check CHECK ((length(note) < 10))
);

CREATE TABLE discord_bot.rows (
    id bigint NOT NULL,
    state discord_bot.state DEFAULT 'open'::discord_bot.state NOT NULL
);

ALTER TABLE discord_bot.rows ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME discord_bot.rows_id_seq
    START WITH 1
);

ALTER TABLE ONLY public.buzz_thing
    ADD CONSTRAINT buzz_thing_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.buzz_thing
    ADD CONSTRAINT buzz_thing_owner_fk FOREIGN KEY ("ownerId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.buzz_thing
    ADD CONSTRAINT buzz_thing_unique UNIQUE ("ownerId", note);

ALTER TABLE ONLY discord_bot.rows
    ADD CONSTRAINT rows_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX buzz_thing_owner_idx ON public.buzz_thing USING btree ("ownerId", id DESC);

CREATE INDEX buzz_thing_note_idx ON public.buzz_thing USING btree (note) WHERE (note IS NOT NULL);

CREATE INDEX rows_state_idx ON discord_bot.rows USING btree (state);
`

func TestParseDump(t *testing.T) {
	t.Parallel()
	objs := parseDump(sampleDump)
	if len(objs.tables) != 2 || len(objs.enums) != 1 || len(objs.domains) != 1 {
		t.Fatalf("tables %d, enums %d, domains %d", len(objs.tables), len(objs.enums), len(objs.domains))
	}
	buzz := objs.tables[0].buzzDetail("db/migrations/buzz/00001_baseline.sql")
	for _, want := range []string{
		"buzz_thing  (db/migrations/buzz/00001_baseline.sql:",
		"\n  id  varchar(255)  primary notNull default\n",
		"\n  ownerId  varchar(255)  notNull\n",
		"\n  note  text\n",
		"\n  PK (id)\n",
		"\n  FK (ownerId) -> buzz_user(id) onDelete=cascade\n",
		"\n  UNIQUE (ownerId, note)\n",
		"\n  UNIQUE INDEX buzz_thing_owner_idx: (ownerId, id DESC)\n",
		"\n  INDEX buzz_thing_note_idx: (note)\n",
		"\n  CHECK buzz_thing_note_check",
	} {
		if !strings.Contains(buzz+"\n", want) {
			t.Errorf("buzz detail lacks %q:\n%s", want, buzz)
		}
	}
	bot := objs.tables[1].botDetail()
	for _, want := range []string{
		"table discord_bot.rows\n",
		"\n  id  bigint  notNull identity\n",
		"\n  state  discord_bot.state  notNull default 'open'::discord_bot.state\n",
		"\n  CONSTRAINT rows_pkey: PRIMARY KEY (id)\n",
		"\n  CREATE INDEX rows_state_idx ON discord_bot.rows USING btree (state)",
	} {
		if !strings.Contains(bot+"\n", want) {
			t.Errorf("bot detail lacks %q:\n%s", want, bot)
		}
	}
	if e := objs.enums[0]; e.schema != "discord_bot" || e.name != "state" || strings.Join(e.values, ",") != "open,done" {
		t.Errorf("enum = %+v", e)
	}
	if d := objs.domains[0]; d.schema != "discord_bot" || d.name != "discord_id" || d.typ != "text" {
		t.Errorf("domain = %+v", d)
	}
}

// A table hit names its file from the repo root, as every other kind does, so
// the path can be opened as given and the line is the table's CREATE.
func TestATableNamesItsFileFromTheRepoRoot(t *testing.T) {
	t.Parallel()
	r := thisRepo(t)
	tables, err := r.tables()
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(detail(t, tables, "buzz_page"), "\n")
	m := regexp.MustCompile(`^buzz_page {2}\((sites/backend/db/migrations/buzz/00001_baseline.sql):(\d+)\)$`).FindStringSubmatch(first)
	if m == nil {
		t.Fatalf("first line = %q", first)
	}
	text, err := r.read(strings.Split(m[1], "/")...)
	if err != nil {
		t.Fatalf("the named file cannot be opened from the root: %v", err)
	}
	n, _ := strconv.Atoi(m[2])
	lines := strings.Split(text, "\n")
	if n < 1 || n > len(lines) || !strings.HasPrefix(lines[n-1], "CREATE TABLE public.buzz_page ") {
		t.Errorf("line %d of %s is not the table's CREATE", n, m[1])
	}
}

func TestTablesDescribeThePageTableAndTheBotsTables(t *testing.T) {
	t.Parallel()
	tables, err := thisRepo(t).tables()
	if err != nil {
		t.Fatal(err)
	}
	page := detail(t, tables, "buzz_page")
	if !regexp.MustCompile(`\n {2}slug {2}varchar\(60\)`).MatchString(page) {
		t.Errorf("the page table has no slug column:\n%s", page)
	}
	if !strings.Contains(detail(t, tables, "buzz_page_version"), "FK (pageId) -> buzz_page(id)") {
		t.Errorf("no foreign key on page versions:\n%s", detail(t, tables, "buzz_page_version"))
	}
	events := detail(t, tables, "discord_bot.events")
	for _, want := range []string{
		"table discord_bot.events\n",
		"\n  guild_id  discord_bot.discord_id  notNull",
		"\n  status  discord_bot.event_status  notNull default 'active'",
	} {
		if !strings.Contains(events, want) {
			t.Errorf("events lacks %q:\n%s", want, events)
		}
	}
	for _, name := range []string{"events", "tasks", "event_steps", "row_versions"} {
		if !strings.HasPrefix(detail(t, tables, "discord_bot."+name), "table discord_bot."+name+"\n") {
			t.Errorf("%s is not described as a table", name)
		}
	}
	// A later migration's column, an enum's values in sort order, a domain, a primary key.
	if !strings.Contains(detail(t, tables, "discord_bot.event_steps"), "not_needed_at  timestamp with time zone") {
		t.Error("event_steps lacks not_needed_at")
	}
	if !regexp.MustCompile(`^enum discord_bot\.event_step_kind: .*engage_picture, budget_approved, slides`).MatchString(detail(t, tables, "discord_bot.event_step_kind")) {
		t.Errorf("event_step_kind = %q", detail(t, tables, "discord_bot.event_step_kind"))
	}
	if got := detail(t, tables, "discord_bot.discord_id"); got != "domain discord_bot.discord_id: text" {
		t.Errorf("discord_id = %q", got)
	}
	if !strings.Contains(detail(t, tables, "discord_bot.event_steps"), "CONSTRAINT event_steps_pkey: PRIMARY KEY (event_id, kind)") {
		t.Error("event_steps has no primary key line")
	}
	// The database holds no functions or triggers of the bot's; the writes are Go.
	for _, e := range tables {
		if strings.HasPrefix(e.detail, "function ") {
			t.Errorf("%s is a function", e.name)
		}
	}
}

// Every table in the dumps is listed, with those a later buzz migration creates and
// less those one drops: the count here is the migrated databases', not a hand count.
func TestTablesListsEveryTableOfBothDumps(t *testing.T) {
	t.Parallel()
	r := thisRepo(t)
	tables, err := r.tables()
	if err != nil {
		t.Fatal(err)
	}
	buzz, _ := r.read("sites", "backend", "db", "migrations", "buzz", "00001_baseline.sql")
	bot, _ := r.read("sites", "backend", "db", "migrations", "bot", "00001_baseline.sql")
	later := 0
	for _, name := range r.list("sites", "backend", "db", "migrations", "buzz") {
		if name != "00001_baseline.sql" {
			text, _ := r.read("sites", "backend", "db", "migrations", "buzz", name)
			up, _, _ := strings.Cut(text, "\n-- +goose Down")
			later += strings.Count(up, "\nCREATE TABLE ") - strings.Count(up, "\nDROP TABLE ")
		}
	}
	want := strings.Count(buzz, "\nCREATE TABLE ") + later + strings.Count(bot, "\nCREATE TABLE ") +
		strings.Count(bot, "\nCREATE TYPE ") + strings.Count(bot, "\nCREATE DOMAIN ")
	if len(tables) != want {
		t.Errorf("%d entries, want %d", len(tables), want)
	}
	if slices.ContainsFunc(tables, func(e entry) bool { return e.name == "buzz_parity_diff" }) {
		t.Error("buzz_parity_diff is listed, though migration 00002 drops it")
	}
}

// A table that a later buzz migration drops is not listed, and the tables that stay
// still point at the baseline's lines. Only the Up section drops: a Down section, a
// comment and a table of another schema do nothing.
func TestTablesLeaveOutWhatALaterMigrationDrops(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(file, body string) {
		t.Helper()
		full := filepath.Join(root, "sites", "backend", "db", "migrations", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("buzz/00001_baseline.sql", strings.Join([]string{
		"-- +goose Up",
		"CREATE TABLE public.buzz_kept (", "    id text NOT NULL", ");",
		"CREATE TABLE public.buzz_gone (", "    id text NOT NULL", ");",
		"CREATE TABLE public.buzz_gone_too (", "    id text NOT NULL", ");",
		"CREATE TABLE public.buzz_commented (", "    id text NOT NULL", ");",
		"CREATE TABLE public.buzz_down (", "    id text NOT NULL", ");",
		"",
	}, "\n"))
	write("buzz/00002_drop.sql", strings.Join([]string{
		"-- +goose Up",
		"-- DROP TABLE public.buzz_commented;",
		"DROP TABLE public.buzz_gone;",
		"DROP TABLE IF EXISTS buzz_gone_too, public.buzz_missing CASCADE;",
		"",
		"-- +goose Down",
		"DROP TABLE public.buzz_down;",
		"",
	}, "\n"))
	write("buzz/00003_new.sql", strings.Join([]string{
		"-- +goose Up",
		"CREATE TABLE public.buzz_new (", "    id text NOT NULL", ");",
		"",
		"-- +goose Down",
		"DROP TABLE public.buzz_new;",
		"",
	}, "\n"))
	write("bot/00001_baseline.sql", "CREATE TABLE discord_bot.buzz_gone (\n    id bigint NOT NULL\n);\n")

	tables, err := repo{root}.tables()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range tables {
		names = append(names, e.name)
	}
	if want := "buzz_commented buzz_down buzz_kept buzz_new discord_bot.buzz_gone"; strings.Join(names, " ") != want {
		t.Errorf("tables = %v, want %s", names, want)
	}
	if got := detail(t, tables, "buzz_kept"); !strings.HasPrefix(got, "buzz_kept  (sites/backend/db/migrations/buzz/00001_baseline.sql:2)\n") {
		t.Errorf("buzz_kept points at %q, want the baseline's line 2", got)
	}
	if got := detail(t, tables, "buzz_new"); !strings.HasPrefix(got, "buzz_new  (sites/backend/db/migrations/buzz/00003_new.sql:2)\n") {
		t.Errorf("buzz_new points at %q, want line 2 of the file that creates it", got)
	}
}

// An index that a later buzz migration creates is listed with the table's others,
// in the form the baseline writes them, and one it drops is not; one in a Down
// section, or on a table the baseline does not have, is not listed. Names a
// migration leaves unqualified are in public. The baseline's
// own lines stay where they were.
func TestTablesListAnIndexALaterMigrationCreates(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(file, body string) {
		t.Helper()
		full := filepath.Join(root, "sites", "backend", "db", "migrations", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("buzz/00001_baseline.sql", strings.Join([]string{
		"-- +goose Up",
		"CREATE TABLE public.buzz_kept (", "    id text NOT NULL,", "    owner text NOT NULL", ");",
		"CREATE INDEX buzz_kept_old_idx ON public.buzz_kept USING btree (id);",
		"CREATE INDEX buzz_kept_replaced_idx ON public.buzz_kept USING btree (id);",
		"CREATE INDEX buzz_kept_bare_dropped_idx ON public.buzz_kept USING btree (owner);",
		"",
	}, "\n"))
	write("buzz/00002_index.sql", strings.Join([]string{
		"-- +goose Up",
		"-- CREATE INDEX buzz_kept_commented_idx ON public.buzz_kept USING btree (id);",
		"CREATE INDEX IF NOT EXISTS buzz_kept_owner_idx ON public.buzz_kept USING btree (owner);",
		"CREATE INDEX buzz_nowhere_idx ON public.buzz_nowhere USING btree (id);",
		"DROP INDEX IF EXISTS public.buzz_kept_replaced_idx;",
		"CREATE INDEX buzz_kept_bare_idx ON buzz_kept USING btree (owner);",
		"DROP INDEX buzz_kept_bare_dropped_idx;",
		"",
		"-- +goose Down",
		"CREATE INDEX buzz_kept_down_idx ON public.buzz_kept USING btree (id);",
		"",
	}, "\n"))
	write("bot/00001_baseline.sql", "CREATE TABLE discord_bot.buzz_other (\n    id bigint NOT NULL\n);\n")

	tables, err := repo{root}.tables()
	if err != nil {
		t.Fatal(err)
	}
	got := detail(t, tables, "buzz_kept")
	for _, want := range []string{"buzz_kept_old_idx", "buzz_kept_owner_idx", "buzz_kept_bare_idx"} {
		if !strings.Contains(got, want) {
			t.Errorf("buzz_kept does not list %s:\n%s", want, got)
		}
	}
	for _, not := range []string{"buzz_kept_commented_idx", "buzz_kept_down_idx", "buzz_nowhere_idx", "buzz_kept_replaced_idx", "buzz_kept_bare_dropped_idx"} {
		if strings.Contains(got, not) {
			t.Errorf("buzz_kept lists %s:\n%s", not, got)
		}
	}
	if !strings.HasPrefix(got, "buzz_kept  (sites/backend/db/migrations/buzz/00001_baseline.sql:2)\n") {
		t.Errorf("buzz_kept points at %q, want the baseline's line 2", got)
	}
}

// The repo's own: the index of migration 00003 is listed, and the ledger's one it
// replaces is not.
func TestTablesListTheIndexOfMigration00003(t *testing.T) {
	t.Parallel()
	tables, err := thisRepo(t).tables()
	if err != nil {
		t.Fatal(err)
	}
	got := detail(t, tables, "buzz_points_ledger")
	if !strings.Contains(got, "buzz_points_ledger_event_cover_idx") || strings.Contains(got, "buzz_points_ledger_event_idx") {
		t.Errorf("buzz_points_ledger lists the replaced index or not the new one:\n%s", got)
	}
}

func TestRpcsAreTheContractsMethodsWithTheirAccess(t *testing.T) {
	t.Parallel()
	rpcs := thisRepo(t).rpcs()
	byName := map[string]entry{}
	for _, e := range rpcs {
		byName[e.name] = e
	}
	for name, level := range map[string]string{
		"auth.whoami":      "MEMBER",
		"audit.log":        "OFFICER",
		"chapter.overview": "OFFICER",
		"page.create":      "OFFICER",
		"member.setRole":   "SUPER_ADMIN",
	} {
		e, ok := byName[name]
		if !ok {
			t.Errorf("%s is not listed", name)
			continue
		}
		if e.line != name+"  "+level {
			t.Errorf("%s line = %q, want level %s", name, e.line, level)
		}
		if !regexp.MustCompile(`^` + regexp.QuoteMeta(name) + `  ` + level + `  packages/contract/proto/buzz/v1/\w+\.proto:\d+$`).MatchString(e.detail) {
			t.Errorf("%s detail = %q", name, e.detail)
		}
	}
	// The method named in the detail is the one on that line of the proto.
	text, _ := thisRepo(t).read("packages", "contract", "proto", "buzz", "v1", "audit.proto")
	line := strings.Split(text, "\n")
	var n int
	for _, c := range byName["audit.log"].detail[strings.LastIndex(byName["audit.log"].detail, ":")+1:] {
		n = n*10 + int(c-'0')
	}
	if !strings.Contains(line[n-1], "rpc Log(") {
		t.Errorf("line %d of audit.proto is %q", n, line[n-1])
	}
	// Sorted, and one entry per method.
	for i := 1; i < len(rpcs); i++ {
		if rpcs[i-1].name >= rpcs[i].name {
			t.Errorf("%s is out of order before %s", rpcs[i-1].name, rpcs[i].name)
		}
	}
}

func TestRoutesStripGroupsAndSlots(t *testing.T) {
	t.Parallel()
	routes, err := thisRepo(t).routes()
	if err != nil {
		t.Fatal(err)
	}
	if got := detail(t, routes, "/portal/admin/pages"); !strings.HasPrefix(got, "/portal/admin/pages  portal admin  sites/web/src/app/") {
		t.Errorf("pages = %q", got)
	}
	if got := detail(t, routes, "/[slug]"); !strings.Contains(got, "  marketing  ") {
		t.Errorf("slug = %q", got)
	}
	for _, e := range routes {
		if strings.ContainsAny(e.name, "()@") {
			t.Errorf("%s keeps a group or slot", e.name)
		}
	}
	for url, tag := range map[string]string{
		"/api": "api", "/api/health": "api", "/portal": "portal member", "/portal/admin": "portal admin",
		"/portal/administration": "portal member", "/about": "marketing", "/": "marketing",
	} {
		if got := routeTag(url); got != tag {
			t.Errorf("routeTag(%q) = %q, want %q", url, got, tag)
		}
	}
}

func TestMigrationsListBothSets(t *testing.T) {
	t.Parallel()
	r := thisRepo(t)
	out, err := r.find("00001_baseline.sql", "migration", 1)
	if err != nil || out != "sites/backend/db/migrations/buzz/00001_baseline.sql" {
		t.Errorf("buzz baseline: %q, %v", out, err)
	}
	out, err = r.find("bot/00001_baseline.sql", "migration", 1)
	if err != nil || out != "sites/backend/db/migrations/bot/00001_baseline.sql" {
		t.Errorf("bot baseline: %q, %v", out, err)
	}
}

func TestCommandsComeFromTheBotsRegistry(t *testing.T) {
	t.Parallel()
	cmds, err := commands()
	if err != nil {
		t.Fatal(err)
	}
	if got := detail(t, cmds, "/ping"); got != "/ping  Check that the bot is responding" {
		t.Errorf("ping = %q", got)
	}
	if len(cmds) < 4 {
		t.Errorf("%d commands", len(cmds))
	}
}

func TestDescribeCommand(t *testing.T) {
	t.Parallel()
	got := describeCommand(handlers.CommandDefinition{
		Name: "event", Description: "Manage events", DefaultMemberPermissions: "8192",
		Options: []handlers.CommandOption{
			{Type: 1, Name: "create", Description: "Add one", Options: []handlers.CommandOption{
				{Type: 3, Name: "name", Description: "What it is called", Required: true},
				{Type: 4, Name: "seats"},
			}},
			{Type: 2, Name: "step"},
			{Type: 99, Name: "odd"},
		},
	})
	want := strings.Join([]string{
		"/event  Manage events",
		"  default_member_permissions: 8192",
		"  create  (subcommand)  Add one",
		"    name: string  required  What it is called",
		"    seats: integer",
		"  step  (subcommand group)",
		"  odd: type 99",
	}, "\n")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFindPagesFiftyAtATime(t *testing.T) {
	t.Parallel()
	r := thisRepo(t)
	counts, err := r.find("", "", 1)
	if err != nil || !regexp.MustCompile(`^rpc \d+  table \d+  route \d+  cmd \d+  migration \d+$`).MatchString(counts) {
		t.Fatalf("counts = %q, %v", counts, err)
	}
	// The rpc methods are the kind with more than a page, however many route folders the web app has.
	first, _ := r.find("", "rpc", 1)
	lines := strings.Split(first, "\n")
	if len(lines) != 51 || lines[50] != "more: page=2" || !regexp.MustCompile(`^\w+\.\w+ {2}[A-Z_]+$`).MatchString(lines[0]) {
		t.Errorf("first page: %d lines, first %q, last %q", len(lines), lines[0], lines[len(lines)-1])
	}
	if out, _ := r.find("", "rpc", 99); !strings.HasPrefix(out, "no page 99") {
		t.Errorf("page 99 = %q", out)
	}
	var total int
	for _, part := range strings.Split(counts, "  ") {
		if rest, ok := strings.CutPrefix(part, "rpc "); ok {
			_, _ = fmt.Sscanf(rest, "%d", &total)
		}
	}
	if out, _ := r.find("", "rpc", (total+49)/50); strings.Contains(out, "more:") {
		t.Errorf("the last page has a footer: %q", out)
	}
}

func TestFindGroupsHitsByKindAndReportsNone(t *testing.T) {
	t.Parallel()
	r := thisRepo(t)
	out, _ := r.find("page", "", 1)
	if !strings.HasPrefix(out, "rpc:\npage.") || !strings.Contains(out, "\ntable:\nbuzz_page") || !strings.Contains(out, "\nroute:\n") {
		t.Errorf("grouped = %q", out)
	}
	if out, _ := r.find("zzz-none", "route", 1); out != "no match" {
		t.Errorf("none = %q", out)
	}
	if out, _ := r.find("  Audit.LOG ", "rpc", 1); !strings.HasPrefix(out, "audit.log  OFFICER  ") {
		t.Errorf("a trimmed, case-folded exact name gives its detail: %q", out)
	}
	if out, err := r.find("", "nonsense", 1); err == nil {
		t.Errorf("an unknown kind: %q", out)
	}
}

// A table written on one line has no columns to read, and is no reason to stop.
func TestParseDumpSurvivesATableOnOneLine(t *testing.T) {
	t.Parallel()
	objs := parseDump(strings.Join([]string{
		"CREATE TABLE public.one_line (id text);",
		"CREATE TABLE public.empty (",
		");",
		"CREATE TABLE public.two (",
		"    id text NOT NULL",
		");",
	}, "\n"))
	if len(objs.tables) != 3 || len(objs.tables[0].cols) != 0 || len(objs.tables[1].cols) != 0 || len(objs.tables[2].cols) != 1 {
		t.Errorf("tables = %+v", objs.tables)
	}
}
