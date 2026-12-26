import {
  dehydrate,
  HydrationBoundary,
  type DehydrateOptions,
} from "@tanstack/react-query";

import { RpcProvider } from "./client";
import { getQueryClient } from "./server";

/**
 * Hydrates the queries a page prefetched and mounts the Connect client for the
 * client components under it. The provider lives here, not in a layout, and
 * apart from `server.ts` so a page with no client `useQuery` imports neither
 * this nor the client code.
 */
export function HydrateClient({
  children,
  shouldDehydrateQuery,
}: {
  children: React.ReactNode;
  /**
   * Which queries the HTML carries to the browser: all of them when left out.
   * A page that also `load`s answers it only draws from says so here.
   */
  shouldDehydrateQuery?: DehydrateOptions["shouldDehydrateQuery"];
}) {
  return (
    <RpcProvider>
      <HydrationBoundary
        state={dehydrate(getQueryClient(), { shouldDehydrateQuery })}
      >
        {children}
      </HydrationBoundary>
    </RpcProvider>
  );
}
