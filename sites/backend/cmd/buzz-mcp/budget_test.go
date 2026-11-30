// ports: tests/mcp/mcp-budget.test.ts, against the same packages/mcp/budget.txt
package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var budgetLine = regexp.MustCompile(`^(.*\S)\s+(\d+)$`)

// readBudget is `item bytes` per line of packages/mcp/budget.txt, which the
// TypeScript server's test reads too: one set of caps while both servers exist.
func readBudget(t *testing.T, r repo) map[string]int {
	t.Helper()
	text, err := r.read("packages", "mcp", "budget.txt")
	if err != nil {
		t.Fatal(err)
	}
	budget := map[string]int{}
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := budgetLine.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("budget.txt: cannot read %q", line)
		}
		n, _ := strconv.Atoi(m[2])
		budget[m[1]] = n
	}
	return budget
}

// budgetCalls are the buzz_find calls each budget line measures, as the
// TypeScript test makes them.
var budgetCalls = []struct {
	item string
	args map[string]any
}{
	{"find", map[string]any{}},
	{"find in=rpc", map[string]any{"in": "rpc"}},
	{"find in=route", map[string]any{"in": "route"}},
	{"find in=table", map[string]any{"in": "table"}},
	{"find in=cmd", map[string]any{"in": "cmd"}},
	{"find in=migration", map[string]any{"in": "migration"}},
	{"find q=page.create in=rpc", map[string]any{"q": "page.create", "in": "rpc"}},
	{"find q=buzz_page in=table", map[string]any{"q": "buzz_page", "in": "table"}},
	{"find q=discord_bot.events in=table", map[string]any{"q": "discord_bot.events", "in": "table"}},
	{"find q=/event in=cmd", map[string]any{"q": "/event", "in": "cmd"}},
}

func TestBudget(t *testing.T) {
	cs, r := connect(t, refuseEverything(t))
	measured := map[string]int{}

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The lists are measured as `{"tools":[...]}` and `{"resources":[...]}`, which is what
	// the TypeScript server sent. The Go SDK also wraps every list in a protocol envelope
	// (resultType, _meta.serverInfo, ttlMs, cacheScope, about 140 bytes) that nothing here
	// writes, so it is left out of the count.
	listJSON, _ := json.Marshal(map[string]any{"tools": tools.Tools})
	measured["tools/list"] = len(listJSON)
	resources, err := cs.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resJSON, _ := json.Marshal(map[string]any{"resources": resources.Resources})
	measured["resources/list"] = len(resJSON)

	for _, tool := range tools.Tools {
		if len(tool.Description) > 100 {
			t.Errorf("%s: description is %d bytes, over 100", tool.Name, len(tool.Description))
		}
		schema, _ := tool.InputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		for name, p := range props {
			desc, _ := p.(map[string]any)["description"].(string)
			if len(desc) > 30 {
				t.Errorf("%s.%s: description is %d bytes, over 30", tool.Name, name, len(desc))
			}
		}
	}

	for _, c := range budgetCalls {
		out, isErr := call(t, cs, "buzz_find", c.args)
		if isErr {
			t.Fatalf("%s: %s", c.item, out)
		}
		if len(out) > maxResponseBytes {
			t.Errorf("%s: %d bytes, over the hard cap %d", c.item, len(out), maxResponseBytes)
		}
		measured[c.item] = len(out)
	}

	// check and status call out to turbo, gh and the live site, so they are
	// measured at their longest from the formatters that build them.
	var noisy []string
	for i := range 80 {
		noisy = append(noisy, fmt.Sprintf("(fail) %d error TS2322: %s", i, strings.Repeat("x", 300)))
	}
	measured["check PASS"] = len(passText(checkTasks, 612.3))
	measured["check FAIL"] = len(failText(checkTasks, strings.Join(noisy, "\n")))
	longSha := strings.Repeat("a", 40)
	failed := ciRun{Conclusion: "failure", Status: "completed", HeadSha: strings.Repeat("b", 40), URL: "https://github.com/GT-SASE/buzz/actions/runs/12345678901"}
	why := strings.Repeat("d", 99)
	measured["status main line"] = len(formatMain(longSha, strings.Repeat("x", 72),
		[]commitStatus{{Context: "Vercel", State: "failure", Description: &why}},
		formatCiRun([]ciRun{failed}, longSha)))

	budget := readBudget(t, r)
	var items []string
	for item := range measured {
		items = append(items, item)
	}
	slices.Sort(items)
	for _, item := range items {
		if cap, ok := budget[item]; !ok || measured[item] > cap {
			t.Errorf("%s: %d B, budget %v", item, measured[item], budget[item])
		}
		t.Logf("%-40s %5d B  (budget %d)", item, measured[item], budget[item])
	}
	for item := range budget {
		if _, ok := measured[item]; !ok {
			t.Errorf("budget.txt names %q, which nothing measures", item)
		}
	}
}
