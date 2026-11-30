package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// checkTasks are the tasks buzz_check takes, in the order its schema lists them.
var checkTasks = []string{
	"lint",
	"typecheck",
	"format",
	"test",
	"typecheck:tsc",
	"bot:test",
	"bot:test:db",
	"bot:test:db:concurrency",
}

// turboTasks are the turbo task ids per check; see `check` in package.json and
// turbo.json. The bot's concurrency suite has no turbo task.
var turboTasks = map[string][]string{
	"lint":                    {"//#lint"},
	"typecheck":               {"typecheck", "//#typecheck:self"},
	"format":                  {"//#format:check"},
	"test":                    {"//#test"},
	"typecheck:tsc":           {"typecheck:tsc", "//#typecheck:tsc:self"},
	"bot:test":                {"test"},
	"bot:test:db":             {"test:db"},
	"bot:test:db:concurrency": {},
}

// needsTestDatabase are the tasks that run test code, so they need a guarded
// scratch database.
var needsTestDatabase = []string{"test", "bot:test", "bot:test:db", "bot:test:db:concurrency"}

const botDir = "sites/discord-bot"

// planChecks is the bun commands a task list expands to, without running
// anything. The bot's concurrency suite is its own `bun run` command.
func planChecks(tasks []string, force bool) [][]string {
	var turbo []string
	for _, t := range tasks {
		for _, id := range turboTasks[t] {
			if !slices.Contains(turbo, id) {
				turbo = append(turbo, id)
			}
		}
	}
	var plan [][]string
	if len(turbo) > 0 {
		args := append([]string{"x", "turbo", "run"}, turbo...)
		if force {
			args = append(args, "--force")
		}
		plan = append(plan, args)
	}
	if slices.Contains(tasks, "bot:test:db:concurrency") {
		plan = append(plan, []string{"run", "--cwd", botDir, "test:db:concurrency"})
	}
	return plan
}

// overrides are the query keys pgx and libpq read over the URL's own host and
// database, so a local-looking URL could dial anywhere.
var overrides = []string{"host", "hostaddr", "dbname", "database", "service"}

// guardTestDatabase refuses to run the test suite against anything but a local
// scratch database, and returns why. It is pure: the caller passes the repo
// .env's DATABASE_URL (production) in, "" when there is none.
func guardTestDatabase(env map[string]string, repoEnvDatabaseURL, key string) (reason string) {
	raw := strings.TrimSpace(env[key])
	if raw == "" {
		return key + " is not set in the MCP server's environment. Create a disposable Postgres (pgx) and start the server with " + key + " pointing at it."
	}
	if strings.Contains(strings.ToLower(raw), "neon.tech") {
		return key + " points at neon.tech."
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return key + " is not a valid URL."
	}
	for _, param := range overrides {
		if u.Query().Has(param) {
			return key + " sets " + param + " in the query, which overrides the URL."
		}
	}
	switch host := strings.ToLower(u.Hostname()); host {
	case "localhost", "127.0.0.1", "::1":
	default:
		return key + ` host "` + host + `" is not localhost, 127.0.0.1 or ::1.`
	}
	if prod := strings.TrimSpace(repoEnvDatabaseURL); prod != "" && raw == prod {
		return key + " equals DATABASE_URL in the repo .env."
	}
	return ""
}

// checkResult is what a run says: whether it passed, and the text to show.
type checkResult struct {
	ok     bool
	output string
}

var (
	// A failing bun test and tsc's error: a failure wherever the line sits.
	hardLine = regexp.MustCompile(`\(fail\)|\berror TS\d+`)
	// Other lines a tool prints for a failure: `error:`, `Error:` or `TypeError:` at
	// the start (after turbo's `pkg:task: `), eslint's `1:2  error`, prettier's
	// `[warn]`, and `go test`'s `--- FAIL`.
	realLine = regexp.MustCompile(`(?i)^(?:\S+: )?\s*\w*error:|\s\d+:\d+\s+error\s|\[warn\]|--- FAIL`)
	// Turbo and bun saying a task failed, which every failure prints.
	plumbingLine = regexp.MustCompile(`\bexited (?:\(\d+\)|with code \d+)|^Failed:|\bERR_\w+|\brun failed\b`)
	// Any line that merely mentions an error, such as a passing test's name.
	mentionLine = regexp.MustCompile(`(?i)\berror\b|\bFAIL\b`)
	// The user and password of a URL: ://user:pass@host.
	urlUser = regexp.MustCompile(`(://)[^\s/@]+@`)
	// Terminal control sequences: colours and cursor moves, then OSC strings.
	controlSeq = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
)

const (
	maxFailureLines = 15
	maxLineRunes    = 160
	tailLines       = 10
)

// failureLines is the lines that say what broke, at most 15, each cut at 160
// characters: the real failure lines, else the lines that mention an error, then
// the turbo and bun lines that say a task failed if there is room. With none of
// these, the last 10 lines. A passing test named "handles an error" is not a
// failure, and turbo's summary never pushes a real error out. The user and
// password in a URL are replaced with `***` before the cut, so a test that
// prints a connection string leaks nothing.
func failureLines(output string) string {
	var lines, real, mention, plumbing []string
	for l := range strings.SplitSeq(controlSeq.ReplaceAllString(output, ""), "\n") {
		if l = strings.TrimSuffix(l, "\r"); l != "" {
			lines = append(lines, l)
		}
	}
	for _, l := range lines {
		switch {
		case hardLine.MatchString(l):
			real = append(real, l)
		case plumbingLine.MatchString(l):
			plumbing = append(plumbing, l)
		case realLine.MatchString(l):
			real = append(real, l)
		case mentionLine.MatchString(l):
			mention = append(mention, l)
		}
	}
	lead := real
	if len(lead) == 0 {
		lead = mention
	}
	var hits []string
	if len(lead) > 0 {
		hits = append(append(hits, lead...), plumbing...)
	} else {
		hits = lines[max(0, len(lines)-tailLines):]
	}
	hits = hits[:min(len(hits), maxFailureLines)]
	for i, l := range hits {
		l = urlUser.ReplaceAllString(l, "$1***@")
		if r := []rune(l); len(r) > maxLineRunes {
			l = string(r[:maxLineRunes])
		}
		hits[i] = l
	}
	return strings.Join(hits, "\n")
}

func passText(tasks []string, secs float64) string {
	return fmt.Sprintf("PASS %s %gs", strings.Join(tasks, ","), secs)
}

func failText(tasks []string, output string) string {
	return "FAIL " + strings.Join(tasks, ",") + "\n" + failureLines(output)
}

// runTimeout bounds one bun command.
const runTimeout = 15 * time.Minute

// runChecks runs the tasks through turbo. The bot's database tasks, and test,
// are refused unless TEST_DATABASE_URL (and CONCURRENCY_DATABASE_URL for the
// concurrency suite) pass guardTestDatabase. The child never gets the
// production DATABASE_URL or the bot's: a test reads its database from
// TEST_DATABASE_URL, which tests/setup/env.ts copies over.
func (r repo) runChecks(ctx context.Context, tasks []string, force bool, run runner) checkResult {
	env := environ(os.Environ())
	if slices.ContainsFunc(tasks, func(t string) bool { return slices.Contains(needsTestDatabase, t) }) {
		prod, _ := envFileValue(r.path(".env"), "DATABASE_URL")
		keys := []string{"TEST_DATABASE_URL"}
		if slices.Contains(tasks, "bot:test:db:concurrency") {
			// The concurrency suite connects through its own URL, so that one is checked too.
			keys = append(keys, "CONCURRENCY_DATABASE_URL")
		}
		for _, key := range keys {
			if why := guardTestDatabase(env, prod, key); why != "" {
				return checkResult{false, "Refused: " + why}
			}
		}
	}
	delete(env, "DATABASE_URL")
	delete(env, "DISCORD_BOT_DATABASE_URL")
	env["SKIP_ENV_VALIDATION"] = "1"
	env["MSYS_NO_PATHCONV"] = "1"

	started := time.Now()
	for _, args := range planChecks(tasks, force) {
		if out, ok := run(ctx, r.root, args, env); !ok {
			return checkResult{false, failText(tasks, out)}
		}
	}
	secs := float64(time.Since(started).Round(100*time.Millisecond)) / float64(time.Second)
	return checkResult{true, passText(tasks, secs)}
}

// environ is a process environment as a map. On Windows a key keeps the case it
// was set with, and a duplicate is not expected.
func environ(pairs []string) map[string]string {
	env := make(map[string]string, len(pairs))
	for _, p := range pairs {
		if k, v, ok := strings.Cut(p, "="); ok && k != "" {
			env[k] = v
		}
	}
	return env
}

// runner runs bun with args in dir and returns the tail of what it printed.
type runner func(ctx context.Context, dir string, args []string, env map[string]string) (output string, ok bool)

func runBun(ctx context.Context, dir string, args []string, env map[string]string) (output string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bun", args...) //nolint:gosec // the program is fixed; the arguments are from planChecks, which takes enum tasks
	cmd.Dir = dir
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return "Failed to start: " + err.Error(), false
	}
	err := cmd.Wait()
	lines := strings.Split(strings.TrimRight(out.String(), " \t\r\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-300):], "\n"), err == nil
}
