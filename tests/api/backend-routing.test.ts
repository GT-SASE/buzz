import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, mock } from "bun:test";
import { getOption } from "@bufbuild/protobuf";
import type { TRPCError } from "@trpc/server";

import {
  Access,
  access,
} from "../../packages/contract/src/gen/buzz/v1/options_pb";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(null),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));

const routing = await import("../../packages/api/src/backend/routing");
const { SERVICES } = await import("../../packages/api/src/backend/forward");
const { appRouter, createCaller } = await import("../../packages/api/src/root");
const { CASES } = await import("../parity/cases");

const {
  GO,
  SHADOW,
  NEVER_SHADOW,
  ROUTE_CALLS,
  routeFor,
  matches,
  currentLists,
} = routing;

afterEach(unstubAllEnvs);

// Any use of the database by a call refused first would be a bug in the call.
const unreachableDb = new Proxy(
  {},
  {
    get(_target, property) {
      throw new Error(`db.${String(property)} was reached`);
    },
  },
);

const procedures = appRouter._def.procedures as unknown as Record<
  string,
  { _def: { type: string } }
>;
const paths = Object.keys(procedures);
// What the upload routes ask of Go has no procedure: `routing.ts` names those calls.
const routeCalls = Object.keys(ROUTE_CALLS);
const routeCall = (path: string) =>
  (ROUTE_CALLS as Record<string, { type: string; level: string } | undefined>)[
    path
  ];
const typeOf = (path: string) =>
  procedures[path]?._def.type ?? routeCall(path)?.type;
const expand = (patterns: readonly string[]) =>
  [...paths, ...routeCalls].filter((path) =>
    patterns.some((pattern) => matches(pattern, path)),
  );

const none = { go: [], shadow: [], forceTs: [] };

describe("routeFor", () => {
  it("sends every procedure to TypeScript while both lists are empty", () => {
    for (const path of paths) {
      expect(routeFor(path, typeOf(path)!, none)).toBe("ts");
    }
  });

  it("serves a listed procedure from Go, by path, by router or by `*`", () => {
    for (const go of [["event.getById"], ["event.*"], ["*"]]) {
      expect(routeFor("event.getById", "query", { ...none, go })).toBe("go");
    }
    expect(
      routeFor("event.listAll", "query", { ...none, go: ["event.getById"] }),
    ).toBe("ts");
    expect(
      routeFor("events.listAll", "query", { ...none, go: ["event.*"] }),
    ).toBe("ts");
  });

  it("shadows a listed query, and never a mutation", () => {
    const lists = { ...none, shadow: ["event.*"] };
    expect(routeFor("event.getById", "query", lists)).toBe("shadow");
    expect(routeFor("event.create", "mutation", lists)).toBe("ts");
  });

  it("never shadows a query that writes", () => {
    for (const path of NEVER_SHADOW) {
      expect(routeFor(path, "query", { ...none, shadow: ["*"] })).toBe("ts");
    }
  });

  it("serves a mutation from Go when it is listed in GO", () => {
    expect(
      routeFor("event.create", "mutation", { ...none, go: ["event.create"] }),
    ).toBe("go");
  });

  it("lets GO win over SHADOW, and BUZZ_FORCE_TS win over both", () => {
    const both = {
      go: ["event.getById"],
      shadow: ["event.getById"],
      forceTs: [],
    };
    expect(routeFor("event.getById", "query", both)).toBe("go");
    for (const forceTs of [["event.getById"], ["event.*"], ["*"]]) {
      expect(routeFor("event.getById", "query", { ...both, forceTs })).toBe(
        "ts",
      );
    }
  });

  it("reads BUZZ_FORCE_TS as a comma separated list, now", () => {
    expect(currentLists().forceTs).toEqual([]);
    stubEnv("BUZZ_FORCE_TS", " event.*, member.list ,");
    expect(currentLists().forceTs).toEqual(["event.*", "member.list"]);
  });
});

type Level = "public" | "member" | "officer" | "superAdmin";

/** What TypeScript requires of the caller of `path`: the builder it was made with. */
async function tsLevel(path: string): Promise<Level> {
  const [router = "", name = ""] = path.split(".");
  stubEnv("BUZZ_FORCE_TS", "*"); // so a path in GO is not sent to Go
  const refusal = async (role: string | null): Promise<TRPCError | null> => {
    const caller = createCaller({
      db: unreachableDb,
      session: role
        ? {
            user: { id: "user-1", role, email: "user@example.com" },
            expires: "2099-01-01T00:00:00.000Z",
          }
        : null,
      headers: new Headers(),
    } as never) as unknown as Record<
      string,
      Record<string, () => Promise<unknown>>
    >;
    try {
      await caller[router]![name]!();
    } catch (error) {
      return error as TRPCError;
    }
    return null;
  };
  if ((await refusal(null))?.code !== "UNAUTHORIZED") return "public";
  const member = await refusal("MEMBER");
  if (member?.code !== "FORBIDDEN") return "member";
  return member.message.startsWith("Super admin") ? "superAdmin" : "officer";
}

const GO_LEVELS: Record<number, Level> = {
  [Access.MEMBER]: "member",
  [Access.OFFICER]: "officer",
  [Access.SUPER_ADMIN]: "superAdmin",
};

/** What the Go method behind `router.name` requires, from its `access` option. */
const goLevels = Object.fromEntries(
  Object.entries(SERVICES).flatMap(([router, service]) =>
    Object.entries(service.method).map(([name, method]) => [
      `${router}.${name}`,
      GO_LEVELS[getOption(method, access)],
    ]),
  ),
) as Record<string, Level | undefined>;

type Facts = {
  cases: readonly { path: string; readOnly?: boolean }[];
  goLevels: Record<string, Level | undefined>;
};

/**
 * The rules a change to `GO` or `SHADOW` must keep. They are a function so they
 * can be shown to fail: with `SHADOW` empty a rule about it only runs in a test.
 */
async function problems(
  lists: { go: readonly string[]; shadow: readonly string[] },
  facts: Facts,
): Promise<string[]> {
  const found: string[] = [];
  for (const pattern of [...lists.go, ...lists.shadow]) {
    if (expand([pattern]).length === 0)
      found.push(`${pattern} matches no procedure`);
  }
  const go = expand(lists.go);
  const shadow = expand(lists.shadow);
  for (const path of shadow) {
    if (routeCall(path))
      found.push(`${path} is a route call, which is never shadowed`);
    if (typeOf(path) !== "query")
      found.push(`${path} is shadowed but is not a query`);
    if (NEVER_SHADOW.includes(path))
      found.push(`${path} writes, so it cannot be shadowed`);
    if (go.includes(path)) found.push(`${path} is in both GO and SHADOW`);
    if (facts.cases.some((c) => c.path === path && !c.readOnly))
      found.push(`${path} is shadowed, so its parity cases must be readOnly`);
  }
  for (const path of [...go, ...shadow]) {
    // A route call has no procedure to run on the TypeScript side of a case:
    // tests/integration/upload-routes.integration.test.ts runs the route as each.
    if (!routeCall(path) && !facts.cases.some((c) => c.path === path))
      found.push(`${path} has no parity case`);
    const goLevel = facts.goLevels[path];
    if (!goLevel) {
      found.push(`${path} has no Go method`);
      continue;
    }
    // Go is the only gate once a call goes there: the session check and the
    // role check of the procedure's TypeScript builder are skipped.
    const required = routeCall(path)?.level ?? (await tsLevel(path));
    if (goLevel !== required)
      found.push(
        `${path}: Go requires ${goLevel} but TypeScript requires ${required}`,
      );
  }
  return found;
}

const casePaths = CASES.map((c) => c.path);

describe("the routing lists in git", () => {
  it("keep every rule", async () => {
    expect(
      await problems({ go: GO, shadow: SHADOW }, { cases: CASES, goLevels }),
    ).toEqual([]);
  });

  it("serve every router from Go, one entry each, and shadow nothing", () => {
    // A new router is a deliberate edit to `GO`: this fails until it is listed.
    const routers = new Set(
      [...paths, ...routeCalls].map((path) => path.split(".")[0]),
    );
    expect([...GO].toSorted()).toEqual(
      [...routers].toSorted().map((router) => `${router}.*`),
    );
    expect(SHADOW).toEqual([]);
  });

  it("are checked by rules that can fail", async () => {
    const some = (
      shadow: string[],
      go: string[] = [],
      facts: Partial<Facts> = {},
    ) => problems({ go, shadow }, { cases: [], goLevels: {}, ...facts });
    expect(await some(["event.nonesuch"])).toContain(
      "event.nonesuch matches no procedure",
    );
    expect(await some(["event.create"])).toContain(
      "event.create is shadowed but is not a query",
    );
    expect(await some(["event.exportAttendance"])).toContain(
      "event.exportAttendance writes, so it cannot be shadowed",
    );
    expect(await some(["event.getById"], ["event.getById"])).toContain(
      "event.getById is in both GO and SHADOW",
    );
    expect(await some(["event.getById"])).toEqual([
      "event.getById has no parity case",
      "event.getById has no Go method",
    ]);
    expect(
      await some(["event.myStats"], [], {
        cases: [{ path: "event.myStats" }],
        goLevels: { "event.myStats": "member" },
      }),
    ).toEqual([
      "event.myStats is shadowed, so its parity cases must be readOnly",
    ]);
    expect(
      await some([], ["member.list"], {
        cases: [{ path: "member.list" }],
        goLevels: { "member.list": "member" },
      }),
    ).toEqual([
      "member.list: Go requires member but TypeScript requires officer",
    ]);
    expect(
      await some([], ["member.setRole"], {
        cases: [{ path: "member.setRole" }],
        goLevels: { "member.setRole": "officer" },
      }),
    ).toEqual([
      "member.setRole: Go requires officer but TypeScript requires superAdmin",
    ]);
    expect(await some(["resume.download"])).toContain(
      "resume.download is a route call, which is never shadowed",
    );
    expect(await some([], ["resume.upload"])).toEqual([
      "resume.upload has no Go method",
    ]);
    expect(
      await some([], ["resume.upload"], {
        goLevels: { "resume.upload": "member" },
      }),
    ).toEqual([]);
    expect(
      await some([], ["resume.*"], {
        cases: [{ path: "resume.mine" }, { path: "resume.remove" }],
        goLevels: {
          "resume.mine": "member",
          "resume.remove": "member",
          "resume.upload": "officer",
          "resume.download": "member",
          "resume.downloadMember": "officer",
        },
      }),
    ).toEqual([
      "resume.upload: Go requires officer but TypeScript requires member",
    ]);
    expect(
      await some(["event.myStats"], ["member.list"], {
        cases: [
          { path: "event.myStats", readOnly: true },
          { path: "member.list" },
        ],
        goLevels: { "event.myStats": "member", "member.list": "officer" },
      }),
    ).toEqual([]);
  });

  it("read each procedure's level from the builder it was made with", async () => {
    expect(await tsLevel("event.myStats")).toBe("member");
    expect(await tsLevel("member.list")).toBe("officer");
    expect(await tsLevel("member.setRole")).toBe("superAdmin");
  });

  it("have a parity case, and a Go method, for what they serve today", () => {
    // `auth.whoami` is the one method with no procedure: its cases run the harness.
    expect(goLevels["auth.whoami"]).toBe("member");
    expect(casePaths).toContain("auth.whoami");
  });
});

describe("the calls the upload routes make", () => {
  it("are no procedure, and each has a Go method at the level the route checks", () => {
    for (const [path, { level }] of Object.entries(ROUTE_CALLS)) {
      expect(paths).not.toContain(path);
      expect(goLevels[path]).toBe(level);
    }
  });

  it("go to Go when listed, by path, router or `*`, and the rollback sends them back", () => {
    for (const go of [["resume.upload"], ["resume.*"], ["*"]]) {
      expect(routeFor("resume.upload", "mutation", { ...none, go })).toBe("go");
      expect(
        routeFor("resume.upload", "mutation", {
          ...none,
          go,
          forceTs: ["resume.*"],
        }),
      ).toBe("ts");
    }
    expect(routeFor("resume.upload", "mutation", none)).toBe("ts");
  });

  it("are not served by Go through another call's path", () => {
    const lists = { ...none, go: ["resume.remove", "headshot.mine"] };
    for (const path of Object.keys(ROUTE_CALLS)) {
      const type = ROUTE_CALLS[path as keyof typeof ROUTE_CALLS].type;
      expect(routeFor(path, type, lists)).toBe("ts");
    }
  });

  it("are never shadowed", () => {
    const lists = { ...none, shadow: ["resume.*", "headshot.*"] };
    for (const path of Object.keys(ROUTE_CALLS)) {
      const type = ROUTE_CALLS[path as keyof typeof ROUTE_CALLS].type;
      expect(routeFor(path, type, lists)).not.toBe("go");
    }
  });
});

describe("NEVER_SHADOW", () => {
  // A query is a writer when its own body records an audit row, takes a rate
  // limit token, runs the lazy election flips or writes a table. A query that
  // writes through a helper is not seen here: the parity harness leaves a
  // shadowed case's tables compared, so a write shows there.
  const WRITES =
    /\b(recordAudit|assertRateLimit|takeToken|runScheduledFlips)\(|\.(insert|update|delete|transaction)\(/;

  function body(path: string): string {
    const [router, name] = path.split(".");
    const lines = readFileSync(
      `packages/api/src/routers/${router}.ts`,
      "utf8",
    ).split("\n");
    const start = lines.findIndex((line) => line.startsWith(`  ${name}: `));
    const length = lines
      .slice(start + 1)
      .findIndex((line) => /^ {2}\w+: /.test(line));
    return lines
      .slice(start, length < 0 ? undefined : start + 1 + length)
      .join("\n");
  }

  const queries = paths.filter((path) => typeOf(path) === "query");

  it("lists every query that writes", () => {
    const writers = queries.filter((path) => WRITES.test(body(path)));
    expect(writers.toSorted()).toEqual([...NEVER_SHADOW].toSorted());
  });

  it("names only queries that exist", () => {
    for (const path of NEVER_SHADOW) expect(queries).toContain(path);
  });
});
