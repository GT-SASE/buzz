import { fromJson } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterAll, describe, expect, it } from "bun:test";

import { createBackendClient } from "../../packages/contract/src/client";
import { ViolationsSchema } from "../../packages/contract/src/gen/buf/validate/validate_pb";
import { AuthService } from "../../packages/contract/src/gen/buzz/v1/auth_pb";

const { errorText } = await import("../../sites/web/src/rpc/errors");
const { proxyRpc } = await import("../../sites/web/src/rpc/proxy");

const OFFLINE = "Could not reach the server. Try again.";
const SESSION_ENDED = "Your sign-in expired. Sign in again.";

// A stand-in for Go behind the browser's proxy: each test sets what it answers.
let answer = (): Response => Response.json({});
const server = Bun.serve({ port: 0, fetch: () => answer() });
afterAll(() => server.stop(true));

const client = (baseUrl: string) =>
  createBackendClient(AuthService, { baseUrl, internalSecret: "s".repeat(32) });

/** The error a member's call fails with, through the real Connect transport. */
async function failedWith(respond: () => Response): Promise<unknown> {
  answer = respond;
  try {
    await client(server.url.origin).whoami({});
  } catch (error) {
    return error;
  }
  throw new Error("the call should have failed");
}

const connect = (status: number, code: string, message: string) => () =>
  Response.json({ code, message }, { status });

describe("what a member reads when the call never reached Go", () => {
  it.each([
    ["Chrome", "Failed to fetch"],
    ["Safari", "Load failed"],
    ["Firefox", "NetworkError when attempting to fetch resource."],
  ])("is the could-not-reach sentence for %s's failed fetch", (_, message) => {
    expect(errorText(new TypeError(message))).toBe(OFFLINE);
    expect(errorText(ConnectError.from(new TypeError(message)))).toBe(OFFLINE);
  });

  it("is the same sentence when nothing is listening", async () => {
    const gone = Bun.serve({ port: 0, fetch: () => Response.json({}) });
    const baseUrl = gone.url.origin;
    await gone.stop(true);
    const error = await client(baseUrl)
      .whoami({})
      .catch((caught: unknown) => caught);
    expect(error).toBeInstanceOf(Error);
    expect(errorText(error)).toBe(OFFLINE);
  });

  it("is the same sentence for an error with no code of its own", () => {
    expect(errorText(new ConnectError("boom"))).toBe(OFFLINE);
    expect(errorText(new ConnectError("boom", Code.Unknown))).toBe(OFFLINE);
    expect(errorText(new Error("Network down"))).toBe(OFFLINE);
    expect(errorText("boom")).toBe(OFFLINE);
  });

  it("is the same sentence for a gateway page that is not Connect's, not 'HTTP 502'", async () => {
    const page = () =>
      new Response("<html>Bad Gateway</html>", {
        status: 502,
        headers: { "content-type": "text/html" },
      });
    const error = await failedWith(page);
    expect(error).toMatchObject({ rawMessage: "HTTP 502" });
    expect(errorText(error)).toBe(OFFLINE);
  });

  it("is the same sentence for a gateway answer whose JSON is not a Connect error", async () => {
    const error = await failedWith(() => Response.json(null, { status: 504 }));
    expect(error).toMatchObject({ rawMessage: "HTTP 504" });
    expect(errorText(error)).toBe(OFFLINE);
  });

  it("is the same sentence for a failure whose body is cut off", async () => {
    const empty = () =>
      new Response("", {
        status: 502,
        headers: { "content-type": "application/json" },
      });
    expect(errorText(await failedWith(empty))).toBe(OFFLINE);
  });
});

describe("what a member reads when the session ended", () => {
  it("is an instruction to sign in again, not Go's word for the code", async () => {
    const error = await failedWith(
      connect(401, "unauthenticated", "UNAUTHORIZED"),
    );
    expect(error).toMatchObject({
      code: Code.Unauthenticated,
      rawMessage: "UNAUTHORIZED",
    });
    expect(errorText(error)).toBe(SESSION_ENDED);
  });

  it("is the same for a 401 with no Connect body", async () => {
    const error = await failedWith(
      () =>
        new Response("no", {
          status: 401,
          headers: { "content-type": "text/plain" },
        }),
    );
    expect(errorText(error)).toBe(SESSION_ENDED);
  });
});

describe("what a member reads when Go's 401 reaches the browser through the proxy", () => {
  // The browser's call goes through `proxyRpc`; this serves it from a stand-in
  // for Go that answers what the test says.
  const upstream = { answer: (): Response => Response.json({}) };
  const through = Bun.serve({
    port: 0,
    fetch: (req) =>
      proxyRpc(req, ["buzz.v1.AuthService", "Whoami"], {
        target: {
          baseUrl: "http://backend.test",
          internalSecret: "s".repeat(40),
        },
        onDrain: () => undefined,
        fetch: (() =>
          Promise.resolve(upstream.answer())) as unknown as typeof fetch,
        allowed: new Map([["buzz.v1.AuthService", new Set(["Whoami"])]]),
      }),
  });
  afterAll(() => through.stop(true));

  it.each([
    [
      "Go's usual body",
      () =>
        JSON.stringify({ code: "unauthenticated", message: "UNAUTHORIZED" }),
    ],
    ["an empty body", () => ""],
    ["a body that is not JSON", () => "not json {"],
    ["a JSON null", () => "null"],
  ])("is the sign-in instruction for a 401 with %s", async (_, body) => {
    upstream.answer = () =>
      new Response(body(), {
        status: 401,
        headers: { "content-type": "application/json" },
      });
    const error = await client(through.url.origin)
      .whoami({})
      .catch((caught: unknown) => caught);
    expect(errorText(error)).toBe(SESSION_ENDED);
  });
});

describe("what a member still reads as Go wrote it", () => {
  it.each([
    [403, "permission_denied", "Officer access required."],
    [404, "not_found", "Application not found."],
    [400, "invalid_argument", "This event is full."],
    [503, "unavailable", "Image uploads are not ready yet."],
    [500, "internal", "Could not create that event."],
  ])("is the sentence of a %i %s refusal", async (status, code, message) => {
    expect(errorText(await failedWith(connect(status, code, message)))).toBe(
      message,
    );
  });

  it("is the first violation Go listed", () => {
    const refused = new ConnectError(
      "validation error",
      Code.InvalidArgument,
      undefined,
      [
        {
          desc: ViolationsSchema,
          value: fromJson(ViolationsSchema, {
            violations: [
              { message: "Enter a message." },
              { message: "Enter a subject." },
            ],
          }),
        },
      ],
    );
    expect(errorText(refused)).toBe("Enter a message.");
  });
});
