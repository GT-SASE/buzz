import type { ReactNode } from "react";

import { TransportProvider } from "@connectrpc/connect-query";
import { createRouterTransport, type ConnectRouter } from "@connectrpc/connect";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";

/**
 * Renders a component against Go as a router of handlers in memory: the same
 * protobuf messages go in and out of the hooks as on the wire, with nothing
 * mocked between the component and the generated client.
 */
export function renderWithRpc(
  ui: ReactNode,
  routes: (router: ConnectRouter) => void,
) {
  const transport = createRouterTransport(routes);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const tree = (node: ReactNode) => (
    <QueryClientProvider client={queryClient}>
      <TransportProvider transport={transport}>{node}</TransportProvider>
    </QueryClientProvider>
  );
  const view = render(tree(ui));
  return {
    ...view,
    queryClient,
    rerender: (next: ReactNode) => view.rerender(tree(next)),
  };
}
