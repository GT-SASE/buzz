package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxSubjectRunes is how much of a commit subject, a status context or an error
// a status line shows. They are written by other people and by tools.
const maxSubjectRunes = 100

// siteRepo is the GitHub repository the status reads.
const siteRepo = "GT-SASE/buzz"

// packageJSON is the part of a workspace's package.json the status reads.
type packageJSON struct {
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Workspaces []string `json:"workspaces"`
}

func (r repo) readPackage(parts ...string) (packageJSON, error) {
	var p packageJSON
	text, err := r.read(append(parts, "package.json")...)
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal([]byte(text), &p)
}

// workspaceDirs is the root ("" ) and each directory the root's workspaces
// globs match, as slash paths.
func (r repo) workspaceDirs() ([]string, error) {
	root, err := r.readPackage()
	if err != nil {
		return nil, err
	}
	dirs := []string{""}
	for _, glob := range root.Workspaces {
		base := strings.TrimSuffix(glob, "/*")
		for _, name := range r.list(base) {
			if exists(r.path(base, name, "package.json")) {
				dirs = append(dirs, path.Join(base, name))
			}
		}
	}
	return dirs, nil
}

// versionMismatches is the workspaces whose package.json version differs from
// the site's, as "name version".
func (r repo) versionMismatches() ([]string, error) {
	site, err := r.readPackage("sites", "web")
	if err != nil {
		return nil, err
	}
	dirs, err := r.workspaceDirs()
	if err != nil {
		return nil, err
	}
	var off []string
	for _, dir := range dirs {
		w, err := r.readPackage(strings.Split(dir, "/")...)
		if err != nil {
			return nil, err
		}
		if w.Version != site.Version {
			off = append(off, w.Name+" "+w.Version)
		}
	}
	return off, nil
}

// git runs git in dir and returns its trimmed output.
type git func(dir string, args ...string) (string, error)

func runGit(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // the program is fixed; the arguments are written in this package
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// versionLine matches the line of package.json that sets its version.
const versionLine = `-G^\s*.version.:`

// siteVersion is the footer's vX.Y.Z, as sites/web/build-version.ts computes it:
// the site package.json's version plus one patch for each first-parent commit
// since that line last changed, rolling into MINOR at 10. A shallow clone has no
// history to count, and the TypeScript would fetch it from the network; this
// answers the package's own version instead, as does a checkout with no git.
func (r repo) siteVersion(g git) string {
	pkg, err := r.readPackage("sites", "web")
	if err != nil {
		return "unknown"
	}
	major, minor, patch, ok := versionParts(pkg.Version)
	if !ok {
		return pkg.Version
	}
	web := r.path("sites", "web")
	if _, err := g(web, "rev-parse", "HEAD"); err != nil {
		return pkg.Version
	}
	if shallow, err := g(web, "rev-parse", "--is-shallow-repository"); err != nil || shallow == "true" {
		return pkg.Version
	}
	base, err := g(web, "log", "-1", "--first-parent", "--format=%H", versionLine, "--", "package.json")
	if err != nil {
		return pkg.Version
	}
	count := []string{"rev-list", "--first-parent", "--count", "HEAD"}
	if base != "" {
		count = append(count, "^"+base)
	}
	n, err := g(web, count...)
	if err != nil {
		return pkg.Version
	}
	merges, err := strconv.Atoi(n)
	if err != nil {
		return pkg.Version
	}
	patches := patch + merges
	return fmt.Sprintf("%d.%d.%d", major, minor+patches/10, patches%10)
}

func versionParts(version string) (major, minor, patch int, ok bool) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var err1, err2, err3 error
	major, err1 = strconv.Atoi(parts[0])
	minor, err2 = strconv.Atoi(parts[1])
	patch, err3 = strconv.Atoi(parts[2])
	return major, minor, patch, err1 == nil && err2 == nil && err3 == nil
}

// commitStatus is one of GitHub's commit statuses.
type commitStatus struct {
	Context     string  `json:"context"`
	State       string  `json:"state"`
	Description *string `json:"description"`
}

// latestVercelStatuses keeps one status per Vercel context. GitHub lists them
// newest first and keeps history.
func latestVercelStatuses(statuses []commitStatus) []commitStatus {
	seen := map[string]bool{}
	var out []commitStatus
	for _, s := range statuses {
		if !strings.Contains(strings.ToLower(s.Context), "vercel") || seen[s.Context] {
			continue
		}
		seen[s.Context] = true
		out = append(out, s)
	}
	return out
}

// ciRun is one GitHub Actions run, as gh prints it.
type ciRun struct {
	Conclusion string `json:"conclusion"`
	Status     string `json:"status"`
	HeadSha    string `json:"headSha"`
	URL        string `json:"url"`
}

func short(sha string) string { return sha[:min(7, len(sha))] }

// formatCiRun is the newest CI run on main; mainSha flags a run for an older
// commit.
func formatCiRun(runs []ciRun, mainSha string) string {
	if len(runs) == 0 {
		return "CI: no runs found"
	}
	r := runs[0]
	state := r.Conclusion
	if state == "" {
		state = r.Status
	}
	stale := ""
	if mainSha != "" && r.HeadSha != mainSha {
		stale = fmt.Sprintf(" (run is for %s, not main's %s)", short(r.HeadSha), short(mainSha))
	}
	notGreen := ""
	if state != "success" {
		notGreen = " NOT GREEN " + r.URL
	}
	return "CI: " + state + stale + notGreen
}

// vercelProject is what follows "Vercel" in a status context ("Vercel – buzz" is
// "buzz"), or "" when the context is only "Vercel".
func vercelProject(context string) string {
	rest := strings.TrimSpace(clean(context, maxSubjectRunes))
	if len(rest) >= 6 && strings.EqualFold(rest[:6], "vercel") {
		rest = rest[6:]
	}
	return strings.Trim(rest, " \t–—-:/")
}

// formatVercel is "ok" when every Vercel deployment succeeded. Otherwise each
// one is named with its state and, for a failure, its description cut at 80
// characters, so the line says which project failed and why.
func formatVercel(statuses []commitStatus) string {
	latest := latestVercelStatuses(statuses)
	if len(latest) == 0 {
		return "none"
	}
	allOK := true
	for _, s := range latest {
		allOK = allOK && s.State == "success"
	}
	if allOK {
		return "ok"
	}
	parts := make([]string, 0, len(latest))
	for _, s := range latest {
		part := s.State
		if s.State == "success" {
			part = "ok"
		} else if s.Description != nil {
			if why := clean(*s.Description, 80); why != "" {
				part += " (" + why + ")"
			}
		}
		if name := vercelProject(s.Context); name != "" {
			part = name + " " + part
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

// formatMain is the main-commit line: sha, subject, Vercel state, then CI.
func formatMain(sha, subject string, statuses []commitStatus, ci string) string {
	return fmt.Sprintf("main %s %s; vercel %s; %s", short(sha), clean(subject, maxSubjectRunes), formatVercel(statuses), ci)
}

// ghFunc runs gh and returns its output.
type ghFunc func(args ...string) (string, error)

func runGh(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", args...).Output() //nolint:gosec // the program is fixed; the arguments are written in this package
	return strings.TrimSpace(string(out)), err
}

// firstLine is the first line of an error, which is all a status line has room
// for, with nothing in it that is not text.
func firstLine(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return clean(line, maxSubjectRunes)
}

// ciStatus is the latest CI conclusion for main. It degrades to a message when
// gh is missing or fails.
func ciStatus(gh ghFunc, mainSha string) string {
	out, err := gh("run", "list", "--repo", siteRepo, "--workflow", "CI", "--branch", "main", "--limit", "1",
		"--json", "conclusion,status,headSha,url,displayTitle")
	if err != nil {
		return "CI: unavailable (" + firstLine(err) + ")"
	}
	var runs []ciRun
	if err := json.Unmarshal([]byte(out), &runs); err != nil {
		return "CI: unavailable (" + firstLine(err) + ")"
	}
	return formatCiRun(runs, mainSha)
}

// mainLine is main's commit, its Vercel deployments and its CI.
func mainLine(gh ghFunc) (string, error) {
	sha, err := gh("api", "repos/"+siteRepo+"/commits/main", "--jq", ".sha")
	if err != nil {
		return "", err
	}
	subject, err := gh("api", "repos/"+siteRepo+"/commits/"+sha, "--jq", `.commit.message | split("\n")[0]`)
	if err != nil {
		return "", err
	}
	raw, err := gh("api", "repos/"+siteRepo+"/commits/"+sha+"/statuses")
	if err != nil {
		return "", err
	}
	var statuses []commitStatus
	if err := json.Unmarshal([]byte(raw), &statuses); err != nil {
		return "", err
	}
	return formatMain(sha, subject, statuses, ciStatus(gh, sha)), nil
}

var footerVersion = regexp.MustCompile(`v(?:<!-- -->)?(\d+\.\d+\.\d+)`)

// liveVersion is the version in the footer of the site at url: SITE_URL, which
// never touches /api/health or any route that reads the database. An empty url
// means SITE_URL is not set.
func liveVersion(ctx context.Context, url string) string {
	if url == "" {
		return "live unknown (SITE_URL not set)"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "live unreachable: " + clean(err.Error(), maxSubjectRunes)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "live unreachable: " + clean(err.Error(), maxSubjectRunes)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return "live unreachable: " + clean(err.Error(), maxSubjectRunes)
	}
	if m := footerVersion.FindSubmatch(body); m != nil {
		return fmt.Sprintf("live v%s (HTTP %d)", m[1], res.StatusCode)
	}
	return fmt.Sprintf("live no version (HTTP %d)", res.StatusCode)
}

// status is the version, the workspaces off it, main's Vercel and CI state, and
// the live footer's version. Each part that fails says so on its own line.
func (r repo) status(ctx context.Context, g git, gh ghFunc, live string) string {
	lines := []string{"version " + r.siteVersion(g)}
	if off, err := r.versionMismatches(); err != nil {
		lines = append(lines, "workspaces unreadable ("+firstLine(err)+")")
	} else if len(off) > 0 {
		lines = append(lines, "MISMATCH "+strings.Join(off, ", "))
	}
	if line, err := mainLine(gh); err != nil {
		lines = append(lines, "github unavailable ("+firstLine(err)+")")
	} else {
		lines = append(lines, line)
	}
	return strings.Join(append(lines, liveVersion(ctx, live)), "\n")
}
