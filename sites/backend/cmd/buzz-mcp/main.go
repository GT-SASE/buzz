// Command buzz-mcp is the buzz repo's MCP server over stdio: what an agent asks
// about the code and the checks, in three tools and one resource, held to the
// byte budgets in budget.txt. It reads the checkout it runs in and the Go
// contract it links, so it lists the RPCs and their access levels by
// reflection, not by parsing a router.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/GT-SASE/buzz/sites/backend/internal/siteurl"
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
	server := newServer(r, env{git: runGit, gh: runGh, run: runBun, live: siteurl.Configured(os.Getenv)}, r.siteVersion(runGit))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return server.Run(ctx, &mcp.StdioTransport{})
}
