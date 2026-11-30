/**
 * Requests to the interactions endpoint, signed as Discord signs them, for the tests
 * of how the endpoint hands an interaction to Go (src/http/*.test.ts).
 */

import { generateKeyPairSync, sign } from "node:crypto";
import {
  ApplicationCommandType,
  InteractionContextType,
  InteractionType,
} from "discord-api-types/v10";
import { stubEnv } from "./stubs.ts";

const { publicKey, privateKey } = generateKeyPairSync("ed25519");
export const PUBLIC_KEY_HEX = publicKey
  .export({ format: "der", type: "spki" })
  .subarray(-32)
  .toString("hex");

export const ALLOWED_GUILD = "1".repeat(18);
export const OTHER_GUILD = "2".repeat(18);
export const MEMBER = "3".repeat(18);
export const APP_ID = "4".repeat(18);
export const INTERACTION_ID = "6".repeat(18);
export const INTERACTION_TOKEN = "interaction-token-that-must-not-be-logged";
const WELL_FORMED_SIGNATURE = "ab".repeat(64);

export const PING = { type: InteractionType.Ping };

export function nowSeconds(): string {
  return String(Math.floor(Date.now() / 1000));
}

/** The settings the endpoint reads of Discord, as a deployment holds them. */
export function stubDiscordEnv(): void {
  stubEnv("DISCORD_PUBLIC_KEY", PUBLIC_KEY_HEX);
  stubEnv("DISCORD_APP_ID", APP_ID);
  stubEnv("ALLOWED_GUILD_IDS", ALLOWED_GUILD);
}

function requestWith(
  body: Uint8Array,
  headers: Record<string, string>,
): Request {
  return new Request("https://bot.example.test/api/interactions", {
    method: "POST",
    headers,
    body: Buffer.from(body),
  });
}

export function signedBytes(
  body: Uint8Array,
  timestamp = nowSeconds(),
): Request {
  const signature = sign(
    null,
    Buffer.concat([Buffer.from(timestamp), body]),
    privateKey,
  ).toString("hex");
  return requestWith(body, {
    "x-signature-ed25519": signature,
    "x-signature-timestamp": timestamp,
  });
}

export function signedRequest(payload: unknown): Request {
  return signedBytes(Buffer.from(JSON.stringify(payload)));
}

export function badlySignedRequest(payload: unknown): Request {
  return requestWith(Buffer.from(JSON.stringify(payload)), {
    "x-signature-ed25519": WELL_FORMED_SIGNATURE,
    "x-signature-timestamp": nowSeconds(),
  });
}

export function command(
  overrides: Record<string, unknown> = {},
): Record<string, unknown> {
  return {
    type: InteractionType.ApplicationCommand,
    id: INTERACTION_ID,
    token: INTERACTION_TOKEN,
    channel: { id: "7".repeat(18), type: 0 },
    application_id: APP_ID,
    guild_id: ALLOWED_GUILD,
    context: InteractionContextType.Guild,
    authorizing_integration_owners: { "0": ALLOWED_GUILD },
    member: { user: { id: MEMBER }, roles: [], permissions: "0" },
    data: { type: ApplicationCommandType.ChatInput, name: "ping" },
    ...overrides,
  };
}
