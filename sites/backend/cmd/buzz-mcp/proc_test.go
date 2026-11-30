package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// childEnv is the test's environment with the child's part set.
func childEnv(extra map[string]string) map[string]string {
	env := environ(os.Environ())
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestRunCommandPassesAndFails(t *testing.T) {
	t.Parallel()
	out, ok := runCommand(t.Context(), t.TempDir(), os.Args[0], []string{"-test.run=^$"}, childEnv(nil), time.Minute, time.Second)
	if !ok || !strings.Contains(out, "PASS") {
		t.Errorf("a passing run: %q, %v", out, ok)
	}
	out, ok = runCommand(t.Context(), t.TempDir(), os.Args[0], []string{"-test.nonsense"}, childEnv(nil), time.Minute, time.Second)
	if ok || !strings.Contains(out, "flag provided but not defined") {
		t.Errorf("a failing run: %q, %v", out, ok)
	}
	out, ok = runCommand(t.Context(), t.TempDir(), "no-such-program-here", nil, childEnv(nil), time.Minute, time.Second)
	if ok || !strings.HasPrefix(out, "Failed to start: ") {
		t.Errorf("a missing program: %q, %v", out, ok)
	}
}

// A command that outlives its timeout is ended, and so is everything it started:
// a grandchild that kept the output open would otherwise hold the call for good.
func TestRunCommandEndsTheWholeTreeAtItsTimeout(t *testing.T) {
	t.Parallel()
	beat := filepath.Join(t.TempDir(), "beat")
	env := childEnv(map[string]string{asMode: "hang", "BUZZ_MCP_TEST_BEAT": beat})
	started := time.Now()
	out, ok := runCommand(t.Context(), t.TempDir(), os.Args[0], nil, env, 3*time.Second, 5*time.Second)
	if took := time.Since(started); took > 20*time.Second {
		t.Errorf("the call took %v for a 3s timeout and a 5s delay", took)
	}
	if ok || !strings.HasSuffix(out, "error: timed out after 3s") {
		t.Errorf("out = %q, ok = %v", out, ok)
	}
	first, err := os.ReadFile(beat) //nolint:gosec // a file of this test's temp directory
	if err != nil {
		t.Fatalf("the grandchild never ran: %v", err)
	}
	time.Sleep(time.Second)
	second, _ := os.ReadFile(beat) //nolint:gosec // a file of this test's temp directory
	if string(first) != string(second) {
		t.Errorf("the grandchild is still running: its heartbeat went from %s to %s", first, second)
	}
}

func TestRunCommandKeepsOnlyTheEndOfALongOutput(t *testing.T) {
	t.Parallel()
	out, ok := runCommand(t.Context(), t.TempDir(), os.Args[0], nil, childEnv(map[string]string{asMode: "flood"}), time.Minute, 5*time.Second)
	lines := strings.Split(out, "\n")
	if !ok || len(lines) != outputLines || lines[len(lines)-1] != "flood done" {
		t.Errorf("ok = %v, %d lines, last %q", ok, len(lines), lines[len(lines)-1])
	}
}

func TestTailKeepsTheLastBytes(t *testing.T) {
	t.Parallel()
	b := &tail{max: 100}
	for i := range 50 {
		_, _ = b.Write([]byte(strings.Repeat(string(rune('a'+i%26)), 40)))
	}
	got := b.String()
	if len(got) != 100 || !strings.HasSuffix(got, strings.Repeat("x", 40)) {
		t.Errorf("kept %d bytes, ending %q", len(got), got[len(got)-10:])
	}
	if cap(b.buf) > 1000 {
		t.Errorf("the buffer grew to %d bytes", cap(b.buf))
	}
	short := &tail{max: 100}
	_, _ = short.Write([]byte("abc"))
	if short.String() != "abc" {
		t.Errorf("short = %q", short.String())
	}
}

func TestScrubSecrets(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		"PATH": "/bin", "HOME": "/h", "SystemRoot": `C:\Windows`,
		"DATABASE_URL": "a", "Database_Url": "b", "DISCORD_BOT_DATABASE_URL": "c",
		"GH_TOKEN": "d", "GITHUB_TOKEN": "e", "github_token": "e2",
		"VERCEL_TOKEN": "f", "VERCEL_GIT_COMMIT_SHA": "g", "AWS_SECRET_ACCESS_KEY": "h", "aws_region": "i",
		"PGPASSWORD": "j", "PGSERVICE": "k", "PGHOSTADDR": "l", "PGHOST": "kept",
		"CRON_SECRET": "m", "turbo_token": "n", "BACKEND_INTERNAL_SECRET": "o", "AUTH_SECRET": "p",
		"TEST_DATABASE_URL": "q", "CONCURRENCY_DATABASE_URL": "r", "BOT_APP_PASSWORD": "s", "test_database_url": "t",
		"BUN_INSTALL": "u", "TOKENIZER": "kept", "SECRETARY": "kept",
	}
	scrubSecrets(env)
	var left []string
	for k := range env {
		left = append(left, k)
	}
	slices.Sort(left)
	want := []string{"BOT_APP_PASSWORD", "BUN_INSTALL", "CONCURRENCY_DATABASE_URL", "HOME", "PATH", "PGHOST", "SECRETARY", "SystemRoot", "TEST_DATABASE_URL", "TOKENIZER", "test_database_url"}
	if !slices.Equal(left, want) {
		t.Errorf("left %v, want %v", left, want)
	}
}

func TestEnvironIsAMap(t *testing.T) {
	t.Parallel()
	env := environ([]string{"A=1", "B=x=y", "=C:=C:\\", "NOEQUALS", "EMPTY="})
	if len(env) != 3 || env["A"] != "1" || env["B"] != "x=y" || env["EMPTY"] != "" {
		t.Errorf("env = %v", env)
	}
}

func TestClean(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   string
		max  int
		want string
	}{
		"colours":                   {"\x1b[31mred\x1b[0m text", 0, "red text"},
		"a title string":            {"a\x1b]0;a window title\x07b", 0, "ab"},
		"a C1 introducer":           {"a\u009b31mb", 0, "ab"},
		"control characters":        {"a\x00b\x07c\x7fd\u0085e\u009ff", 0, "abcdef"},
		"a line break and a tab":    {"a\nb\rc\td", 0, "abc d"},
		"bidi overrides":            {"a\u202eb\u2066c\u2069d\u200fe", 0, "abcde"},
		"zero width characters":     {"a\u200bb\u2060c\ufeffd", 0, "abcd"},
		"cut at the character":      {"😀😀😀😀", 3, "😀😀😀"},
		"cut after the removals":    {"\x1b[31mabcdef", 3, "abc"},
		"nothing to do":             {"plain text", 0, "plain text"},
		"an escape that is no code": {"a\x1b", 0, "a"},
	} {
		if got := clean(tc.in, tc.max); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
