// Package backend is the module's root directory, which owns package.json: the
// repo version lives there, one file for every workspace, and Go can only embed
// a file from the directory of the package that asks for it.
package backend

import (
	_ "embed"
	"encoding/json"
)

//go:embed package.json
var packageJSON []byte

// Version is the repo version in package.json, MAJOR.MINOR.0 as every workspace
// has it (tests/repo/versions.test.ts makes them equal). The site's footer adds
// a patch counted from git history, which the Go build on Vercel has no copy of;
// a build that has one sets it with -ldflags (see cmd/server).
func Version() string {
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(packageJSON, &pkg); err != nil || pkg.Version == "" {
		return "dev"
	}
	return pkg.Version
}
