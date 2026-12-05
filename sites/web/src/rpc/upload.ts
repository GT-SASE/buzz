import "server-only";

import { createBackendClient } from "@buzz/contract";
import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { Code, ConnectError } from "@connectrpc/connect";

import { backendTarget, SECRET_REFUSED } from "./backend";
import { CALL_TIMEOUT_MS } from "./shared";

/**
 * What the upload routes that are still Next's (`/api/portal/headshot` and
 * `/api/admin/page-image`) call Go with. A route is not a page, so it cannot use
 * the query client: it builds typed clients for one request, from that request's
 * `Cookie` header, and they send the caller's session. Every call gives up after
 * `CALL_TIMEOUT_MS`, which `goFailure` answers as unavailable, so no call is left
 * without an answer. Throws an `Unavailable` error when the address or the secret
 * is not set. The resume routes are Go's own (`cmd/server/resume.go`).
 */
export function goBackend(cookie: string | null) {
  const target = backendTarget();
  if (!target) {
    throw new ConnectError("Backend is not configured.", Code.Unavailable);
  }
  const options = { ...target, cookie, timeoutMs: CALL_TIMEOUT_MS };
  return {
    page: createBackendClient(PageService, options),
    headshot: createBackendClient(HeadshotService, options),
  };
}

type FailureMessages = {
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
 * routes use. Go's sentence goes on only for the codes where it is written for
 * the member (a refused file, a seat that is not theirs, nothing found); a
 * limit is the route's own sentence, and anything else is a fault of ours that
 * says so without saying what. Nothing is logged but the code.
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
  console.error(
    JSON.stringify({ level: "error", event: "upload.go", error: "unexpected" }),
  );
  return answer("Something went wrong.", 500);
}
