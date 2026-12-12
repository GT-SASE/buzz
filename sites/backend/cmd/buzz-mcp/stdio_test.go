// ports: tests/mcp/mcp-server.test.ts, which runs the server as a child over stdio
package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// asMode is set in a child: the test binary then plays a part instead of running
// the tests. "server" is the MCP server; "hang", "grandchild" and "flood" are the
// commands the process tests run.
const asMode = "BUZZ_MCP_TEST_AS"

func TestMain(m *testing.M) {
	switch os.Getenv(asMode) {
	case "server":
		main()
	case "hang":
		hang()
	case "grandchild":
		heartbeat(os.Getenv("BUZZ_MCP_TEST_BEAT"))
	case "flood":
		flood()
	case "leave":
		leave(0)
	case "leavefail":
		leave(1)
	default:
		os.Exit(m.Run())
	}
}

// hang starts a grandchild that keeps this process's output open, then waits
// for the hour its timeout is meant to cut short.
func hang() {
	grandchild := exec.CommandContext(context.Background(), os.Args[0]) //nolint:gosec // this test binary, run again as the grandchild
	grandchild.Env = append(os.Environ(), asMode+"=grandchild")
	grandchild.Stdout, grandchild.Stderr = os.Stdout, os.Stderr
	if err := grandchild.Start(); err != nil {
		os.Exit(2)
	}
	time.Sleep(time.Hour)
}

// leave starts a grandchild that keeps this process's output open, says it is
// done and exits with code: a test that started a server and forgot it.
func leave(code int) {
	grandchild := exec.CommandContext(context.Background(), os.Args[0]) //nolint:gosec // this test binary, run again as the grandchild
	grandchild.Env = append(os.Environ(), asMode+"=grandchild")
	grandchild.Stdout, grandchild.Stderr = os.Stdout, os.Stderr
	if err := grandchild.Start(); err != nil {
		os.Exit(2)
	}
	// Exit only once the grandchild is running, so the test can tell it was ended.
	for range 200 {
		if _, err := os.Stat(os.Getenv("BUZZ_MCP_TEST_BEAT")); err == nil { //nolint:gosec // the file the test named
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_, _ = os.Stdout.WriteString("child done\n")
	os.Exit(code)
}

// beatEvery is how often heartbeat writes.
const beatEvery = 50 * time.Millisecond

// heartbeat rewrites file every beatEvery with a number that grows, so a test can
// tell whether the process is still alive.
func heartbeat(file string) {
	for i := 1; ; i++ {
		_ = os.WriteFile(file, []byte(strconv.Itoa(i)), 0o600) //nolint:gosec // the file the test named
		time.Sleep(beatEvery)
	}
}

// flood prints about 3 MB, the last line "flood done".
func flood() {
	line := strings.Repeat("x", 99) + "\n"
	for range 30000 {
		_, _ = os.Stdout.WriteString(line)
	}
	_, _ = os.Stdout.WriteString("flood done\n")
}

func TestServerOverStdio(t *testing.T) {
	r := thisRepo(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // this test binary, run again as the server
	cmd.Dir = r.root
	// No scratch database in the child's environment, so the refusal below needs none set up.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "DATABASE_URL", "TEST_DATABASE_URL", "DISCORD_BOT_DATABASE_URL":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, asMode+"=server")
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
	out, isErr := call(t, cs, "buzz_check", map[string]any{"tasks": []string{"test"}})
	if !isErr || !strings.HasPrefix(out, "Refused: TEST_DATABASE_URL is not set") {
		t.Errorf("check = %q, error %v", out, isErr)
	}
}
