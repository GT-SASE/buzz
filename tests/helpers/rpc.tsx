import {
  createRouterTransport,
  type ConnectRouter,
  type Transport,
} from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";

import type { retryTransient } from "../../sites/web/src/rpc/query-client";

/**
 * A Connect transport that answers in process, and the providers a component
 * reads it through: what `RpcProvider` mounts in the app, with the services the
 * test writes in place of Go. Every call is a real round trip through the
 * codec, so a handler that answers the wrong shape fails here. Retries are off
 * by default, so a failed call is the test's answer on the first try. Pass the
 * app's own `retry` (`retryTransient`) to run its policy, or a component that
 * sets its own `retry` still runs that; either way with no back-off wait
 * (`retryDelay: 0`), so a test never sits through React Query's 1 s + 2 s.
 * Pass `wrapper` to `render`.
 */
export function rpcWrapper(
  routes: (router: ConnectRouter) => void,
  { retry = false }: { retry?: typeof retryTransient | false } = {},
) {
  const transport: Transport = createRouterTransport(routes);
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry, retryDelay: 0 },
      mutations: { retry: false, retryDelay: 0 },
    },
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

/**
 * Renders a client component the way the browser mounts it: the hooks, the
 * generated descriptors and the messages are the real ones, and `routes` plays
 * Go. `rerender` keeps the same providers.
 */
export function renderWithRpc(
  ui: ReactNode,
  routes: (router: ConnectRouter) => void,
) {
  const { wrapper, queryClient, transport } = rpcWrapper(routes);
  return { ...render(ui, { wrapper }), queryClient, transport };
}
