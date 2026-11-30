// ports: tests/mcp/mcp-guard.test.ts (guardTestDatabase, bot check tasks, failureLines)
package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const prod = "postgresql://u@localhost:5432/prod"

func guard(url, repoEnv string) string {
	return guardTestDatabase(map[string]string{"TEST_DATABASE_URL": url}, repoEnv, "TEST_DATABASE_URL")
}

func TestGuardTestDatabase(t *testing.T) {
	t.Parallel()
	if guardTestDatabase(map[string]string{}, "", "TEST_DATABASE_URL") == "" {
		t.Error("a missing TEST_DATABASE_URL was accepted")
	}
	for name, url := range map[string]string{
		"neon.tech":        "postgresql://u@localhost/x?host=a.neon.tech",
		"a non-local host": "postgresql://u@db.example.com:5432/x",
		"not a URL":        "just some text",
		"two hosts":        "postgresql://u@localhost,db.example.com:5432/x",
		"a fallback host":  "postgresql://u@localhost:5544,127.0.0.1:5545,db.example.com/x",
		"another scheme":   "mysql://u@localhost:3306/x",
		// A string the review found: a scheme of its own, and a host in a value that has a space.
		"a key/value string behind a scheme": "x://localhost/?a=b host=db.example.com",
		"a host in the fragment":             "postgresql://u@localhost/x#?host=db.example.com",
		"a fragment":                         "postgresql://u@localhost/x#frag",
		"a key/value string":                 "host=db.example.com dbname=x",
		// Go lowercases a scheme and pgconn does not: these are key/value strings to pgconn.
		"an upper case scheme":      "POSTGRES://db.example.com/?a=b host=localhost",
		"a capitalised scheme":      "Postgresql://u@db.example.com/x?a=b host=localhost",
		"an upper case local URL":   "POSTGRESQL://u@localhost:5544/x",
		"a tab":                     "postgresql://u@localhost:5544/x?a=b\thost=db.example.com",
		"a line break":              "postgresql://u@localhost:5544/x?a=b\nhost=db.example.com",
		"a space before the scheme": "x postgresql://u@localhost:5544/x",
		"a second host that is far": "postgresql://u@localhost:5544,db.example.com:5432/x",
		"a bracketed far host":      "postgresql://u@[2001:db8::1]:5432/x",
		// libpq ends the user at the first @ before a /, even one in the query; Go's
		// Query() drops what it cannot read (a ; or more than 10000 parameters).
		"a host hidden by many ampersands": "postgres://localhost?host=evil.example" + strings.Repeat("&", 10001) + "@localhost/buzz",
		"a host hidden by a semicolon":     "postgres://localhost/x?a=b;host=evil.example",
		"a semicolon before a hidden host": "postgres://localhost?a=b;host=evil.example&@localhost/buzz",
		"an @ in the query":                "postgresql://localhost/x?application_name=a@b",
		"an override in another case":      "postgresql://localhost/x?HOST=evil.example",
		"neon.tech escaped":                "postgresql://localhost/x?application_name=neon%2Etech",
		"neon.tech in the host, escaped":   "postgresql://u@a.neon%2Etech/x",
		"no host":                          "postgresql:///x",
		"no host and a user":               "postgres://u@/x",
		"an empty first host":              "postgresql://,localhost/x",
		"an empty last host":               "postgresql://localhost,/x",
		"a trailing newline":               "postgresql://u@localhost:5544/x\n",
		"a leading space":                  " postgresql://u@localhost:5544/x",
		"a trailing no-break space":        "postgresql://u@localhost:5544/x\u00a0",
	} {
		if guard(url, "") == "" {
			t.Errorf("%s: %s was accepted", name, url)
		}
	}
	// pgx and libpq read these over the URL, so a local-looking URL can dial anywhere.
	for _, param := range []string{"host=db.example.com", "hostaddr=10.0.0.5", "dbname=buzz", "database=buzz", "service=prod"} {
		if guard("postgresql://u@localhost:5544/x?"+param, "") == "" {
			t.Errorf("%s was accepted", param)
		}
	}
	if why := guard("postgresql://u@localhost:5544/x?sslmode=disable", ""); why != "" {
		t.Errorf("a plain query refused: %s", why)
	}
	if why, want := guard(prod, prod), "TEST_DATABASE_URL equals DATABASE_URL in the repo .env."; why != want {
		t.Errorf("reason = %q, want %q", why, want)
	}
	for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
		if why := guard("postgresql://u:p@"+host+":5544/scratch", prod); why != "" {
			t.Errorf("%s refused: %s", host, why)
		}
	}
	// The scheme may be either.
	for _, url := range []string{"postgres://u@localhost:5544/x", "postgresql://u@localhost:5544/x"} {
		if why := guard(url, prod); why != "" {
			t.Errorf("%s refused: %s", url, why)
		}
	}
	// A variable's name is read as Windows reads it.
	if why := guardTestDatabase(map[string]string{"Test_Database_Url": "postgresql://u@db.example.com/x"}, "", "TEST_DATABASE_URL"); why == "" {
		t.Error("a variable of another case was not read")
	}
}

// The repo's .env names a database by its host, port and name: the same database
// with another user, password or option is the same database.
func TestSameDatabase(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		a, b string
		want bool
	}{
		"equal":                    {prod, prod, true},
		"another user and options": {"postgresql://other:pw@localhost:5432/prod?sslmode=disable", prod, true},
		"the host in another case": {"postgresql://u@LOCALHOST:5432/prod", prod, true},
		"another database":         {"postgresql://u@localhost:5432/scratch", prod, false},
		"another port":             {"postgresql://u@localhost:5544/prod", prod, false},
		"no .env URL":              {prod, "", false},
		"a .env that is no URL":    {prod, "not a url at all", false},
		// Every name of this machine is the same server.
		"localhost and 127.0.0.1":    {"postgresql://u@127.0.0.1:5432/prod", prod, true},
		"localhost and ::1":          {"postgresql://u@[::1]:5432/prod", prod, true},
		"::1 and 127.0.0.1":          {"postgresql://u@[::1]:5432/prod", "postgresql://u@127.0.0.1:5432/prod", true},
		"another port on both":       {"postgresql://u@127.0.0.1:5544/prod", prod, false},
		"a fallback of this one":     {"postgresql://u@db.example.com:5432,127.0.0.1:5432/prod", prod, true},
		"a fallback of the .env":     {prod, "postgresql://u@db.example.com:5432,127.0.0.1:5432/prod", true},
		"a remote host of the same":  {"postgresql://u@db.example.com:5432/prod", prod, false},
		"fallbacks that do not meet": {"postgresql://u@db.example.com:5432,127.0.0.1:5544/prod", prod, false},
	} {
		if got := sameDatabase(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if why := guard("postgresql://other:pw@localhost:5432/prod?sslmode=disable", prod); why != "TEST_DATABASE_URL equals DATABASE_URL in the repo .env." {
		t.Errorf("the same database by another URL: %q", why)
	}
}

func TestRunChecksRefusesAnUnknownTask(t *testing.T) {
	t.Parallel()
	res := repo{t.TempDir()}.runChecks(t.Context(), []string{"lint", "deploy"}, false, refusedRunner(t))
	if res.ok || !strings.HasPrefix(res.output, `Refused: task "deploy" is not one of lint, typecheck`) {
		t.Errorf("res = %+v", res)
	}
}

// A .env that cannot be read to its end cannot be compared with, so the run is refused.
func TestRunChecksRefusesWhenTheEnvFileCannotBeRead(t *testing.T) {
	root := t.TempDir()
	// A directory where the file should be: it opens, and reading it fails.
	if err := os.Mkdir(filepath.Join(root, ".env"), 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_DATABASE_URL", "postgresql://u@localhost:5544/x")
	res := repo{root}.runChecks(t.Context(), []string{"test"}, false, refusedRunner(t))
	if res.ok || !strings.HasPrefix(res.output, "Refused: the repo .env cannot be read") {
		t.Errorf("res = %+v", res)
	}
}

func TestPlanChecks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		tasks []string
		force bool
		want  [][]string
	}{
		"the bot's tasks map to the bot's turbo tasks": {
			[]string{"bot:test", "bot:test:db"}, true,
			[][]string{{"x", "turbo", "run", "test", "test:db", "--force"}},
		},
		"the concurrency suite is its own command, never turbo": {
			[]string{"bot:test:db:concurrency"}, false,
			[][]string{{"run", "--cwd", "sites/discord-bot", "test:db:concurrency"}},
		},
		"a task shared by two checks runs once": {
			[]string{"typecheck", "typecheck:tsc", "typecheck"}, false,
			[][]string{{"x", "turbo", "run", "typecheck", "//#typecheck:self", "typecheck:tsc", "//#typecheck:tsc:self"}},
		},
		"turbo first, then the concurrency suite": {
			[]string{"lint", "bot:test:db:concurrency"}, false,
			[][]string{{"x", "turbo", "run", "//#lint"}, {"run", "--cwd", "sites/discord-bot", "test:db:concurrency"}},
		},
	} {
		if got := planChecks(tc.tasks, tc.force); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// refusedRunner fails the test if anything runs.
func refusedRunner(t *testing.T) runner {
	return func(context.Context, string, []string, map[string]string) (string, bool) {
		t.Error("bun ran")
		return "", false
	}
}

func TestRunChecksRefusesTestTasksWithoutAScratchDatabase(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "")
	r := repo{t.TempDir()}
	for _, task := range []string{"test", "bot:test", "bot:test:db", "bot:test:db:concurrency"} {
		res := r.runChecks(t.Context(), []string{task}, false, refusedRunner(t))
		if res.ok || !strings.HasPrefix(res.output, "Refused: TEST_DATABASE_URL is not set") {
			t.Errorf("%s: %+v", task, res)
		}
	}
}

func TestRunChecksGuardsTheConcurrencyURLToo(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "postgresql://u:p@localhost:5544/x")
	t.Setenv("CONCURRENCY_DATABASE_URL", "postgresql://u:p@x.neon.tech/x")
	res := repo{t.TempDir()}.runChecks(t.Context(), []string{"bot:test:db:concurrency"}, false, refusedRunner(t))
	if want := (checkResult{false, "Refused: CONCURRENCY_DATABASE_URL points at neon.tech."}); res != want {
		t.Errorf("res = %+v, want %+v", res, want)
	}
}

// The repo's .env is the production database: a scratch URL equal to its
// DATABASE_URL is refused, though the file is never put in a child's environment.
func TestRunChecksRefusesTheURLOfTheRepoEnvFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("DATABASE_URL='postgresql://u:p@localhost:5432/prod'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_DATABASE_URL", "postgresql://u:p@localhost:5432/prod")
	res := repo{root}.runChecks(t.Context(), []string{"test"}, false, refusedRunner(t))
	if res.ok || res.output != "Refused: TEST_DATABASE_URL equals DATABASE_URL in the repo .env." {
		t.Errorf("res = %+v", res)
	}
}

// Production credentials never reach a child: not DATABASE_URL, not the bot's,
// and nothing from the .env file. Tests get their database from TEST_DATABASE_URL.
func TestRunChecksKeepsProductionCredentialsFromTheChild(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("DATABASE_URL=postgresql://u:p@db.example.com/prod\nSECRET_FROM_ENV_FILE=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "postgresql://prod.example.com/x")
	t.Setenv("DISCORD_BOT_DATABASE_URL", "postgresql://bot.example.com/x")
	t.Setenv("GH_TOKEN", "gh-secret")
	t.Setenv("PGPASSWORD", "pg-secret")
	t.Setenv("VERCEL_ORG_ID", "org")
	t.Setenv("AWS_ACCESS_KEY_ID", "aws")
	t.Setenv("CRON_SECRET", "cron-secret")
	t.Setenv("TEST_DATABASE_URL", "postgresql://u:p@127.0.0.1:5544/scratch")
	var gotEnv map[string]string
	var gotDir string
	var calls [][]string
	run := func(_ context.Context, dir string, args []string, env map[string]string) (string, bool) {
		gotDir, gotEnv = dir, env
		calls = append(calls, args)
		return "ok", true
	}
	res := repo{root}.runChecks(t.Context(), []string{"test"}, true, run)
	if !res.ok || !strings.HasPrefix(res.output, "PASS test ") || !strings.HasSuffix(res.output, "s") {
		t.Errorf("res = %+v", res)
	}
	if gotDir != root {
		t.Errorf("ran in %q, want the root %q", gotDir, root)
	}
	for _, key := range []string{"DATABASE_URL", "DISCORD_BOT_DATABASE_URL", "SECRET_FROM_ENV_FILE", "GH_TOKEN", "PGPASSWORD", "VERCEL_ORG_ID", "AWS_ACCESS_KEY_ID", "CRON_SECRET"} {
		if v, ok := gotEnv[key]; ok {
			t.Errorf("the child has %s=%s", key, v)
		}
	}
	if gotEnv["TEST_DATABASE_URL"] == "" || gotEnv["SKIP_ENV_VALIDATION"] != "1" || gotEnv["MSYS_NO_PATHCONV"] != "1" {
		t.Errorf("the child env lacks what the tests need: %v", gotEnv)
	}
	if want := [][]string{{"x", "turbo", "run", "//#test", "--force"}}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
}

func TestRunChecksReportsTheFailingLines(t *testing.T) {
	run := func(context.Context, string, []string, map[string]string) (string, bool) {
		return "(pass) a\n(fail) b > c [1ms]\nFailed:    //#lint", false
	}
	res := repo{t.TempDir()}.runChecks(t.Context(), []string{"lint"}, false, run)
	if want := "FAIL lint\n(fail) b > c [1ms]\nFailed:    //#lint"; res.ok || res.output != want {
		t.Errorf("res = %+v, want %q", res, want)
	}
}

func TestFailureLines(t *testing.T) {
	t.Parallel()
	join := func(lines ...string) string { return strings.Join(lines, "\n") }
	repeat := func(n int, f func(i int) string) []string {
		var out []string
		for i := range n {
			out = append(out, f(i))
		}
		return out
	}

	t.Run("keeps failing test names and error lines, not the passing output", func(t *testing.T) {
		t.Parallel()
		in := join(append(append([]string{"bun test v1.4"}, repeat(50, func(i int) string { return "(pass) suite > case " + strconv.Itoa(i) })...),
			"(fail) page router > rejects a bad slug [1.2ms]",
			"error: expect(received).toBe(expected)",
			"\x1b[31mapps/x.ts(3,1): error TS2322: bad type\x1b[0m")...)
		want := join("(fail) page router > rejects a bad slug [1.2ms]", "error: expect(received).toBe(expected)", "apps/x.ts(3,1): error TS2322: bad type")
		if got := failureLines(in); got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("is not filled by passing tests whose names mention an error", func(t *testing.T) {
		t.Parallel()
		in := join(append(repeat(20, func(i int) string { return "(pass) suite > fails on an error " + strconv.Itoa(i) }), "(fail) suite > rejects a bad slug [1.2ms]")...)
		if got, want := failureLines(in), "(fail) suite > rejects a bad slug [1.2ms]"; got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("reads lint, format, go and turbo failure lines", func(t *testing.T) {
		t.Parallel()
		lines := []string{
			"//:test: (pass) handles an error 1",
			"@buzz/api:lint:   12:5  error  Unexpected any  no-explicit-any",
			"//:format:check: [warn] src/a.ts",
			"backend:test: --- FAIL: TestX (0.00s)",
			"//#test:  ERROR  command exited (1)",
			"Failed:    //#test",
		}
		if got, want := failureLines(join(lines...)), join(lines[1:]...); got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("puts a Node-style error before turbo's summary lines", func(t *testing.T) {
		t.Parallel()
		in := join("//:test: Error: boom", "//:test:     at run (a.ts:1:1)", `//:test: error: script "test" exited with code 1`,
			`//#test:  ERROR  command (C:\repo) bun.exe run test exited (1)`, " Tasks:    0 successful, 1 total", "Failed:    //#test", " ERROR  run failed: command  exited (1)")
		lines := strings.Split(failureLines(in), "\n")
		if lines[0] != "//:test: Error: boom" {
			t.Errorf("first line %q", lines[0])
		}
		if !contains(lines, "Failed:    //#test") {
			t.Errorf("no turbo summary in %v", lines)
		}
		if got, want := failureLines("TypeError: x is not a function\nFailed:    //#test"), "TypeError: x is not a function\nFailed:    //#test"; got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("drops turbo's summary lines when real errors fill the cap", func(t *testing.T) {
		t.Parallel()
		in := join(append(repeat(20, func(i int) string { return "error: case " + strconv.Itoa(i) }), "Failed:    //#test")...)
		lines := strings.Split(failureLines(in), "\n")
		if len(lines) != 15 || lines[14] != "error: case 14" {
			t.Errorf("%d lines, last %q", len(lines), lines[len(lines)-1])
		}
	})

	t.Run("falls back to a line that mentions an error, when none is a marker", func(t *testing.T) {
		t.Parallel()
		if got := failureLines("starting\nthe run hit an error\ndone"); got != "the run hit an error" {
			t.Errorf("got %q", got)
		}
		// With only turbo's summary and no other line, the last lines show.
		if got := failureLines("a\nFailed:    //#test"); got != "a\nFailed:    //#test" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("hides the user and password of a URL, even one the cut would split", func(t *testing.T) {
		t.Parallel()
		in := join("error: connect failed postgres://postgres:pw1@127.0.0.1:5544/x",
			// The 160-character cut would land inside `u:pw2`.
			"error: "+strings.Repeat("x", 137)+" postgres://u:pw2@h/db")
		got := failureLines(in)
		if first, _, _ := strings.Cut(got, "\n"); first != "error: connect failed postgres://***@127.0.0.1:5544/x" {
			t.Errorf("first line %q", first)
		}
		if strings.Contains(got, "pw") {
			t.Errorf("a password survived: %q", got)
		}
	})

	t.Run("falls back to the last lines and caps the line count and width", func(t *testing.T) {
		t.Parallel()
		quiet := join(repeat(30, func(i int) string { return "line " + strconv.Itoa(i) })...)
		if n := len(strings.Split(failureLines(quiet), "\n")); n != 10 {
			t.Errorf("%d lines, want 10", n)
		}
		noisy := join(repeat(80, func(int) string { return "error: " + strings.Repeat("x", 300) })...)
		lines := strings.Split(failureLines(noisy), "\n")
		if len(lines) != 15 || len([]rune(lines[0])) != 160 {
			t.Errorf("%d lines, first %d wide", len(lines), len([]rune(lines[0])))
		}
	})
}

func TestEnvFileValue(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), ".env")
	body := "# DATABASE_URL=commented\nOTHER=1\nexport DATABASE_URL = \"postgres://u@h/db\"  \nQUOTED='a b'\nBARE=value  # note\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"DATABASE_URL": "postgres://u@h/db", "QUOTED": "a b", "BARE": "value", "MISSING": ""} {
		if got, err := envFileValue(file, key); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", key, got, err, want)
		}
	}
	if got, err := envFileValue(filepath.Join(t.TempDir(), "none"), "X"); err != nil || got != "" {
		t.Errorf("a missing file: %q, %v", got, err)
	}
}

// A file saved with a byte order mark names its first key as every other.
func TestEnvFileValueReadsPastAByteOrderMark(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte("\xef\xbb\xbfDATABASE_URL=postgres://u@h/db\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := envFileValue(file, "DATABASE_URL"); err != nil || got != "postgres://u@h/db" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A file that fails while it is read is an error, not a file with no such key.
func TestEnvFileValueReportsAReadError(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), ".env")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if got, err := envFileValue(dir, "DATABASE_URL"); err == nil {
		t.Errorf("a directory read as a file: %q", got)
	}
}

func contains(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// A password may hold an @ or a / that was never escaped: the user and password
// run to the last @ of the word. The passwords are joined in at run time, so no
// connection string with a password is written in this file.
func TestFailureLinesHidesAWholePassword(t *testing.T) {
	t.Parallel()
	for _, pw := range []string{"ab/cd", "x@y", "x%40y", "x:y"} {
		in := "error: connect postgres://u:" + pw + "@h:5432/db failed"
		if got, want := failureLines(in), "error: connect postgres://***@h:5432/db failed"; got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for _, line := range []string{
		"error: connect postgres://h/db failed",
		"error: see https://x.example/a and mail a@b",
	} {
		if got := failureLines(line); got != line {
			t.Errorf("%q changed to %q", line, got)
		}
	}
}

// A key set twice in the .env takes its last value, as Node's loadEnvFile does,
// so the guard compares with the database the app would use.
func TestEnvFileValueTakesTheLastDuplicate(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), ".env")
	body := "DATABASE_URL=postgres://u@first/db\nOTHER=1\nexport DATABASE_URL=postgres://u@second/db # c\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := envFileValue(file, "DATABASE_URL"); err != nil || got != "postgres://u@second/db" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A quoted value is what is inside the quotes, with a comment after them; the
// comment is not part of it.
func TestEnvFileValueUnquotesBeforeItStripsAComment(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		"K=\"postgres://u@h/db\" # note":      "postgres://u@h/db",
		"K='postgres://u@h/db'   # note":      "postgres://u@h/db",
		"K=`postgres://u@h/db` #note":         "postgres://u@h/db",
		"K=\"postgres://u@h/db\"":             "postgres://u@h/db",
		"K=\"a # not a comment\" # a comment": "a # not a comment",
		"K=postgres://u@h/db # note":          "postgres://u@h/db",
		"K=postgres://u@h/db\t# note":         "postgres://u@h/db",
		"K=":                                  "",
		"K= # only a note":                    "",
		"K=\"\" # empty":                      "",
	} {
		file := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(file, []byte(body+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := envFileValue(file, "K"); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", body, got, err, want)
		}
	}
}

// A value readers disagree on is not guessed at: the run is refused. Another
// key's odd value is no concern.
func TestEnvFileValueRefusesAValueReadersDisagreeOn(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"an unclosed quote":             "K=\"postgres://u@h/db\n",
		"text after the closing quote":  "K=\"postgres://u@h/db\"x\n",
		"a second quoted word":          "K=\"a\" \"b\"\n",
		"a # that touches the text":     "K=postgres://u@h/db#frag\n",
		"the same on a later duplicate": "K=fine\nK=\"open\n",
	} {
		file := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := envFileValue(file, "K"); err == nil || !strings.HasPrefix(err.Error(), "K in .env has ") {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
		if got, err := envFileValue(file, "OTHER"); err != nil || got != "" {
			t.Errorf("%s: another key: got %q, %v", name, got, err)
		}
	}
}

// What hides in a line is gone before the line is redacted, so a zero-width
// character inside "://" does not keep a password out of reach of the pattern.
func TestFailureLinesRedactsAfterItCleans(t *testing.T) {
	t.Parallel()
	pw := "x/y"
	for _, mark := range []string{"\u200b", "\u2060", "\ufe0f", "\U000E0041", "\x1b[31m"} {
		in := "error: connect postgres:" + mark + "//u:" + pw + "@h/db failed"
		if got, want := failureLines(in), "error: connect postgres://***@h/db failed"; got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
