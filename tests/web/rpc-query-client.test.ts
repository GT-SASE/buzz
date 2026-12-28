import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { callUnaryMethod } from "@connectrpc/connect-query";
import { environmentManager, QueryObserver } from "@tanstack/react-query";
import { afterAll, afterEach, describe, expect, it } from "bun:test";

import { createBackendClient } from "../../packages/contract/src/client";
import { AuthService } from "../../packages/contract/src/gen/buzz/v1/auth_pb";

const { connectCode, createQueryClient, isTransient } =
  await import("../../sites/web/src/rpc/query-client");
const { MAX_BODY_BYTES, proxyRpc } =
  await import("../../sites/web/src/rpc/proxy");

/** Every code but OK, and whether a second try can answer differently. */
const RETRY: [string, Code, boolean][] = [
  ["Unavailable", Code.Unavailable, true],
  ["DeadlineExceeded", Code.DeadlineExceeded, true],
  ["Aborted", Code.Aborted, true],
  ["Unknown", Code.Unknown, true],
  ["Canceled", Code.Canceled, false],
  ["InvalidArgument", Code.InvalidArgument, false],
  ["NotFound", Code.NotFound, false],
  ["AlreadyExists", Code.AlreadyExists, false],
  ["PermissionDenied", Code.PermissionDenied, false],
  ["ResourceExhausted", Code.ResourceExhausted, false],
  ["FailedPrecondition", Code.FailedPrecondition, false],
  ["OutOfRange", Code.OutOfRange, false],
  ["Unimplemented", Code.Unimplemented, false],
  ["Internal", Code.Internal, false],
  ["DataLoss", Code.DataLoss, false],
  ["Unauthenticated", Code.Unauthenticated, false],
];

describe("which failed queries are asked again", () => {
  it("covers every Connect code", () => {
    const named = Object.values(Code).filter(
      (c): c is Code => typeof c === "number",
    );
    expect(RETRY.map(([, code]) => code).sort((a, b) => a - b)).toEqual(
      named.sort((a, b) => a - b),
    );
  });

  it.each(RETRY)("%s: retry is %p", (_, code, retries) => {
    expect(isTransient(new ConnectError("no", code))).toBe(retries);
  });

  it.each([
    ["Chrome", "Failed to fetch"],
    ["Safari", "Load failed"],
    ["Firefox", "NetworkError when attempting to fetch resource."],
  ])("asks again after %s's failed fetch", (_, message) => {
    expect(isTransient(new TypeError(message))).toBe(true);
  });

  it("does not ask again after the browser abandoned the call", () => {
    expect(isTransient(new DOMException("aborted", "AbortError"))).toBe(false);
  });

  // query-client reads the code without importing connect (bundle size), so it
  // has to agree with ConnectError.from on everything a query can reject with.
  it.each([
    ["a ConnectError", new ConnectError("no", Code.NotFound)],
    ["a transient ConnectError", new ConnectError("no", Code.Unavailable)],
    ["a fetch TypeError", new TypeError("Failed to fetch")],
    ["an AbortError", new DOMException("aborted", "AbortError")],
    ["a TimeoutError", new DOMException("timed out", "TimeoutError")],
    [
      "a DOMException with a legacy code",
      new DOMException("x", "IndexSizeError"),
    ],
    ["a plain Error", new Error("boom")],
    [
      "an Error with a numeric code",
      Object.assign(new Error("x"), { code: 14 }),
    ],
    [
      "a ConnectError from another copy of the package",
      Object.assign(new Error("no"), {
        name: "ConnectError",
        code: Code.PermissionDenied,
        metadata: new Headers(),
        details: [],
        rawMessage: "no",
        cause: undefined,
      }),
    ],
    ["a string", "boom"],
    ["undefined", undefined],
  ])("reads the code of %s as ConnectError.from does", (_, error) => {
    expect(connectCode(error)).toBe(ConnectError.from(error).code);
  });

  it("does not import connect, which would grow every portal route", async () => {
    const source = await Bun.file("sites/web/src/rpc/query-client.ts").text();
    expect(source).not.toMatch(/from "@connectrpc\/connect"/);
  });
});

describe("what the browser sees of the proxy's refusals", () => {
  const TARGET = {
    baseUrl: "http://backend.test",
    internalSecret: "s".repeat(40),
  };
  let target: typeof TARGET | undefined;
  let upstream: () => Promise<Response>;
  let oversize: boolean;
  afterEach(() => {
    target = TARGET;
    upstream = () => Promise.resolve(Response.json({}));
    oversize = false;
  });
  const through = Bun.serve({
    port: 0,
    fetch: (req) =>
      proxyRpc(
        // The Whoami call is a few bytes: send the proxy more than it takes.
        oversize
          ? new Request(req.url, {
              method: "POST",
              headers: req.headers,
              body: "x".repeat(MAX_BODY_BYTES + 1),
            })
          : req,
        ["buzz.v1.AuthService", "Whoami"],
        {
          target,
          onDrain: () => undefined,
          fetch: (() => upstream()) as unknown as typeof fetch,
          allowed: new Map([["buzz.v1.AuthService", new Set(["Whoami"])]]),
        },
      ),
  });
  afterAll(() => through.stop(true));
  // `afterEach` has not run before the first test.
  target = TARGET;
  upstream = () => Promise.resolve(Response.json({}));
  oversize = false;

  /** The error a call fails with, through the real Connect transport. */
  async function failure(): Promise<ConnectError> {
    const client = createBackendClient(AuthService, {
      baseUrl: through.url.origin,
      internalSecret: "s".repeat(32),
    });
    const error = await client.whoami({}).catch((caught: unknown) => caught);
    return ConnectError.from(error);
  }

  it.each([
    [
      "503, the backend is not configured",
      () => {
        target = undefined;
      },
      Code.Unavailable,
      true,
    ],
    [
      "503, Go cannot be reached",
      () => {
        upstream = () => Promise.reject(new TypeError("fetch failed"));
      },
      Code.Unavailable,
      true,
    ],
    [
      "503, Go answers with something that is not JSON",
      () => {
        upstream = () =>
          Promise.resolve(
            new Response("<html>Down</html>", {
              status: 200,
              headers: { "content-type": "text/html" },
            }),
          );
      },
      Code.Unavailable,
      true,
    ],
    [
      "504, Go is too slow",
      () => {
        upstream = () =>
          Promise.reject(new DOMException("timed out", "TimeoutError"));
      },
      Code.DeadlineExceeded,
      true,
    ],
    [
      "413, the body is too large",
      () => {
        oversize = true;
      },
      Code.ResourceExhausted,
      false,
    ],
    [
      "403 from Go",
      () => {
        upstream = () =>
          Promise.resolve(
            Response.json({ code: "permission_denied" }, { status: 403 }),
          );
      },
      Code.PermissionDenied,
      false,
    ],
    [
      "404 from Go",
      () => {
        upstream = () =>
          Promise.resolve(
            Response.json({ code: "not_found" }, { status: 404 }),
          );
      },
      Code.NotFound,
      false,
    ],
    [
      "429 from Go",
      () => {
        upstream = () =>
          Promise.resolve(
            Response.json({ code: "resource_exhausted" }, { status: 429 }),
          );
      },
      Code.ResourceExhausted,
      false,
    ],
    [
      "500 from Go",
      () => {
        upstream = () =>
          Promise.resolve(Response.json({ code: "internal" }, { status: 500 }));
      },
      Code.Internal,
      false,
    ],
  ])("%s", async (_, arrange, code, retries) => {
    arrange();
    const error = await failure();
    expect(error.code).toBe(code);
    expect(isTransient(error)).toBe(retries);
  });
});

describe("the QueryClient's default", () => {
  /** A Go that answers every call with `code`, and how often it was asked. */
  function failing(code: Code) {
    let calls = 0;
    const transport = createRouterTransport(({ service }) => {
      service(AuthService, {
        whoami: () => {
          calls += 1;
          throw new ConnectError("no", code);
        },
      });
    });
    const options = {
      queryKey: ["whoami"],
      queryFn: () => callUnaryMethod(transport, AuthService.method.whoami, {}),
      // Not React Query's 1 s + 2 s: the count is what is under test.
      retryDelay: 0,
    };
    return { options, calls: () => calls };
  }

  /** What `useQuery` does: watch the query until it fails, retries included. */
  function settles(
    client: ReturnType<typeof createQueryClient>,
    options: ReturnType<typeof failing>["options"],
  ) {
    const observer = new QueryObserver(client, options);
    return new Promise<Code>((resolve) => {
      const stop = observer.subscribe((result) => {
        if (result.status !== "error") return;
        stop();
        resolve(ConnectError.from(result.error).code);
      });
    });
  }

  /** React Query tells the browser's client from the server's by `window`. */
  const server = (isServer: boolean) =>
    environmentManager.setIsServer(() => isServer);
  afterEach(() => server(typeof window === "undefined"));

  it.each([
    ["NotFound", Code.NotFound],
    ["PermissionDenied", Code.PermissionDenied],
  ])("settles a %s query after one call", async (_, code) => {
    server(false);
    const { options, calls } = failing(code);
    expect(await settles(createQueryClient(), options)).toBe(code);
    expect(calls()).toBe(1);
  });

  it("asks an Unavailable query twice more, three calls in all", async () => {
    server(false);
    const { options, calls } = failing(Code.Unavailable);
    expect(await settles(createQueryClient(), options)).toBe(Code.Unavailable);
    expect(calls()).toBe(3);
  });

  it("never asks again on the server, where a render would wait for it", async () => {
    server(true);
    const { options, calls } = failing(Code.Unavailable);
    const error = await createQueryClient()
      .fetchQuery(options)
      .catch((caught: unknown) => ConnectError.from(caught).code);
    expect(error).toBe(Code.Unavailable);
    expect(calls()).toBe(1);
  });

  it("drops what was loaded once Go refuses the role, and only then", async () => {
    server(false);
    const client = createQueryClient();
    const queryKey = ["roster"];
    const fails = (code: Code) =>
      client
        .fetchQuery({
          queryKey,
          queryFn: () => Promise.reject(new ConnectError("no", code)),
          retry: false,
          staleTime: 0,
        })
        .catch(() => undefined);

    client.setQueryData(queryKey, ["Ada"]);
    await fails(Code.Unavailable);
    await fails(Code.Unauthenticated);
    expect(client.getQueryData<string[]>(queryKey)).toEqual(["Ada"]);

    await fails(Code.PermissionDenied);
    await fails(Code.Unavailable);
    expect(client.getQueryData<string[]>(queryKey)).toBeUndefined();
  });

  it("leaves mutations at none", () => {
    expect(createQueryClient().getDefaultOptions().mutations?.retry).toBe(
      undefined,
    );
  });
});
