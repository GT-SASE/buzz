package backend

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestVersionIsTheOneInPackageJSON(t *testing.T) {
	raw, err := os.ReadFile("package.json")
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	got := Version()
	if got != pkg.Version {
		t.Fatalf("Version() = %q, package.json says %q", got, pkg.Version)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(got) {
		t.Fatalf("Version() = %q, want MAJOR.MINOR.PATCH, never \"dev\"", got)
	}
}
