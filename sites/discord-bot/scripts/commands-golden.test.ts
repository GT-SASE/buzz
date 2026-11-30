import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";
import { COMMANDS } from "../src/handlers/registry.ts";

// The Go port of command registration (`buzzctl discord register`) is checked against this
// file, so it must be what the registry here gives. After a command changes, run
// `bun cmd/buzzctl/testdata/gen-golden.ts` from sites/backend.
const GOLDEN = new URL(
  "../../backend/cmd/buzzctl/testdata/commands.golden.json",
  import.meta.url,
);

describe("the golden file of commands", () => {
  it("is exactly what this bot registers with Discord", () => {
    expect(readFileSync(GOLDEN, "utf8")).toBe(
      `${JSON.stringify(COMMANDS, null, 2)}\n`,
    );
  });
});
