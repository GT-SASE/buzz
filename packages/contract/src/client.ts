import type { DescService } from "@bufbuild/protobuf";
import {
  createClient,
  type Client,
  type Interceptor,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

// This package loads no Node types (it only needs fetch). NODE_ENV is all it
// reads of the environment.
declare const process: { env: { NODE_ENV?: string } };

/** Where the Go service mounts its RPCs: `Prefix` in sites/backend/internal/rpc. */
const RPC_PREFIX = "/rpc";

export type BackendOptions = {
  /** The service's origin, such as the `PRIVATE_API_URL` binding. */
  baseUrl: string;
  /**
   * BACKEND_INTERNAL_SECRET: what proves to the service that a request came
   * from this app. Server code only; it must never reach the browser.
   */
  internalSecret: string;
  /**
   * The incoming request's `Cookie` header. The Auth.js session cookie in it
   * goes to the service as `x-buzz-session`; with none, the call is anonymous.
   */
  cookie?: string | null;
  /**
   * How long a call may take before the client gives up with DeadlineExceeded.
   * Unset, a call waits as long as fetch does, and a Go that hangs hangs the
   * caller; a call can still set its own `timeoutMs`.
   */
  timeoutMs?: number;
  /**
   * Marks a call made only to compare Go's answer with TypeScript's (shadow
   * mode). The service serves it from a database pool that cannot write.
   */
  shadow?: boolean;
};

/**
 * The name of Auth.js's session cookie. `packages/auth/src/config.ts` picks it
 * by the same NODE_ENV test, and a test pins the two together.
 */
export function sessionCookieName(): string {
  return process.env.NODE_ENV === "production"
    ? "__Secure-authjs.session-token"
    : "authjs.session-token";
}

/** The session token in a `Cookie` header, if there is one. */
function sessionToken(cookie: string | null | undefined): string | undefined {
  const name = sessionCookieName();
  for (const pair of cookie?.split(";") ?? []) {
    const [key, ...value] = pair.trim().split("=");
    if (key === name) return value.join("=") || undefined;
  }
  return undefined;
}

/**
 * A Connect client for one generated service, over fetch so it runs wherever
 * the Next app does (Bun included). Requests are plain JSON over POST.
 *
 * Build one per request, from that request's cookie. It sends the caller's
 * session, so a client kept at module scope would act for whoever came first.
 */
export function createBackendClient<S extends DescService>(
  service: S,
  { baseUrl, internalSecret, cookie, shadow, timeoutMs }: BackendOptions,
): Client<S> {
  const token = sessionToken(cookie);
  const addHeaders: Interceptor = (next) => (req) => {
    // fetch drops the whitespace around a header value, and the service drops it
    // from the variable too, so a secret saved with a trailing newline still matches.
    req.header.set("x-buzz-internal", internalSecret.trim());
    if (token) req.header.set("x-buzz-session", token);
    if (shadow) req.header.set("x-buzz-shadow", "1");
    return next(req);
  };
  return createClient(
    service,
    createConnectTransport({
      baseUrl: baseUrl.replace(/\/+$/, "") + RPC_PREFIX,
      defaultTimeoutMs: timeoutMs,
      interceptors: [addHeaders],
    }),
  );
}
