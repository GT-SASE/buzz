package handlers

import (
	"bytes"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"slices"
	"testing"
)

// The routes this router answers, as the TypeScript bot's `GO_ROUTES` must name them
// (sites/discord-bot/src/http/go-routes.ts). The TypeScript test `go-routes.test.ts`
// reads routes.golden.json, so a route Go does not answer cannot be listed there, and a
// route of the TypeScript router that Go lacks fails it. Regenerate after a route moves
// with `go test ./internal/bot/handlers -run TestRoutesGolden -update` from sites/backend,
// and review the diff.

var update = flag.Bool("update", false, "rewrite testdata/routes.golden.json")

const routesGolden = "testdata/routes.golden.json"

// routeTables is the golden file: each surface's keys, sorted. `autocomplete` is the
// command paths whose picker Go answers.
type routeTables struct {
	Commands     []string `json:"commands"`
	Autocomplete []string `json:"autocomplete"`
	Components   []string `json:"components"`
	Modals       []string `json:"modals"`
}

func sortedKeys[V any](m map[string]V) []string {
	keys := slices.Sorted(maps.Keys(m))
	if keys == nil {
		return []string{}
	}
	return keys
}

func TestRoutesGoldenIsWhatTheRouterAnswers(t *testing.T) {
	router, _, err := Registry()
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(routeTables{
		Commands:     sortedKeys(router.commands),
		Autocomplete: sortedKeys(router.autocomplete),
		Components:   sortedKeys(router.components),
		Modals:       sortedKeys(router.modals),
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err := os.WriteFile(routesGolden, got, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(routesGolden) //nolint:gosec // G304: a fixed path of this package.
	if err != nil {
		t.Fatal(err)
	}
	// A checkout may have turned the file's line ends into CRLF.
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("routes.golden.json is stale; run go test ./internal/bot/handlers -run TestRoutesGolden -update and review the diff\ngot:\n%swant:\n%s", got, want)
	}
}
