/**
 * What the upload routes (`/api/portal/resume`, `/api/portal/headshot` and the
 * officer's résumé download) use to call Go. A route is not a tRPC procedure, so
 * it asks the same lists the facade does, under the names in `ROUTE_CALLS`, and
 * answers from TypeScript unless `routeFor` says Go, which `BUZZ_FORCE_TS` can
 * always undo. `forward.ts` is loaded only when a call is made.
 */
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { TRPCError } from "@trpc/server";

import type { RouteClients } from "./forward";
import { SECRET_REFUSED } from "./legacy";
import { routeFor, ROUTE_CALLS, type RouteCall } from "./routing";

/** Whether Go serves this route call. */
export function servedByGo(call: RouteCall): boolean {
  return routeFor(call, ROUTE_CALLS[call].type) === "go";
}

/** Clients for one request: build them from its `Cookie` header, and no earlier. */
export async function goBackend(cookie: string | null): Promise<RouteClients> {
  const { routeClients } = await import("./forward");
  return routeClients(cookie);
}

/** A timestamp Go answered, as the ISO text the route's JSON carries. */
export function isoOf(at: Timestamp | undefined): string {
  if (!at) throw new Error("Go answered with no time.");
  return timestampDate(at).toISOString();
}

export type FailureMessages = {
  /** What a caller whose session Go no longer accepts is told. */
  signIn: string;
  /** The route's own sentence for a limit, where it is not the usual one. */
  limit?: string;
  /**
   * Go's own sentences for a service that is not ready. Only these are passed on:
   * another `Unavailable` is a network or platform error, whose text is not ours.
   */
  notReady?: readonly string[];
};

const answer = (error: string, status: number) =>
  Response.json({ error }, { status });

/**
 * The response for a call to Go that failed, in the words and statuses the
 * TypeScript routes use. Go's sentence goes on only for the codes where it is
 * written for the member (a refused file, a seat that is not theirs, nothing
 * found); a limit is the route's own sentence, and anything else is a fault of
 * ours that says so without saying what. Nothing is logged but the code.
 */
export function goFailure(error: unknown, messages: FailureMessages): Response {
  if (error instanceof ConnectError) {
    // The app and the service disagree about the secret: a fault here, not a
    // session that ended.
    const secret =
      error.code === Code.Unauthenticated &&
      error.rawMessage === SECRET_REFUSED;
    switch (error.code) {
      case Code.InvalidArgument:
        return answer(error.rawMessage, 400);
      case Code.Unauthenticated:
        if (!secret) return answer(messages.signIn, 401);
        break;
      case Code.PermissionDenied:
        return answer(error.rawMessage, 403);
      case Code.NotFound:
        return answer(error.rawMessage, 404);
      case Code.ResourceExhausted:
        return answer(
          messages.limit ?? "Too many requests. Try again shortly.",
          429,
        );
      case Code.Unavailable:
        if (messages.notReady?.includes(error.rawMessage)) {
          return answer(error.rawMessage, 503);
        }
        break;
    }
    console.error(
      JSON.stringify({
        level: "error",
        event: "upload.go",
        code: Code[error.code],
      }),
    );
    const unreached =
      secret ||
      error.code === Code.Unknown ||
      error.code === Code.Unavailable ||
      error.code === Code.DeadlineExceeded ||
      error.code === Code.Canceled;
    return unreached
      ? answer("The service is unavailable. Try again shortly.", 503)
      : answer("Something went wrong.", 500);
  }
  // The facade's own refusal, when the address or the secret is not set.
  const unconfigured =
    error instanceof TRPCError && error.code === "SERVICE_UNAVAILABLE";
  console.error(
    JSON.stringify({
      level: "error",
      event: "upload.go",
      error: unconfigured ? "not_configured" : "unexpected",
    }),
  );
  return unconfigured
    ? answer("The service is unavailable. Try again shortly.", 503)
    : answer("Something went wrong.", 500);
}
