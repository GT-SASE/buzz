import type { DescService } from "@bufbuild/protobuf";
import {
  createClient,
  type Client,
  type Interceptor,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

/** Where the Go service mounts its RPCs: `Prefix` in sites/backend/internal/rpc. */
const RPC_PREFIX = "/rpc";

export type BackendOptions = {
  /** The service's origin, such as the `PRIVATE_API_URL` binding. */
  baseUrl: string;
  /** Sent on every call, such as the session and internal-secret headers. */
  headers?: Record<string, string>;
};

/**
 * A Connect client for one generated service, over fetch so it runs wherever
 * the Next app does (Bun included). Requests are plain JSON over POST.
 */
export function createBackendClient<S extends DescService>(
  service: S,
  { baseUrl, headers = {} }: BackendOptions,
): Client<S> {
  const addHeaders: Interceptor = (next) => (req) => {
    for (const [name, value] of Object.entries(headers)) {
      req.header.set(name, value);
    }
    return next(req);
  };
  return createClient(
    service,
    createConnectTransport({
      baseUrl: baseUrl.replace(/\/+$/, "") + RPC_PREFIX,
      interceptors: [addHeaders],
    }),
  );
}
