import { readFileSync } from "node:fs";
import { afterAll, afterEach, describe, expect, it } from "bun:test";

import {
  createBackendClient,
  sessionCookieName,
} from "../../packages/contract/src/client";
import { AuthService } from "../../packages/contract/src/gen/buzz/v1/auth_pb";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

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
afterEach(() => {
  seen.length = 0;
  unstubAllEnvs();
});

const secret = "s".repeat(32);
const baseUrl = server.url.origin;

async function sent(options: {
  cookie?: string | null;
  internalSecret?: string;
  shadow?: boolean;
}): Promise<Headers> {
  const client = createBackendClient(AuthService, {
    baseUrl,
    internalSecret: options.internalSecret ?? secret,
    cookie: options.cookie,
    shadow: options.shadow,
  });
  await client.whoami({});
  return seen[0]!.headers;
}

describe("createBackendClient", () => {
  it("posts JSON to the service's RPC path with the secret and the session", async () => {
    const client = createBackendClient(AuthService, {
      baseUrl: `${baseUrl}/`,
      internalSecret: secret,
      cookie: "theme=dark; authjs.session-token=tok; other=1",
    });
    await client.whoami({});

    expect(seen).toHaveLength(1);
    expect(seen[0]?.path).toBe("/rpc/buzz.v1.AuthService/Whoami");
    expect(seen[0]?.contentType).toBe("application/json");
    expect(seen[0]?.headers.get("x-buzz-session")).toBe("tok");
    expect(seen[0]?.headers.get("x-buzz-internal")).toBe(secret);
  });

  it("sends no session for a visitor with no session cookie", async () => {
    for (const cookie of [undefined, null, "", "theme=dark"]) {
      seen.length = 0;
      const headers = await sent({ cookie });
      expect(headers.get("x-buzz-session")).toBeNull();
      expect(headers.get("x-buzz-internal")).toBe(secret);
    }
  });

  it("reads the cookie Auth.js uses in this environment, and no other", async () => {
    // Development sets the plain name; a production cookie is not it.
    stubEnv("NODE_ENV", "development");
    const dev = "__Secure-authjs.session-token=prod; authjs.session-token=dev";
    expect((await sent({ cookie: dev })).get("x-buzz-session")).toBe("dev");

    // Production reads the __Secure- one and ignores a plain cookie, which
    // anyone can set on their own browser.
    seen.length = 0;
    stubEnv("NODE_ENV", "production");
    expect((await sent({ cookie: dev })).get("x-buzz-session")).toBe("prod");
    seen.length = 0;
    expect(
      (await sent({ cookie: "authjs.session-token=dev" })).get(
        "x-buzz-session",
      ),
    ).toBeNull();
  });

  it("does not take a cookie whose name only ends the same way", async () => {
    const headers = await sent({
      cookie: "x-authjs.session-token=nope; authjs.session-token.0=nope",
    });
    expect(headers.get("x-buzz-session")).toBeNull();
  });

  it("marks a shadow call, and only a shadow call", async () => {
    expect((await sent({ shadow: true })).get("x-buzz-shadow")).toBe("1");
    seen.length = 0;
    expect((await sent({ shadow: false })).get("x-buzz-shadow")).toBeNull();
    seen.length = 0;
    expect((await sent({})).get("x-buzz-shadow")).toBeNull();
  });

  it("trims the secret, as the service does", async () => {
    const headers = await sent({ internalSecret: `${secret}\r\n` });
    expect(headers.get("x-buzz-internal")).toBe(secret);
  });

  it("surfaces the service's error code and message", async () => {
    const client = createBackendClient(AuthService, {
      baseUrl,
      internalSecret: secret,
      cookie: "authjs.session-token=expired",
    });
    const err = await client.whoami({}).catch((e: unknown) => e);

    // A ConnectError, with Code.Unauthenticated (16).
    expect(err).toMatchObject({ code: 16, rawMessage: "UNAUTHORIZED" });
  });
});

describe("sessionCookieName", () => {
  it("is the name packages/auth sets, in both environments", () => {
    const config = readFileSync("packages/auth/src/config.ts", "utf8");
    expect(config).toContain('process.env.NODE_ENV === "production"');
    stubEnv("NODE_ENV", "production");
    expect(config).toContain(`? "${sessionCookieName()}"`);
    stubEnv("NODE_ENV", "development");
    expect(config).toContain(`: "${sessionCookieName()}"`);
  });
});
