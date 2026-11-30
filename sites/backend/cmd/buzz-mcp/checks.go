package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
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

// lookup is an environment variable by name. Windows does not tell Path from
// PATH, so neither does this.
func lookup(env map[string]string, key string) string {
	if v, ok := env[key]; ok {
		return v
	}
	for k, v := range env {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// guardTestDatabase refuses to run the test suite against anything but a local
// scratch database, and returns why. It reads the URL as pgx does, as
// internal/testdb.Guard does for the Go tests: a postgres scheme, no query key
// that overrides the host, and every host pgx would dial, the fallbacks too,
// local. It is pure: the caller passes the repo .env's DATABASE_URL
// (production) in, "" when there is none.
func guardTestDatabase(env map[string]string, repoEnvDatabaseURL, key string) (reason string) {
	raw := lookup(env, key)
	if strings.TrimSpace(raw) == "" {
		return key + " is not set in the MCP server's environment. Create a disposable Postgres (pgx) and start the server with " + key + " pointing at it."
	}
	// The string is judged exactly as the child will read it: nothing is trimmed.
	// Whitespace is what separates the pairs of a key/value string, so a URL that
	// has it can be read as one by whoever looks at it second.
	if raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, " \t\n\v\f\r") {
		return key + " has whitespace in it."
	}
	if unescaped, err := url.PathUnescape(raw); strings.Contains(strings.ToLower(raw), "neon.tech") || (err == nil && strings.Contains(strings.ToLower(unescaped), "neon.tech")) {
		return key + " points at neon.tech."
	}
	// The scheme is read as pgconn reads it, which is case-sensitive: it takes a
	// string for a URL only when it starts with exactly one of these. Go's own
	// parser lowercases the scheme, so POSTGRES://... would pass a check made on
	// the parsed URL and be read by pgconn as a key/value string instead.
	if !strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://") {
		return key + " is not a postgres:// URL."
	}
	u, err := url.Parse(raw)
	if err != nil {
		return key + " is not a valid URL."
	}
	// A fragment is no part of the connection, and the libraries that read it
	// as part of the query disagree with those that drop it.
	if strings.Contains(raw, "#") {
		return key + " has a # in it."
	}
	// A URL may name several hosts, separated by commas; each is checked as the
	// URL reads it, besides the ones pgconn goes on to report. An empty one is
	// refused: the connection would take its host from PGHOST, which a child may
	// fill from a file.
	for _, hostport := range strings.Split(u.Host, ",") {
		if hostport == "" {
			return key + " names no host, or an empty one."
		}
		if host := hostOf(hostport); !db.IsLocalHost(host) {
			return key + ` host "` + host + `" is not localhost, 127.0.0.1 or ::1.`
		}
	}
	// libpq ends the user and password at the first @ before a /, even one in the
	// query, and Go's Query() drops a query it cannot read (a ; in it, more than
	// 10000 parameters) without a word: either shows a reader a host the other
	// does not. So the query is read strictly, and holds no @.
	if strings.Contains(u.RawQuery, "@") {
		return key + " has an @ in its query."
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return key + " has a query that cannot be read."
	}
	for name := range query {
		if slices.Contains(overrides, strings.ToLower(name)) {
			return key + " sets " + name + " in the query, which overrides the URL."
		}
	}
	cfg, err := pgconn.ParseConfig(raw)
	if err != nil {
		return key + " is not a valid connection string."
	}
	hosts := []string{cfg.Host}
	for _, fb := range cfg.Fallbacks {
		hosts = append(hosts, fb.Host)
	}
	for _, host := range hosts {
		if !db.IsLocalHost(host) {
			return key + ` host "` + host + `" is not localhost, 127.0.0.1 or ::1.`
		}
	}
	if sameDatabase(raw, repoEnvDatabaseURL) {
		return key + " equals DATABASE_URL in the repo .env."
	}
	return ""
}

// hostOf is the host of one host:port of a URL's authority: brackets and port
// removed.
func hostOf(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

// endpoints are the host and port pgconn would try for a connection string, the
// fallbacks too, with every name of this machine as one: localhost, 127.0.0.1
// and ::1 reach the same server.
func endpoints(cfg *pgconn.Config) []string {
	var out []string
	for _, e := range append([]*pgconn.FallbackConfig{{Host: cfg.Host, Port: cfg.Port}}, cfg.Fallbacks...) {
		host := strings.ToLower(e.Host)
		if db.IsLocalHost(host) && !strings.HasPrefix(host, "/") {
			host = "localhost"
		}
		out = append(out, host+":"+strconv.Itoa(int(e.Port)))
	}
	return out
}

// sameDatabase reports whether two URLs name the same database: the same
// database name on a host and port that either one tries, whatever the user, the
// password or the options. Text that is not a connection string is the same
// only when it is equal.
func sameDatabase(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if b == "" {
		return false
	}
	if a == b {
		return true
	}
	ca, errA := pgconn.ParseConfig(a)
	cb, errB := pgconn.ParseConfig(b)
	if errA != nil || errB != nil || ca.Database != cb.Database {
		return false
	}
	theirs := endpoints(cb)
	return slices.ContainsFunc(endpoints(ca), func(e string) bool { return slices.Contains(theirs, e) })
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
	// The user and password of a URL: ://user:pass@host, to the last @ of the
	// word, since a password may hold an @ or a / that was never escaped.
	urlUser = regexp.MustCompile(`(://)\S*@`)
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
// prints a connection string leaks nothing, and a line carries no escape
// sequence or control character.
func failureLines(output string) string {
	var lines, real, mention, plumbing []string
	for l := range strings.SplitSeq(ansi.ReplaceAllString(output, ""), "\n") {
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
	out := make([]string, len(hits))
	for i, l := range hits {
		// In this order: what hides in a line (a zero-width character inside "://")
		// goes first, so redaction sees the line the agent will read, and the cut
		// comes last, so it cannot split a password from its @.
		out[i] = clean(urlUser.ReplaceAllString(clean(l, 0), "$1***@"), maxLineRunes)
	}
	return strings.Join(out, "\n")
}

func passText(tasks []string, secs float64) string {
	return fmt.Sprintf("PASS %s %gs", strings.Join(tasks, ","), secs)
}

func failText(tasks []string, output string) string {
	return "FAIL " + strings.Join(tasks, ",") + "\n" + failureLines(output)
}

// The longest a bun command runs, and how long its pipes get to drain after it
// is killed. A grandchild that outlives its parent keeps the pipes open, so the
// wait would otherwise never end.
const (
	runTimeout = 15 * time.Minute
	waitDelay  = 30 * time.Second
	// maxOutput is how much of a command's output is kept: the last of it.
	maxOutput = 1 << 20
	// outputLines is how many of those lines a failure is read from.
	outputLines = 300
)

// secretKeep are the variables a test needs whatever their names look like.
var secretKeep = []string{"TEST_DATABASE_URL", "CONCURRENCY_DATABASE_URL", "BOT_APP_PASSWORD"}

// scrubSecrets removes from env what a test run must not inherit: every
// database URL of the host (DATABASE_URL and its variants, the bot's, Vercel's
// POSTGRES_ family), the credentials of GitHub, Vercel and AWS, Postgres'
// password and where-to-connect variables, and anything named like a secret, a
// token, a password or a key. Tests that need a credential set it themselves.
// No allowlist: that would break a test that reads a variable nobody listed.
func scrubSecrets(env map[string]string) {
	for key := range env {
		name := strings.ToUpper(key)
		if slices.Contains(secretKeep, name) {
			continue
		}
		switch {
		case slices.Contains([]string{"DISCORD_BOT_DATABASE_URL", "GH_TOKEN", "GITHUB_TOKEN", "PGPASSWORD", "PGSERVICE", "PGHOSTADDR"}, name),
			strings.HasPrefix(name, "DATABASE_URL"), strings.HasPrefix(name, "POSTGRES_"),
			strings.HasPrefix(name, "VERCEL_"), strings.HasPrefix(name, "AWS_"),
			strings.HasSuffix(name, "_SECRET"), strings.HasSuffix(name, "_TOKEN"),
			strings.HasSuffix(name, "_PASSWORD"), strings.HasSuffix(name, "_KEY"):
			delete(env, key)
		}
	}
}

// runChecks runs the tasks through turbo. The bot's database tasks, and test,
// are refused unless TEST_DATABASE_URL (and CONCURRENCY_DATABASE_URL for the
// concurrency suite) pass guardTestDatabase. The child never gets the
// production DATABASE_URL or the bot's, or a credential (scrubSecrets): a test
// reads its database from TEST_DATABASE_URL, which tests/setup/env.ts copies over.
func (r repo) runChecks(ctx context.Context, tasks []string, force bool, run runner) checkResult {
	for _, t := range tasks {
		if _, ok := turboTasks[t]; !ok {
			return checkResult{false, fmt.Sprintf("Refused: task %q is not one of %s", t, strings.Join(checkTasks, ", "))}
		}
	}
	env := environ(os.Environ())
	if slices.ContainsFunc(tasks, func(t string) bool { return slices.Contains(needsTestDatabase, t) }) {
		prod, err := envFileValue(r.path(".env"), "DATABASE_URL")
		if err != nil {
			return checkResult{false, "Refused: the repo .env cannot be read, so it cannot be compared with TEST_DATABASE_URL: " + clean(err.Error(), maxLineRunes)}
		}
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
	scrubSecrets(env)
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

// environ is a process environment as a map.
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
	return runCommand(ctx, dir, "bun", args, env, runTimeout, waitDelay)
}

// tail keeps the last max bytes written to it, so a command that prints without
// end costs a bounded amount of memory. It is safe for one writer and one
// reader at once: the reader may be the caller that gave up waiting for the
// writer.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf[max(0, len(t.buf)-t.max):])
}

// runCommand runs name in a process tree of its own and returns the last of its
// output, which is what a failure is read from. The command passed or failed
// when the program it started exited, whatever it left behind: the whole tree is
// ended then, so a server a test started and forgot, or a process that holds the
// output open, neither outlives the call nor turns a pass into a failure. The
// tree is ended too when the timeout passes or the context ends, and the call
// returns within delay after that even if something got out of the tree and
// still holds the output.
func runCommand(ctx context.Context, dir, name string, args []string, env map[string]string, timeout, delay time.Duration) (output string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the program is fixed by the caller; the arguments are from planChecks, which takes enum tasks
	cmd.Dir = dir
	cmd.WaitDelay = delay
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// One pipe for both streams, read here: the command's own copying would make
	// Wait wait for every process that holds the pipe, not only for the command.
	pr, pw, err := os.Pipe()
	if err != nil {
		return "Failed to start: " + err.Error(), false
	}
	defer func() { _ = pr.Close() }()
	cmd.Stdout, cmd.Stderr = pw, pw
	kill, err := start(cmd)
	_ = pw.Close() // the child has its own; this end must go for the reader to see the end
	if err != nil {
		return "Failed to start: " + err.Error(), false
	}
	out := &tail{max: maxOutput}
	drained := make(chan struct{})
	go func() {
		_, _ = io.Copy(out, pr)
		close(drained)
	}()
	err = cmd.Wait()
	kill()
	select {
	case <-drained:
	case <-time.After(delay):
		// Something outside the tree holds the pipe. What it printed so far is
		// kept; closing pr (deferred) ends the read where the system lets it.
	}
	lines := strings.Split(strings.TrimRight(out.String(), " \t\r\n"), "\n")
	text := strings.Join(lines[max(0, len(lines)-outputLines):], "\n")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		text += "\nerror: timed out after " + timeout.String()
	}
	return text, err == nil
}
