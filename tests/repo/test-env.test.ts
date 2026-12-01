import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

const PRELOAD = "tests/setup/env.ts";

/** A fresh process that loads the preload, started from a clean environment. */
function runPreload(env: Record<string, string | undefined>) {
  const base: Record<string, string | undefined> = { ...process.env };
  for (const name of ["TEST_DATABASE_URL", "DATABASE_URL", "GMAIL_USER"]) {
    delete base[name];
  }
  return Bun.spawnSync(
    [
      process.execPath,
      "--preload",
      `./${PRELOAD}`,
      "-e",
      "console.log(JSON.stringify({d: process.env.DATABASE_URL ?? null, g: process.env.GMAIL_USER ?? null}))",
    ],
    { env: { ...base, ...env } },
  );
}

/** What the preload leaves in the environment of a fresh process. */
function afterPreload(env: Record<string, string | undefined>) {
  const run = runPreload(env);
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

  it("accepts the local scratch databases CI and pgx use", () => {
    for (const url of [
      "postgres://postgres:postgres@localhost:5432/buzz",
      "postgres://postgres@localhost:5432/postgres?sslmode=disable",
      "postgresql://u@127.0.0.1:5544/scratch",
      "postgresql://u@[::1]:5544/scratch",
    ]) {
      expect(afterPreload({ TEST_DATABASE_URL: url }).d).toBe(url);
    }
  });

  it("refuses a TEST_DATABASE_URL that is not a local scratch database", () => {
    for (const url of [
      "postgresql://u:password@ep-cool-rain-123.us-east-2.aws.neon.tech/neondb",
      "postgresql://u:password@db.example.com:5432/x",
      "postgresql://u:password@localhost/x?host=db.example.com",
      "postgresql://u:password@db.example.com#@localhost/x",
      "mysql://u:password@localhost/x",
      "POSTGRES://u:password@localhost/x",
      "postgresql://u:password@localhost/x?a=1;host=db.example.com",
      "postgresql://u:password@localhost/x?a=u@db.example.com",
      "postgresql://u:password@/x",
      " postgresql://u:password@localhost/x",
    ]) {
      const run = runPreload({ TEST_DATABASE_URL: url });
      expect(run.exitCode).not.toBe(0);
      const out = run.stdout.toString() + run.stderr.toString();
      expect(out).toContain("Refusing to run tests");
      expect(out).not.toContain(":password@");
    }
  });

  it("clears the credentials that would send real mail", () => {
    expect(afterPreload({ GMAIL_USER: "chapter@example.com" }).g).toBeNull();
  });
});
