package bot

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The bot's schema has one door. depguard keeps other packages from importing this
// one (.golangci.yml); this test keeps them from reaching the schema around it, with
// SQL of their own.
func TestOnlyThisPackageNamesTheBotSchema(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "..") // sites/backend
	// Where the schema's name belongs: this package, the test databases and migrations
	// that build it, and the migrate package, which applies and adopts them.
	allowed := []string{
		filepath.Join("internal", "db", "bot"),
		filepath.Join("internal", "testdb"),
		filepath.Join("db", "migrations"),
		filepath.Join("internal", "migrate"),
	}
	// The tests of the jobs that run on the bot's tables seed and read rows as the
	// superuser, which is the one thing a test file of another package may do with the
	// schema's name. The MCP server's tests name its tables to check it describes them
	// from the dump. Their non-test code may not.
	allowedTests := []string{
		filepath.Join("internal", "bot", "reminders"),
		filepath.Join("cmd", "server"),
		filepath.Join("cmd", "buzz-mcp"),
		filepath.Join("internal", "bot", "handlers"),
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		for _, dir := range allowed {
			if strings.HasPrefix(rel, dir+string(filepath.Separator)) {
				return nil
			}
		}
		if strings.HasSuffix(rel, "_test.go") {
			for _, dir := range allowedTests {
				if strings.HasPrefix(rel, dir+string(filepath.Separator)) {
					return nil
				}
			}
		}
		source, err := os.ReadFile(path) //nolint:gosec // G304: a Go file of this module, found by the walk.
		if err != nil {
			return err
		}
		if strings.Contains(string(source), "discord_bot") {
			t.Errorf("%s names the discord_bot schema; only internal/db/bot may", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
