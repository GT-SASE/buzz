package main

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

const (
	protoDir      = "packages/contract/proto"
	webAppDir     = "sites/web/src/app"
	migrationsDir = "sites/backend/db/migrations/buzz"
	botMigrations = "sites/backend/db/migrations/bot"
)

// lowerFirst is s with its first letter lower-cased: Overview is overview.
func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[n:]
}

// rpcs is every method of every service in the contract, named as the tRPC
// procedure it replaces (AuditService.Log is audit.log, as the facade's GO and
// SHADOW lists name it), with the access level its option sets and the line of
// the .proto that declares it.
func (r repo) rpcs() []entry {
	var out []entry
	protoregistry.GlobalFiles.RangeFilesByPackage("buzz.v1", func(fd protoreflect.FileDescriptor) bool {
		file := path.Join(protoDir, fd.Path())
		text, _ := r.read(strings.Split(file, "/")...)
		lines := strings.Split(text, "\n")
		for i := range fd.Services().Len() {
			svc := fd.Services().Get(i)
			router := lowerFirst(strings.TrimSuffix(string(svc.Name()), "Service"))
			for j := range svc.Methods().Len() {
				m := svc.Methods().Get(j)
				access, _ := proto.GetExtension(m.Options(), buzzv1.E_Access).(buzzv1.Access)
				name := router + "." + lowerFirst(string(m.Name()))
				level := strings.TrimPrefix(access.String(), "ACCESS_")
				where := file
				if n := slices.IndexFunc(lines, func(l string) bool {
					return strings.HasPrefix(strings.TrimSpace(l), "rpc "+string(m.Name())+"(")
				}); n >= 0 {
					where = fmt.Sprintf("%s:%d", file, n+1)
				}
				out = append(out, entry{name, name + "  " + level, name + "  " + level + "  " + where})
			}
		}
		return true
	})
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	return out
}

// routeTag is what kind of page a URL is.
func routeTag(url string) string {
	switch {
	case url == "/api" || strings.HasPrefix(url, "/api/"):
		return "api"
	case url == "/portal/admin" || strings.HasPrefix(url, "/portal/admin/"):
		return "portal admin"
	case url == "/portal" || strings.HasPrefix(url, "/portal/"):
		return "portal member"
	}
	return "marketing"
}

// routes is the Next app's pages and route handlers. Route groups `(x)` and
// parallel slots `@x` are not in the URL.
func (r repo) routes() ([]entry, error) {
	root := r.path(filepath.FromSlash(webAppDir))
	var out []entry
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (d.Name() != "page.tsx" && d.Name() != "route.ts") {
			return nil
		}
		dir, _ := filepath.Rel(root, filepath.Dir(file))
		var segs []string
		for seg := range strings.SplitSeq(filepath.ToSlash(dir), "/") {
			if seg == "." || seg == "" || (strings.HasPrefix(seg, "(") && strings.HasSuffix(seg, ")")) || strings.HasPrefix(seg, "@") {
				continue
			}
			segs = append(segs, seg)
		}
		url := "/" + strings.Join(segs, "/")
		tag := routeTag(url)
		out = append(out, entry{url, url + "  " + tag, url + "  " + tag + "  " + r.rel(file)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("routes: %w", err)
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// migrations is the two sets of goose migrations.
func (r repo) migrations() []entry {
	var out []entry
	for _, set := range []struct{ dir, prefix string }{{migrationsDir, ""}, {botMigrations, "bot/"}} {
		for _, f := range r.list(strings.Split(set.dir, "/")...) {
			if strings.HasSuffix(f, ".sql") {
				out = append(out, entry{set.prefix + f, set.prefix + f, set.dir + "/" + f})
			}
		}
	}
	return out
}

var optionTypes = map[int]string{
	1: "subcommand", 2: "subcommand group", 3: "string", 4: "integer", 5: "boolean",
	6: "user", 7: "channel", 8: "role", 9: "mentionable", 10: "number", 11: "attachment",
}

func describeOption(o handlers.CommandOption, depth int) []string {
	pad := strings.Repeat("  ", depth)
	kind, ok := optionTypes[o.Type]
	if !ok {
		kind = fmt.Sprintf("type %d", o.Type)
	}
	if o.Type == 1 || o.Type == 2 {
		out := []string{strings.TrimRight(fmt.Sprintf("%s%s  (%s)  %s", pad, o.Name, kind, o.Description), " ")}
		for _, sub := range o.Options {
			out = append(out, describeOption(sub, depth+1)...)
		}
		return out
	}
	parts := []string{fmt.Sprintf("%s%s: %s", pad, o.Name, kind)}
	if o.Required {
		parts = append(parts, "required")
	}
	if o.Description != "" {
		parts = append(parts, o.Description)
	}
	return []string{strings.Join(parts, "  ")}
}

// describeCommand is one command with its subcommands and options, as an
// indented block.
func describeCommand(c handlers.CommandDefinition) string {
	out := []string{strings.TrimRight("/"+c.Name+"  "+c.Description, " ")}
	if c.DefaultMemberPermissions != "" {
		out = append(out, "  default_member_permissions: "+c.DefaultMemberPermissions)
	}
	for _, o := range c.Options {
		out = append(out, describeOption(o, 1)...)
	}
	return strings.Join(out, "\n")
}

// commands is the slash commands the Go bot registers, which is what
// `Registry` sends to Discord. A command still served by the TypeScript bot is
// not here until it is ported.
func commands() ([]entry, error) {
	_, defs, err := handlers.Registry()
	if err != nil {
		return nil, fmt.Errorf("commands: %w", err)
	}
	out := make([]entry, 0, len(defs))
	for _, c := range defs {
		out = append(out, entry{"/" + c.Name, strings.TrimRight("/"+c.Name+"  "+c.Description, " "), describeCommand(c)})
	}
	return out, nil
}
