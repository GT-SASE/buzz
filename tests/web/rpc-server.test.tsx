import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";
import * as React from "react";

import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { dehydrate } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

// React's `cache` memoizes for the length of one server render and is a
// pass-through anywhere else. This stands in for a render: a fresh `memo` is a new one.
let memo = new Map<unknown, unknown>();
mock.module("react", () => ({
  ...React,
  default: React,
  cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A): R => {
      if (!memo.has(fn)) memo.set(fn, fn(...args));
      return memo.get(fn) as R;
    },
}));

const afters: (() => unknown)[] = [];
let cookie: string | null = null;
mock.module("server-only", () => ({}));
mock.module("next/headers", () => ({
  headers: () => Promise.resolve(new Headers(cookie ? { cookie } : {})),
}));
mock.module("next/server", () => ({
  after: (task: () => unknown) => afters.push(task),
}));

const { AnnouncementService } =
  await import("../../packages/contract/src/gen/buzz/v1/announcement_pb");
const { HydrateClient } = await import("../../sites/web/src/rpc/hydrate");
const { getQueryClient, load, prefetch } =
  await import("../../sites/web/src/rpc/server");

const SECRET = "s".repeat(40);
const get = AnnouncementService.method.get;

type Call = {
  url: string;
  headers: Headers;
  body: string;
  redirect?: RequestRedirect;
};
let calls: Call[];
let answer: () => Response;

const banner = () =>
  new Response(
    JSON.stringify({
      enabled: true,
      message: "Welcome back",
      updatedAt: "2026-11-30T12:00:00Z",
    }),
    { headers: { "content-type": "application/json" } },
  );

beforeEach(() => {
  memo = new Map();
  afters.length = 0;
  calls = [];
  cookie = "theme=dark; authjs.session-token=tok-123";
  answer = banner;
  spyOn(console, "warn").mockImplementation(() => undefined);
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", SECRET);
  spyOn(globalThis, "fetch").mockImplementation(((
    url: string,
    init: { headers: HeadersInit; body?: string; redirect?: RequestRedirect },
  ) => {
    calls.push({
      url,
      headers: new Headers(init.headers),
      body: init.body ?? "",
      redirect: init.redirect,
    });
    return Promise.resolve(answer());
  }) as unknown as typeof fetch);
});
afterEach(() => {
  cleanup();
  unstubAllEnvs();
  spyOn(console, "warn").mockRestore();
  spyOn(globalThis, "fetch").mockRestore();
});

describe("the server's Connect client", () => {
  it("calls Go over the private address as the member whose request it is", async () => {
    const answered = await load(get, {});

    expect(answered.message).toBe("Welcome back");
    expect(answered.updatedAt?.seconds).toBe(1_796_040_000n);
    expect(calls).toHaveLength(1);
    expect(calls[0]?.url).toBe(
      "http://backend.internal:8080/rpc/buzz.v1.AnnouncementService/Get",
    );
    expect(calls[0]?.headers.get("x-buzz-internal")).toBe(SECRET);
    expect(calls[0]?.headers.get("x-buzz-session")).toBe("tok-123");
    expect(calls[0]?.headers.get("x-buzz-shadow")).toBeNull();
    expect(calls[0]?.headers.get("cookie")).toBeNull();
  });

  it("never follows a redirect with the secret and the session on the request, for a call or a drain", async () => {
    await load(get, {});
    expect(calls[0]?.redirect).toBe("error");

    // The drain carries the secret too.
    answer = () =>
      new Response("{}", {
        headers: {
          "content-type": "application/json",
          "x-buzz-drain": "election",
        },
      });
    memo = new Map();
    await load(get, {});
    await afters[0]?.();
    expect(calls.at(-1)?.url).toContain("/internal/");
    expect(calls.at(-1)?.redirect).toBe("error");
  });

  it("calls as nobody when the request has no session", async () => {
    cookie = null;
    await load(get, {});
    expect(calls[0]?.headers.get("x-buzz-session")).toBeNull();
    expect(calls[0]?.headers.get("x-buzz-internal")).toBe(SECRET);
  });

  it("fails before any request when the deployment names no backend", async () => {
    stubEnv("PRIVATE_API_URL", "ftp://backend.internal");
    const failure = await load(get, {}).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(ConnectError);
    expect((failure as ConnectError).code).toBe(Code.Unavailable);
    expect(calls).toEqual([]);
  });

  it("keeps what a prefetch fetched in the request's query client, under the key a hook builds", async () => {
    await prefetch(get, {});

    const queries = getQueryClient().getQueryCache().getAll();
    expect(queries).toHaveLength(1);
    expect(queries[0]?.state.status).toBe("success");
    expect(queries[0]?.queryKey).toEqual([
      "connect-query",
      {
        serviceName: "buzz.v1.AnnouncementService",
        methodName: "Get",
        transport: "buzz-rpc",
        cardinality: "finite",
        input: {},
      },
    ]);
  });

  it("swallows a failed prefetch and leaves the browser to ask again", async () => {
    answer = () =>
      new Response(JSON.stringify({ code: "unavailable", message: "down" }), {
        status: 503,
        headers: { "content-type": "application/json" },
      });
    await expect(prefetch(get, {})).resolves.toBeUndefined();
    expect(getQueryClient().getQueryCache().getAll()[0]?.state.status).toBe(
      "error",
    );
  });

  it.each([
    ["an answer", 200],
    ["an error", 400],
  ])("asks for a drain when Go says one is owed on %s", async (_, status) => {
    answer = () =>
      new Response("{}", {
        status,
        headers: {
          "content-type": "application/json",
          "x-buzz-drain": "election",
        },
      });
    await load(get, {}).catch(() => undefined);
    expect(afters).toHaveLength(1);

    await afters[0]?.();
    const drain = calls.at(-1);
    expect(drain?.url).toBe(
      "http://backend.internal:8080/internal/election/announcements/drain",
    );
    expect([...(drain?.headers.keys() ?? [])]).toEqual(["x-buzz-internal"]);
  });

  it("asks for none when Go says none is owed", async () => {
    await load(get, {});
    expect(afters).toEqual([]);
  });
});

function Banner() {
  const { data } = useQuery(get, {});
  return (
    <p>{data ? `${data.message} at ${data.updatedAt?.seconds}` : "loading"}</p>
  );
}

describe("a page that prefetches over the private binding", () => {
  it("dehydrates to JSON that survives the wire, with its 64-bit seconds", async () => {
    await prefetch(get, {});

    const wire = JSON.stringify(dehydrate(getQueryClient()));
    expect(wire).toContain("Welcome back");
    expect(wire).toContain("1796040000");
  });

  it("is read by the client component's hook from the hydrated query, with no request of its own", async () => {
    await prefetch(get, {});
    expect(calls.map(({ url }) => url)).toEqual([
      "http://backend.internal:8080/rpc/buzz.v1.AnnouncementService/Get",
    ]);

    const { container } = render(
      <HydrateClient>
        <Banner />
      </HydrateClient>,
    );

    expect(container.textContent).toBe("Welcome back at 1796040000");
    // The hook's own transport reaches `/api/rpc`; it was not asked.
    await Promise.resolve();
    expect(calls).toHaveLength(1);
  });
});
