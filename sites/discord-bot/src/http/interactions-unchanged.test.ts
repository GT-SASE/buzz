/**
 * With nothing listed in GO_ROUTES the endpoint answers exactly as it did before the Go
 * service existed: the same status, content type and bytes, and no request to Go. The
 * literals below were taken from the endpoint as it stood before the forwarding was
 * added, and this file passes on that code too, which is the proof. The lists are empty
 * here on purpose: the real GO_ROUTES names every route, and emptying it is the rollback
 * this file pins.
 */

import { beforeEach, describe, expect, it, mock, spyOn } from "bun:test";
import {
  badlySignedRequest,
  command,
  OTHER_GUILD,
  PING,
  signedBytes,
  signedRequest,
  stubDiscordEnv,
} from "../../test/support/endpoint.ts";
import { asFetch, stubEnv } from "../../test/support/stubs.ts";

const waitUntil = mock<(work: Promise<unknown>) => void>();
await mock.module("@vercel/functions", () => ({ waitUntil }));
await mock.module("./go-routes.ts", () => ({
  GO_ROUTES: { commands: [], customIdPrefixes: [] },
}));
const { POST } = await import("./interactions.ts");

const fetched = mock<(input: string | URL | Request) => Promise<Response>>();

beforeEach(() => {
  waitUntil.mockClear();
  fetched.mockReset();
  fetched.mockImplementation(() =>
    Promise.reject(
      new Error("The endpoint called out with nothing to forward"),
    ),
  );
  spyOn(globalThis, "fetch").mockImplementation(asFetch(fetched));
  stubDiscordEnv();
  // Set, so that a request to Go would be possible if anything tried one.
  stubEnv("PRIVATE_API_URL", "https://go.example.test");
  stubEnv("BACKEND_INTERNAL_SECRET", "s".repeat(32));
});

const JSON_TYPE = "application/json";
// A Response built from a string has no content-type header until it is sent.
const TEXT_TYPE = null;

describe("with GO_ROUTES empty", () => {
  it.each<[string, () => Request, number, string | null, string]>([
    ["a PING", () => signedRequest(PING), 200, JSON_TYPE, '{"type":1}'],
    [
      "/ping",
      () => signedRequest(command()),
      200,
      JSON_TYPE,
      '{"type":4,"data":{"content":"Pong!","allowed_mentions":{"parse":[],"users":[]},"flags":68}}',
    ],
    [
      "an unknown command",
      () => signedRequest(command({ data: { type: 1, name: "unknown" } })),
      200,
      JSON_TYPE,
      '{"type":4,"data":{"content":"You can\'t do that, or it doesn\'t exist.","allowed_mentions":{"parse":[],"users":[]},"flags":68}}',
    ],
    [
      "a button with an unknown prefix",
      () =>
        signedRequest(
          command({
            type: 3,
            message: { id: "8".repeat(18), flags: 64 },
            data: { custom_id: "unknown:1", component_type: 2 },
          }),
        ),
      200,
      JSON_TYPE,
      '{"type":4,"data":{"content":"You can\'t do that, or it doesn\'t exist.","allowed_mentions":{"parse":[],"users":[]},"flags":68}}',
    ],
    [
      "a guild that is not allowed",
      () => signedRequest(command({ guild_id: OTHER_GUILD })),
      403,
      TEXT_TYPE,
      "forbidden",
    ],
    [
      "a bad signature",
      () => badlySignedRequest(command()),
      401,
      TEXT_TYPE,
      "invalid request signature",
    ],
    [
      "a body that is not JSON",
      () => signedBytes(Buffer.from("not json")),
      400,
      TEXT_TYPE,
      "invalid request body",
    ],
  ])(
    "answers %s as before, with no call to Go",
    async (_label, build, status, type, text) => {
      const response = await POST(build());

      expect(response.status).toBe(status);
      expect(response.headers.get("content-type")).toBe(type);
      expect(await response.text()).toBe(text);
      expect(fetched).not.toHaveBeenCalled();
      expect(waitUntil).not.toHaveBeenCalled();
    },
  );
});
