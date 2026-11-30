/**
 * An interaction listed in GO_ROUTES goes to the Go service after the endpoint has
 * checked it, and what Go answers is what Discord gets. Go is a fake here: fetch.
 */

import { beforeEach, describe, expect, it, mock, spyOn } from "bun:test";
import {
  badlySignedRequest,
  command,
  INTERACTION_TOKEN,
  OTHER_GUILD,
  signedBytes,
  signedRequest,
  stubDiscordEnv,
} from "../../test/support/endpoint.ts";
import { asFetch, stubEnv, type FetchLike } from "../../test/support/stubs.ts";

const waitUntil = mock<(work: Promise<unknown>) => void>();
await mock.module("@vercel/functions", () => ({ waitUntil }));
await mock.module("./go-routes.ts", () => ({
  GO_ROUTES: { commands: ["ping"], customIdPrefixes: ["setup.confirm"] },
}));
const { POST } = await import("./interactions.ts");

const SECRET = "s".repeat(32);
const SEALED = "sealed-text-that-must-not-be-logged";
const PONG = { type: 4, data: { content: "Pong!", flags: 68 } };
const ACK = { type: 5, data: { flags: 64 } };
const TRY_AGAIN =
  "Something went wrong. Nothing else was changed. Please try again in a moment.";

const go = mock<FetchLike>();
const logged = mock<(...args: unknown[]) => void>();

const answers = (body: unknown, status = 200) =>
  go.mockImplementation(() =>
    Promise.resolve(new Response(JSON.stringify(body), { status })),
  );

const button = (customId: string) =>
  command({
    type: 3,
    message: { id: "8".repeat(18), flags: 64 },
    data: { custom_id: customId, component_type: 2 },
  });

beforeEach(() => {
  waitUntil.mockClear();
  go.mockReset();
  logged.mockReset();
  spyOn(globalThis, "fetch").mockImplementation(asFetch(go));
  spyOn(console, "error").mockImplementation(logged);
  stubDiscordEnv();
  stubEnv("PRIVATE_API_URL", "https://go.example.test");
  stubEnv("BACKEND_INTERNAL_SECRET", SECRET);
});

describe("an interaction Go answers", () => {
  it("is sent as the raw bytes and Discord's headers, and Go's reply is returned as it is", async () => {
    answers({ reply: PONG });
    const request = signedRequest(command());
    const body = Buffer.from(await request.clone().arrayBuffer());

    const response = await POST(request);

    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toBe("application/json");
    expect(await response.text()).toBe(JSON.stringify(PONG));
    expect(go).toHaveBeenCalledTimes(1);
    const [url, init] = go.mock.calls[0] ?? [];
    expect(url).toBe("https://go.example.test/internal/discord/interactions");
    expect(Buffer.from(init?.body as Buffer).equals(body)).toBe(true);
    expect(init?.headers).toMatchObject({
      "x-buzz-internal": SECRET,
      "x-signature-ed25519": request.headers.get("x-signature-ed25519"),
      "x-signature-timestamp": request.headers.get("x-signature-timestamp"),
    });
    expect(waitUntil).not.toHaveBeenCalled();
  });

  it("is forwarded for a listed button prefix too", async () => {
    answers({ reply: { type: 6 } });

    const response = await POST(signedRequest(button("setup.confirm:0:abc")));

    expect(await response.json()).toEqual({ type: 6 });
    expect(go).toHaveBeenCalledTimes(1);
    expect(go.mock.calls[0]?.[0]).toBe(
      "https://go.example.test/internal/discord/interactions",
    );
  });

  it("hands the work Go deferred back to it, kept alive by waitUntil", async () => {
    answers({ reply: ACK, deferred: SEALED });

    const response = await POST(signedRequest(command()));

    expect(await response.json()).toEqual(ACK);
    expect(waitUntil).toHaveBeenCalledTimes(1);
    go.mockImplementation(() =>
      Promise.resolve(new Response(null, { status: 204 })),
    );
    await waitUntil.mock.calls[0]?.[0];
    expect(go).toHaveBeenCalledTimes(2);
    const [url, init] = go.mock.calls[1] ?? [];
    expect(url).toBe("https://go.example.test/internal/discord/deferred");
    expect(init?.body).toBe(SEALED);
    expect(init?.headers).toMatchObject({ "x-buzz-internal": SECRET });
  });

  it("is answered with the fixed private reply when Go cannot answer, with no retry and no fallback", async () => {
    go.mockRejectedValue(new TypeError("refused"));

    const response = await POST(signedRequest(command()));

    expect(response.status).toBe(200);
    const reply = (await response.json()) as {
      type: number;
      data: { content: string; flags: number };
    };
    expect(reply.type).toBe(4);
    expect(reply.data).toMatchObject({ content: TRY_AGAIN, flags: 68 });
    expect(go).toHaveBeenCalledTimes(1);
    expect(waitUntil).not.toHaveBeenCalled();
  });

  it.each<[string, () => void]>([
    ["a 500", () => answers({ reply: PONG }, 500)],
    [
      "a reply that could post publicly",
      () => answers({ reply: { type: 4, data: { content: "hi", flags: 0 } } }),
    ],
    ["no reply", () => answers({})],
  ])(
    "is answered with the fixed private reply when Go gives %s",
    async (_label, arrange) => {
      arrange();

      const response = await POST(signedRequest(command()));

      expect(JSON.stringify(await response.json())).toContain(TRY_AGAIN);
      expect(waitUntil).not.toHaveBeenCalled();
    },
  );
});

describe("what is not forwarded", () => {
  it.each<[string, () => Request, number]>([
    ["a bad signature", () => badlySignedRequest(command()), 401],
    [
      "a missing header",
      () => {
        const request = signedRequest(command());
        request.headers.delete("x-signature-timestamp");
        return request;
      },
      401,
    ],
    [
      "a signature that is too old",
      () =>
        signedBytes(
          Buffer.from(JSON.stringify(command())),
          String(Math.floor(Date.now() / 1000) - 301),
        ),
      401,
    ],
    [
      "a guild that is not allowed",
      () => signedRequest(command({ guild_id: OTHER_GUILD })),
      403,
    ],
    [
      "a member of the wrong shape",
      () => signedRequest(command({ member: { user: { id: "1" } } })),
      403,
    ],
    [
      "a body that is not JSON",
      () => signedBytes(Buffer.from("not json")),
      400,
    ],
  ])("never reaches Go for %s", async (_label, build, status) => {
    answers({ reply: PONG });

    const response = await POST(build());

    expect(response.status).toBe(status);
    expect(go).not.toHaveBeenCalled();
  });

  it("is left to this service when it is not listed, as before", async () => {
    const response = await POST(
      signedRequest(command({ data: { type: 1, name: "unknown" } })),
    );

    expect(JSON.stringify(await response.json())).toContain(
      "You can't do that, or it doesn't exist.",
    );
    expect(go).not.toHaveBeenCalled();
  });

  it("is left to this service for a PING, which is not an interaction of a guild", async () => {
    const response = await POST(signedRequest({ type: 1 }));

    expect(await response.json()).toEqual({ type: 1 });
    expect(go).not.toHaveBeenCalled();
  });
});

describe("what is logged", () => {
  it("is never the body, the token, the secret or the sealed text", async () => {
    answers({ reply: ACK, deferred: SEALED });
    await POST(signedRequest(command()));
    go.mockRejectedValue(new Error(`${INTERACTION_TOKEN} ${SECRET} ${SEALED}`));
    await POST(signedRequest(command()));
    await waitUntil.mock.calls[0]?.[0];

    const output = JSON.stringify(logged.mock.calls);
    for (const text of [INTERACTION_TOKEN, SECRET, SEALED]) {
      expect(output).not.toContain(text);
    }
  });
});
