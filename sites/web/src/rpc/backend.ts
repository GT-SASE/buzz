/** Where the Go service is and the secret that proves a call is ours. */
export type Target = { baseUrl: string; internalSecret: string };

function isHttp(raw: string): boolean {
  try {
    return /^https?:$/.test(new URL(raw).protocol);
  } catch {
    return false;
  }
}

/**
 * The service's private address (`PRIVATE_API_URL`, the binding Vercel injects)
 * and `BACKEND_INTERNAL_SECRET`, or nothing when either is missing. The secret and
 * the session travel to this address, so it must be one fetch reaches as http or
 * https and nothing else. Only the environment names it: no request can.
 */
export function backendTarget(
  source: Record<string, string | undefined> = process.env,
): Target | undefined {
  const baseUrl = source.PRIVATE_API_URL;
  const internalSecret = source.BACKEND_INTERNAL_SECRET;
  if (!baseUrl || !internalSecret || !isHttp(baseUrl)) return undefined;
  return { baseUrl: baseUrl.replace(/\/+$/, ""), internalSecret };
}

/** The sentence Go answers with when this app and Go disagree about the secret. */
export const SECRET_REFUSED = "Internal secret required.";

/** Set by Go, to `election`, on a response whose call left an announcement owed. */
const DRAIN_HEADER = "x-buzz-drain";
const DRAIN_PATH = "/internal/election/announcements/drain";
// Under the 60 s `maxDuration` of the routes that call Go. Go sends inside this
// request, so what it has not sent when the function ends is left to the next
// drain or the 09:00 cron.
const DRAIN_TIMEOUT_MS = 55_000;

/** Whether Go's answer, or its error, says an election announcement is owed. */
export function owesDrain(headers: Headers): boolean {
  return headers.get(DRAIN_HEADER) === "election";
}

/**
 * Asks Go to send the election announcements that are owed. Run it in Next's
 * `after()`: Go sends inside this request, so the sends never depend on a
 * goroutine outliving a response. Nothing here throws, and nothing it logs holds
 * the secret or the address: a status or an error name only.
 */
export async function drainAnnouncements(
  target: Target | undefined = backendTarget(),
): Promise<void> {
  if (!target) return;
  try {
    const response = await fetch(target.baseUrl + DRAIN_PATH, {
      method: "POST",
      headers: { "x-buzz-internal": target.internalSecret.trim() },
      // The secret rides on this request: never follow it to another address.
      redirect: "error",
      signal: AbortSignal.timeout(DRAIN_TIMEOUT_MS),
    });
    if (!response.ok) {
      console.warn(
        JSON.stringify({
          level: "warn",
          event: "election.drain",
          status: response.status,
        }),
      );
    }
  } catch (error) {
    console.error(
      JSON.stringify({
        level: "error",
        event: "election.drain",
        error: error instanceof Error ? error.name : "unknown",
      }),
    );
  }
}
