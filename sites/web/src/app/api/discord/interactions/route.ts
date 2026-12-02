import { relayInteraction } from "~/server/discord-relay";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

// The work Go defers after its first answer runs inside this function (the
// relay waits for it in after()), and Go stops it at 55 s.
export const maxDuration = 60;

/**
 * Discord's interactions endpoint. The only code of the bot in this app: it
 * checks the signature, answers Discord's pings and hands everything else to
 * the Go service (`src/server/discord-relay.ts`). It reads `DISCORD_PUBLIC_KEY`
 * per request, never through `src/env.ts`, so the public site builds without it.
 */
export async function POST(request: Request): Promise<Response> {
  try {
    return await relayInteraction(request);
  } catch (error) {
    // Only the type of the error is recorded: it could quote request data.
    console.error(
      `Interaction failed: ${error instanceof Error ? error.name : "unknown error"}`,
    );
    return new Response("internal error", { status: 500 });
  }
}
