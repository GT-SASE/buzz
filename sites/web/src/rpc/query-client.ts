import {
  defaultShouldDehydrateQuery,
  environmentManager,
  QueryCache,
  QueryClient,
} from "@tanstack/react-query";
import SuperJSON from "superjson";

/** The retries a failed query gets, after its first try. */
const MAX_RETRIES = 2;

/**
 * The codes a second try can answer differently. `Unavailable` is the proxy's
 * 503 (backend unconfigured or down) and a gateway's 502/503/504,
 * `DeadlineExceeded` is the proxy's 504, `Aborted` is a lost race in Go, and
 * `Unknown` is a fetch that failed (a `TypeError`) or a body that is not
 * Connect's. Every other code is Go's answer to the call itself and repeats.
 * `ResourceExhausted`, Go's rate limit or the proxy's 413, only gets worse for
 * asking. A platform 429 with no Connect body reaches the browser as
 * `Unavailable` and is retried; still fewer tries than React Query's default. `isRetryable` in `errors.ts` is another question, whether to offer
 * the member a Retry button, and says yes to more.
 */
const TRANSIENT: ReadonlySet<number> = new Set([
  14, // Code.Unavailable
  4, // Code.DeadlineExceeded
  10, // Code.Aborted
  2, // Code.Unknown
]);

/**
 * `ConnectError.from(error).code`, without importing `@connectrpc/connect`:
 * every page loads this module, and that import put about 8 kB gzipped of its
 * runtime into the chunk every portal route ships (bundle-budget). The rules are
 * `from`'s (connect 2.x): a ConnectError keeps its code, a fetch AbortError or
 * TimeoutError is Canceled, anything else is Unknown. A ConnectError is told by
 * its name, as connect's own `instanceof` does across copies of the package; a
 * DOMException's legacy numeric `code` is never read.
 * `tests/web/rpc-query-client.test.ts` checks this against `from` for every case.
 */
export function connectCode(error: unknown): number {
  if (error instanceof Error) {
    if (error.name === "ConnectError") {
      const code: unknown = (error as { code?: unknown }).code;
      if (typeof code === "number") return code;
    }
    if (error.name === "AbortError" || error.name === "TimeoutError") return 1; // Code.Canceled
  }
  return 2; // Code.Unknown
}

export function isTransient(error: unknown): boolean {
  return TRANSIENT.has(connectCode(error));
}

/**
 * The `retry` of every query. React Query's own default is 3 retries with
 * back-off for any error, which held a not-found or not-allowed page on its
 * skeleton for 7 s before it showed the answer.
 */
export function retryTransient(failureCount: number, error: unknown): boolean {
  return failureCount < MAX_RETRIES && isTransient(error);
}

export const createQueryClient = () =>
  new QueryClient({
    queryCache: new QueryCache({
      // A role taken away takes what it had loaded with it. Screens keep data
      // through a failed refetch and look only at the latest error, so a dropped
      // connection after the refusal would bring the rows back.
      onError: (error, query) => {
        if (connectCode(error) === 7) query.setState({ data: undefined }); // Code.PermissionDenied
      },
    }),
    defaultOptions: {
      queries: {
        // Not on the server, where React Query's own default is none: a render
        // would wait out the back-off before it streamed. Being set, it also
        // replaces the no-retry default of an imperative `fetchQuery` in the
        // browser; pass `retry: false` there when a retry is unwanted.
        retry: environmentManager.isServer() ? false : retryTransient,
        // Prefetched RSC data should survive tab switches without a refetch.
        // Mutations still invalidate the keys they write.
        staleTime: 2 * 60 * 1000,
      },
      dehydrate: {
        serializeData: SuperJSON.serialize,
        shouldDehydrateQuery: (query) =>
          defaultShouldDehydrateQuery(query) ||
          query.state.status === "pending",
      },
      hydrate: {
        deserializeData: SuperJSON.deserialize,
      },
    },
  });
