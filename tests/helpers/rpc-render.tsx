import { createRouterTransport, type ConnectRouter } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";

/**
 * Renders a client component the way the browser mounts it, on a Connect
 * transport that answers in memory: the hooks, the generated descriptors and the
 * messages are the real ones, and `routes` plays Go. A call is a real round
 * trip through the codec, so a handler that answers the wrong shape fails here.
 * Retries are off, so a failed call is the test's answer on the first try.
 */
export function renderWithRpc(
  ui: ReactNode,
  routes: (router: ConnectRouter) => void,
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const transport = createRouterTransport(routes);
  return {
    queryClient,
    ...render(
      <QueryClientProvider client={queryClient}>
        <TransportProvider transport={transport}>{ui}</TransportProvider>
      </QueryClientProvider>,
    ),
  };
}
