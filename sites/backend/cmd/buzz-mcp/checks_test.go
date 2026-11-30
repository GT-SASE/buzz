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
		"no host":          "postgresql:///x",
		"two hosts":        "postgresql://u@localhost,db.example.com:5432/x",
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
	for _, key := range []string{"DATABASE_URL", "DISCORD_BOT_DATABASE_URL", "SECRET_FROM_ENV_FILE"} {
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
	for key, want := range map[string]string{"DATABASE_URL": "postgres://u@h/db", "QUOTED": "a b", "BARE": "value"} {
		if got, ok := envFileValue(file, key); !ok || got != want {
			t.Errorf("%s = %q, %v, want %q", key, got, ok, want)
		}
	}
	if _, ok := envFileValue(file, "MISSING"); ok {
		t.Error("a missing key was found")
	}
	if _, ok := envFileValue(filepath.Join(t.TempDir(), "none"), "X"); ok {
		t.Error("a missing file had a key")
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
