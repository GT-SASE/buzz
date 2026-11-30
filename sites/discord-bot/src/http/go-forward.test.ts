import { beforeEach, describe, expect, it, mock, spyOn } from "bun:test";
import {
  parseAllowedGuildInteraction,
  type GuildInteraction,
} from "../discord/interactions.ts";
import { askGo, isGoRoute, relayDeferred } from "./go-forward.ts";
import type { GoRoutes } from "./go-routes.ts";
import {
  ALLOWED_GUILD,
  APP_ID,
  command,
  INTERACTION_TOKEN,
} from "../../test/support/endpoint.ts";
import { asFetch, stubEnv } from "../../test/support/stubs.ts";

const SECRET = "s".repeat(32);
const SIGNATURE = "ab".repeat(64);
const TIMESTAMP = "1700000000";
const BODY = new TextEncoder().encode(JSON.stringify(command()));
const SEALED = "sealed-text-that-must-not-be-logged";

const EPHEMERAL = 64 | 4;
const PONG = { type: 4, data: { content: "Pong!", flags: EPHEMERAL } };

const send =
  mock<
    (input: string | URL | Request, init?: RequestInit) => Promise<Response>
  >();
const logged = mock<(...args: unknown[]) => void>();

beforeEach(() => {
  send.mockReset();
  logged.mockReset();
  spyOn(globalThis, "fetch").mockImplementation(asFetch(send));
  spyOn(console, "error").mockImplementation(logged);
  stubEnv("PRIVATE_API_URL", "https://go.example.test/");
  stubEnv("BACKEND_INTERNAL_SECRET", `${SECRET}\r\n`);
});

function interactionFrom(payload: unknown): GuildInteraction {
  const parsed = parseAllowedGuildInteraction(payload, {
    applicationId: APP_ID,
    allowedGuildIds: new Set([ALLOWED_GUILD]),
  });
  if (parsed === undefined) {
    throw new Error("Test payload was not accepted");
  }
  return parsed;
}

const ROUTES: GoRoutes = {
  commands: ["setup", "task assign", "config"],
  customIdPrefixes: ["setup.confirm", "config.add"],
};
const NO_ROUTES: GoRoutes = { commands: [], customIdPrefixes: [] };

const named = (name: string, options?: unknown[]) =>
  command({ data: { type: 1, name, ...(options && { options }) } });
const picker = (customId: string, type = 3) =>
  command({
    type,
    message: { id: "8".repeat(18), flags: 64 },
    data: { custom_id: customId, component_type: 2 },
  });

describe("isGoRoute", () => {
  it.each<[string, Record<string, unknown>, boolean]>([
    ["a listed command", named("setup"), true],
    ["a command that is not listed", named("ping"), false],
    ["a listed subcommand", named("task", [{ type: 1, name: "assign" }]), true],
    [
      "a subcommand that is not listed, of a command that has one listed",
      named("task", [{ type: 1, name: "edit" }]),
      false,
    ],
    [
      "the command alone, when only a subcommand is listed",
      named("task"),
      false,
    ],
    [
      "an autocomplete request for a listed subcommand",
      command({
        type: 4,
        data: {
          type: 1,
          name: "task",
          options: [
            {
              type: 1,
              name: "assign",
              options: [{ name: "event", type: 3, value: "x", focused: true }],
            },
          ],
        },
      }),
      true,
    ],
    ["a name every object has", named("constructor"), false],
    ["a listed button prefix with fields", picker("setup.confirm:0:abc"), true],
    ["a listed button prefix with no field", picker("config.add"), true],
    [
      "a prefix that only starts with a listed one",
      picker("setup.confirmed:1"),
      false,
    ],
    ["a listed prefix in a later field", picker("x:setup.confirm"), false],
    ["a listed prefix on a modal", picker("setup.confirm:0:abc", 5), true],
    ["a name every object has, as a prefix", picker("constructor:1"), false],
    [
      "a subcommand group, which the bot registers none of",
      named("task", [{ type: 2, name: "assign" }]),
      false,
    ],
  ])("says %s is Go's: %p", (_label, payload, expected) => {
    expect(isGoRoute(interactionFrom(payload), ROUTES)).toBe(expected);
  });

  it("lists nothing when nothing is listed", () => {
    for (const payload of [named("setup"), picker("setup.confirm:0:abc")]) {
      expect(isGoRoute(interactionFrom(payload), NO_ROUTES)).toBe(false);
    }
  });
});

describe("askGo", () => {
  const input = { body: BODY, signature: SIGNATURE, timestamp: TIMESTAMP };
  const answers = (body: unknown, status = 200) =>
    send.mockImplementation(() =>
      Promise.resolve(
        new Response(typeof body === "string" ? body : JSON.stringify(body), {
          status,
        }),
      ),
    );

  it("sends the raw body and Discord's headers with the secret, and refuses a redirect", async () => {
    answers({ reply: PONG });

    await askGo(input);

    expect(send).toHaveBeenCalledTimes(1);
    const [url, init] = send.mock.calls[0] ?? [];
    expect(url).toBe("https://go.example.test/internal/discord/interactions");
    expect(init?.method).toBe("POST");
    expect(init?.redirect).toBe("error");
    expect(init?.headers).toEqual({
      "content-type": "application/json",
      "x-buzz-internal": SECRET,
      "x-signature-ed25519": SIGNATURE,
      "x-signature-timestamp": TIMESTAMP,
    });
    expect(new Uint8Array(init?.body as Buffer)).toEqual(BODY);
    expect(init?.signal).toBeInstanceOf(AbortSignal);
  });

  it("gives back what Go answers, with the sealed text of any deferred work", async () => {
    const reply = { type: 5, data: { flags: 64 } };
    answers({ reply, deferred: SEALED });

    expect(await askGo(input)).toEqual({ reply, deferred: SEALED });
  });

  it.each<[string, () => void]>([
    [
      "is not configured",
      () => {
        stubEnv("PRIVATE_API_URL", undefined);
      },
    ],
    [
      "has no secret",
      () => {
        stubEnv("BACKEND_INTERNAL_SECRET", " ");
      },
    ],
    [
      "is at an address that is not http",
      () => {
        stubEnv("PRIVATE_API_URL", "file:///etc");
      },
    ],
    [
      "is at an address that is not a URL",
      () => {
        stubEnv("PRIVATE_API_URL", "go");
      },
    ],
  ])(
    "answers nothing, and sends nothing, when Go %s",
    async (_label, change) => {
      change();

      expect(await askGo(input)).toBeUndefined();
      expect(send).not.toHaveBeenCalled();
    },
  );

  it.each<[string, () => void]>([
    ["a status other than 200", () => answers({ reply: PONG }, 500)],
    ["a body that is not JSON", () => answers("not json")],
    ["a body with no reply", () => answers({})],
    ["a reply that is not an object", () => answers({ reply: "Pong!" })],
    [
      "a reply that could post where others can see",
      () => answers({ reply: { type: 4, data: { content: "hi", flags: 0 } } }),
    ],
    ["a public acknowledgement", () => answers({ reply: { type: 5 } })],
    [
      "sealed text that is not text",
      () => answers({ reply: PONG, deferred: 1 }),
    ],
    ["empty sealed text", () => answers({ reply: PONG, deferred: "" })],
    [
      "a refused connection",
      () => send.mockRejectedValue(new TypeError("refused")),
    ],
    [
      "a timeout",
      () =>
        send.mockRejectedValue(new DOMException("timed out", "TimeoutError")),
    ],
  ])("answers nothing when Go gives %s", async (_label, arrange) => {
    arrange();

    expect(await askGo(input)).toBeUndefined();
  });

  it("never logs the body, the token, the secret, the signature or what Go answered", async () => {
    answers({ reply: { type: 4, data: { content: "canary", flags: 0 } } });
    await askGo(input);
    send.mockRejectedValue(new Error(`${INTERACTION_TOKEN} ${SECRET}`));
    await askGo(input);
    stubEnv("PRIVATE_API_URL", undefined);
    await askGo(input);

    const output = JSON.stringify(logged.mock.calls);
    expect(logged).toHaveBeenCalledTimes(3);
    for (const secretText of [
      INTERACTION_TOKEN,
      SECRET,
      SIGNATURE,
      "canary",
      "go.example.test",
    ]) {
      expect(output).not.toContain(secretText);
    }
  });
});

describe("relayDeferred", () => {
  it("sends the sealed text and the secret, and nothing else", async () => {
    send.mockImplementation(() =>
      Promise.resolve(new Response(null, { status: 204 })),
    );

    await relayDeferred(SEALED);

    expect(send).toHaveBeenCalledTimes(1);
    const [url, init] = send.mock.calls[0] ?? [];
    expect(url).toBe("https://go.example.test/internal/discord/deferred");
    expect(init?.method).toBe("POST");
    expect(init?.redirect).toBe("error");
    expect(init?.body).toBe(SEALED);
    expect(init?.headers).toEqual({
      "content-type": "text/plain",
      "x-buzz-internal": SECRET,
    });
    expect(logged).not.toHaveBeenCalled();
  });

  it.each<[string, () => void]>([
    [
      "refuses",
      () => send.mockResolvedValue(new Response("no", { status: 401 })),
    ],
    [
      "cannot be reached",
      () => send.mockRejectedValue(new TypeError(`${SEALED} ${SECRET}`)),
    ],
    [
      "is not configured",
      () => {
        stubEnv("PRIVATE_API_URL", undefined);
      },
    ],
  ])(
    "never rejects when Go %s, and logs neither the sealed text nor what Go said",
    async (_label, arrange) => {
      arrange();

      await relayDeferred(SEALED);

      expect(logged).toHaveBeenCalledTimes(1);
      const output = JSON.stringify(logged.mock.calls);
      expect(output).not.toContain(SEALED);
      expect(output).not.toContain(SECRET);
    },
  );
});
