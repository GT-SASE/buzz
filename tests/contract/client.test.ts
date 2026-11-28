import { afterAll, describe, expect, it } from "bun:test";

import { createBackendClient } from "../../packages/contract/src/client";
import { AuthService } from "../../packages/contract/src/gen/buzz/v1/auth_pb";

// A stand-in for the Go service that records what the client sent.
const seen: { path: string; headers: Headers; contentType: string | null }[] =
  [];
const server = Bun.serve({
  port: 0,
  fetch(req) {
    seen.push({
      path: new URL(req.url).pathname,
      headers: req.headers,
      contentType: req.headers.get("content-type"),
    });
    if (req.headers.get("x-buzz-session") === "expired") {
      return Response.json(
        { code: "unauthenticated", message: "UNAUTHORIZED" },
        { status: 401 },
      );
    }
    return Response.json({});
  },
});
afterAll(() => server.stop(true));

describe("createBackendClient", () => {
  it("posts JSON to the service's RPC path with the given headers", async () => {
    const client = createBackendClient(AuthService, {
      baseUrl: `${server.url.origin}/`,
      headers: { "x-buzz-session": "tok", "x-buzz-internal": "shh" },
    });
    await client.whoami({});

    expect(seen).toHaveLength(1);
    expect(seen[0]?.path).toBe("/rpc/buzz.v1.AuthService/Whoami");
    expect(seen[0]?.contentType).toBe("application/json");
    expect(seen[0]?.headers.get("x-buzz-session")).toBe("tok");
    expect(seen[0]?.headers.get("x-buzz-internal")).toBe("shh");
  });

  it("surfaces the service's error code and message", async () => {
    const client = createBackendClient(AuthService, {
      baseUrl: server.url.origin,
      headers: { "x-buzz-session": "expired" },
    });
    const err = await client.whoami({}).catch((e: unknown) => e);

    // A ConnectError, with Code.Unauthenticated (16).
    expect(err).toMatchObject({ code: 16, rawMessage: "UNAUTHORIZED" });
  });
});
