import "server-only";

import type {
  DescMessage,
  DescMethodUnary,
  MessageInitShape,
} from "@bufbuild/protobuf";
import { backendHeaders, RPC_PREFIX } from "@buzz/contract";
import { Code, ConnectError, type Interceptor } from "@connectrpc/connect";
import {
  addStaticKeyToTransport,
  createQueryOptions,
} from "@connectrpc/connect-query";
import { createConnectTransport } from "@connectrpc/connect-web";
import { headers } from "next/headers";
import { after } from "next/server";
import { cache } from "react";

import { createQueryClient } from "./query-client";
import { backendTarget, drainAnnouncements, owesDrain } from "./backend";
import { CALL_TIMEOUT_MS, TRANSPORT_KEY } from "./shared";

/** One QueryClient for the whole server render of a request. */
export const getQueryClient = cache(createQueryClient);

/**
 * Go's answer, or its error, may say an election announcement is owed. The
 * secret and the session ride on every call, so a redirect is an error here
 * whatever the transport asked for: it is never followed to another address.
 */
const relayDrain = (async (input, init) => {
  const response = await fetch(input, { ...init, redirect: "error" });
  if (owesDrain(response.headers)) after(() => drainAnnouncements());
  return response;
}) as typeof fetch;

/**
 * The request's session and the internal secret, added when a call is made: the
 * transport is built before anything has asked for the request's headers, so a
 * prefetch can start in the page's own tick and its query still be dehydrated.
 */
const authenticate: Interceptor = (next) => async (req) => {
  const target = backendTarget();
  if (!target) {
    throw new ConnectError("Backend is not configured.", Code.Unavailable);
  }
  const cookie = (await headers()).get("cookie");
  for (const [name, value] of Object.entries(
    backendHeaders({ internalSecret: target.internalSecret, cookie }),
  )) {
    req.header.set(name, value);
  }
  return next(req);
};

/**
 * Calls Go over the private binding, as the request's member. One per request:
 * it reads that request's cookie, so one kept at module scope would act for
 * whoever came first.
 */
const getTransport = cache(() =>
  addStaticKeyToTransport(
    createConnectTransport({
      // With no target the interceptor refuses before anything is fetched.
      baseUrl: (backendTarget()?.baseUrl ?? "") + RPC_PREFIX,
      defaultTimeoutMs: CALL_TIMEOUT_MS,
      fetch: relayDrain,
      interceptors: [authenticate],
    }),
    TRANSPORT_KEY,
  ),
);

/**
 * Runs a query for a client component to find, as `useQuery` would build it,
 * and puts it in the QueryClient `HydrateClient` dehydrates. Await it inside
 * the page's Suspense body: a query left pending can settle before the browser
 * hydrates, and the first client render then differs from the server's HTML
 * (React error 418). A failure is swallowed here, and the browser asks again
 * through `/api/rpc`.
 */
export function prefetch<I extends DescMessage, O extends DescMessage>(
  method: DescMethodUnary<I, O>,
  input?: MessageInitShape<I>,
) {
  return getQueryClient().prefetchQuery(
    createQueryOptions(method, input, { transport: getTransport() }),
  );
}

/**
 * The query's answer for a page that reads it itself and also renders a client
 * `useQuery` on the same call, so one request fills both. It rejects on
 * failure, which `prefetch` does not.
 */
export function load<I extends DescMessage, O extends DescMessage>(
  method: DescMethodUnary<I, O>,
  input?: MessageInitShape<I>,
) {
  return getQueryClient().fetchQuery(
    createQueryOptions(method, input, { transport: getTransport() }),
  );
}
