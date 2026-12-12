import { backendHeaders, RPC_PREFIX } from "@buzz/contract";

import { owesDrain, SECRET_REFUSED, type Target } from "./backend";
import { ALLOWED } from "./services";
import { CALL_TIMEOUT_MS } from "./shared";

/**
 * The most a request body may hold. The largest legitimate call is a CMS page,
 * 100,000 characters, which JSON escaping can grow to about 600 KB; Vercel stops
 * a body at 4.5 MB and Go reads 5 MB.
 */
export const MAX_BODY_BYTES = 1 << 20;

const JSON_TYPE = /^application\/json\s*(?:;|$)/i;

/** Whether Go's 401 body says it refused this app's secret. */
function secretRefused(text: string): boolean {
  try {
    const answer = JSON.parse(text) as { message?: unknown } | null;
    return answer?.message === SECRET_REFUSED;
  } catch {
    return false;
  }
}

/** Whether `text` is a JSON object, the shape of a Connect error. */
function isConnectBody(text: string): boolean {
  try {
    const body: unknown = JSON.parse(text);
    return typeof body === "object" && body !== null && !Array.isArray(body);
  } catch {
    return false;
  }
}

/** A Connect error, which is what the browser's transport knows how to read. */
function refuse(status: number, code: string, message: string): Response {
  return Response.json(
    { code, message },
    { status, headers: { "cache-control": "no-store" } },
  );
}

const unavailable = () => refuse(503, "unavailable", "Backend unavailable.");

/**
 * What `work` answers, or the reason `signal` aborted, whichever comes first.
 * `work` is always attached to, so a read that fails after the deadline has
 * passed is handled here and never left rejecting with no one waiting.
 */
function before<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise((resolve, reject) => {
    work.then(resolve, reject);
    if (signal.aborted) return reject(signal.reason as Error);
    signal.addEventListener("abort", () => reject(signal.reason as Error), {
      once: true,
    });
  });
}

/**
 * The body, or undefined when it holds more than `max` bytes. A body that is
 * slow to arrive ends with `signal`, as the call does.
 */
async function readCapped(
  req: Request,
  max: number,
  signal: AbortSignal,
): Promise<Blob | undefined> {
  const declared = req.headers.get("content-length");
  if (declared !== null && Number(declared) > max) return undefined;
  // A chunked body declares no length, so count what arrives.
  const chunks: Uint8Array[] = [];
  let size = 0;
  const reader = req.body?.getReader();
  try {
    for (;;) {
      const next = await before(
        reader?.read() ?? Promise.resolve(undefined),
        signal,
      );
      if (!next || next.done) break;
      size += next.value.byteLength;
      if (size > max) return undefined;
      chunks.push(next.value);
    }
  } finally {
    await reader?.cancel().catch(() => undefined);
  }
  return new Blob(chunks as BlobPart[]);
}

type ProxyDeps = {
  /** Where Go is; undefined when the deployment does not say. */
  target: Target | undefined;
  /** Called once when Go says an election announcement is owed. */
  onDrain: () => void;
  /** Replaces fetch in tests. */
  fetch?: typeof fetch;
  /** Replaces the services a call may name, in tests. */
  allowed?: typeof ALLOWED;
};

/**
 * Forwards one browser call to Go. `segments` is what follows `/api/rpc`.
 *
 * Nothing the browser sends reaches Go but the body and the session in its
 * cookie. The path is looked up in `ALLOWED`, and the address is rebuilt from the
 * match and `target`, which only the environment sets, so the request cannot pick
 * where the call goes. The headers are built here: the internal secret, the
 * session, and fixed Connect ones. Nothing Go sends back reaches the browser but
 * the status and a JSON body.
 */
export async function proxyRpc(
  req: Request,
  segments: readonly string[],
  { target, onDrain, fetch: send = fetch, allowed = ALLOWED }: ProxyDeps,
): Promise<Response> {
  const [service = "", method = ""] = segments;
  // Go's handlers write to the real database, so a method is reachable from the
  // browser only when it is a unary method of a service in `ALLOWED`, and not one
  // that only an upload route may call.
  if (segments.length !== 2 || !allowed.get(service)?.has(method)) {
    return refuse(404, "not_found", "Not found.");
  }
  if (!JSON_TYPE.test(req.headers.get("content-type") ?? "")) {
    return refuse(415, "invalid_argument", "Send application/json.");
  }
  if (!target) return unavailable();

  // The method as Go's `rpc.error` line names it, so the two lines of one call
  // can be found together. It is in `ALLOWED`, so it is no text of the browser's.
  const path = `${service}/${method}`;
  // One deadline for the whole call, the body's arrival included, and a browser
  // that goes away ends it too.
  const deadline = AbortSignal.any([
    req.signal,
    AbortSignal.timeout(CALL_TIMEOUT_MS),
  ]);
  let upstream: Response;
  try {
    const body = await readCapped(req, MAX_BODY_BYTES, deadline);
    if (!body) return refuse(413, "resource_exhausted", "Request too large.");

    upstream = await send(
      `${target.baseUrl}${RPC_PREFIX}/${service}/${method}`,
      {
        method: "POST",
        headers: {
          ...backendHeaders({
            internalSecret: target.internalSecret,
            cookie: req.headers.get("cookie"),
          }),
          "content-type": "application/json",
          "connect-protocol-version": "1",
          "connect-timeout-ms": String(CALL_TIMEOUT_MS),
        },
        body,
        // The secret rides on this request: never follow it to another address.
        redirect: "error",
        cache: "no-store",
        signal: deadline,
      },
    );
  } catch (error) {
    if (req.signal.aborted) {
      // The browser went away. React Query aborts a query when its page does, so
      // every navigation lands here. Nobody reads the answer, and 499 is the HTTP
      // status Connect gives canceled, so it adds to no count of 5xx faults.
      console.info(
        JSON.stringify({
          level: "info",
          event: "rpc.proxy",
          path,
          error: "canceled",
        }),
      );
      return refuse(499, "canceled", "Request canceled.");
    }
    // Only the name of the failure is logged: the message can hold the address.
    console.error(
      JSON.stringify({
        level: "error",
        event: "rpc.proxy",
        path,
        error: error instanceof Error ? error.name : "unknown",
      }),
    );
    return error instanceof Error && error.name === "TimeoutError"
      ? refuse(504, "deadline_exceeded", "Backend timed out.")
      : unavailable();
  }

  if (owesDrain(upstream.headers)) onDrain();

  // Go answers JSON, error or not. Anything else is not Go (a platform error
  // page, say), and what it holds is not for the browser.
  if (!JSON_TYPE.test(upstream.headers.get("content-type") ?? "")) {
    await upstream.body?.cancel();
    return unavailable();
  }

  const headers = {
    "content-type": "application/json",
    "cache-control": "no-store",
  };
  if (upstream.status === 401) {
    // A refused secret is this deployment's fault, not a member who signed out.
    const text = await upstream.text();
    if (secretRefused(text)) return unavailable();
    // The browser's transport reads an error's code from its body: with an empty
    // or unreadable one it has only "Unknown", and the member would be told the
    // server could not be reached, not that the sign-in ended.
    return isConnectBody(text)
      ? new Response(text, { status: 401, headers })
      : refuse(401, "unauthenticated", "UNAUTHORIZED");
  }
  return new Response(upstream.body, { status: upstream.status, headers });
}
