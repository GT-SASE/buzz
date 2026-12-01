// ports: tests/mcp/mcp-server.test.ts (over the SDK's in-memory transport, not stdio)
// ports: tests/mcp/mcp-introspection.test.ts, against the Go sources of each kind
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// refuseEverything is an env whose git, gh and bun the test never expects to run.
func refuseEverything(t *testing.T) env {
	t.Helper()
	return env{
		git: func(string, ...string) (string, error) { t.Error("git ran"); return "", context.Canceled },
		gh:  func(...string) (string, error) { t.Error("gh ran"); return "", context.Canceled },
		run: func(context.Context, string, []string, map[string]string) (string, bool) {
			t.Error("bun ran")
			return "", false
		},
		live: "http://127.0.0.1:1/",
	}
}

// connect is the server on this checkout, and a client on the other end of an
// in-memory pair.
func connect(t *testing.T, e env) (*mcp.ClientSession, repo) {
	t.Helper()
	return connectWith(t, e, nil)
}

// connectWith is connect for a server the test may add to first.
func connectWith(t *testing.T, e env, add func(*mcp.Server)) (*mcp.ClientSession, repo) {
	t.Helper()
	root, err := findRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	r := repo{root}
	server := newServer(r, e, "0.0.0")
	if add != nil {
		add(server)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Wait() })
	return cs, r
}

// call is a tool's text and whether it was an error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		tc, ok := c.(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s: content %T", name, c)
		}
		sb.WriteString(tc.Text)
	}
	return sb.String(), res.IsError
}

func TestServerListsThreeToolsAndTheGuide(t *testing.T) {
	cs, _ := connect(t, refuseEverything(t))
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if got := strings.Join(names, " "); got != "buzz_check buzz_find buzz_status" {
		t.Errorf("tools = %s", got)
	}
	// AGENTS.md is a resource, not a tool.
	guide, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "buzz://AGENTS.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(guide.Contents) != 1 || !strings.Contains(guide.Contents[0].Text, "## MCP server") || guide.Contents[0].MIMEType != "text/markdown" {
		t.Errorf("guide = %+v", guide.Contents)
	}
}

func TestFindAnswersFromTheCheckout(t *testing.T) {
	cs, _ := connect(t, refuseEverything(t))
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"an rpc, its level and its proto line": {map[string]any{"q": "audit.log"}, "audit.log  OFFICER  packages/contract/proto/buzz/v1/audit.proto:"},
		"a migration":                          {map[string]any{"q": "00001_baseline.sql", "in": "migration"}, "db/migrations/buzz/00001_baseline.sql"},
		"a bot table":                          {map[string]any{"q": "discord_bot.events", "in": "table"}, "table discord_bot.events"},
		"a buzz table":                         {map[string]any{"q": "buzz_page", "in": "table"}, "slug  varchar(60)"},
		"a route":                              {map[string]any{"q": "cron/discord", "in": "route"}, "/api/cron/discord-reminders  api"},
		"a slash command":                      {map[string]any{"q": "/ping", "in": "cmd"}, "/ping  Check that the bot is responding"},
	} {
		out, isErr := call(t, cs, "buzz_find", tc.args)
		if isErr || !strings.Contains(out, tc.want) {
			t.Errorf("%s: %q (error %v), want it to contain %q", name, out, isErr, tc.want)
		}
	}
}

func TestFindRefusesAnUnknownKind(t *testing.T) {
	cs, _ := connect(t, refuseEverything(t))
	out, isErr := call(t, cs, "buzz_find", map[string]any{"in": "nonsense"})
	if !isErr || !strings.HasPrefix(out, "Error: in must be one of rpc, table") {
		t.Errorf("out = %q, error %v", out, isErr)
	}
	out, isErr = call(t, cs, "buzz_check", map[string]any{"tasks": []string{"deploy"}})
	if !isErr || !strings.HasPrefix(out, `Error: task "deploy" is not one of lint`) {
		t.Errorf("out = %q, error %v", out, isErr)
	}
	out, isErr = call(t, cs, "buzz_check", map[string]any{"tasks": []string{}})
	if !isErr || out != "Error: tasks is empty" {
		t.Errorf("out = %q, error %v", out, isErr)
	}
}

// The bot tasks are guarded: without a scratch DB the call is refused, and
// nothing runs.
func TestCheckIsRefusedWithoutAScratchDatabase(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "")
	t.Setenv("CONCURRENCY_DATABASE_URL", "")
	cs, _ := connect(t, refuseEverything(t))
	out, isErr := call(t, cs, "buzz_check", map[string]any{"tasks": []string{"bot:test:db:concurrency"}})
	if !isErr || !strings.HasPrefix(out, "Refused: TEST_DATABASE_URL is not set") {
		t.Errorf("out = %q, error %v", out, isErr)
	}
}

func TestStatusReadsVersionGithubAndTheLiveFooter(t *testing.T) {
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<footer>v<!-- -->4.7.3</footer>`))
	}))
	t.Cleanup(live.Close)
	e := refuseEverything(t)
	e.live = live.URL
	e.git = func(_ string, args ...string) (string, error) {
		switch args[0] {
		case "rev-parse":
			if args[1] == "--is-shallow-repository" {
				return "true", nil
			}
			return "abc1234", nil
		}
		return "", context.Canceled
	}
	e.gh = func(args ...string) (string, error) {
		switch {
		case args[0] == "api" && strings.HasSuffix(args[1], "/commits/main"):
			return strings.Repeat("a", 40), nil
		case args[0] == "api" && strings.HasSuffix(args[1], "/statuses"):
			return `[{"context":"Vercel – buzz","state":"failure","description":"Build failed"},{"context":"Vercel – docs","state":"success","description":"ok"}]`, nil
		case args[0] == "api":
			return "feat: a subject", nil
		case args[0] == "run":
			return `[{"conclusion":"success","status":"completed","headSha":"` + strings.Repeat("a", 40) + `","url":"u"}]`, nil
		}
		return "", context.Canceled
	}
	cs, _ := connect(t, e)
	out, isErr := call(t, cs, "buzz_status", nil)
	if isErr {
		t.Fatal(out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "version ") {
		t.Fatalf("status = %q", out)
	}
	if want := "main aaaaaaa feat: a subject; vercel buzz failure (Build failed), docs ok; CI: success"; lines[1] != want {
		t.Errorf("main line = %q, want %q", lines[1], want)
	}
	if lines[2] != "live v4.7.3 (HTTP 200)" {
		t.Errorf("live line = %q", lines[2])
	}
}

func TestCapCutsAtALineBreak(t *testing.T) {
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	out := capText(sb.String())
	if len(out) > maxResponseBytes || !strings.HasSuffix(out, "\n... cut; narrow q or in") {
		t.Errorf("cut to %d bytes, ends %q", len(out), out[max(0, len(out)-30):])
	}
	if capText("short") != "short" {
		t.Error("a short answer was cut")
	}
}

// A page number is a page number before it is a count of hits: the largest does not overflow.
func TestFindAnswersAHugePage(t *testing.T) {
	cs, _ := connect(t, refuseEverything(t))
	for _, page := range []int64{math.MaxInt64, math.MaxInt64/50 + 1, 1 << 40, 1000} {
		out, isErr := call(t, cs, "buzz_find", map[string]any{"in": "route", "page": page})
		if isErr || !strings.HasPrefix(out, "no page "+strconv.FormatInt(page, 10)+"; ") {
			t.Errorf("page %d: %q, error %v", page, out, isErr)
		}
	}
	// Below the first page is the first page.
	for _, page := range []int{0, -1, math.MinInt32} {
		first, _ := call(t, cs, "buzz_find", map[string]any{"in": "route", "page": page})
		again, _ := call(t, cs, "buzz_find", map[string]any{"in": "route"})
		if first != again {
			t.Errorf("page %d is not the first page", page)
		}
	}
	// A number that is not an int is a refused call, not a crash.
	out, isErr := call(t, cs, "buzz_find", map[string]any{"page": 1e30})
	if !isErr || !strings.HasPrefix(out, "Error: bad arguments") {
		t.Errorf("1e30: %q, error %v", out, isErr)
	}
}

// One bad call must not end the session: a panic in a handler is an error the
// agent reads, and the next call works.
func TestAPanicIsAToolErrorAndTheSessionGoesOn(t *testing.T) {
	cs, _ := connectWith(t, refuseEverything(t), func(s *mcp.Server) {
		s.AddTool(&mcp.Tool{Name: "boom", InputSchema: json.RawMessage(`{"type":"object"}`)},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				panic("the handler broke " + string(rune(27)) + "[31m")
			})
		s.AddResource(&mcp.Resource{URI: "buzz://boom", Name: "boom"},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				panic("the resource broke")
			})
	})
	out, isErr := call(t, cs, "boom", nil)
	if !isErr || out != "Error: internal error: the handler broke " {
		t.Errorf("boom: %q, error %v", out, isErr)
	}
	if _, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "buzz://boom"}); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("a resource that panics: %v", err)
	}
	if out, isErr := call(t, cs, "buzz_find", map[string]any{"q": "audit.log", "in": "rpc"}); isErr || !strings.HasPrefix(out, "audit.log") {
		t.Errorf("the session after a panic: %q, error %v", out, isErr)
	}
}
