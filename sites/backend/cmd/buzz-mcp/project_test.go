// ports: tests/mcp/mcp-guard.test.ts (latestVercelStatuses, ciStatus, the status line, workspace versions)
package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestLatestVercelStatusesKeepsTheNewestPerContext(t *testing.T) {
	t.Parallel()
	rows := []commitStatus{
		{"Vercel", "success", ptr("done")},
		{"ci/other", "success", ptr("")},
		{"Vercel", "pending", ptr("deploying")},
	}
	got := latestVercelStatuses(rows)
	if len(got) != 1 || got[0].State != "success" {
		t.Errorf("got %+v", got)
	}
}

func TestFormatCiRun(t *testing.T) {
	t.Parallel()
	run := ciRun{Conclusion: "failure", Status: "completed", HeadSha: strings.Repeat("a", 40), URL: "https://github.com/GT-SASE/buzz/actions/runs/1"}
	if got := formatCiRun([]ciRun{run}, ""); !strings.Contains(got, "CI: failure") || !strings.Contains(got, "NOT GREEN") {
		t.Errorf("a red run: %q", got)
	}
	green := run
	green.Conclusion = "success"
	if got := formatCiRun([]ciRun{green}, ""); strings.Contains(got, "NOT GREEN") {
		t.Errorf("a green run: %q", got)
	}
	if got := formatCiRun([]ciRun{run}, strings.Repeat("b", 40)); !strings.Contains(got, "not main's bbbbbbb") {
		t.Errorf("an older commit: %q", got)
	}
	running := run
	running.Conclusion, running.Status = "", "in_progress"
	if got := formatCiRun([]ciRun{running}, ""); !strings.Contains(got, "in_progress") {
		t.Errorf("in progress: %q", got)
	}
	if got := formatCiRun(nil, ""); !strings.Contains(got, "no runs found") {
		t.Errorf("none: %q", got)
	}
}

func TestCiStatus(t *testing.T) {
	t.Parallel()
	missing := func(...string) (string, error) { return "", errors.New("exec: \"gh\": not found\nmore") }
	if got, want := ciStatus(missing, ""), `CI: unavailable (exec: "gh": not found)`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	parsed := func(...string) (string, error) {
		return `[{"conclusion":"failure","status":"completed","headSha":"` + strings.Repeat("a", 40) + `","url":"u"}]`, nil
	}
	if got := ciStatus(parsed, ""); !strings.Contains(got, "failure") {
		t.Errorf("got %q", got)
	}
	garbage := func(...string) (string, error) { return "not json", nil }
	if got := ciStatus(garbage, ""); !strings.HasPrefix(got, "CI: unavailable (") {
		t.Errorf("got %q", got)
	}
}

func TestFormatMain(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("a", 40)
	ok := []commitStatus{{"Vercel", "success", ptr("x")}}
	if got, want := formatMain(sha, "subject", ok, "CI: success"), "main aaaaaaa subject; vercel ok; CI: success"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	bad := []commitStatus{{"Vercel", "failure", ptr(strings.Repeat("d", 200))}}
	if got := formatMain(sha, "s", bad, "CI: success"); !strings.Contains(got, "failure ("+strings.Repeat("d", 80)+")") || strings.Contains(got, strings.Repeat("d", 81)) {
		t.Errorf("a failure cuts its description at 80: %q", got)
	}
	if got := formatMain(sha, "s", nil, "CI: success"); !strings.Contains(got, "vercel none") {
		t.Errorf("none: %q", got)
	}
	// GitHub sends null for a pending status with no description yet.
	pending := []commitStatus{{"Vercel", "pending", nil}}
	if got, want := formatMain(sha, "s", pending, "CI: success"), "main aaaaaaa s; vercel pending; CI: success"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What #234 lost: with several Vercel projects, the line names the one that failed.
func TestFormatMainNamesTheVercelProjectThatFailed(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("a", 40)
	statuses := []commitStatus{
		{"Vercel – buzz", "failure", ptr("Build failed")},
		{"Vercel – docs", "success", ptr("Deployment has completed")},
		{"Vercel – buzz", "pending", ptr("Building")},
		{"Vercel Preview Comments", "pending", nil},
		{"ci/other", "failure", ptr("not vercel")},
	}
	want := "main aaaaaaa s; vercel buzz failure (Build failed), docs ok, Preview Comments pending; CI: success"
	if got := formatMain(sha, "s", statuses, "CI: success"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	allOK := []commitStatus{{"Vercel – buzz", "success", nil}, {"Vercel – docs", "success", nil}}
	if got := formatVercel(allOK); got != "ok" {
		t.Errorf("all ok: %q", got)
	}
}

func TestVercelProject(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Vercel": "", "Vercel – buzz": "buzz", "Vercel - buzz": "buzz", "vercel: buzz-bot": "buzz-bot",
		"Vercel Preview Comments": "Preview Comments", "ci/vercel": "ci/vercel",
	} {
		if got := vercelProject(in); got != want {
			t.Errorf("vercelProject(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeRepo is a checkout with three workspaces, the site's at version 4.2.7.
func fakeRepo(t *testing.T, versions map[string]string) repo {
	t.Helper()
	root := t.TempDir()
	write := func(dir, name, version string, workspaces string) {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
		body := `{"name":"` + name + `","version":"` + version + `"` + workspaces + `}`
		if err := os.WriteFile(filepath.Join(root, dir, "package.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("", "buzz", versions["root"], `,"workspaces":["packages/*","sites/*"]`)
	write("packages/auth", "@buzz/auth", versions["auth"], "")
	write("sites/web", "@buzz/web", versions["web"], "")
	// A directory with no package.json is not a workspace.
	if err := os.MkdirAll(filepath.Join(root, "sites", "scratch"), 0o750); err != nil {
		t.Fatal(err)
	}
	return repo{root}
}

func TestVersionMismatches(t *testing.T) {
	t.Parallel()
	r := fakeRepo(t, map[string]string{"root": "4.2.7", "auth": "4.2.0", "web": "4.2.7"})
	got, err := r.versionMismatches()
	if err != nil || len(got) != 1 || got[0] != "@buzz/auth 4.2.0" {
		t.Errorf("got %v, %v", got, err)
	}
	same := fakeRepo(t, map[string]string{"root": "4.2.7", "auth": "4.2.7", "web": "4.2.7"})
	if got, err := same.versionMismatches(); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

// The real checkout has no workspace off the site's version, which
// tests/repo/versions.test.ts enforces for the whole repo.
func TestThisCheckoutHasNoVersionMismatch(t *testing.T) {
	t.Parallel()
	root, err := findRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := (repo{root}).versionMismatches(); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestSiteVersion(t *testing.T) {
	t.Parallel()
	r := fakeRepo(t, map[string]string{"root": "4.2.0", "auth": "4.2.0", "web": "4.2.0"})
	gitWith := func(shallow string, merges string, fail string) git {
		return func(_ string, args ...string) (string, error) {
			if fail != "" && args[0] == fail {
				return "", errors.New("git failed")
			}
			switch {
			case args[0] == "rev-parse" && args[1] == "HEAD":
				return "abc", nil
			case args[0] == "rev-parse":
				return shallow, nil
			case args[0] == "log":
				if !slices.Contains(args, "--first-parent") {
					t.Errorf("log args = %v, want the merge into main, not the side commit", args)
				}
				return "basecommit", nil
			case args[0] == "rev-list":
				if args[len(args)-1] != "^basecommit" {
					t.Errorf("rev-list args = %v, want the commit the version line last changed on excluded", args)
				}
				return merges, nil
			}
			return "", nil
		}
	}
	for name, tc := range map[string]struct {
		g    git
		want string
	}{
		"counts merges since the version line changed": {gitWith("false", "7", ""), "4.2.7"},
		"rolls into the minor at 10":                   {gitWith("false", "23", ""), "4.4.3"},
		"a shallow clone has no history to count":      {gitWith("true", "7", ""), "4.2.0"},
		"no git at all is the package's version":       {gitWith("false", "7", "rev-parse"), "4.2.0"},
		"a count that fails is the package's version":  {gitWith("false", "7", "rev-list"), "4.2.0"},
		"a count that is not a number":                 {gitWith("false", "many", ""), "4.2.0"},
	} {
		if got := r.siteVersion(tc.g); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	patched := fakeRepo(t, map[string]string{"root": "4.2.5", "auth": "4.2.5", "web": "4.2.5"})
	if got := patched.siteVersion(gitWith("false", "5", "")); got != "4.3.0" {
		t.Errorf("counting on from 4.2.5: %q, want 4.3.0", got)
	}
}

func TestStatusSaysWhichPartIsUnavailable(t *testing.T) {
	t.Parallel()
	r := fakeRepo(t, map[string]string{"root": "4.2.0", "auth": "4.1.0", "web": "4.2.0"})
	noGit := func(string, ...string) (string, error) { return "", errors.New("no git") }
	noGh := func(...string) (string, error) { return "", errors.New("gh: not logged in\nrun gh auth login") }
	out := r.status(context.Background(), noGit, noGh, "http://127.0.0.1:1/")
	lines := strings.Split(out, "\n")
	if len(lines) != 4 || lines[0] != "version 4.2.0" || lines[1] != "MISMATCH @buzz/auth 4.1.0" ||
		lines[2] != "github unavailable (gh: not logged in)" || !strings.HasPrefix(lines[3], "live unreachable: ") {
		t.Errorf("status = %q", out)
	}
}

func TestLiveSaysWhenNoSiteIsSet(t *testing.T) {
	t.Parallel()
	if got := liveVersion(context.Background(), ""); got != "live unknown (SITE_URL not set)" {
		t.Errorf("liveVersion = %q", got)
	}
}
