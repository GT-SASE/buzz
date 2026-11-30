package main

import (
	"fmt"
	"strings"
)

// kinds are what buzz_find searches, in the order the counts list them.
var kinds = []string{"rpc", "table", "route", "cmd", "migration"}

const pageSize = 50

// entry is one thing buzz_find lists: line is its one-line listing, detail is
// what an exact name returns.
type entry struct{ name, line, detail string }

// load reads one kind from the checkout. Only the kinds searched are read.
func (r repo) load(kind string) ([]entry, error) {
	switch kind {
	case "rpc":
		return r.rpcs(), nil
	case "table":
		return r.tables()
	case "route":
		return r.routes()
	case "cmd":
		return commands()
	case "migration":
		return r.migrations(), nil
	}
	return nil, fmt.Errorf("no kind %q", kind)
}

// find with no q and no kind is a count per kind. Otherwise it is the entries of
// kind (all kinds when unset) whose name contains q, 50 a page. An exact name,
// or a single hit, returns its detail instead of a list.
func (r repo) find(q, kind string, page int) (string, error) {
	needle := strings.ToLower(strings.TrimSpace(q))
	searched := kinds
	if kind != "" {
		searched = []string{kind}
	}
	type hit struct {
		kind string
		entry
	}
	var all []hit
	counts := make([]string, 0, len(searched))
	for _, k := range searched {
		entries, err := r.load(k)
		if err != nil {
			return "", err
		}
		counts = append(counts, fmt.Sprintf("%s %d", k, len(entries)))
		for _, e := range entries {
			if needle == "" || strings.Contains(strings.ToLower(e.name), needle) {
				all = append(all, hit{k, e})
			}
		}
	}
	if needle == "" && kind == "" {
		return strings.Join(counts, "  "), nil
	}
	if len(all) == 0 {
		return "no match", nil
	}

	var exact []hit
	for _, h := range all {
		if strings.ToLower(h.name) == needle {
			exact = append(exact, h)
		}
	}
	if len(exact) == 0 && len(all) == 1 {
		exact = all
	}
	if len(exact) > 0 {
		details := make([]string, len(exact))
		for i, h := range exact {
			details[i] = h.detail
		}
		return strings.Join(details, "\n\n"), nil
	}

	// Compared as a page number before it is multiplied: a huge one must not overflow.
	page = max(page, 1)
	if page > (len(all)-1)/pageSize+1 {
		return fmt.Sprintf("no page %d; %d hits", page, len(all)), nil
	}
	start := (page - 1) * pageSize
	shown := all[start:min(start+pageSize, len(all))]
	var lines []string
	last := ""
	for _, h := range shown {
		if kind == "" && h.kind != last {
			lines = append(lines, h.kind+":")
		}
		last = h.kind
		lines = append(lines, h.line)
	}
	if start+pageSize < len(all) {
		lines = append(lines, fmt.Sprintf("more: page=%d", page+1))
	}
	return strings.Join(lines, "\n"), nil
}
