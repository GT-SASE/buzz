import {
  createRouterTransport,
  type ConnectRouter,
  type Transport,
} from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";

/**
 * A Connect transport that answers in process, and the providers a component
 * reads it through: what `RpcProvider` mounts in the app, with the services the
 * test writes in place of Go. Pass `wrapper` to `render`.
 */
export function rpcWrapper(routes: (router: ConnectRouter) => void) {
  const transport: Transport = createRouterTransport(routes);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  function Wrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <TransportProvider transport={transport}>{children}</TransportProvider>
      </QueryClientProvider>
    );
  }
  return { wrapper: Wrapper, queryClient, transport };
}
