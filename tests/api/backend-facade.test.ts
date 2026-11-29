import {
  afterAll,
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  setSystemTime,
} from "bun:test";

import { TRPCError } from "@trpc/server";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(null),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));

// The routing lists in git are empty; each test puts the procedures it needs on
// them (the file runs isolated, so nothing leaks).
const { GO, SHADOW } = await import("../../packages/api/src/backend/routing");
const lists = {
  set go(paths: string[]) {
    (GO as string[]).splice(0, GO.length, ...paths);
  },
  set shadow(paths: string[]) {
    (SHADOW as string[]).splice(0, SHADOW.length, ...paths);
  },
};

const { createCallerFactory, createTRPCRouter, protectedProcedure } =
  await import("../../packages/api/src/trpc");

// A stand-in for the Go service. `auth.whoami` is the one method it has.
const seen: { path: string; headers: Headers }[] = [];
let answer: () => Response = () => Response.json({});
const go = Bun.serve({
  port: 0,
  fetch(req) {
    seen.push({ path: new URL(req.url).pathname, headers: req.headers });
    return answer();
  },
});
afterAll(() => go.stop(true));

const secret = "s".repeat(32);
const ada = {
  id: "user-1",
  email: "ada@example.com",
  name: "Ada",
  role: "ADMIN",
} as const;
const fromGo = (role: string) =>
  Response.json({ id: "user-1", email: "ada@example.com", name: "Ada", role });

let tsCalls = 0;
const router = createTRPCRouter({
  auth: createTRPCRouter({
    whoami: protectedProcedure.query(() => {
      tsCalls++;
      return ada;
    }),
    rename: protectedProcedure.mutation(() => {
      tsCalls++;
      return "renamed";
    }),
  }),
});

type Recorded = { values: Record<string, unknown> | null };
function context(
  overrides: {
    defer?: (task: () => Promise<unknown>) => void;
    session?: null;
  } = {},
) {
  const recorded: Recorded = { values: null };
  const db = {
    insert: () => ({
      values: (values: Record<string, unknown>) => {
        recorded.values = values;
        return { onConflictDoUpdate: () => Promise.resolve() };
      },
    }),
  };
  return {
    recorded,
    caller: createCallerFactory(router)({
      db,
      session: { user: { id: "user-1", role: "ADMIN" }, expires: "2099-01-01" },
      headers: new Headers({ cookie: "theme=dark; authjs.session-token=tok" }),
      ...overrides,
    } as never),
  };
}

beforeEach(() => {
  stubEnv("PRIVATE_API_URL", go.url.origin);
  stubEnv("BACKEND_INTERNAL_SECRET", secret);
});
afterEach(() => {
  unstubAllEnvs();
  lists.go = [];
  lists.shadow = [];
  seen.length = 0;
  tsCalls = 0;
  answer = () => Response.json({});
});

describe("with both lists empty", () => {
  it("answers from TypeScript and never calls Go", async () => {
    expect(await context().caller.auth.whoami()).toEqual(ada);
    expect(await context().caller.auth.rename()).toBe("renamed");
    expect(seen).toHaveLength(0);
  });
});

describe("a procedure in GO", () => {
  it("is answered by Go, in the shape TypeScript returns, with the caller's session", async () => {
    lists.go = ["auth.whoami"];
    answer = () => fromGo("ROLE_ADMIN");

    expect(await context().caller.auth.whoami()).toEqual(ada);
    expect(tsCalls).toBe(0);
    expect(seen).toHaveLength(1);
    expect(seen[0]?.path).toBe("/rpc/buzz.v1.AuthService/Whoami");
    expect(seen[0]?.headers.get("x-buzz-session")).toBe("tok");
    expect(seen[0]?.headers.get("x-buzz-internal")).toBe(secret);
  });

  it("turns a refusal from Go into the TRPCError it was", async () => {
    lists.go = ["auth.whoami"];
    answer = () =>
      Response.json(
        { code: "permission_denied", message: "Officer access required." },
        { status: 403 },
      );

    await expect(context().caller.auth.whoami()).rejects.toMatchObject({
      code: "FORBIDDEN",
      message: "Officer access required.",
    });
  });

  it("is unavailable, naming no host, when the backend is not configured", async () => {
    lists.go = ["auth.whoami"];
    unstubAllEnvs();
    await expect(context().caller.auth.whoami()).rejects.toMatchObject({
      code: "SERVICE_UNAVAILABLE",
    });
  });

  it("is unavailable, and nothing is sent, when PRIVATE_API_URL is not http or https", async () => {
    lists.go = ["auth.whoami"];
    for (const url of [
      "file:///etc/passwd",
      "ftp://example.com",
      "not a url",
    ]) {
      stubEnv("PRIVATE_API_URL", url);
      await expect(context().caller.auth.whoami()).rejects.toMatchObject({
        code: "SERVICE_UNAVAILABLE",
      });
    }
    expect(seen).toHaveLength(0);
  });

  it("does not tell the browser the app and the service disagree about the secret", async () => {
    lists.go = ["auth.whoami"];
    answer = () =>
      Response.json(
        { code: "unauthenticated", message: "Internal secret required." },
        { status: 401 },
      );
    await expect(context().caller.auth.whoami()).rejects.toMatchObject({
      code: "SERVICE_UNAVAILABLE",
      message: "SERVICE_UNAVAILABLE",
    });
  });

  it("does not pass on the message of an Internal error connect-es raised itself", async () => {
    lists.go = ["auth.whoami"];
    // A reply that is not Connect: connect-es raises an Internal error that
    // names the content type it saw.
    answer = () =>
      new Response("<html></html>", {
        headers: { "content-type": "text/html" },
      });
    const error = (await context()
      .caller.auth.whoami()
      .catch((e: unknown) => e)) as TRPCError;
    expect(error).toBeInstanceOf(TRPCError);
    expect(error.message).toBe(error.code);
  });

  it("goes back to TypeScript under BUZZ_FORCE_TS", async () => {
    lists.go = ["auth.whoami"];
    stubEnv("BUZZ_FORCE_TS", "auth.*");

    expect(await context().caller.auth.whoami()).toEqual(ada);
    expect(tsCalls).toBe(1);
    expect(seen).toHaveLength(0);
  });
});

describe("a query in SHADOW", () => {
  it("answers from TypeScript at once, and asks Go only afterwards", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_ADMIN");
    const deferred: (() => Promise<unknown>)[] = [];
    const { caller, recorded } = context({
      defer: (task) => void deferred.push(task),
    });

    expect(await caller.auth.whoami()).toEqual(ada);
    expect(seen).toHaveLength(0);
    expect(deferred).toHaveLength(1);

    await deferred[0]!();
    expect(seen).toHaveLength(1);
    expect(seen[0]?.headers.get("x-buzz-session")).toBe("tok");
    expect(recorded.values).toBeNull();
  });

  it("records a difference by path and field, never by value", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_MEMBER");
    const deferred: (() => Promise<unknown>)[] = [];
    const { caller, recorded } = context({
      defer: (task) => void deferred.push(task),
    });

    await caller.auth.whoami();
    await deferred[0]!();

    expect(recorded.values).toEqual({
      path: "auth.whoami",
      kind: "output",
      fields: ["role"],
      userId: "user-1",
    });
    expect(JSON.stringify(recorded.values)).not.toMatch(/MEMBER|ADMIN|ada@/);
  });

  it("writes no row when Go cannot be reached, logs it at most once a minute, and still answers", async () => {
    lists.shadow = ["auth.whoami"];
    const refused = Bun.serve({ port: 0, fetch: () => new Response() });
    const { origin } = refused.url;
    await refused.stop(true);
    stubEnv("PRIVATE_API_URL", origin);

    const warn = console.warn;
    const logged: string[] = [];
    console.warn = (line: string) => void logged.push(line);
    try {
      for (let i = 0; i < 3; i++) {
        const deferred: (() => Promise<unknown>)[] = [];
        const { caller, recorded } = context({
          defer: (task) => void deferred.push(task),
        });
        expect(await caller.auth.whoami()).toEqual(ada);
        await deferred[0]!();
        expect(recorded.values).toBeNull();
      }
      expect(logged).toHaveLength(1);
      expect(JSON.parse(logged[0]!)).toMatchObject({
        event: "parity.unreached",
        path: "auth.whoami",
        code: "SERVICE_UNAVAILABLE",
        count: 1,
      });

      setSystemTime(new Date(Date.now() + 61_000));
      await context().caller.auth.whoami();
      expect(logged).toHaveLength(2);
      expect(JSON.parse(logged[1]!)).toMatchObject({ count: 3 });
    } finally {
      console.warn = warn;
      setSystemTime();
    }
  });

  it("marks its call to Go as a shadow call, which a call served by Go is not", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_ADMIN");
    await context().caller.auth.whoami();
    expect(seen[0]?.headers.get("x-buzz-shadow")).toBe("1");

    lists.shadow = [];
    lists.go = ["auth.whoami"];
    await context().caller.auth.whoami();
    expect(seen[1]?.headers.get("x-buzz-shadow")).toBeNull();
  });

  it("compares only signed-in calls", async () => {
    lists.shadow = ["auth.whoami"];
    const deferred: (() => Promise<unknown>)[] = [];
    const { caller } = context({
      session: null,
      defer: (task) => void deferred.push(task),
    });
    // protectedProcedure refuses the visitor; nothing is queued behind it.
    await expect(caller.auth.whoami()).rejects.toMatchObject({
      code: "UNAUTHORIZED",
    });
    expect(deferred).toHaveLength(0);
    expect(seen).toHaveLength(0);
  });

  it("compares a sample: at most 60 calls a minute for each procedure", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_ADMIN");
    setSystemTime(new Date(Date.now() + 3_600_000));
    try {
      for (let i = 0; i < 70; i++) await context().caller.auth.whoami();
      expect(seen).toHaveLength(60);

      setSystemTime(new Date(Date.now() + 61_000));
      await context().caller.auth.whoami();
      expect(seen).toHaveLength(61);
    } finally {
      setSystemTime();
    }
  });

  it("never fails the response, whatever the comparison does", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_MEMBER");
    const errors = mock(() => undefined);
    const log = console.error;
    console.error = errors;
    const { caller } = createCallerPair();
    try {
      expect(await caller.auth.whoami()).toEqual(ada);
    } finally {
      console.error = log;
    }
    expect(errors).toHaveBeenCalledTimes(1);
  });

  it("runs in place where there is no defer, as in a test or a script", async () => {
    lists.shadow = ["auth.whoami"];
    answer = () => fromGo("ROLE_ADMIN");
    await context().caller.auth.whoami();
    expect(seen).toHaveLength(1);
  });

  it("is never applied to a mutation", async () => {
    lists.shadow = ["auth.rename"];
    expect(await context().caller.auth.rename()).toBe("renamed");
    expect(seen).toHaveLength(0);
  });
});

/** A caller whose database refuses the diff, to show a failed record is contained. */
function createCallerPair() {
  const failing = {
    insert: () => ({
      values: () => ({
        onConflictDoUpdate: () => Promise.reject(new Error("db down")),
      }),
    }),
  };
  return {
    caller: createCallerFactory(router)({
      db: failing,
      session: { user: { id: "user-1", role: "ADMIN" }, expires: "2099-01-01" },
      headers: new Headers(),
    } as never),
  };
}
