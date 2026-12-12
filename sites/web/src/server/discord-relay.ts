import "server-only";

import { createPublicKey, verify } from "node:crypto";

import { after } from "next/server";

import { backendTarget, type Target } from "~/rpc/backend";

/**
 * Discord's interactions endpoint, as far as the web app goes: it checks what is
 * cheap and must answer Discord itself (the signature, the size, a ping), then
 * hands the request to the Go service over the private binding and returns what
 * Go says. Every command, button, select and modal is Go's: it checks the
 * signature again over the same bytes, with the application, the allowed servers
 * and the five minute skew, so nothing here decides who may do what.
 *
 * Do not log the body, the signature, Go's answer or the sealed text: the body
 * and the token inside it let their holder reply as the bot. Only fixed words,
 * a status code and an error's name are written.
 */

const INTERACTIONS_PATH = "/internal/discord/interactions";
const DEFERRED_PATH = "/internal/discord/deferred";
// The interaction webhook: its token, in the path, is the only credential.
const DISCORD_API = "https://discord.com/api/v10";

const MAX_BODY_BYTES = 64 * 1024;
// Discord drops an interaction that is not answered in 3 seconds. Go's own read
// before the acknowledgement stops at 2.2, so this leaves time for the fixed reply.
const REPLY_TIMEOUT_MS = 2_500;
// Go stops its deferred work at 55 seconds, inside the function's limit of 60.
const DEFERRED_TIMEOUT_MS = 58_000;
// One call to Discord, made only after the deferred work has already failed.
const NOTICE_TIMEOUT_MS = 3_000;
// Discord can take a moment to create the deferred reply, and its webhook routes
// can fail for a moment. These are the Go client's waits between tries at the
// original reply (`originalRetryWaits`), inside its 8 s operation budget.
const NOTICE_RETRY_WAITS_MS = [250, 500, 1_000];
const NOTICE_BUDGET_MS = 8_000;
// A 429 is tried this many times and no more, as the Go client does.
const MAX_RATE_LIMITED_TRIES = 3;
const DEFAULT_RETRY_AFTER_MS = 1_000;
// The `maxDuration` of the interactions route: the notice has what is left of it.
const INVOCATION_LIMIT_MS = 60_000;
const MAX_TIMESTAMP_SKEW_MS = 5 * 60 * 1000;

// Either case decodes to the same bytes, so one signature has more than one
// accepted spelling. Never use the signature string as a dedupe key.
const SIGNATURE_HEX = /^[0-9a-f]{128}$/i;
const UNIX_SECONDS = /^\d{1,12}$/;
const PUBLIC_KEY_HEX = /^[0-9a-f]{64}$/i;
// DER header for an Ed25519 SubjectPublicKeyInfo (RFC 8410). Discord publishes
// only the raw 32-byte key, and Node needs this wrapper to load it.
const ED25519_SPKI_PREFIX = Buffer.from("302a300506032b6570032100", "hex");

// What a member reads when Go cannot answer: private, and nothing changed. The
// same words and flags (suppress embeds, ephemeral) as Go's own fixed reply.
const TRY_AGAIN = {
  type: 4,
  data: {
    content:
      "Something went wrong. Nothing else was changed. Please try again in a moment.",
    allowed_mentions: { parse: [], users: [] },
    flags: 68,
  },
};

// What a member reads when deferred work failed. Go may already have saved the
// change before the hand-off broke, so this cannot say nothing changed: the same
// words as Go's maybeSavedText for a failed change.
const MAYBE_SAVED =
  "Something went wrong and this may or may not have been saved. Check before trying again.";

const PONG = { type: 1 };

// An autocomplete interaction (type 4) is answered with a callback of type 8,
// the suggested choices, and not with a message: a message there shows the
// member "Loading options failed". No choices is the answer that changes nothing.
const AUTOCOMPLETE_INTERACTION = 4;
const NO_CHOICES = { type: 8, data: { choices: [] } };
// The acknowledgement that shows "thinking...": private, so the message that
// later replaces it is private too.
const DEFERRED_REPLY = 5;
const SUPPRESS_EMBEDS = 4;

const json = (body: object) =>
  new Response(JSON.stringify(body), {
    headers: { "content-type": "application/json" },
  });

/**
 * Whether a reply could post where others can see, judged by what will be sent
 * and nothing Go says about it: a pong, an acknowledgement that changes nothing,
 * autocomplete results, a modal, or a message only the caller sees.
 */
export function isDirectPayload(payload: unknown): boolean {
  if (typeof payload !== "object" || payload === null) return false;
  const { type, data } = payload as { type?: unknown; data?: unknown };
  if (type === 1 || type === 6 || type === 8 || type === 9) return true;
  const flags = (data as { flags?: unknown } | null | undefined)?.flags;
  return (
    (type === 4 || type === 5) &&
    typeof flags === "number" &&
    (flags & 64) !== 0
  );
}

function field(value: unknown, key: string): unknown {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)[key]
    : undefined;
}

/** What Discord is told when Go cannot answer: the fixed reply the interaction can take. */
const cannotAnswer = (payload: unknown) =>
  field(payload, "type") === AUTOCOMPLETE_INTERACTION ? NO_CHOICES : TRY_AGAIN;

type GoAnswer = { reply: object; deferred?: string };

function isAnswer(value: unknown): value is GoAnswer {
  if (typeof value !== "object" || value === null) return false;
  const { reply, deferred } = value as { reply?: unknown; deferred?: unknown };
  return (
    typeof reply === "object" &&
    reply !== null &&
    // Go's own check says the same, so this only matters if Go is wrong.
    isDirectPayload(reply) &&
    (deferred === undefined ||
      (typeof deferred === "string" && deferred !== ""))
  );
}

const failed = (what: string, error: unknown) =>
  `${what} failed: ${error instanceof Error ? error.name : "unknown error"}`;

function failure(what: string, error: unknown) {
  console.error(failed(what, error));
}

/** The body, or undefined once it passes `limit`. Nothing trusts the declared length. */
async function readBodyWithin(request: Request, limit: number) {
  const declared = request.headers.get("content-length");
  if (
    declared !== null &&
    !(/^\d{1,15}$/.test(declared) && Number(declared) <= limit)
  ) {
    return undefined;
  }
  if (request.body === null) return new Uint8Array();
  const chunks: Uint8Array[] = [];
  let length = 0;
  for await (const chunk of request.body as ReadableStream<Uint8Array>) {
    length += chunk.byteLength;
    if (length > limit) return undefined;
    chunks.push(chunk);
  }
  return Buffer.concat(chunks);
}

/** Whether Discord signed these exact bytes, and not long ago. */
function isSigned(
  body: Uint8Array,
  signature: string,
  timestamp: string,
  publicKeyHex: string,
  nowMs: number,
) {
  const publicKey = createPublicKey({
    key: Buffer.concat([ED25519_SPKI_PREFIX, Buffer.from(publicKeyHex, "hex")]),
    format: "der",
    type: "spki",
  });
  const valid = verify(
    null,
    Buffer.concat([Buffer.from(timestamp, "utf8"), body]),
    publicKey,
    Buffer.from(signature, "hex"),
  );
  // Only meaningful once the signature has passed: the signature is what makes
  // the timestamp trustworthy.
  return (
    valid && Math.abs(nowMs - Number(timestamp) * 1000) <= MAX_TIMESTAMP_SKEW_MS
  );
}

/**
 * What Go answers, or no answer when it cannot be reached, is not configured,
 * answers anything but a 200 with the expected shape, or takes longer than
 * Discord allows. `status` is Go's, for the one refusal that is passed on (403).
 * The caller then answers with the fixed "try again" reply: nothing has run by
 * then that a retry would repeat, because Go claims an interaction only in its
 * deferred work.
 */
async function askGo(
  target: Target,
  request: { body: Uint8Array; signature: string; timestamp: string },
  send: typeof fetch,
): Promise<{ answer?: GoAnswer; status?: number }> {
  try {
    const response = await send(target.baseUrl + INTERACTIONS_PATH, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-buzz-internal": target.internalSecret.trim(),
        "x-signature-ed25519": request.signature,
        "x-signature-timestamp": request.timestamp,
      },
      body: Buffer.from(request.body),
      // A redirect would send the secret and the body somewhere else.
      redirect: "error",
      signal: AbortSignal.timeout(REPLY_TIMEOUT_MS),
    });
    if (response.status !== 200) {
      console.error(`The Go service answered ${String(response.status)}`);
      await response.body?.cancel();
      return { status: response.status };
    }
    const answer: unknown = await response.json();
    if (!isAnswer(answer)) {
      console.error("The Go service answered something that is not a reply");
      return {};
    }
    return { answer };
  } catch (error) {
    failure("The Go service", error);
    return {};
  }
}

/** What it takes to edit the "thinking" message: both come from the signed payload. */
type Notice = { applicationId: string; token: string };

/**
 * Where to tell the member that deferred work failed, or nowhere. Only for the
 * private "thinking" reply: a deferred update has no loading state, and its
 * message is not ours to replace.
 */
function noticeFor(payload: unknown, reply: object): Notice | undefined {
  const applicationId = field(payload, "application_id");
  const token = field(payload, "token");
  if (
    field(reply, "type") !== DEFERRED_REPLY ||
    typeof applicationId !== "string" ||
    !/^\d{1,20}$/.test(applicationId) ||
    typeof token !== "string" ||
    // "." and ".." would turn into path traversal in the request URL.
    ["", ".", ".."].includes(token)
  ) {
    return undefined;
  }
  return { applicationId, token };
}

/** Time as the notice sees it: the clock, a wait, and when the platform stops this invocation. */
type Clock = {
  now: () => number;
  sleep: (ms: number) => Promise<void>;
  limit: number;
};

/** Seconds as header text or a JSON number, rounded up to milliseconds. */
function secondsToMs(value: unknown): number | undefined {
  const seconds =
    typeof value === "string" && value.trim() !== "" ? Number(value) : value;
  return typeof seconds === "number" &&
    Number.isFinite(seconds) &&
    seconds >= 0 &&
    seconds <= 2 ** 31
    ? Math.ceil(seconds * 1000)
    : undefined;
}

/**
 * What a 429 says about waiting, read as the Go client reads it: a header, then
 * the body, then a second. One that names no route, or no JSON, is global, and
 * waiting does not help with that.
 */
async function rateLimitOf(response: Response) {
  let body: unknown;
  let isJson = true;
  try {
    body = await response.json();
  } catch {
    isJson = false;
  }
  const scope = response.headers.get("x-ratelimit-scope");
  return {
    global: scope
      ? scope === "global"
      : response.headers.get("x-ratelimit-global") === "true" ||
        field(body, "global") === true ||
        !isJson,
    waitMs:
      secondsToMs(response.headers.get("retry-after")) ??
      secondsToMs(field(body, "retry_after")) ??
      DEFAULT_RETRY_AFTER_MS,
  };
}

/**
 * Replaces the member's "thinking" message with the fixed "may or may not have
 * been saved" text, for work that Go did not confirm. Never rejects, and never
 * sends again after Discord took it. The edit is the same each time, so a try
 * that did land and was not seen changes nothing more.
 *
 * Discord may not have made the reply yet (404), or may fail for a moment (a
 * network error or a 5xx): those wait as the Go client does, and so does a 429
 * that is not global, for as long as Discord says. Any other refusal is final.
 * All of it stays inside a budget and what is left of the invocation.
 */
async function sayMaybeSaved(
  { applicationId, token }: Notice,
  send: typeof fetch,
  clock: Clock,
) {
  const url = `${DISCORD_API}/webhooks/${applicationId}/${encodeURIComponent(token)}/messages/@original`;
  const body = JSON.stringify({
    content: MAYBE_SAVED,
    allowed_mentions: TRY_AGAIN.data.allowed_mentions,
    // flags 64 is not editable and the message is private already.
    flags: SUPPRESS_EMBEDS,
  });
  const stop = Math.min(clock.limit, clock.now() + NOTICE_BUDGET_MS);
  let waits = 0;
  let limited = 0;
  for (;;) {
    const left = stop - clock.now();
    if (left <= 0) {
      console.error("The failure notice to Discord ran out of time");
      return;
    }
    let said: string;
    let retryIn: number | undefined;
    try {
      const response = await send(url, {
        method: "PATCH",
        headers: {
          "content-type": "application/json",
          // Discord asks for a name and a URL, as the Go client gives.
          "user-agent": "DiscordBot (https://github.com/GT-SASE/buzz)",
        },
        body,
        redirect: "error",
        signal: AbortSignal.timeout(Math.min(NOTICE_TIMEOUT_MS, left)),
      });
      if (response.ok) {
        await response.body?.cancel();
        return;
      }
      said = `Discord answered ${String(response.status)} to the failure notice`;
      if (response.status === 429) {
        const limit = await rateLimitOf(response);
        if (!limit.global && ++limited < MAX_RATE_LIMITED_TRIES) {
          retryIn = limit.waitMs;
        }
      } else {
        await response.body?.cancel();
        if (response.status === 404 || response.status >= 500) {
          retryIn = NOTICE_RETRY_WAITS_MS[waits++];
        }
      }
    } catch (error) {
      said = failed("The failure notice to Discord", error);
      retryIn = NOTICE_RETRY_WAITS_MS[waits++];
    }
    if (retryIn === undefined || retryIn >= stop - clock.now()) {
      console.error(said);
      return;
    }
    await clock.sleep(retryIn);
  }
}

/**
 * Asks Go to do the work it deferred, with the sealed text it handed over, and
 * waits for it, so that `after` keeps this invocation alive meanwhile. Never
 * rejects. Go answers 204 once it has edited the reply itself. Anything else
 * means Go did not, so the "thinking" message would stay until Discord drops it
 * fifteen minutes later: the token that can change it is in the payload, so the
 * notice is sent from here.
 */
async function relayDeferred(
  target: Target,
  sealed: string,
  send: typeof fetch,
  notice: Notice | undefined,
  clock: Clock,
) {
  let finished = false;
  try {
    const response = await send(target.baseUrl + DEFERRED_PATH, {
      method: "POST",
      headers: {
        "content-type": "text/plain",
        "x-buzz-internal": target.internalSecret.trim(),
      },
      body: sealed,
      redirect: "error",
      signal: AbortSignal.timeout(DEFERRED_TIMEOUT_MS),
    });
    await response.body?.cancel();
    finished = response.status === 204;
    if (!finished) {
      console.error(
        `The Go service answered ${String(response.status)} to deferred work`,
      );
    }
  } catch (error) {
    failure("Deferred work for the Go service", error);
  }
  if (!finished && notice) await sayMaybeSaved(notice, send, clock);
}

type RelayDeps = {
  target?: Target | undefined;
  fetch?: typeof fetch;
  /** Keeps the invocation alive for work after the response: Next's `after`. */
  defer?: (work: () => Promise<void>) => void;
  now?: () => number;
  sleep?: (ms: number) => Promise<void>;
  publicKeyHex?: string | undefined;
};

/**
 * Answers one request of Discord's. Everything up to the signature check runs
 * for anyone on the internet, so what can be refused is refused before the body
 * is read, and the signature must pass before anything is sent to Go.
 */
export async function relayInteraction(
  request: Request,
  {
    target = backendTarget(),
    fetch: send = fetch,
    defer = after,
    now = Date.now,
    sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
    publicKeyHex = process.env.DISCORD_PUBLIC_KEY,
  }: RelayDeps = {},
): Promise<Response> {
  const startedAt = now();
  const signature = request.headers.get("x-signature-ed25519");
  const timestamp = request.headers.get("x-signature-timestamp");
  if (
    signature === null ||
    timestamp === null ||
    !SIGNATURE_HEX.test(signature) ||
    !UNIX_SECONDS.test(timestamp)
  ) {
    return new Response("invalid request signature", { status: 401 });
  }
  const body = await readBodyWithin(request, MAX_BODY_BYTES);
  if (body === undefined) {
    return new Response("request body too large", { status: 413 });
  }
  // A value saved with a trailing newline would otherwise refuse every call, as
  // the secret is trimmed on both sides for the same reason.
  const key = publicKeyHex?.trim();
  if (key === undefined || !PUBLIC_KEY_HEX.test(key)) {
    console.error("DISCORD_PUBLIC_KEY must be 64 hex characters");
    return new Response("internal error", { status: 500 });
  }
  if (!isSigned(body, signature, timestamp, key, now())) {
    return new Response("invalid request signature", { status: 401 });
  }

  // Discord checks the URL with a ping, and checks that a bad signature is
  // refused: both are answered here, whatever state Go is in.
  let payload: unknown;
  try {
    payload = JSON.parse(
      new TextDecoder("utf-8", { fatal: true }).decode(body),
    );
  } catch {
    return new Response("invalid request body", { status: 400 });
  }
  if ((payload as { type?: unknown } | null)?.type === 1) return json(PONG);

  if (!target) {
    console.error("The Go service is not configured");
    return json(cannotAnswer(payload));
  }
  const { answer, status } = await askGo(
    target,
    { body, signature, timestamp },
    send,
  );
  // Go refuses an interaction from a server or application that is not ours.
  if (status === 403) return new Response("forbidden", { status: 403 });
  if (!answer) return json(cannotAnswer(payload));
  if (answer.deferred !== undefined) {
    const sealed = answer.deferred;
    const notice = noticeFor(payload, answer.reply);
    const clock = { now, sleep, limit: startedAt + INVOCATION_LIMIT_MS };
    defer(() => relayDeferred(target, sealed, send, notice, clock));
  }
  return json(answer.reply);
}
