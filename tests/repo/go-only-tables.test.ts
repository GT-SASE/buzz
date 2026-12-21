import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "bun:test";

// Tables only the Go backend reads or writes, and nothing in TypeScript may
// touch them: a TypeScript path to the data would have its own idea of what a
// row means (see docs/go-backend.md, "The outbox"). The web reads a few of the
// Go backend's other tables with plain SQL (`sites/web/src/data`) and writes
// none of them.
const GO_ONLY = ["buzz_election_announcement", "electionAnnouncements"];

// Where a mention is allowed: this rule. The goose migration that creates the
// table is SQL.
const ALLOWED = [/^tests\/repo\/go-only-tables\.test\.ts$/];

const SKIP_DIRS = new Set([
  "node_modules",
  ".git",
  ".next",
  ".turbo",
  "dist",
  "internal", // sites/backend/internal: Go
]);

function sources(dir: string, out: string[] = []): string[] {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue;
    const path = join(dir, entry.name);
    if (entry.isDirectory()) sources(path, out);
    else if (/\.(ts|tsx|mjs|js)$/.test(entry.name)) out.push(path);
  }
  return out;
}

describe("tables only Go touches", () => {
  it("are named by no TypeScript", () => {
    const roots = ["packages", "sites/web/src", "tests", "scripts"];
    const offenders: string[] = [];
    for (const file of roots.flatMap((root) => sources(root))) {
      const path = file.replaceAll("\\", "/");
      if (ALLOWED.some((pattern) => pattern.test(path))) continue;
      const text = readFileSync(file, "utf8");
      for (const name of GO_ONLY) {
        if (text.includes(name)) offenders.push(`${path} names ${name}`);
      }
    }
    expect(offenders).toEqual([]);
    // Walking the tree is slow on a loaded machine, so the default 5 s is too short.
  }, 30_000);
});
