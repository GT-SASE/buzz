import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test";
import { Code, ConnectError } from "@connectrpc/connect";
import { TRPCError } from "@trpc/server";

import { goFailure, isoOf } from "../../packages/api/src/backend/route";
import {
  ROUTE_TIMEOUT_MS,
  routeClients,
} from "../../packages/api/src/backend/forward";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

// The words and statuses the upload routes answered before they called Go.
const MESSAGES = {
  signIn: "Sign in to upload a resume.",
  notReady: ["Resume storage is not ready yet."],
};

async function answered(error: unknown) {
  const response = goFailure(error, MESSAGES);
  return {
    status: response.status,
    body: (await response.json()) as { error: string },
  };
}

let logged: string[];
beforeEach(() => {
  logged = [];
  spyOn(console, "error").mockImplementation((line: string) => {
    logged.push(line);
  });
});
afterEach(unstubAllEnvs);

describe("goFailure", () => {
  it.each([
    [Code.InvalidArgument, "Upload a PDF.", 400, "Upload a PDF."],
    [
      Code.PermissionDenied,
      "Only members on the current board can add a board photo.",
      403,
      "Only members on the current board can add a board photo.",
    ],
    [Code.NotFound, "Resume not found.", 404, "Resume not found."],
  ])("passes on Go's sentence for %s", async (code, text, status, message) => {
    expect(await answered(new ConnectError(text, code))).toEqual({
      status,
      body: { error: message },
    });
  });

  it("answers a limit in the route's own words, whatever Go said", async () => {
    expect(
      await answered(
        new ConnectError("rate limit key abc", Code.ResourceExhausted),
      ),
    ).toEqual({
      status: 429,
      body: { error: "Too many requests. Try again shortly." },
    });
  });

  it("uses the route's own sentence for a limit when it has one", async () => {
    const response = goFailure(
      new ConnectError("rate limit key abc", Code.ResourceExhausted),
      { ...MESSAGES, limit: "Too many uploads. Try again shortly." },
    );
    expect(response.status).toBe(429);
    expect(await response.json()).toEqual({
      error: "Too many uploads. Try again shortly.",
    });
  });

  it("tells a caller whose session Go refused to sign in", async () => {
    expect(
      await answered(new ConnectError("Sign in.", Code.Unauthenticated)),
    ).toEqual({ status: 401, body: { error: MESSAGES.signIn } });
  });

  it("passes on only Go's own sentences for a service that is not ready", async () => {
    expect(
      await answered(
        new ConnectError("Resume storage is not ready yet.", Code.Unavailable),
      ),
    ).toEqual({
      status: 503,
      body: { error: "Resume storage is not ready yet." },
    });
    const other = await answered(
      new ConnectError(
        "upstream connect error 10.0.0.7:3001",
        Code.Unavailable,
      ),
    );
    expect(other.status).toBe(503);
    expect(JSON.stringify(other.body)).not.toContain("10.0.0.7");
  });

  it("treats a secret the service refused as our fault, not the member's", async () => {
    const refused = await answered(
      new ConnectError("Internal secret required.", Code.Unauthenticated),
    );
    expect(refused.status).toBe(503);
    expect(refused.body.error).not.toContain("Sign in");
  });

  it.each([
    ["a fetch that failed", new ConnectError("fetch failed", Code.Unknown)],
    ["a timeout", new ConnectError("timed out", Code.DeadlineExceeded)],
    [
      "an unset address or secret",
      new TRPCError({ code: "SERVICE_UNAVAILABLE", message: "unset" }),
    ],
  ])("answers %s as unavailable, without saying why", async (_name, error) => {
    expect(await answered(error)).toEqual({
      status: 503,
      body: { error: "The service is unavailable. Try again shortly." },
    });
  });

  it("answers any other fault with a status and no detail, and logs only a code", async () => {
    const secretAddress = "http://10.1.2.3:3001/rpc/buzz.v1.ResumeService";
    for (const error of [
      new ConnectError(`boom ${secretAddress}`, Code.Internal),
      new Error(`boom ${secretAddress}`),
    ]) {
      expect(await answered(error)).toEqual({
        status: 500,
        body: { error: "Something went wrong." },
      });
    }
    expect(logged).toHaveLength(2);
    expect(logged.join("")).not.toContain("10.1.2.3");
    expect(JSON.parse(logged[0]!)).toEqual({
      level: "error",
      event: "upload.go",
      code: "Internal",
    });
  });
});

describe("the clients of a route", () => {
  it("send the member's session and the internal secret, and nothing else of the request", async () => {
    const seen: Headers[] = [];
    const server = Bun.serve({
      port: 0,
      fetch(request) {
        seen.push(request.headers);
        return Response.json({});
      },
    });
    try {
      const { resume } = routeClients("authjs.session-token=abc; other=1", {
        baseUrl: `http://127.0.0.1:${server.port}`,
        internalSecret: `${"s".repeat(40)}\n`,
      });
      await resume.download({});
      expect(seen[0]?.get("x-buzz-session")).toBe("abc");
      expect(seen[0]?.get("x-buzz-internal")).toBe("s".repeat(40));
      expect(seen[0]?.get("cookie")).toBeNull();
      expect(seen[0]?.get("x-buzz-shadow")).toBeNull();
    } finally {
      await server.stop(true);
    }
  });

  it("refuse to be built when the address or the secret is not set", () => {
    stubEnv("PRIVATE_API_URL", "");
    stubEnv("BACKEND_INTERNAL_SECRET", "");
    expect(() => routeClients(null)).toThrow("Backend is not configured.");
    stubEnv("PRIVATE_API_URL", "ftp://backend.internal");
    stubEnv("BACKEND_INTERNAL_SECRET", "s".repeat(40));
    expect(() => routeClients(null)).toThrow("Backend is not configured.");
  });
});

describe("isoOf", () => {
  it("reads a timestamp as ISO text and refuses to invent one", () => {
    expect(
      isoOf({ seconds: 1_700_000_000n, nanos: 123_000_000 } as never),
    ).toBe("2023-11-14T22:13:20.123Z");
    expect(() => isoOf(undefined)).toThrow();
  });
});

describe("a Go that hangs", () => {
  it("ends as DeadlineExceeded, which the route answers as unavailable", async () => {
    const server = Bun.serve({
      port: 0,
      fetch: () => new Promise<Response>(() => undefined),
    });
    try {
      const { resume } = routeClients(
        null,
        {
          baseUrl: `http://127.0.0.1:${server.port}`,
          internalSecret: "s".repeat(40),
        },
        150,
      );
      const failure: unknown = await resume
        .download({})
        .catch((e: unknown) => e);
      expect(failure).toBeInstanceOf(ConnectError);
      expect((failure as ConnectError).code).toBe(Code.DeadlineExceeded);
      expect(goFailure(failure, MESSAGES).status).toBe(503);
    } finally {
      await server.stop(true);
    }
  });

  it("is waited for 15 s unless a call says otherwise", () => {
    expect(ROUTE_TIMEOUT_MS).toBe(15_000);
  });
});
