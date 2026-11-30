import { spawn } from "node:child_process";
import { stripVTControlCharacters } from "node:util";

import { readEnvFileValue, repoPath, repoRoot } from "./repo";

export const CHECK_TASKS = [
  "lint",
  "typecheck",
  "format",
  "test",
  "typecheck:tsc",
  "bot:test",
  "bot:test:db",
  "bot:test:db:concurrency",
] as const;
export type CheckTask = (typeof CHECK_TASKS)[number];

/** Turbo task ids per check; see `check` in package.json and turbo.json. */
const TURBO_TASKS: Record<CheckTask, string[]> = {
  lint: ["//#lint"],
  typecheck: ["typecheck", "//#typecheck:self"],
  format: ["//#format:check"],
  test: ["//#test"],
  "typecheck:tsc": ["typecheck:tsc", "//#typecheck:tsc:self"],
  // The bot's own turbo tasks.
  "bot:test": ["test"],
  "bot:test:db": ["test:db"],
  "bot:test:db:concurrency": [],
};

/** Tasks that run test code, so they need a guarded scratch database. */
const NEEDS_TEST_DATABASE = new Set<CheckTask>([
  "test",
  "bot:test",
  "bot:test:db",
  "bot:test:db:concurrency",
]);

const BOT_DIR = "sites/discord-bot";
const CONCURRENCY_SCRIPT = ["run", "--cwd", BOT_DIR, "test:db:concurrency"];

/**
 * The commands a task list expands to, without running anything. The bot's
 * concurrency suite has no turbo task, so it is its own `bun run` command.
 */
export function planChecks(tasks: CheckTask[], force = false): string[][] {
  const turbo = [...new Set(tasks.flatMap((t) => TURBO_TASKS[t]))];
  const plan: string[][] = [];
  if (turbo.length > 0) {
    plan.push(["x", "turbo", "run", ...turbo, ...(force ? ["--force"] : [])]);
  }
  if (tasks.includes("bot:test:db:concurrency")) plan.push(CONCURRENCY_SCRIPT);
  return plan;
}

export type GuardResult = { ok: true } | { ok: false; reason: string };

const LOCAL_HOSTS = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);
const OVERRIDES = ["host", "hostaddr", "dbname", "database", "service"];

/**
 * Refuses to run the test suite against anything but a local scratch database.
 * Pure: the caller passes the repo .env DATABASE_URL (production) in.
 */
export function guardTestDatabase(
  env: Record<string, string | undefined>,
  repoEnvDatabaseUrl: string | undefined,
  key = "TEST_DATABASE_URL",
): GuardResult {
  const url = env[key]?.trim();
  if (!url) {
    return {
      ok: false,
      reason: `${key} is not set in the MCP server's environment. Create a disposable Postgres (pgx) and start the server with ${key} pointing at it.`,
    };
  }
  if (url.toLowerCase().includes("neon.tech")) {
    return { ok: false, reason: `${key} points at neon.tech.` };
  }
  let host: string;
  let parsed: URL;
  try {
    parsed = new URL(url);
    host = parsed.hostname.toLowerCase();
  } catch {
    return { ok: false, reason: `${key} is not a valid URL.` };
  }
  // pgx and libpq let these override the URL's own host and database, so a
  // local-looking URL could dial anywhere (sites/backend/internal/testdb.Guard).
  for (const param of OVERRIDES) {
    if (parsed.searchParams.has(param)) {
      return {
        ok: false,
        reason: `${key} sets ${param} in the query, which overrides the URL.`,
      };
    }
  }
  if (!LOCAL_HOSTS.has(host)) {
    return {
      ok: false,
      reason: `${key} host "${host}" is not localhost, 127.0.0.1 or ::1.`,
    };
  }
  if (url === repoEnvDatabaseUrl?.trim()) {
    return {
      ok: false,
      reason: `${key} equals DATABASE_URL in the repo .env.`,
    };
  }
  return { ok: true };
}

export type CheckResult = { ok: boolean; output: string };

/** bun's failing test and tsc's error: a failure wherever the line sits. */
const HARD = /\(fail\)|\berror TS\d+/;

/**
 * Other lines a tool prints for a failure: `error:`, `Error:` or
 * `TypeError:` at the start (after turbo's `pkg:task: `), eslint's
 * `1:2  error`, prettier's `[warn]`, and `go test`'s `--- FAIL`.
 */
const REAL = /^(?:\S+: )?\s*\w*error:|\s\d+:\d+\s+error\s|\[warn\]|--- FAIL/i;

/** Turbo and bun saying a task failed, which every failure prints. */
const PLUMBING =
  /\bexited (?:\(\d+\)|with code \d+)|^Failed:|\bERR_\w+|\brun failed\b/;

/** Any line that merely mentions an error, such as a passing test's name. */
const MENTION = /\berror\b|\bFAIL\b/i;

/**
 * The lines that say what broke, at most 15, each cut at 160 characters:
 * the real failure lines, else the lines that mention an error, then the
 * turbo and bun lines that say a task failed if there is room. With none of
 * these, the last 10 lines. A passing test named "handles an error" is not a
 * failure, and turbo's summary never pushes a real error out.
 * The user and password in a URL (`://user:pass@host`) are replaced with
 * `***` before the cut, so a test that prints a connection string leaks
 * nothing.
 */
export function failureLines(output: string): string {
  const lines = stripVTControlCharacters(output).split(/\r?\n/).filter(Boolean);
  const real: string[] = [];
  const mention: string[] = [];
  const plumbing: string[] = [];
  for (const l of lines) {
    if (HARD.test(l)) real.push(l);
    else if (PLUMBING.test(l)) plumbing.push(l);
    else if (REAL.test(l)) real.push(l);
    else if (MENTION.test(l)) mention.push(l);
  }
  const lead = real.length > 0 ? real : mention;
  const hits = lead.length > 0 ? [...lead, ...plumbing] : lines.slice(-10);
  return hits
    .slice(0, 15)
    .map((l) => l.replace(/(:\/\/)[^\s/@]+@/g, "$1***@").slice(0, 160))
    .join("\n");
}

export const passText = (tasks: CheckTask[], secs: number) =>
  `PASS ${tasks.join(",")} ${secs}s`;

export const failText = (tasks: CheckTask[], output: string) =>
  `FAIL ${tasks.join(",")}\n${failureLines(output)}`;

export async function runChecks(
  tasks: CheckTask[],
  force = false,
): Promise<CheckResult> {
  const env: NodeJS.ProcessEnv = { ...process.env };
  if (tasks.some((t) => NEEDS_TEST_DATABASE.has(t))) {
    const prod = readEnvFileValue(repoPath(".env"), "DATABASE_URL");
    // The concurrency suite connects through its own URL, so that one is checked too.
    const keys = tasks.includes("bot:test:db:concurrency")
      ? ["TEST_DATABASE_URL", "CONCURRENCY_DATABASE_URL"]
      : ["TEST_DATABASE_URL"];
    for (const key of keys) {
      const guard = guardTestDatabase(env, prod, key);
      if (!guard.ok) return { ok: false, output: `Refused: ${guard.reason}` };
    }
  }
  // Production credentials must never reach a child. Tests get their database
  // from TEST_DATABASE_URL (tests/setup/env.ts copies it over).
  delete env.DATABASE_URL;
  delete env.DISCORD_BOT_DATABASE_URL;
  env.SKIP_ENV_VALIDATION = "1";
  env.MSYS_NO_PATHCONV = "1";

  const started = Date.now();
  for (const args of planChecks(tasks, force)) {
    const r = await runBun(args, env);
    if (!r.ok) return { ok: false, output: failText(tasks, r.output) };
  }
  const secs = Math.round((Date.now() - started) / 100) / 10;
  return { ok: true, output: passText(tasks, secs) };
}

function runBun(args: string[], env: NodeJS.ProcessEnv): Promise<CheckResult> {
  return new Promise((resolve) => {
    const child = spawn("bun", args, { cwd: repoRoot, env });
    let out = "";
    child.stdout.on("data", (d: Buffer) => (out += d.toString()));
    child.stderr.on("data", (d: Buffer) => (out += d.toString()));
    const timer = setTimeout(() => child.kill(), 15 * 60_000);
    child.on("error", (e) => {
      clearTimeout(timer);
      resolve({ ok: false, output: `Failed to start: ${e.message}` });
    });
    child.on("close", (code) => {
      clearTimeout(timer);
      const tail = out.trimEnd().split(/\r?\n/).slice(-300).join("\n");
      resolve({ ok: code === 0, output: tail });
    });
  });
}
