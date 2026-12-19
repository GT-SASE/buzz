import { describe, expect, it } from "bun:test";
import { readFileSync } from "node:fs";

// Every bin a script runs here (next, eslint, prettier, tsc, tsrs, buf, shadcn)
// starts with `#!/usr/bin/env node`. `[run] bun = true` in bunfig.toml makes
// `bun run` answer `node` with Bun, but Bun reads bunfig.toml only from the
// directory the script runs in, and turbo runs a workspace's tasks there. So the
// root and each workspace with a non-Go script carry their own.
const pkg = JSON.parse(readFileSync("package.json", "utf8")) as {
  workspaces: string[];
};
const workspaces = pkg.workspaces
  .flatMap((pattern) => [...new Bun.Glob(`${pattern}/package.json`).scanSync()])
  .map((file) => file.replaceAll("\\", "/").replace(/\/package\.json$/, ""))
  .filter((dir) => {
    const { scripts = {} } = JSON.parse(
      readFileSync(`${dir}/package.json`, "utf8"),
    ) as { scripts?: Record<string, string> };
    return Object.values(scripts).some((s) => !s.startsWith("go "));
  });

describe("bun runtime", () => {
  it("finds the JavaScript workspaces", () => {
    for (const dir of ["sites/web", "packages/auth", "packages/contract"]) {
      expect(workspaces).toContain(dir);
    }
  });

  it.each([".", ...workspaces])("runs node as Bun in %s", (cwd) => {
    const run = Bun.spawnSync(
      [
        process.execPath,
        "run",
        "node",
        "-e",
        "console.log(process.versions.bun ?? 'node')",
      ],
      { cwd, stdout: "pipe", stderr: "pipe" },
    );
    expect(run.stdout.toString().trim()).toBe(Bun.version);
  });
});
