/**
 * The web app's part of Discord's endpoint: it checks the signature and the size,
 * answers a ping, and hands everything else to the Go service, whose answer is
 * what Discord gets. Go is a fake here: fetch.
 */
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";
import { generateKeyPairSync, sign } from "node:crypto";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

mock.module("server-only", () => ({}));
mock.module("next/server", () => ({ after: () => undefined }));

const { isDirectPayload, relayInteraction } =
  await import("~/server/discord-relay");

const SECRET = "s".repeat(32);
const TARGET = { baseUrl: "https://go.example.test", internalSecret: SECRET };
const SEALED = "sealed-text-that-must-not-be-logged";
const INTERACTION_TOKEN = "interaction-token-that-must-not-be-logged";
const APPLICATION_ID = "2".repeat(18);
const ORIGINAL_REPLY = `https://discord.com/api/v10/webhooks/${APPLICATION_ID}/${INTERACTION_TOKEN}/messages/@original`;
const TRY_AGAIN =
  "Something went wrong. Nothing else was changed. Please try again in a moment.";
const MAYBE_SAVED =
  "Something went wrong and this may or may not have been saved. Check before trying again.";
const PONG = { type: 4, data: { content: "Pong!", flags: 68 } };
const ACK = { type: 5, data: { flags: 64 } };
const NO_CHOICES = { type: 8, data: { choices: [] } };

const { privateKey, publicKey } = generateKeyPairSync("ed25519");
const PUBLIC_KEY_HEX = publicKey
  .export({ format: "der", type: "spki" })
  .subarray(-32)
  .toString("hex");

const command = (extra: object = {}) => ({
  type: 2,
  token: INTERACTION_TOKEN,
  application_id: APPLICATION_ID,
  guild_id: "1".repeat(18),
  data: { type: 1, name: "ping" },
  ...extra,
});

/** A request as Discord signs it: the timestamp, then the exact body bytes. */
function signed(
  body: Uint8Array,
  timestamp = String(Math.floor(Date.now() / 1000)),
  headers: Record<string, string> = {},
) {
  const signature = sign(
    null,
    Buffer.concat([Buffer.from(timestamp), body]),
    privateKey,
  ).toString("hex");
  return new Request("https://buzz.test/api/discord/interactions", {
    method: "POST",
    body: new Blob([body as BlobPart]),
    headers: {
      "x-signature-ed25519": signature,
      "x-signature-timestamp": timestamp,
      ...headers,
    },
  });
}

const signedJson = (payload: object) =>
  signed(Buffer.from(JSON.stringify(payload)));

type Call = { url: string; init: RequestInit };
const calls: Call[] = [];
let answer: () => Promise<Response>;
const deferred: (() => Promise<void>)[] = [];

const send = ((url: string, init: RequestInit) => {
  calls.push({ url, init });
  return answer();
}) as unknown as typeof fetch;

// Time is the test's: a wait moves the clock and is recorded, and costs nothing.
let clock = 0;
const waits: number[] = [];
const sleep = (ms: number) => {
  waits.push(ms);
  clock += ms;
  return Promise.resolve();
};

const relay = (request: Request, extra: Record<string, unknown> = {}) =>
  relayInteraction(request, {
    target: TARGET,
    fetch: send,
    defer: (work) => deferred.push(work),
    now: () => clock,
    sleep,
    publicKeyHex: PUBLIC_KEY_HEX,
    ...extra,
  });

const goAnswers = (body: unknown, status = 200) => {
  answer = () =>
    Promise.resolve(new Response(JSON.stringify(body), { status }));
};

let logged: unknown[][];
afterEach(() => {
  unstubAllEnvs();
});

beforeEach(() => {
  calls.length = 0;
  deferred.length = 0;
  waits.length = 0;
  clock = Date.now();
  logged = [];
  goAnswers({ reply: PONG });
  spyOn(console, "error").mockImplementation((...args: unknown[]) => {
    logged.push(args);
  });
});

describe("an interaction Go answers", () => {
  it("is sent as the raw bytes and Discord's headers, and Go's reply is returned as it is", async () => {
    const request = signedJson(command());
    const body = Buffer.from(await request.clone().arrayBuffer());

    const response = await relay(request);

    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toBe("application/json");
    expect(await response.text()).toBe(JSON.stringify(PONG));
    expect(calls).toHaveLength(1);
    const { url, init } = calls[0]!;
    expect(url).toBe("https://go.example.test/internal/discord/interactions");
    expect(Buffer.from(init.body as Buffer).equals(body)).toBe(true);
    expect(init.headers).toMatchObject({
      "x-buzz-internal": SECRET,
      "x-signature-ed25519": request.headers.get("x-signature-ed25519"),
      "x-signature-timestamp": request.headers.get("x-signature-timestamp"),
    });
    // The secret rides on this request: a redirect is an error, and Discord's
    // three seconds bound the wait.
    expect(init.redirect).toBe("error");
    expect(init.signal).toBeInstanceOf(AbortSignal);
    expect(deferred).toEqual([]);
  });

  it("hands the work Go deferred back to it, kept alive by the deferral", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });

    const response = await relay(signedJson(command()));

    expect(await response.json()).toEqual(ACK);
    expect(deferred).toHaveLength(1);
    answer = () => Promise.resolve(new Response(null, { status: 204 }));
    await deferred[0]!();
    expect(calls).toHaveLength(2);
    const { url, init } = calls[1]!;
    expect(url).toBe("https://go.example.test/internal/discord/deferred");
    expect(init.body).toBe(SEALED);
    expect(init.headers).toMatchObject({ "x-buzz-internal": SECRET });
    expect(init.redirect).toBe("error");
  });

  it("never rejects when the deferred work fails", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    answer = () => Promise.reject(new TypeError("refused"));
    await expect(deferred[0]!()).resolves.toBeUndefined();
  });

  it("never rejects when the deferred work and the notice both fail", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    answer = () => Promise.reject(new TypeError("refused"));
    await expect(deferred[0]!()).resolves.toBeUndefined();
    // Go's interaction and deferred endpoints, then the notice and its three retries.
    expect(calls).toHaveLength(6);
    expect(waits).toEqual([250, 500, 1_000]);
  });

  it("is answered with the fixed private reply when Go cannot answer, with no retry", async () => {
    answer = () => Promise.reject(new TypeError("refused"));

    const response = await relay(signedJson(command()));

    expect(response.status).toBe(200);
    const reply = (await response.json()) as {
      type: number;
      data: { content: string; flags: number };
    };
    expect(reply.type).toBe(4);
    expect(reply.data).toMatchObject({ content: TRY_AGAIN, flags: 68 });
    expect(calls).toHaveLength(1);
    expect(deferred).toEqual([]);
  });

  it.each<[string, () => void]>([
    ["a 500", () => goAnswers({ reply: PONG }, 500)],
    ["a 401", () => goAnswers({}, 401)],
    [
      "a reply that could post publicly",
      () =>
        goAnswers({ reply: { type: 4, data: { content: "hi", flags: 0 } } }),
    ],
    [
      "a public reply with no data at all",
      () => goAnswers({ reply: { type: 4 } }),
    ],
    ["no reply", () => goAnswers({})],
    [
      "a deferred text that is not text",
      () => goAnswers({ reply: ACK, deferred: 7 }),
    ],
  ])(
    "is answered with the fixed private reply when Go gives %s",
    async (_label, arrange) => {
      arrange();

      const response = await relay(signedJson(command()));

      expect(response.status).toBe(200);
      expect(JSON.stringify(await response.json())).toContain(TRY_AGAIN);
      expect(deferred).toEqual([]);
    },
  );

  it("is answered with the fixed private reply when the Go service is not configured", async () => {
    const response = await relay(signedJson(command()), { target: undefined });

    expect(JSON.stringify(await response.json())).toContain(TRY_AGAIN);
    expect(calls).toEqual([]);
  });

  it("is refused with 403 when Go says the server or application is not ours", async () => {
    answer = () => Promise.resolve(new Response("forbidden", { status: 403 }));

    const response = await relay(signedJson(command()));

    expect(response.status).toBe(403);
    expect(deferred).toEqual([]);
  });
});

/** Runs the deferred work of a command Go acknowledged, once, with Go's answer to it. */
async function finishWith(
  deferredAnswer: () => Promise<Response>,
  interaction: object = command(),
  reply: object = ACK,
) {
  goAnswers({ reply, deferred: SEALED });
  await relay(signedJson(interaction));
  calls.length = 0;
  answer = deferredAnswer;
  await deferred[0]!();
}

describe("work Go deferred and did not finish", () => {
  it.each<[string, () => Promise<Response>]>([
    ["a 500", () => Promise.resolve(new Response(null, { status: 500 }))],
    ["a 401", () => Promise.resolve(new Response(null, { status: 401 }))],
    ["a 400", () => Promise.resolve(new Response("x", { status: 400 }))],
    ["a network error", () => Promise.reject(new TypeError("refused"))],
    [
      "a timeout",
      () => Promise.reject(new DOMException("timed out", "TimeoutError")),
    ],
  ])(
    "replaces the thinking message with the try again text once, after %s",
    async (_label, failed) => {
      let patched = 0;
      await finishWith(() => {
        // The first call is Go's deferred endpoint, the second is Discord's.
        return patched++ === 0 ? failed() : Promise.resolve(new Response("{}"));
      });

      expect(calls).toHaveLength(2);
      expect(calls[0]!.url).toBe(
        "https://go.example.test/internal/discord/deferred",
      );
      const { url, init } = calls[1]!;
      expect(url).toBe(ORIGINAL_REPLY);
      expect(init.method).toBe("PATCH");
      expect(JSON.parse(init.body as string)).toEqual({
        content: MAYBE_SAVED,
        allowed_mentions: { parse: [], users: [] },
        flags: 4,
      });
      // The token in the path is the credential: no bot token, no internal secret.
      expect(init.headers).not.toHaveProperty("authorization");
      expect(init.headers).not.toHaveProperty("x-buzz-internal");
      expect(init.redirect).toBe("error");
    },
  );

  it("sends nothing to Discord when Go finished with a 204", async () => {
    await finishWith(() =>
      Promise.resolve(new Response(null, { status: 204 })),
    );

    expect(calls).toHaveLength(1);
    expect(calls[0]!.url).toContain("/internal/discord/deferred");
  });

  it("leaves a deferred update alone, as it has no thinking message and its message is not ours", async () => {
    await finishWith(
      () => Promise.resolve(new Response(null, { status: 500 })),
      command({ type: 3, data: { custom_id: "x", component_type: 2 } }),
      { type: 6 },
    );

    expect(calls).toHaveLength(1);
  });

  it.each<[string, object]>([
    ["no application id", command({ application_id: undefined })],
    [
      "an application id that is not digits",
      command({ application_id: "../x" }),
    ],
    ["no token", command({ token: undefined })],
    ["a token of ..", command({ token: ".." })],
  ])(
    "sends nothing to Discord when the payload has %s",
    async (_label, interaction) => {
      await finishWith(
        () => Promise.resolve(new Response(null, { status: 500 })),
        interaction,
      );

      expect(calls).toHaveLength(1);
    },
  );

  it("keeps a token with reserved characters inside its path segment", async () => {
    let n = 0;
    await finishWith(
      () =>
        Promise.resolve(new Response(null, { status: n++ === 0 ? 500 : 200 })),
      command({ token: "a/b?c#d" }),
    );

    expect(calls[1]!.url).toBe(
      `https://discord.com/api/v10/webhooks/${APPLICATION_ID}/a%2Fb%3Fc%23d/messages/@original`,
    );
  });
});

const reply = (status: number, body: BodyInit | null = null, headers = {}) =>
  new Response(body, { status, headers });

/** Go's deferred endpoint fails with a 500, and the notice gets these answers in turn, the last one for good. */
async function noticeGets(...patches: (() => Response | Promise<Response>)[]) {
  let patch = 0;
  await finishWith(() =>
    Promise.resolve(
      calls.length === 1
        ? reply(500)
        : patches[Math.min(patch++, patches.length - 1)]!(),
    ),
  );
}

const patches = () => calls.slice(1);

describe("the notice, when Discord has no reply to edit yet", () => {
  it("is sent again after a 404 and stops once Discord has taken it", async () => {
    await noticeGets(
      () => reply(404, '{"code":10008,"message":"Unknown Message"}'),
      () => reply(200, "{}"),
      () => reply(500),
    );

    expect(patches().map((call) => call.url)).toEqual([
      ORIGINAL_REPLY,
      ORIGINAL_REPLY,
    ]);
    expect(waits).toEqual([250]);
  });

  it("gives up after the Go client's waits, with the same edit each time", async () => {
    await noticeGets(() => reply(404));

    expect(patches()).toHaveLength(4);
    expect(waits).toEqual([250, 500, 1_000]);
    expect(new Set(patches().map((call) => call.init.body)).size).toBe(1);
  });

  it.each<[string, () => Response | Promise<Response>]>([
    ["a 500", () => reply(500)],
    ["a 503", () => reply(503)],
    ["a network error", () => Promise.reject(new TypeError("refused"))],
    [
      "a timeout",
      () => Promise.reject(new DOMException("timed out", "TimeoutError")),
    ],
  ])("is sent again after %s", async (_label, failed) => {
    await noticeGets(failed, () => reply(200, "{}"));

    expect(patches()).toHaveLength(2);
    expect(waits).toEqual([250]);
  });

  it.each([400, 401, 403, 405, 410])(
    "is not sent again after a %d, which a wait does not change",
    async (status) => {
      await noticeGets(() => reply(status));

      expect(patches()).toHaveLength(1);
      expect(waits).toEqual([]);
    },
  );

  it.each([200, 204])("is not sent again after a %d", async (status) => {
    await noticeGets(
      () => reply(status),
      () => reply(404),
    );

    expect(patches()).toHaveLength(1);
    expect(waits).toEqual([]);
  });

  it("never rejects, whatever Discord does", async () => {
    answer = () => Promise.reject(new TypeError("refused"));
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    answer = () => Promise.reject(new TypeError("refused"));

    await expect(deferred[0]!()).resolves.toBeUndefined();
  });
});

describe("the notice, when Discord says to slow down", () => {
  it("waits as long as the body says, then goes on", async () => {
    await noticeGets(
      () => reply(429, '{"retry_after":0.5,"global":false}'),
      () => reply(200, "{}"),
    );

    expect(patches()).toHaveLength(2);
    expect(waits).toEqual([500]);
  });

  it("prefers the Retry-After header, and rounds up to a millisecond", async () => {
    await noticeGets(
      () => reply(429, '{"retry_after":5}', { "retry-after": "0.0011" }),
      () => reply(200, "{}"),
    );

    expect(waits).toEqual([2]);
  });

  it("waits a second when Discord names no time", async () => {
    await noticeGets(
      () => reply(429, "{}"),
      () => reply(200, "{}"),
    );

    expect(waits).toEqual([1_000]);
  });

  it("tries three times and no more", async () => {
    await noticeGets(() => reply(429, '{"retry_after":0.1}'));

    expect(patches()).toHaveLength(3);
    expect(waits).toEqual([100, 100]);
  });

  it.each<[string, () => Response]>([
    [
      "a header",
      () => reply(429, '{"retry_after":0.1}', { "x-ratelimit-global": "true" }),
    ],
    [
      "a scope header",
      () =>
        reply(429, '{"retry_after":0.1}', { "x-ratelimit-scope": "global" }),
    ],
    ["the body", () => reply(429, '{"retry_after":0.1,"global":true}')],
    ["a body that is not JSON", () => reply(429, "<html>")],
  ])(
    "does not wait when the limit is global, by %s",
    async (_label, limited) => {
      await noticeGets(limited, () => reply(200, "{}"));

      expect(patches()).toHaveLength(1);
      expect(waits).toEqual([]);
    },
  );

  it("waits when the limit is for a route", async () => {
    await noticeGets(
      () => reply(429, '{"retry_after":0.1}', { "x-ratelimit-scope": "user" }),
      () => reply(200, "{}"),
    );

    expect(patches()).toHaveLength(2);
  });

  it("does not wait for longer than it has", async () => {
    await noticeGets(() => reply(429, '{"retry_after":9}'));

    expect(patches()).toHaveLength(1);
    expect(waits).toEqual([]);
  });
});

describe("the notice, inside the time that is left", () => {
  it("tries once when the work took nearly all of the invocation, and does not wait", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    calls.length = 0;
    answer = () => {
      // The 58 s of Go's work, and then some, are gone before the notice.
      clock += calls.length === 1 ? 59_900 : 0;
      return Promise.resolve(reply(calls.length === 1 ? 500 : 404));
    };
    await deferred[0]!();

    expect(patches()).toHaveLength(1);
    expect(waits).toEqual([]);
  });

  it("is not sent when the invocation is over", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    calls.length = 0;
    answer = () => {
      clock += 60_000;
      return Promise.resolve(reply(500));
    };
    await deferred[0]!();

    expect(patches()).toEqual([]);
  });

  it("stops at its own budget of eight seconds", async () => {
    await noticeGets(() => reply(429, '{"retry_after":7}'));

    // The first wait fits, and the second would pass the budget.
    expect(patches()).toHaveLength(2);
    expect(waits).toEqual([7_000]);
  });

  it("bounds each try by what is left", async () => {
    await noticeGets(() => reply(200, "{}"));

    expect(patches()[0]!.init.signal).toBeInstanceOf(AbortSignal);
  });
});

describe("an autocomplete interaction", () => {
  const autocomplete = () =>
    command({
      type: 4,
      data: {
        type: 1,
        name: "task",
        options: [{ name: "id", type: 3, value: "a", focused: true }],
      },
    });

  it.each<[string, () => void]>([
    [
      "times out",
      () => {
        answer = () =>
          Promise.reject(new DOMException("timed out", "TimeoutError"));
      },
    ],
    [
      "cannot be reached",
      () => (answer = () => Promise.reject(new TypeError("refused"))),
    ],
    ["answers a 500", () => goAnswers({}, 500)],
    ["answers something that is not a reply", () => goAnswers({})],
  ])(
    "is answered with no choices, which Discord accepts, when Go %s",
    async (_label, arrange) => {
      arrange();

      const response = await relay(signedJson(autocomplete()));

      expect(response.status).toBe(200);
      expect(await response.json()).toEqual(NO_CHOICES);
    },
  );

  it("is answered with no choices when the Go service is not configured", async () => {
    const response = await relay(signedJson(autocomplete()), {
      target: undefined,
    });

    expect(await response.json()).toEqual(NO_CHOICES);
    expect(calls).toEqual([]);
  });

  it("gets Go's choices when Go answers", async () => {
    const choices = { type: 8, data: { choices: [{ name: "a", value: "a" }] } };
    goAnswers({ reply: choices });

    expect(await (await relay(signedJson(autocomplete()))).json()).toEqual(
      choices,
    );
  });

  it("is still refused with 403 when Go says the server is not ours", async () => {
    goAnswers({}, 403);

    expect((await relay(signedJson(autocomplete()))).status).toBe(403);
  });

  it.each<[string, number]>([
    ["a command", 2],
    ["a button", 3],
    ["a modal submit", 5],
  ])(
    "is not what %s gets: it is answered with the try again message",
    async (_label, type) => {
      answer = () =>
        Promise.reject(new DOMException("timed out", "TimeoutError"));

      const reply = (await (
        await relay(signedJson(command({ type })))
      ).json()) as { type: number; data: { content: string } };

      expect(reply.type).toBe(4);
      expect(reply.data.content).toBe(TRY_AGAIN);
    },
  );
});

describe("what never reaches Go", () => {
  it.each<[string, () => Request, number]>([
    [
      "a bad signature",
      () => {
        const request = signedJson(command());
        const other = generateKeyPairSync("ed25519").privateKey;
        const body = Buffer.from(JSON.stringify(command()));
        const timestamp = request.headers.get("x-signature-timestamp")!;
        return new Request(request.url, {
          method: "POST",
          body,
          headers: {
            "x-signature-ed25519": sign(
              null,
              Buffer.concat([Buffer.from(timestamp), body]),
              other,
            ).toString("hex"),
            "x-signature-timestamp": timestamp,
          },
        });
      },
      401,
    ],
    [
      "a body that is not the one signed",
      () => {
        const request = signedJson(command());
        return new Request(request.url, {
          method: "POST",
          body: JSON.stringify(command({ guild_id: "2".repeat(18) })),
          headers: request.headers,
        });
      },
      401,
    ],
    [
      "a missing header",
      () => {
        const request = signedJson(command());
        request.headers.delete("x-signature-timestamp");
        return request;
      },
      401,
    ],
    [
      "a signature that is not 128 hex characters",
      () =>
        signed(Buffer.from("{}"), undefined, { "x-signature-ed25519": "abc" }),
      401,
    ],
    [
      "a signature that is too old",
      () =>
        signed(
          Buffer.from(JSON.stringify(command())),
          String(Math.floor(Date.now() / 1000) - 301),
        ),
      401,
    ],
    ["a body that is not JSON", () => signed(Buffer.from("not json")), 400],
    [
      "a body that is not UTF-8",
      () => signed(Buffer.from([0xff, 0xfe, 0x7b, 0x7d])),
      400,
    ],
    ["a body over 64 KB", () => signed(Buffer.alloc(64 * 1024 + 1, "a")), 413],
  ])("is not forwarded: %s", async (_label, build, status) => {
    const response = await relay(build());

    expect(response.status).toBe(status);
    expect(calls).toEqual([]);
  });

  it("refuses a declared length over the limit before it reads the body", async () => {
    const request = signedJson(command());
    request.headers.set("content-length", String(64 * 1024 + 1));

    expect((await relay(request)).status).toBe(413);
    expect(calls).toEqual([]);
  });

  it("answers a ping itself, whatever state Go is in", async () => {
    answer = () => Promise.reject(new TypeError("refused"));

    const response = await relay(signedJson({ type: 1 }), {
      target: undefined,
    });

    expect(await response.json()).toEqual({ type: 1 });
    expect(calls).toEqual([]);
  });

  it.each([undefined, "", "abc", "z".repeat(64)])(
    "answers 500 and sends nothing when DISCORD_PUBLIC_KEY is %j",
    async (publicKeyHex) => {
      const response = await relay(signedJson(command()), { publicKeyHex });

      expect(response.status).toBe(500);
      expect(calls).toEqual([]);
    },
  );

  it.each(["\r\n", "\n", " ", "\t\r\n"])(
    "reads a DISCORD_PUBLIC_KEY saved with trailing whitespace %j, as the secret is",
    async (tail) => {
      goAnswers({ reply: PONG });
      const padded = `${PUBLIC_KEY_HEX}${tail}`;

      // As a dependency, and as the environment variable the route reads.
      const injected = await relay(signedJson(command()), {
        publicKeyHex: padded,
      });
      expect(injected.status).toBe(200);
      expect(await injected.json()).toEqual(PONG);

      stubEnv("DISCORD_PUBLIC_KEY", padded);
      const fromEnv = await relayInteraction(signedJson(command()), {
        target: TARGET,
        fetch: send,
        defer: (work) => deferred.push(work),
      });
      expect(fromEnv.status).toBe(200);
      expect(await fromEnv.json()).toEqual(PONG);
    },
  );

  it("still refuses a signature that is not Discord's when the key is padded", async () => {
    const other = generateKeyPairSync("ed25519")
      .publicKey.export({ format: "der", type: "spki" })
      .subarray(-32)
      .toString("hex");

    const response = await relay(signedJson(command()), {
      publicKeyHex: `${other}\r\n`,
    });

    expect(response.status).toBe(401);
    expect(calls).toEqual([]);
  });
});

describe("what is logged", () => {
  it("is never the body, the token, the secret or the sealed text", async () => {
    goAnswers({ reply: ACK, deferred: SEALED });
    await relay(signedJson(command()));
    answer = () =>
      Promise.reject(
        new Error(`${INTERACTION_TOKEN} ${SECRET} ${SEALED} ${PUBLIC_KEY_HEX}`),
      );
    await relay(signedJson(command()));
    await deferred[0]!();
    // The notice to Discord was tried, and failed with the same words.
    expect(calls.at(-1)!.url).toBe(ORIGINAL_REPLY);

    const output = JSON.stringify(logged);
    for (const text of [INTERACTION_TOKEN, SECRET, SEALED, PUBLIC_KEY_HEX]) {
      expect(output).not.toContain(text);
    }
  });
});

describe("isDirectPayload", () => {
  it.each<[string, unknown, boolean]>([
    ["a pong", { type: 1 }, true],
    ["a deferred update", { type: 6 }, true],
    ["autocomplete results", { type: 8, data: { choices: [] } }, true],
    ["a modal", { type: 9, data: {} }, true],
    ["an ephemeral message", { type: 4, data: { flags: 64 } }, true],
    ["an ephemeral acknowledgement", { type: 5, data: { flags: 68 } }, true],
    ["a public message", { type: 4, data: { content: "hi" } }, false],
    [
      "a message with flags that are not ephemeral",
      { type: 4, data: { flags: 4 } },
      false,
    ],
    ["a public acknowledgement", { type: 5 }, false],
    [
      "a message update, which edits a public message",
      { type: 7, data: { flags: 64 } },
      false,
    ],
    ["flags that are not a number", { type: 4, data: { flags: "64" } }, false],
    ["null data", { type: 4, data: null }, false],
    ["an unknown type", { type: 99, data: { flags: 64 } }, false],
    ["null", null, false],
    ["text", "pong", false],
  ])("judges %s", (_label, payload, direct) => {
    expect(isDirectPayload(payload)).toBe(direct);
  });
});
