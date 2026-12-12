"use client";

import {
  addStaticKeyToTransport,
  TransportProvider,
} from "@connectrpc/connect-query";
import { createConnectTransport } from "@connectrpc/connect-web";
import { QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";

import { getQueryClient } from "./browser-query-client";
import { PROXY_PATH, TRANSPORT_KEY } from "./shared";

function getBaseUrl() {
  if (typeof window !== "undefined") return window.location.origin;
  if (process.env.VERCEL_URL) return `https://${process.env.VERCEL_URL}`;
  return `http://localhost:${process.env.PORT ?? 3000}`;
}

/**
 * Mounts the QueryClient and the Connect transport for the client components
 * under it. The browser never calls Go itself: its calls go to `/api/rpc`, which
 * checks them and adds the session and the internal secret.
 */
export function RpcProvider({ children }: { children: React.ReactNode }) {
  const queryClient = getQueryClient();
  const [transport] = useState(() =>
    addStaticKeyToTransport(
      createConnectTransport({ baseUrl: getBaseUrl() + PROXY_PATH }),
      TRANSPORT_KEY,
    ),
  );

  return (
    <QueryClientProvider client={queryClient}>
      <TransportProvider transport={transport}>{children}</TransportProvider>
    </QueryClientProvider>
  );
}
