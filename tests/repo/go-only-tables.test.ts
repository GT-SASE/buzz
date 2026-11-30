import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "bun:test";

// Tables only the Go backend reads or writes. Drizzle declares them, because
// Drizzle owns the DDL until the Go schema tooling takes over, and nothing else
// in TypeScript may touch them: a TypeScript path to the data would have its own
// idea of what a row means (see docs/go-backend.md, "The outbox").
const GO_ONLY = [
  { table: "buzz_election_announcement", symbol: "electionAnnouncements" },
];

// Where a mention is allowed: the declaration, the migrations that create it,
// the parity harness that leaves it out of its comparison, and this rule.
const ALLOWED = [
  /^packages\/db\/src\/schema\.ts$/,
  /^packages\/db\/drizzle\//,
  /^tests\/parity\/harness\.ts$/,
  /^tests\/repo\/go-only-tables\.test\.ts$/,
];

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
  it("are named by no TypeScript outside the schema, the migrations and the parity harness", () => {
    const roots = [
      "packages",
      "sites/web/src",
      "sites/discord-bot/src",
      "tests",
      "scripts",
    ];
    const offenders: string[] = [];
    for (const file of roots.flatMap((root) => sources(root))) {
      const path = file.replaceAll("\\", "/");
      if (ALLOWED.some((pattern) => pattern.test(path))) continue;
      const text = readFileSync(file, "utf8");
      for (const { table, symbol } of GO_ONLY) {
        if (text.includes(table) || text.includes(symbol)) {
          offenders.push(`${path} names ${table}`);
        }
      }
    }
    expect(offenders).toEqual([]);
  });

  it("are declared in the schema, so the rule is looking at something", () => {
    const schema = readFileSync("packages/db/src/schema.ts", "utf8");
    for (const { symbol } of GO_ONLY) expect(schema).toContain(symbol);
  });
});
