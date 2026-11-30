/**
 * Hands an interaction to the Go service over the private binding, and relays the work
 * it defers. Nothing here runs unless the endpoint found the interaction in GO_ROUTES.
 *
 * Do not log the body, the signature, the answer or the sealed text: the body and the
 * token inside it let their holder reply as the bot. Only fixed words, a status code
 * and an error's name are written.
 *
 * Go checks the signature again over the same bytes, so what is sent is the raw body
 * and Discord's two headers, never the parsed interaction. The secret in
 * `x-buzz-internal` is what makes Go answer at all.
 */

import {
  commandPath,
  parseAutocompleteRequest,
  parseChatInputCommand,
  parseComponentInteraction,
  parseModalInteraction,
} from "../discord/interactions.ts";
import type { GuildInteraction } from "../discord/interactions.ts";
import { isDirectPayload } from "../discord/outbound.ts";
import type { GoRoutes } from "./go-routes.ts";

const INTERACTIONS_PATH = "/internal/discord/interactions";
const DEFERRED_PATH = "/internal/discord/deferred";

// Discord drops an interaction that is not answered in 3 seconds. Go's own read before
// the acknowledgement stops at 2.2, so this leaves time for the fixed reply here.
const REPLY_TIMEOUT_MS = 2_500;
// Go stops its deferred work at 55 seconds, inside the function's limit of 60.
const DEFERRED_TIMEOUT_MS = 58_000;

/** Whether this interaction's command or custom_id prefix is one Go answers. */
export function isGoRoute(
  interaction: GuildInteraction,
  routes: GoRoutes,
): boolean {
  const command =
    parseChatInputCommand(interaction) ?? parseAutocompleteRequest(interaction);
  if (command !== undefined) {
    const path = commandPath(command);
    return path !== undefined && routes.commands.includes(path);
  }
  const customId = (
    parseComponentInteraction(interaction) ?? parseModalInteraction(interaction)
  )?.data.custom_id;
  return (
    customId !== undefined &&
    routes.customIdPrefixes.includes(customId.split(":")[0] ?? "")
  );
}

/** The request as Discord sent it, which Go verifies again. */
export interface SignedInput {
  readonly body: Uint8Array;
  readonly signature: string;
  readonly timestamp: string;
}

/** What Go answers: the JSON for Discord, and the sealed text of any work it deferred. */
export interface GoAnswer {
  readonly reply: object;
  readonly deferred?: string;
}

interface Target {
  readonly origin: string;
  readonly secret: string;
}

/** Where Go is and the secret that proves a call is ours, or nothing if either is unset. */
function target(): Target | undefined {
  const base = process.env.PRIVATE_API_URL;
  const secret = process.env.BACKEND_INTERNAL_SECRET?.trim();
  if (base === undefined || base === "" || !secret) {
    return undefined;
  }
  // The secret and the request travel to this address, so it must be one fetch will
  // reach as http or https and nothing else.
  try {
    if (!/^https?:$/.test(new URL(base).protocol)) {
      return undefined;
    }
  } catch {
    return undefined;
  }
  return { origin: base.replace(/\/+$/, ""), secret };
}

function failure(what: string, error: unknown): void {
  console.error(
    `${what} failed: ${error instanceof Error ? error.name : "unknown error"}`,
  );
}

function isAnswer(value: unknown): value is GoAnswer {
  if (typeof value !== "object" || value === null) {
    return false;
  }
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

/**
 * What Go answers, or undefined when it cannot be reached, is not configured, answers
 * anything but a 200 with the expected shape, or takes longer than Discord allows. The
 * caller then answers with the fixed "try again" reply. Nothing has run by then that
 * a retry would repeat: Go claims an interaction only in its deferred work.
 */
export async function askGo(input: SignedInput): Promise<GoAnswer | undefined> {
  const to = target();
  if (to === undefined) {
    console.error("The Go service is not configured");
    return undefined;
  }
  try {
    const response = await fetch(to.origin + INTERACTIONS_PATH, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-buzz-internal": to.secret,
        "x-signature-ed25519": input.signature,
        "x-signature-timestamp": input.timestamp,
      },
      body: Buffer.from(input.body),
      // A redirect would send the secret and the body somewhere else.
      redirect: "error",
      signal: AbortSignal.timeout(REPLY_TIMEOUT_MS),
    });
    if (response.status !== 200) {
      console.error(`The Go service answered ${String(response.status)}`);
      return undefined;
    }
    const answer: unknown = await response.json();
    if (!isAnswer(answer)) {
      console.error("The Go service answered something that is not a reply");
      return undefined;
    }
    return answer;
  } catch (error) {
    failure("The Go service", error);
    return undefined;
  }
}

/**
 * Asks Go to do the work it deferred, with the sealed text it handed over, and waits
 * for it, so that `waitUntil` keeps this invocation alive meanwhile. Never rejects.
 * If it fails the member's "thinking" message stays until Discord drops it, because
 * only Go holds the token that could change it.
 */
export async function relayDeferred(sealed: string): Promise<void> {
  const to = target();
  if (to === undefined) {
    console.error("The Go service is not configured");
    return;
  }
  try {
    const response = await fetch(to.origin + DEFERRED_PATH, {
      method: "POST",
      headers: { "content-type": "text/plain", "x-buzz-internal": to.secret },
      body: sealed,
      redirect: "error",
      signal: AbortSignal.timeout(DEFERRED_TIMEOUT_MS),
    });
    await response.body?.cancel();
    if (response.status !== 204) {
      console.error(
        `The Go service answered ${String(response.status)} to deferred work`,
      );
    }
  } catch (error) {
    failure("Deferred work for the Go service", error);
  }
}
