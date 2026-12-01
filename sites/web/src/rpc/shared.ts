/** Where a browser reaches the Go service: the route handler under `app/api/rpc`. */
export const PROXY_PATH = "/api/rpc";

/**
 * The key the server and the browser transports both carry. connect-query puts a
 * transport's key in every query key, and each transport is its own object with
 * its own generated key, so a query prefetched on the server would never match
 * the hook that reads it. A fixed key makes the two transports one.
 */
export const TRANSPORT_KEY = "buzz-rpc";

/** How long a call waits for Go, the 15 s the tRPC facade gives one. */
export const CALL_TIMEOUT_MS = 15_000;
