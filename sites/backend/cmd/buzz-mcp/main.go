// Command buzz-mcp is the buzz repo's MCP server over stdio: what an agent asks
// about the code and the checks, in three tools and one resource, held to the
// byte budgets in packages/mcp/budget.txt. It reads the checkout it runs in and
// the Go contract it links, so it lists the RPCs and their access levels by
// reflection and parses no TypeScript.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	containDescendants()
	from := os.Getenv("BUZZ_ROOT")
	if from == "" {
		from = "."
	}
	root, err := findRoot(from)
	if err != nil {
		return err
	}
	r := repo{root}
	server := newServer(r, env{git: runGit, gh: runGh, run: runBun, live: liveURL}, r.siteVersion(runGit))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return server.Run(ctx, &mcp.StdioTransport{})
}
