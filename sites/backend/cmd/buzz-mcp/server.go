package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxResponseBytes caps every response, so one broad call cannot flood the agent.
const maxResponseBytes = 6000

const cutNote = "\n... cut; narrow q or in"

// capText cuts t at a line break under maxResponseBytes and says so.
func capText(t string) string {
	if len(t) <= maxResponseBytes {
		return t
	}
	room := maxResponseBytes - len(cutNote)
	cut := t[:room]
	if i := strings.LastIndex(cut, "\n"); i >= 0 {
		cut = cut[:i]
	}
	return cut + cutNote
}

func text(t string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: capText(t)}}, IsError: isError}
}

// The tools' schemas are written by hand, as small as they can be: the whole
// tools/list answer is held to a byte budget (budget.txt).
func findSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"q":{"type":"string","description":"substring or exact name"},` +
		`"in":{"enum":` + enumJSON(kinds) + `},` +
		`"page":{"type":"integer"}}}`)
}

func checkSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"tasks":{"type":"array","items":{"enum":` + enumJSON(checkTasks) + `}},` +
		`"force":{"type":"boolean","description":"skip the turbo cache"}},` +
		`"required":["tasks"]}`)
}

func enumJSON(values []string) string {
	b, _ := json.Marshal(values)
	return string(b)
}

// env is what the tools read from outside the repo: git, gh and the live site.
type env struct {
	git  git
	gh   ghFunc
	run  runner
	live string
}

// newServer is the buzz MCP server on r: three tools and the AGENTS.md resource.
func newServer(r repo, e env, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "buzz", Version: version}, nil)
	s.AddReceivingMiddleware(recovering)

	s.AddResource(&mcp.Resource{URI: "buzz://AGENTS.md", Name: "agents-guide", MIMEType: "text/markdown"},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			body, err := r.read("AGENTS.md")
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: req.Params.URI, MIMEType: "text/markdown", Text: body},
			}}, nil
		})

	s.AddTool(&mcp.Tool{
		Name:        "buzz_find",
		Description: "Search rpc, table, route, cmd, migration. No args: counts. An exact name gives detail.",
		InputSchema: findSchema(),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Q    string `json:"q"`
			In   string `json:"in"`
			Page int    `json:"page"`
		}
		if err := arguments(req, &args); err != nil {
			return text("Error: "+err.Error(), true), nil
		}
		if args.In != "" && !slices.Contains(kinds, args.In) {
			return text(fmt.Sprintf("Error: in must be one of %s", strings.Join(kinds, ", ")), true), nil
		}
		out, err := r.find(args.Q, args.In, args.Page)
		if err != nil {
			return text("Error: "+err.Error(), true), nil
		}
		return text(out, false), nil
	})

	s.AddTool(&mcp.Tool{
		Name:        "buzz_check",
		Description: "Run turbo checks. PASS, or the failing lines. test* tasks need a scratch TEST_DATABASE_URL.",
		InputSchema: checkSchema(),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Tasks []string `json:"tasks"`
			Force bool     `json:"force"`
		}
		if err := arguments(req, &args); err != nil {
			return text("Error: "+err.Error(), true), nil
		}
		if len(args.Tasks) == 0 {
			return text("Error: tasks is empty", true), nil
		}
		for _, t := range args.Tasks {
			if !slices.Contains(checkTasks, t) {
				return text(fmt.Sprintf("Error: task %q is not one of %s", t, strings.Join(checkTasks, ", ")), true), nil
			}
		}
		res := r.runChecks(ctx, args.Tasks, args.Force, e.run)
		return text(res.output, !res.ok), nil
	})

	s.AddTool(&mcp.Tool{
		Name:        "buzz_status",
		Description: "Version, workspace mismatches, main's Vercel and CI state, live footer version.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return text(r.status(ctx, e.git, e.gh, e.live), false), nil
	})
	return s
}

// recovering turns a panic in any handler into an error the agent reads, which is
// what the TypeScript server's `guarded` did: one bad call must not end the
// session, because the server runs for as long as the agent does.
func recovering(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
		defer func() {
			if v := recover(); v != nil {
				msg := "internal error: " + clean(fmt.Sprint(v), 200)
				if method == "tools/call" {
					res, err = text("Error: "+msg, true), nil
				} else {
					res, err = nil, errors.New(msg)
				}
			}
		}()
		return next(ctx, method, req)
	}
}

// arguments reads a call's arguments into dst. A call with none is fine.
func arguments(req *mcp.CallToolRequest, dst any) error {
	raw := req.Params.Arguments
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("bad arguments: " + err.Error())
	}
	return nil
}
