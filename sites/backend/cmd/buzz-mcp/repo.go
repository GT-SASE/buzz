package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// repo is the checkout the server describes. Every path in a response is
// relative to it, with forward slashes.
type repo struct{ root string }

// findRoot walks up from dir to the directory that holds turbo.json and
// AGENTS.md, which is the repo root: `go run -C sites/backend` starts two
// levels below it.
func findRoot(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if exists(filepath.Join(dir, "turbo.json")) && exists(filepath.Join(dir, "AGENTS.md")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("buzz-mcp: no turbo.json and AGENTS.md above " + dir + "; run it inside the buzz checkout")
		}
		dir = parent
	}
}

func exists(path string) bool {
	_, err := os.Stat(path) //nolint:gosec // a path under the checkout this server describes
	return err == nil
}

func (r repo) path(parts ...string) string {
	return filepath.Join(append([]string{r.root}, parts...)...)
}

func (r repo) read(parts ...string) (string, error) {
	b, err := os.ReadFile(r.path(parts...))
	return string(b), err
}

// list is the names in a directory, sorted, or none when it is not there.
func (r repo) list(parts ...string) []string {
	entries, err := os.ReadDir(r.path(parts...))
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

// rel is file relative to the root, with forward slashes.
func (r repo) rel(file string) string {
	rel, err := filepath.Rel(r.root, file)
	if err != nil {
		return filepath.ToSlash(file)
	}
	return filepath.ToSlash(rel)
}

var envLine = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)

// dotenvValue is the value on the right of KEY=, as dotenv readers take it where
// they agree: a quoted value (", ' or `) is what is inside the quotes, and only a
// comment may follow the closing quote; an unquoted one ends at whitespace and #.
// A value they would read differently is an error: an unclosed quote (Node reads
// it as literal, others run it on to the next line), text after the closing
// quote (Node drops it), or a # that touches the text (Node cuts at it, dotenv
// keeps it). The guard that reads the value must not guess.
func dotenvValue(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if q := v[0]; q == '"' || q == '\'' || q == '`' {
		end := strings.IndexByte(v[1:], q)
		if end < 0 {
			return "", errors.New("has a quote that is not closed on its line")
		}
		if rest := strings.TrimSpace(v[end+2:]); rest != "" && !strings.HasPrefix(rest, "#") {
			return "", errors.New("has text after its closing quote")
		}
		return v[1 : end+1], nil
	}
	if i := strings.IndexByte(v, '#'); i >= 0 {
		// At 0 the whitespace before it went with the "=" (KEY= # note): a comment.
		if i > 0 && v[i-1] != ' ' && v[i-1] != '\t' {
			return "", errors.New("has a # that is not a comment in every reader")
		}
		v = strings.TrimSpace(v[:i])
	}
	return v, nil
}

// envFileValue reads one key out of a dotenv file without loading the file into
// the environment, so the repo's production DATABASE_URL never reaches a child
// process. It is read for one thing: to refuse a TEST_DATABASE_URL naming the
// same database. A key set more than once has its last value. A file that is
// not there, or has no such key, gives "" and no error; one that cannot be read
// to its end, or sets the key to a value readers do not agree on (dotenvValue),
// is an error, because the comparison could not be trusted.
func envFileValue(file, key string) (string, error) {
	f, err := os.Open(file) //nolint:gosec // the repo's .env, named by this package
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	first := true
	found := ""
	for sc.Scan() {
		text := sc.Text()
		if first {
			text, first = strings.TrimPrefix(text, string(rune(0xFEFF))), false
		}
		line := strings.TrimSpace(text)
		if strings.HasPrefix(line, "#") {
			continue
		}
		m := envLine.FindStringSubmatch(line)
		if m == nil || m[1] != key {
			continue
		}
		value, err := dotenvValue(m[2])
		if err != nil {
			return "", fmt.Errorf("%s in %s %w", key, filepath.Base(file), err)
		}
		found = value
		// No break: a key set twice takes its last value, as Node's loadEnvFile,
		// util.parseEnv and bun read it.
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return found, nil
}
