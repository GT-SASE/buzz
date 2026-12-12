import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test";

import { backendHeaders } from "../../packages/contract/src/client";
import { backendTarget, type Target } from "~/rpc/backend";
import { MAX_BODY_BYTES, proxyRpc as forward } from "~/rpc/proxy";
import { ALLOWED, ROUTE_ONLY } from "~/rpc/services";

const proxyRpc = forward;

const noop = () => undefined;
const SECRET = "s".repeat(40);
const TARGET: Target = {
  baseUrl: "http://backend.internal:8080",
  internalSecret: SECRET,
};
const GET_BANNER = ["buzz.v1.AnnouncementService", "Get"];
/** What the log lines call that method, as Go's `rpc.error` line does. */
const PATH = "buzz.v1.AnnouncementService/Get";

type Sent = {
  url: string;
  init: RequestInit & { headers: Record<string, string> };
};

/** A fetch that records the call and answers what the test says Go answers. */
function backend(answer: () => Response = () => json({})) {
  const sent: Sent[] = [];
  const send = ((url: string, init: Sent["init"]) => {
    sent.push({ url, init });
    return Promise.resolve(answer());
  }) as unknown as typeof fetch;
  return { sent, send };
}

const json = (
  body: unknown,
  status = 200,
  headers: Record<string, string> = {},
) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", ...headers },
  });

function browser(
  init: RequestInit & { headers?: Record<string, string> } = {},
) {
  return new Request("https://buzz.test/api/rpc/x", {
    method: "POST",
    body: "{}",
    ...init,
    headers: { "content-type": "application/json", ...init.headers },
  });
}

let logged: string[];
let noted: string[];
beforeEach(() => {
  logged = [];
  noted = [];
  spyOn(console, "error").mockImplementation((line: string) => {
    logged.push(line);
  });
  spyOn(console, "info").mockImplementation((line: string) => {
    noted.push(line);
  });
});
afterEach(() => {
  spyOn(console, "error").mockRestore();
  spyOn(console, "info").mockRestore();
});

describe("which calls go to Go", () => {
  it("forwards every method of every service the proxy allows", async () => {
    const { sent, send } = backend();
    let calls = 0;
    for (const [service, methods] of ALLOWED) {
      for (const method of methods) {
        calls += 1;
        const response = await forward(browser(), [service, method], {
          target: TARGET,
          onDrain: noop,
          fetch: send,
        });
        expect(response.status, `${service}/${method}`).toBe(200);
      }
    }
    expect(ALLOWED.size).toBeGreaterThan(10);
    expect(sent).toHaveLength(calls);
  });

  it("forwards nothing for a service or a method it does not allow", async () => {
    const { sent, send } = backend();
    for (const path of [
      ["buzz.v1.AuthService", "Whoami"],
      ["buzz.v1.AnnouncementService", "Nope"],
      ["buzz.v1.Nope", "Get"],
      ["__proto__", "Get"],
      ["buzz.v1.AnnouncementService", "constructor"],
      ["buzz.v1.AnnouncementService"],
      ["buzz.v1.AnnouncementService", "Get", "extra"],
    ]) {
      const response = await forward(browser(), path, {
        target: TARGET,
        onDrain: noop,
        fetch: send,
      });
      expect(response.status, path.join("/")).toBe(404);
    }
    expect(sent).toEqual([]);
  });

  it("lists the unary methods of the services, less the ones only the upload routes call", () => {
    expect(ALLOWED.get("buzz.v1.AnnouncementService")).toEqual(
      new Set(["Get", "Set"]),
    );
    expect(ALLOWED.get("buzz.v1.HeadshotService")).toEqual(
      new Set(["Mine", "Seats", "Remove"]),
    );
    expect(ALLOWED.has("buzz.v1.AuthService")).toBe(false);
  });

  it("forwards an allowed call to the same path under /rpc on the private address", async () => {
    const { sent, send } = backend(() => json({ enabled: true }));
    const response = await proxyRpc(browser({ body: '{"a":1}' }), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual({ enabled: true });
    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(
      "http://backend.internal:8080/rpc/buzz.v1.AnnouncementService/Get",
    );
    expect(sent[0]?.init.method).toBe("POST");
    expect(await new Response(sent[0]?.init.body).text()).toBe('{"a":1}');
  });

  it.each([...ROUTE_ONLY].map((path) => [path, path.split("/")]))(
    "answers 404 and calls nothing for %s, which only an upload route may call",
    async (_, segments) => {
      const { sent, send } = backend();
      const response = await proxyRpc(browser(), segments, {
        target: TARGET,
        onDrain: noop,
        fetch: send,
      });
      expect(response.status).toBe(404);
      expect(sent).toEqual([]);
    },
  );

  it.each([
    [
      "a service that is not opened (AuthService)",
      ["buzz.v1.AuthService", "Whoami"],
    ],
    ["a service that is not there", ["buzz.v1.NopeService", "Get"]],
    ["a method that is not there", ["buzz.v1.AnnouncementService", "Nope"]],
    ["a method in another case", ["buzz.v1.AnnouncementService", "get"]],
    ["no method", ["buzz.v1.AnnouncementService"]],
    ["nothing", []],
    ["a third segment", [...GET_BANNER, "extra"]],
    ["a path that climbs", ["..", "internal", "election"]],
    [
      "a path in a segment",
      ["buzz.v1.AnnouncementService", "Get/../../internal"],
    ],
    ["an encoded slash", ["buzz.v1.AnnouncementService%2FGet"]],
    ["the internal drain", ["internal", "election", "announcements", "drain"]],
    ["another host", ["https://evil.test", "Get"]],
    ["a prototype key", ["__proto__", "Get"]],
    ["a constructor key", ["buzz.v1.AnnouncementService", "constructor"]],
  ])("answers 404 and calls nothing for %s", async (_, segments) => {
    const { sent, send } = backend();
    const response = await proxyRpc(browser(), segments, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(404);
    expect(await response.json()).toEqual({
      code: "not_found",
      message: "Not found.",
    });
    expect(sent).toEqual([]);
  });
});

describe("what Go is sent", () => {
  it("carries the secret, the session, and fixed Connect headers, and nothing the browser chose", async () => {
    const { sent, send } = backend();
    await proxyRpc(
      browser({
        headers: {
          cookie: "theme=dark; authjs.session-token=tok-123; other=1",
          authorization: "Bearer stolen",
          origin: "https://buzz.test",
          referer: "https://buzz.test/portal",
          "x-forwarded-for": "203.0.113.9",
          "x-buzz-internal": "forged",
          "x-buzz-session": "forged",
          "x-buzz-drain": "election",
          "connect-protocol-version": "2",
          "connect-timeout-ms": "999999999",
          "content-encoding": "gzip",
          "accept-encoding": "br",
        },
      }),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    expect(sent[0]?.init.headers).toEqual({
      "x-buzz-internal": SECRET,
      "x-buzz-session": "tok-123",
      "content-type": "application/json",
      "connect-protocol-version": "1",
      "connect-timeout-ms": "15000",
    });
  });

  it("sends no session for a caller with none, and trims the secret as the client does", async () => {
    const { sent, send } = backend();
    await proxyRpc(browser({ headers: { cookie: "theme=dark" } }), GET_BANNER, {
      target: { ...TARGET, internalSecret: `${SECRET}\r\n` },
      onDrain: noop,
      fetch: send,
    });
    expect(sent[0]?.init.headers).toEqual({
      "x-buzz-internal": SECRET,
      "content-type": "application/json",
      "connect-protocol-version": "1",
      "connect-timeout-ms": "15000",
    });
    expect(
      backendHeaders({ internalSecret: `${SECRET}\n`, cookie: null }),
    ).toEqual({ "x-buzz-internal": SECRET });
  });

  it("never follows a redirect, and gives up when the browser does or after 15 s", async () => {
    const timeout = spyOn(AbortSignal, "timeout");
    const { sent, send } = backend();
    const gone = new AbortController();
    await proxyRpc(browser({ signal: gone.signal }), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    const init = sent[0]?.init;
    expect(init?.redirect).toBe("error");
    expect(timeout).toHaveBeenCalledWith(15_000);
    expect(init?.signal?.aborted).toBe(false);
    gone.abort();
    expect(init?.signal?.aborted).toBe(true);
    timeout.mockRestore();
  });

  it("takes the address from the environment only, and only when it is http or https", () => {
    const env = { BACKEND_INTERNAL_SECRET: SECRET };
    expect(
      backendTarget({
        ...env,
        PRIVATE_API_URL: "http://backend.internal:8080/",
      }),
    ).toEqual(TARGET);
    expect(
      backendTarget({ ...env, PRIVATE_API_URL: "https://backend.internal" })
        ?.baseUrl,
    ).toBe("https://backend.internal");
    for (const PRIVATE_API_URL of [
      "ftp://backend.internal",
      "file:///etc/passwd",
      "backend.internal",
      "javascript:1",
      "",
    ]) {
      expect(backendTarget({ ...env, PRIVATE_API_URL })).toBeUndefined();
    }
    expect(backendTarget({ PRIVATE_API_URL: TARGET.baseUrl })).toBeUndefined();
    expect(backendTarget({ BACKEND_INTERNAL_SECRET: SECRET })).toBeUndefined();
  });

  it("answers 503 and calls nothing when the deployment names no backend", async () => {
    const { sent, send } = backend();
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: undefined,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({
      code: "unavailable",
      message: "Backend unavailable.",
    });
    expect(sent).toEqual([]);
  });
});

describe("what the browser is sent", () => {
  it("is Go's status and JSON, with none of Go's headers", async () => {
    const { send } = backend(() =>
      json({ code: "permission_denied", message: "Officers only." }, 403, {
        "x-buzz-internal": SECRET,
        "set-cookie": "authjs.session-token=new; Path=/",
        "x-buzz-drain": "election",
        "x-vercel-id": "cle1::abc",
        server: "go",
        "content-encoding": "gzip",
        "content-length": "999",
      }),
    );
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(403);
    expect(await response.json()).toEqual({
      code: "permission_denied",
      message: "Officers only.",
    });
    expect([...response.headers.keys()].sort()).toEqual([
      "cache-control",
      "content-type",
    ]);
    expect(response.headers.get("content-type")).toBe("application/json");
    expect(response.headers.get("cache-control")).toBe("no-store");
  });

  it("is a bare 503 when Go answers something that is not JSON", async () => {
    const page = "<html>cle1 internal gateway at 10.0.0.7 failed</html>";
    const { send } = backend(
      () =>
        new Response(page, {
          status: 502,
          headers: { "content-type": "text/html" },
        }),
    );
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(503);
    expect(await response.text()).not.toContain("10.0.0.7");
  });

  it("is a 503 that names no address when Go cannot be reached", async () => {
    const send = (() =>
      Promise.reject(
        new TypeError(`fetch failed: connect ECONNREFUSED ${TARGET.baseUrl}`),
      )) as unknown as typeof fetch;
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(503);
    expect(JSON.stringify(await response.json())).not.toContain(
      "backend.internal",
    );
    expect(logged.join()).not.toContain("backend.internal");
    expect(logged.join()).not.toContain(SECRET);
  });

  it("is a 504 when Go takes too long", async () => {
    const send = (() =>
      Promise.reject(
        new DOMException("The operation timed out.", "TimeoutError"),
      )) as unknown as typeof fetch;
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(504);
    expect((await response.json()) as { code: string }).toMatchObject({
      code: "deadline_exceeded",
    });
  });

  it("logs a call that failed as an error, whatever the failure", async () => {
    for (const [failure, name] of [
      [new TypeError("fetch failed"), "TypeError"],
      [
        new DOMException("The operation timed out.", "TimeoutError"),
        "TimeoutError",
      ],
    ] as const) {
      logged.length = 0;
      const send = (() => Promise.reject(failure)) as unknown as typeof fetch;
      await proxyRpc(browser(), GET_BANNER, {
        target: TARGET,
        onDrain: noop,
        fetch: send,
      });
      expect(logged.map((line) => JSON.parse(line) as unknown)).toEqual([
        { level: "error", event: "rpc.proxy", path: PATH, error: name },
      ]);
    }
  });

  it("tells a member whose session Go refused to sign in, and not when Go refused the secret", async () => {
    const signedOut = backend(() =>
      json({ code: "unauthenticated", message: "UNAUTHORIZED" }, 401),
    );
    const refused = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: signedOut.send,
    });
    expect(refused.status).toBe(401);
    expect(await refused.json()).toEqual({
      code: "unauthenticated",
      message: "UNAUTHORIZED",
    });

    const mismatch = backend(() =>
      json(
        { code: "unauthenticated", message: "Internal secret required." },
        401,
      ),
    );
    const outage = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: mismatch.send,
    });
    expect(outage.status).toBe(503);
    expect(await outage.text()).not.toContain("secret");
  });

  // connect-web reads an error's code from the body, so a 401 whose JSON body
  // is empty or unreadable would reach the member as "Unknown".
  it.each([
    ["an empty body", ""],
    ["a body that is not JSON", "not json {"],
    ["a JSON null", "null"],
    ["a JSON list", "[]"],
  ])("answers a Connect error to a 401 with %s", async (_, body) => {
    const empty = backend(
      () =>
        new Response(body, {
          status: 401,
          headers: { "content-type": "application/json" },
        }),
    );
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: empty.send,
    });
    expect(response.status).toBe(401);
    expect(response.headers.get("content-type")).toContain("application/json");
    expect(await response.json()).toEqual({
      code: "unauthenticated",
      message: "UNAUTHORIZED",
    });
  });

  it("passes on a 401 body that is a Connect error, whatever it says", async () => {
    const body = JSON.stringify({ code: "unauthenticated", message: "Gone." });
    const gone = backend(() => json(JSON.parse(body), 401));
    const response = await proxyRpc(browser(), GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: gone.send,
    });
    expect(await response.text()).toBe(body);
  });
});

describe("a browser that goes away mid-call", () => {
  // React Query aborts a query when its page does, so this is every navigation.
  it("is answered 499 and logged as info, with no error line", async () => {
    const gone = new AbortController();
    const send = ((_url: string, init: RequestInit) =>
      new Promise((_resolve, reject) => {
        init.signal?.addEventListener("abort", () =>
          reject(init.signal?.reason as Error),
        );
        gone.abort();
      })) as unknown as typeof fetch;
    const response = await proxyRpc(
      browser({ signal: gone.signal }),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    expect(response.status).toBe(499);
    expect((await response.json()) as { code: string }).toMatchObject({
      code: "canceled",
    });
    expect(logged).toEqual([]);
    expect(noted.map((line) => JSON.parse(line) as unknown)).toEqual([
      { level: "info", event: "rpc.proxy", path: PATH, error: "canceled" },
    ]);
  });

  it("is not logged as an error when it leaves before the body arrives", async () => {
    const { sent, send } = backend();
    const dripping = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("{"));
      },
    });
    const gone = new AbortController();
    const pending = proxyRpc(
      new Request("https://buzz.test/api/rpc/x", {
        method: "POST",
        body: dripping,
        duplex: "half",
        signal: gone.signal,
        headers: { "content-type": "application/json" },
      } as RequestInit),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    gone.abort();
    expect((await pending).status).toBe(499);
    expect(sent).toEqual([]);
    expect(logged).toEqual([]);
  });
});

describe("the request it accepts", () => {
  it.each([
    ["no type", undefined],
    ["a form", "application/x-www-form-urlencoded"],
    ["plain text, which a cross-site form can send", "text/plain"],
    ["a binary Connect body", "application/proto"],
    ["a type that only starts like json", "application/jsonp"],
  ])("answers 415 for %s", async (_, type) => {
    const { sent, send } = backend();
    const req = new Request("https://buzz.test/api/rpc/x", {
      method: "POST",
      body: "{}",
      headers: type ? { "content-type": type } : {},
    });
    // Bun sets text/plain for a string body; the header is what a client sent.
    if (!type) req.headers.delete("content-type");
    const response = await proxyRpc(req, GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(415);
    expect(sent).toEqual([]);
  });

  it("accepts JSON with a charset", async () => {
    const { sent, send } = backend();
    const response = await proxyRpc(
      browser({
        headers: { "content-type": "application/json; charset=utf-8" },
      }),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    expect(response.status).toBe(200);
    expect(sent).toHaveLength(1);
  });

  it("refuses a body that declares more than the cap without reading it", async () => {
    const { sent, send } = backend();
    const req = new Request("https://buzz.test/api/rpc/x", {
      method: "POST",
      body: new ReadableStream<Uint8Array>(),
      duplex: "half",
      headers: {
        "content-type": "application/json",
        "content-length": String(MAX_BODY_BYTES + 1),
      },
    } as RequestInit);
    const response = await proxyRpc(req, GET_BANNER, {
      target: TARGET,
      onDrain: noop,
      fetch: send,
    });
    expect(response.status).toBe(413);
    expect(req.bodyUsed).toBe(false);
    expect(sent).toEqual([]);
  });

  it("refuses a chunked body that grows past the cap, and stops reading it", async () => {
    const { sent, send } = backend();
    const chunk = new Uint8Array(MAX_BODY_BYTES / 2 + 1);
    let pulls = 0;
    const body = new ReadableStream<Uint8Array>({
      pull(controller) {
        pulls++;
        controller.enqueue(chunk);
        if (pulls > 10) controller.close();
      },
    });
    const response = await proxyRpc(
      new Request("https://buzz.test/api/rpc/x", {
        method: "POST",
        body,
        duplex: "half",
        headers: { "content-type": "application/json" },
      } as RequestInit),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    expect(response.status).toBe(413);
    expect(pulls).toBeLessThan(5);
    expect(sent).toEqual([]);
  });

  it("gives up on a body that does not arrive in time, as on a call that does not answer", async () => {
    const timeout = AbortSignal.timeout.bind(AbortSignal);
    spyOn(AbortSignal, "timeout").mockImplementation(() => timeout(20));
    const { sent, send } = backend();
    const dripping = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("{"));
      },
    });
    const response = await proxyRpc(
      new Request("https://buzz.test/api/rpc/x", {
        method: "POST",
        body: dripping,
        duplex: "half",
        headers: { "content-type": "application/json" },
      } as RequestInit),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    spyOn(AbortSignal, "timeout").mockRestore();
    expect(response.status).toBe(504);
    expect(sent).toEqual([]);
  });

  it("leaves no rejection unhandled when the browser is gone before its body is read", async () => {
    const unhandled: unknown[] = [];
    const note = (reason: unknown) => unhandled.push(reason);
    process.on("unhandledRejection", note);
    const { sent, send } = backend();
    // The socket reset with the deadline already passed, so the read fails
    // and nothing is waiting on it.
    const resetting = new ReadableStream<Uint8Array>({
      start: (controller) => controller.error(new Error("socket reset")),
    });
    const response = await proxyRpc(
      new Request("https://buzz.test/api/rpc/x", {
        method: "POST",
        body: resetting,
        duplex: "half",
        signal: AbortSignal.abort(),
        headers: { "content-type": "application/json" },
      } as RequestInit),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    await new Promise((resolve) => setTimeout(resolve, 80));
    process.off("unhandledRejection", note);
    expect(response.status).toBe(499);
    expect(sent).toEqual([]);
    expect(unhandled).toEqual([]);
  });

  it("accepts a body of exactly the cap", async () => {
    const { sent, send } = backend();
    const response = await proxyRpc(
      browser({ body: "x".repeat(MAX_BODY_BYTES) }),
      GET_BANNER,
      { target: TARGET, onDrain: noop, fetch: send },
    );
    expect(response.status).toBe(200);
    expect(
      (await new Response(sent[0]?.init.body).arrayBuffer()).byteLength,
    ).toBe(MAX_BODY_BYTES);
  });
});

describe("the election announcement drain", () => {
  it.each([
    ["an answer", 200, { "x-buzz-drain": "election" }, 1],
    ["an error", 403, { "x-buzz-drain": "election" }, 1],
    ["another value", 200, { "x-buzz-drain": "all" }, 0],
    ["no header", 200, {}, 0],
  ])(
    "is asked for once for %s only when Go says one is owed",
    async (_, status, headers, times) => {
      let drains = 0;
      const { send } = backend(() => json({}, status, headers));
      await proxyRpc(browser(), GET_BANNER, {
        target: TARGET,
        onDrain: () => drains++,
        fetch: send,
      });
      expect(drains).toBe(times);
    },
  );

  it("is not asked for by a browser that sends the header", async () => {
    let drains = 0;
    const { send } = backend();
    await proxyRpc(
      browser({ headers: { "x-buzz-drain": "election" } }),
      GET_BANNER,
      {
        target: TARGET,
        onDrain: () => drains++,
        fetch: send,
      },
    );
    expect(drains).toBe(0);
  });
});
