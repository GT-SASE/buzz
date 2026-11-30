import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

const PRELOAD = "tests/setup/env.ts";

/** What the preload leaves in the environment of a fresh process. */
function afterPreload(env: Record<string, string | undefined>) {
  const base: Record<string, string | undefined> = { ...process.env };
  for (const name of ["TEST_DATABASE_URL", "DATABASE_URL", "GMAIL_USER"]) {
    delete base[name];
  }
  const run = Bun.spawnSync(
    [
      process.execPath,
      "--preload",
      `./${PRELOAD}`,
      "-e",
      "console.log(JSON.stringify({d: process.env.DATABASE_URL ?? null, g: process.env.GMAIL_USER ?? null}))",
    ],
    { env: { ...base, ...env } as Record<string, string> },
  );
  expect(run.exitCode).toBe(0);
  return JSON.parse(run.stdout.toString()) as {
    d: string | null;
    g: string | null;
  };
}

describe("test environment", () => {
  it("never loads the repo-root .env", () => {
    const code = readFileSync(PRELOAD, "utf8")
      .replace(/\/\*[\s\S]*?\*\//g, "")
      .replace(/\/\/.*$/gm, "");
    expect(code).not.toMatch(/loadEnvFile|dotenv|["'`/]\.env\b/);
    // Bun's own auto-load of .env stays off for the same reason.
    expect(readFileSync("bunfig.toml", "utf8")).toMatch(/^env = false$/m);
  });

  it("gives the suites TEST_DATABASE_URL, and never the deployment's URL", () => {
    const scratch = "postgresql://u@localhost:5544/scratch";
    expect(
      afterPreload({
        TEST_DATABASE_URL: scratch,
        DATABASE_URL: "postgresql://prod@db.example.com/prod",
      }).d,
    ).toBe(scratch);
    expect(
      afterPreload({ DATABASE_URL: "postgresql://prod@db.example.com/prod" }).d,
    ).toBeNull();
  });

  it("clears the credentials that would send real mail", () => {
    expect(afterPreload({ GMAIL_USER: "chapter@example.com" }).g).toBeNull();
  });
});
