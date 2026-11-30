import { readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { SQL } from "bun";

import {
  compare,
  diffPaths,
  outcomeOf,
  type Diff,
  type Outcome,
} from "../../packages/api/src/backend/diff";
import { callGo } from "../../packages/api/src/backend/forward";
import { createCaller } from "../../packages/api/src/root";
import { authConfig } from "../../packages/auth/src/config";
import { sessionCookieName } from "../../packages/contract/src/client";
import { createDb } from "../../packages/db/src/index";
import { guardTestDatabase } from "../../packages/mcp/src/checks";

/**
 * Runs one procedure twice, once as TypeScript and once as Go, each on its own
 * copy of the same seeded database, and compares what they answered and what
 * they left in every table. The Go server is the real binary; its answer comes
 * back through the facade's own conversion (`callGo`), so the conversion is
 * under test too.
 *
 * Needs a disposable local Postgres in TEST_DATABASE_URL (the repo's guard
 * refuses anything else) and the Go toolchain.
 */

/** The fixed callers a case can act as. Their tokens are drawn at start-up. */
export type Who =
  | "member"
  | "officer"
  | "superAdmin"
  | "nameless"
  | "expired"
  | "unknown"
  | "anonymous";

/** What the TypeScript side of a case is given. */
export type TsCall = {
  /** What Auth.js would make of the caller's cookie: `auth()`'s answer. */
  session: Awaited<ReturnType<typeof sessionOf>>;
  input: unknown;
  /** The case's own copy of the database, for a procedure that needs one. */
  sql: SQL;
  /** The real `appRouter` on that database, signed in as the case's caller. */
  caller: ReturnType<typeof createCaller>;
};

export type Case = {
  name: string;
  /** The tRPC path, as `routing.ts` names it. */
  path: string;
  as: Who;
  input?: unknown;
  /**
   * A query that must leave every table as it found it, as one in `SHADOW`
   * must. The harness checks both sides, and calls Go as the facade does for a
   * shadowed query, so Go serves it from its read-only pool.
   */
  readOnly?: boolean;
  /** Runs on each side's fresh copy of the database, before the call. */
  seed?: (sql: SQL) => Promise<void>;
  /** What TypeScript answers: the procedure on `call.caller` when absent. */
  ts?: (call: TsCall) => Promise<unknown>;
  /**
   * Columns each side draws at random for itself (an event's check-in key), as
   * `table.column` and the shape a drawn value has. A value of that shape is
   * blanked before the two sides are compared, and one that is not stays, so a
   * key that is the wrong length still shows.
   */
  drawn?: Record<string, RegExp>;
};

export type Result = {
  /** How the two answers differ, or null. */
  output: Diff | null;
  /** The `table[].column` paths at which the rows left behind differ. */
  rows: string[];
  /**
   * For a `readOnly` case, where either side changed a table: `ts:` or `go:`,
   * then the path. Both sides writing the same thing leaves `rows` empty, so
   * only this shows it.
   */
  writes: string[];
};

function viaRouter(path: string, call: TsCall): Promise<unknown> {
  const [router = "", procedure = ""] = path.split(".");
  const procedures = call.caller as unknown as Record<
    string,
    Record<string, (input: unknown) => Promise<unknown>>
  >;
  return procedures[router]![procedure]!(call.input);
}

// What a server needs to start, and nothing else of this process's environment.
const INHERITED = [
  "PATH",
  "HOME",
  "USERPROFILE",
  "SYSTEMROOT",
  "SystemRoot",
  "TEMP",
  "TMP",
  "PGPASSWORD",
];

const SCHEMA = "sites/backend/db/schema/buzz.sql";
const DAY = 86_400_000;
const SECRET = "p".repeat(40);

const FIXTURES: Record<
  Exclude<Who, "unknown" | "anonymous">,
  { name: string | null; role: string; expires: number }
> = {
  member: { name: "Parity Member", role: "MEMBER", expires: DAY },
  officer: { name: "Parity Officer", role: "ADMIN", expires: DAY },
  superAdmin: { name: "Parity Super", role: "SUPER_ADMIN", expires: DAY },
  nameless: { name: null, role: "MEMBER", expires: DAY },
  expired: { name: "Parity Expired", role: "MEMBER", expires: -DAY },
};

/** What `auth()` returns for a session cookie: the adapter's row, then the callback. */
async function sessionOf(sql: SQL, token: string | undefined) {
  if (!token) return null;
  const [row] = await sql<
    {
      sessionToken: string;
      userId: string;
      expires: Date;
      id: string;
      name: string | null;
      email: string;
      image: string | null;
      role: "MEMBER" | "ADMIN" | "SUPER_ADMIN";
    }[]
  >`select s."sessionToken", s."userId", s.expires, u.id, u.name, u.email, u.image, u.role
      from public.buzz_session s join public.buzz_user u on u.id = s."userId"
      where s."sessionToken" = ${token}`;
  if (!row || row.expires.getTime() <= Date.now()) return null;
  const user = {
    id: row.id,
    name: row.name,
    email: row.email,
    emailVerified: null,
    image: row.image,
    role: row.role,
  };
  return authConfig.callbacks.session({
    session: {
      sessionToken: row.sessionToken,
      userId: row.userId,
      expires: row.expires,
      user,
    },
    user,
  } as never);
}

type Tables = Record<string, unknown[]>;

const UUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g;
const INSTANT =
  /\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}(?::\d{2})?)?/g;

function mask(value: unknown, id: (uuid: string) => string): unknown {
  if (value instanceof Date) return "<ts>";
  if (typeof value === "string") {
    return value.replace(INSTANT, "<ts>").replace(UUID, id);
  }
  if (Array.isArray(value)) return value.map((item) => mask(item, id));
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, mask(item, id)]),
    );
  }
  return value;
}

/**
 * Ids and instants differ between two runs by design, so both become
 * placeholders. Ids are numbered in order of appearance, which keeps a
 * reference from one row to another a reference; rows are put in order first
 * with every id blanked, so which ids were drawn cannot change the numbering.
 */
export function normalize(output: unknown, tables: Tables) {
  const blind = (row: unknown) => JSON.stringify(mask(row, () => "<id>"));
  const ordered = Object.fromEntries(
    Object.entries(tables).map(([name, rows]) => [
      name,
      rows.toSorted((a, b) => blind(a).localeCompare(blind(b))),
    ]),
  );
  const numbered = new Map<string, string>();
  const id = (uuid: string) => {
    if (!numbered.has(uuid)) numbered.set(uuid, `<id${numbered.size + 1}>`);
    return numbered.get(uuid)!;
  };
  return { output: mask(output, id), tables: mask(ordered, id) };
}

/** The same URL on another database of the same server. */
function onDatabase(url: string, name: string): string {
  const u = new URL(url);
  u.pathname = `/${name}`;
  return u.toString();
}

/** Bun's client reads a password from the URL only; CI keeps it in PGPASSWORD. */
function connect(url: string): SQL {
  return new SQL({
    url,
    password: new URL(url).password || process.env.PGPASSWORD,
  });
}

/**
 * Tables only the Go backend reads or writes. TypeScript has no counterpart (it
 * sends an announcement in place and never queues it), so a row Go leaves in one
 * is not a difference between them. What the announcement did is compared in the
 * output, as the notice counts.
 */
const GO_ONLY_TABLES = new Set(["buzz_election_announcement"]);

async function snapshot(sql: SQL): Promise<Tables> {
  const names = await sql<{ table_name: string }[]>`
    select table_name from information_schema.tables
    where table_schema = 'public' and table_name like 'buzz\\_%' order by 1`;
  const tables: Tables = {};
  for (const { table_name } of names) {
    if (GO_ONLY_TABLES.has(table_name)) continue;
    const rows = await sql.unsafe<{ row: unknown }[]>(
      `select to_jsonb(t) as row from public."${table_name}" t`,
    );
    tables[table_name] = rows.map((r) => r.row);
  }
  return tables;
}

/** `tables` with the drawn columns of a case blanked where they have the shape. */
export function blankDrawn(tables: Tables, drawn: Case["drawn"]): Tables {
  if (!drawn) return tables;
  const out: Tables = { ...tables };
  for (const [path, shape] of Object.entries(drawn)) {
    const [table = "", column = ""] = path.split(".");
    out[table] = (out[table] ?? []).map((row) => {
      const cells = row as Record<string, unknown>;
      return typeof cells[column] === "string" && shape.test(cells[column])
        ? { ...cells, [column]: "<drawn>" }
        : row;
    });
  }
  return out;
}

/**
 * The columns a JavaScript Date writes, so a whole millisecond: the place in a
 * waitlist is how many rows joined at or before a Date read back from the table,
 * and a row stored finer than that is counted one short by TypeScript. Both sides
 * must keep to it while both write these tables.
 */
const WHOLE_MS = ["buzz_event_rsvp.createdAt", "buzz_event_waitlist.createdAt"];

/**
 * The columns of `WHOLE_MS` that hold an instant finer than a millisecond, in
 * rows the call wrote: a row of `seeded`, the tables as they stood before the
 * call, is a case's own setup (a seed may use the database's `now()`).
 */
export function finerThanMs(
  side: string,
  tables: Tables,
  seeded: Tables = {},
): string[] {
  const key = (row: unknown) => {
    const { eventId, userId } = row as Record<string, unknown>;
    return `${String(eventId)}|${String(userId)}`;
  };
  return WHOLE_MS.flatMap((path) => {
    const [table = "", column = ""] = path.split(".");
    const old = new Set((seeded[table] ?? []).map(key));
    const fine = (tables[table] ?? []).some((row) => {
      const value = (row as Record<string, unknown>)[column];
      return (
        !old.has(key(row)) &&
        typeof value === "string" &&
        /\.\d{4,}/.test(value)
      );
    });
    return fine
      ? [`${side}:${table}[].${column} is finer than a millisecond`]
      : [];
  });
}

async function freePort(): Promise<number> {
  const probe = Bun.serve({ port: 0, fetch: () => new Response() });
  const { port } = probe;
  await probe.stop(true);
  return port!;
}

export type Harness = {
  run(c: Case): Promise<Result>;
  close(): Promise<void>;
};

export async function startHarness(): Promise<Harness> {
  const guard = guardTestDatabase(process.env, undefined);
  if (!guard.ok) throw new Error(guard.reason);
  const adminUrl = process.env.TEST_DATABASE_URL!;

  const run = Math.random().toString(36).slice(2, 8);
  const template = `parity_template_${run}`;
  const work = `parity_work_${run}`;
  const templateUrl = onDatabase(adminUrl, template);
  const workUrl = onDatabase(adminUrl, work);
  const admin = connect(adminUrl);

  // The Go binary, built once. Windows needs the suffix to run it.
  const binary = join(
    tmpdir(),
    `buzz-parity-${run}${process.platform === "win32" ? ".exe" : ""}`,
  );
  const build = Bun.spawnSync(
    ["go", "build", "-tags", "parity", "-o", binary, "./cmd/server"],
    { cwd: "sites/backend", stderr: "pipe" },
  );
  if (!build.success) {
    throw new Error(`go build failed:\n${build.stderr.toString()}`);
  }

  // The harness calls procedures on the real router for TypeScript's side, and
  // Go through `callGo`: a path listed in GO must not send the first to Go.
  const forced = process.env.BUZZ_FORCE_TS;
  process.env.BUZZ_FORCE_TS = "*";

  const close = async () => {
    if (forced === undefined) delete process.env.BUZZ_FORCE_TS;
    else process.env.BUZZ_FORCE_TS = forced;
    rmSync(binary, { force: true });
    await admin.unsafe(`drop database if exists ${work} with (force)`);
    await admin.unsafe(`drop database if exists ${template} with (force)`);
    await admin.close();
  };
  const reclone = async () => {
    await admin.unsafe(`drop database if exists ${work} with (force)`);
    await admin.unsafe(`create database ${work} template ${template}`);
  };

  // The template: the schema both implementations share, and the callers.
  const tokens = new Map<Who, string>();
  try {
    await admin.unsafe(`create database ${template}`);
    const seed = connect(templateUrl);
    await seed.unsafe(readFileSync(SCHEMA, "utf8"));
    for (const [who, f] of Object.entries(FIXTURES) as [
      keyof typeof FIXTURES,
      (typeof FIXTURES)[keyof typeof FIXTURES],
    ][]) {
      const token = `${crypto.randomUUID()}${crypto.randomUUID()}`;
      tokens.set(who, token);
      const id = `parity-${who}`;
      await seed`insert into public.buzz_user (id, name, email, role) values (${id}, ${f.name}, ${`${who}@parity.test`}, ${f.role})`;
      await seed`insert into public.buzz_session ("sessionToken", "userId", expires) values (${token}, ${id}, ${new Date(Date.now() + f.expires)})`;
    }
    await seed.close();
  } catch (error) {
    await close();
    throw error;
  }
  tokens.set("unknown", `${crypto.randomUUID()}${crypto.randomUUID()}`);

  /** Starts the server on `workUrl`, runs `use` against it, stops it. */
  async function withGo<T>(call: (baseUrl: string) => Promise<T>): Promise<T> {
    const port = await freePort();
    const server = Bun.spawn([binary], {
      env: {
        ...Object.fromEntries(
          INHERITED.flatMap((name) =>
            process.env[name] === undefined ? [] : [[name, process.env[name]]],
          ),
        ),
        DATABASE_URL: workUrl,
        BACKEND_INTERNAL_SECRET: SECRET,
        // The check-in codes of both sides are derived from it.
        ...(process.env.AUTH_SECRET
          ? { AUTH_SECRET: process.env.AUTH_SECRET }
          : {}),
        PORT: String(port),
      },
      stdout: "ignore",
      stderr: "pipe",
    });
    try {
      const baseUrl = `http://127.0.0.1:${port}`;
      for (let tries = 0; ; tries++) {
        if (
          await fetch(`${baseUrl}/healthz`).then(
            (r) => r.ok,
            () => false,
          )
        )
          break;
        if (tries >= 100) {
          server.kill();
          throw new Error(
            `the Go server did not start:\n${await new Response(server.stderr).text()}`,
          );
        }
        await Bun.sleep(100);
      }
      return await call(baseUrl);
    } finally {
      server.kill();
      await server.exited;
    }
  }

  return {
    async run(c) {
      const token = tokens.get(c.as);
      const cookie = token ? `${sessionCookieName()}=${token}` : null;

      // TypeScript's side, on a fresh copy.
      await reclone();
      const tsDb = connect(workUrl);
      await c.seed?.(tsDb);
      const before = await snapshot(tsDb);
      const session = await sessionOf(tsDb, token);
      const own = createDb(workUrl);
      const call: TsCall = {
        session,
        input: c.input,
        sql: tsDb,
        caller: createCaller({
          db: own.db,
          session,
          headers: new Headers(),
        }),
      };
      const ts = await outcomeOf(() =>
        (c.ts ?? viaRouter.bind(null, c.path))(call),
      );
      await own.close();
      const tsTables = blankDrawn(await snapshot(tsDb), c.drawn);
      const fine = finerThanMs("ts", tsTables, before);
      await tsDb.close();

      // Go's, on another fresh copy of the same template.
      await reclone();
      const goDb = connect(workUrl);
      await c.seed?.(goDb);
      const go = await withGo((baseUrl) =>
        outcomeOf(() =>
          callGo(c.path, c.input, {
            cookie,
            shadow: c.readOnly,
            target: { baseUrl, internalSecret: SECRET },
          }),
        ),
      );
      const goTables = blankDrawn(await snapshot(goDb), c.drawn);
      fine.push(...finerThanMs("go", goTables, before));
      await goDb.close();

      const data = (outcome: Outcome) => (outcome.ok ? outcome.data : null);
      const a = normalize(data(ts), tsTables);
      const b = normalize(data(go), goTables);
      const writes: string[] = [];
      if (c.readOnly) {
        const left = (side: string, after: typeof a, output: Outcome) =>
          diffPaths(normalize(data(output), before).tables, after.tables).map(
            (path) => `${side}:${path}`,
          );
        writes.push(...left("ts", a, ts), ...left("go", b, go));
      }
      return {
        output: compare(
          ts.ok ? { ok: true, data: a.output } : ts,
          go.ok ? { ok: true, data: b.output } : go,
        ),
        rows: [...diffPaths(a.tables, b.tables), ...fine],
        writes,
      };
    },
    close,
  };
}
