import { dehydrate, HydrationBoundary } from "@tanstack/react-query";

import { RpcProvider } from "./client";
import { getQueryClient } from "./server";

/**
 * Hydrates the queries a page prefetched and mounts the Connect client for the
 * client components under it. The provider lives here, not in a layout, and
 * apart from `server.ts` so a page with no client `useQuery` imports neither
 * this nor the client code.
 */
export function HydrateClient({ children }: { children: React.ReactNode }) {
  return (
    <RpcProvider>
      <HydrationBoundary state={dehydrate(getQueryClient())}>
        {children}
      </HydrationBoundary>
    </RpcProvider>
  );
}
