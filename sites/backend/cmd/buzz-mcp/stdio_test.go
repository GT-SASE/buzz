// ports: tests/mcp/mcp-server.test.ts, which runs the server as a child over stdio
package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// asServer is set in the child: the test binary then runs main instead of the tests.
const asServer = "BUZZ_MCP_TEST_AS_SERVER"

func TestMain(m *testing.M) {
	if os.Getenv(asServer) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestServerOverStdio(t *testing.T) {
	r := thisRepo(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // this test binary, run again as the server
	cmd.Dir = r.root
	// No scratch database in the child's environment, so the refusal below needs none set up.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "DATABASE_URL", "TEST_DATABASE_URL", "CONCURRENCY_DATABASE_URL", "DISCORD_BOT_DATABASE_URL":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, asServer+"=1")
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil).
		Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	// The server's version is the site's, computed once at startup.
	got := cs.InitializeResult().ServerInfo
	if got.Name != "buzz" || got.Version != r.siteVersion(runGit) {
		t.Errorf("server = %+v, want buzz %s", got, r.siteVersion(runGit))
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatalf("tools = %+v, %v", tools, err)
	}
	if out, isErr := call(t, cs, "buzz_find", map[string]any{"q": "audit.log", "in": "rpc"}); isErr || !strings.HasPrefix(out, "audit.log  OFFICER  ") {
		t.Errorf("find = %q, error %v", out, isErr)
	}
	guide, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "buzz://AGENTS.md"})
	if err != nil || !strings.Contains(guide.Contents[0].Text, "## MCP server") {
		t.Errorf("guide = %+v, %v", guide, err)
	}
	out, isErr := call(t, cs, "buzz_check", map[string]any{"tasks": []string{"bot:test:db:concurrency"}})
	if !isErr || !strings.HasPrefix(out, "Refused: TEST_DATABASE_URL is not set") {
		t.Errorf("check = %q, error %v", out, isErr)
	}
}
