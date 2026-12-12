import type { QueryClient } from "@tanstack/react-query";

import { createQueryClient } from "./query-client";

let singleton: QueryClient | undefined = undefined;

/**
 * The query client every `RpcProvider` in the browser shares, so a page keeps
 * its cache across soft navigations. The server makes a fresh one per call.
 */
export function getQueryClient() {
  if (typeof window === "undefined") return createQueryClient();
  singleton ??= createQueryClient();
  return singleton;
}

/**
 * Drops everything the browser cached. Sign-out calls it: the redirect that
 * follows is a soft navigation, so without this the last user's queries (an
 * officer's rosters hold emails) stay in memory for `gcTime` on a shared
 * computer. Needs no provider, so the layout's sign-out button can use it.
 */
export function clearQueryCache() {
  singleton?.clear();
}
