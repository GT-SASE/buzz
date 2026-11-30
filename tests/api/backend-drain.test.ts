import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(null),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));

// `GO` is empty until a flip, so a test that wants the facade to answer from Go
// routes one procedure there. Everything else is the real module.
const realRouting = await import("../../packages/api/src/backend/routing");
mock.module("../../packages/api/src/backend/routing", () => ({
  ...realRouting,
  routeFor: (path: string) => (path === "election.years" ? "go" : "ts"),
}));

const { callGo, drainAnnouncements } =
  await import("../../packages/api/src/backend/forward");
const { createCaller } = await import("../../packages/api/src/root");

const SECRET = "s".repeat(40);
const DRAIN = "/internal/election/announcements/drain";

type Seen = { path: string; secret: string | null; method: string };

// A stand-in for the Go service: the Connect call answers `years`, with or
// without the drain header, and the drain route answers what `drain` says.
let seen: Seen[] = [];
let drainHeader: string | null = "election";
// The Connect call is refused (a vote for a candidate who is not on the ballot).
let refusing = false;
let drain: () => Response = () => new Response("{}", { status: 200 });
let server: ReturnType<typeof Bun.serve>;
let base: string;

beforeEach(() => {
  seen = [];
  drainHeader = "election";
  refusing = false;
  drain = () => new Response("{}", { status: 200 });
  server = Bun.serve({
    port: 0,
    fetch(request) {
      const path = new URL(request.url).pathname;
      seen.push({
        path,
        secret: request.headers.get("x-buzz-internal"),
        method: request.method,
      });
      if (path === DRAIN) return drain();
      const headers: Record<string, string> = drainHeader
        ? { "x-buzz-drain": drainHeader }
        : {};
      if (refusing) {
        return Response.json(
          { code: "invalid_argument", message: "Request failed." },
          { status: 400, headers },
        );
      }
      return Response.json(
        { years: ["2025-2026"] },
        { headers: drainHeader ? { "x-buzz-drain": drainHeader } : {} },
      );
    },
  });
  base = `http://127.0.0.1:${server.port}`;
  stubEnv("PRIVATE_API_URL", base);
  stubEnv("BACKEND_INTERNAL_SECRET", SECRET);
});

afterEach(async () => {
  await server.stop(true);
  unstubAllEnvs();
});

const years = (options: { onDrain?: () => void; shadow?: boolean } = {}) =>
  callGo("election.years", {}, { cookie: null, ...options });

describe("callGo and the drain header", () => {
  it("tells the caller when Go says an announcement is owed", async () => {
    const onDrain = mock(() => undefined);
    await expect(years({ onDrain })).resolves.toBeDefined();
    expect(onDrain).toHaveBeenCalledTimes(1);
  });

  it("says nothing when Go sets no header, or another value", async () => {
    const onDrain = mock(() => undefined);
    drainHeader = null;
    await years({ onDrain });
    drainHeader = "something else";
    await years({ onDrain });
    expect(onDrain).not.toHaveBeenCalled();
  });

  it("never asks for a drain on a shadow call", async () => {
    const onDrain = mock(() => undefined);
    await years({ onDrain, shadow: true });
    refusing = true;
    await expect(years({ onDrain, shadow: true })).rejects.toBeDefined();
    expect(onDrain).not.toHaveBeenCalled();
  });

  it("asks once when the call fails after a flip, from the error's headers", async () => {
    // A refused vote: the flip it triggered committed and queued its announcement,
    // and Go says so on the error.
    refusing = true;
    const onDrain = mock(() => undefined);
    await expect(years({ onDrain })).rejects.toMatchObject({
      code: "BAD_REQUEST",
    });
    expect(onDrain).toHaveBeenCalledTimes(1);
  });

  it("says nothing when a failed call owes nothing", async () => {
    refusing = true;
    drainHeader = null;
    const onDrain = mock(() => undefined);
    await expect(years({ onDrain })).rejects.toBeDefined();
    expect(onDrain).not.toHaveBeenCalled();
  });
});

describe("drainAnnouncements", () => {
  it("posts to the internal route with the secret, trimmed, and nothing else", async () => {
    stubEnv("BACKEND_INTERNAL_SECRET", `${SECRET}\r\n`);
    await drainAnnouncements();
    expect(seen).toEqual([{ path: DRAIN, secret: SECRET, method: "POST" }]);
  });

  it("logs a refusal by its status, without the secret or the address", async () => {
    drain = () => new Response("unauthorized", { status: 401 });
    const warn = spyOn(console, "warn").mockImplementation(() => undefined);
    try {
      await drainAnnouncements();
      const logged = warn.mock.calls.map((call) => String(call[0])).join("\n");
      expect(logged).toContain('"status":401');
      expect(logged).not.toContain(SECRET);
      expect(logged).not.toContain(base);
    } finally {
      warn.mockRestore();
    }
  });

  it("swallows a failure and logs its name only", async () => {
    stubEnv("PRIVATE_API_URL", "http://127.0.0.1:1");
    const error = spyOn(console, "error").mockImplementation(() => undefined);
    try {
      await expect(drainAnnouncements()).resolves.toBeUndefined();
      const logged = error.mock.calls.map((call) => String(call[0])).join("\n");
      expect(logged).toContain("election.drain");
      expect(logged).not.toContain(SECRET);
      expect(logged).not.toContain("127.0.0.1");
    } finally {
      error.mockRestore();
    }
  });

  it("does nothing, and does not throw, when the backend is not configured", async () => {
    stubEnv("BACKEND_INTERNAL_SECRET", "");
    const error = spyOn(console, "error").mockImplementation(() => undefined);
    try {
      await expect(drainAnnouncements()).resolves.toBeUndefined();
      expect(seen).toEqual([]);
    } finally {
      error.mockRestore();
    }
  });

  it("does not follow a redirect with the secret on the request", async () => {
    drain = () =>
      new Response(null, {
        status: 302,
        headers: { location: `${base}/elsewhere` },
      });
    const error = spyOn(console, "error").mockImplementation(() => undefined);
    try {
      await drainAnnouncements();
    } finally {
      error.mockRestore();
    }
    expect(seen.map((s) => s.path)).toEqual([DRAIN]);
  });
});

describe("the facade", () => {
  const context = (defer?: (task: () => Promise<unknown>) => void) =>
    ({
      db: {},
      session: null,
      headers: new Headers(),
      defer,
    }) as never;

  it("asks for the drain after the response, in defer, and only then", async () => {
    const tasks: (() => Promise<unknown>)[] = [];
    const caller = createCaller(context((task) => tasks.push(task)));

    await caller.election.years();

    // The answer is back and nothing has been asked for yet: the drain is held for
    // after the response.
    expect(seen.map((s) => s.path)).not.toContain(DRAIN);
    expect(tasks).toHaveLength(1);

    await tasks[0]!();
    expect(seen.filter((s) => s.path === DRAIN)).toEqual([
      { path: DRAIN, secret: SECRET, method: "POST" },
    ]);
  });

  it("asks for the drain after a call that failed, too", async () => {
    refusing = true;
    const tasks: (() => Promise<unknown>)[] = [];
    await expect(
      createCaller(context((task) => tasks.push(task))).election.years(),
    ).rejects.toMatchObject({ code: "BAD_REQUEST" });
    expect(tasks).toHaveLength(1);
  });

  it("asks for nothing when Go owes nothing", async () => {
    drainHeader = null;
    const tasks: (() => Promise<unknown>)[] = [];
    await createCaller(context((task) => tasks.push(task))).election.years();
    expect(tasks).toHaveLength(0);
  });

  it("asks for nothing where there is no defer (tests, scripts)", async () => {
    await createCaller(context()).election.years();
    expect(seen.map((s) => s.path)).not.toContain(DRAIN);
  });
});
