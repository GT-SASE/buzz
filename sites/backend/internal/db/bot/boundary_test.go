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
	// Where the schema's name belongs: this package, the test databases and dump that
	// build it, and buzzctl, which dumps it.
	allowed := []string{
		filepath.Join("internal", "db", "bot"),
		filepath.Join("internal", "testdb"),
		filepath.Join("db", "schema"),
		filepath.Join("cmd", "buzzctl"),
	}
	// The tests of the handlers set up a guild and read back what a command wrote, as
	// the superuser, which only the schema's own name can do. Their test files only:
	// the handlers' own code still has no way round this package.
	testsOnly := []string{filepath.Join("internal", "bot", "handlers")}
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
		if strings.HasSuffix(path, "_test.go") {
			for _, dir := range testsOnly {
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
