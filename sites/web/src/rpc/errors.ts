import { Code, ConnectError } from "@connectrpc/connect";

import { ViolationsSchema } from "@buzz/contract/gen/buf/validate/validate_pb";

import { OFFLINE } from "~/lib/rsvp-client";

/** What a call refused for want of a session says; Go's own word is "UNAUTHORIZED". */
const SESSION_ENDED = "Your sign-in expired. Sign in again.";

/**
 * Whether the call never got an answer from Go that says what happened: the
 * fetch itself failed (a dropped connection, `ConnectError.from` gives a bare
 * `Unknown` whatever the browser calls it: "Failed to fetch", "Load failed"),
 * the body was not Connect's, or a proxy answered with no body of its own, which
 * connect-web reports as "HTTP 502". Go never sends `Unknown` (its `public`
 * turns that into `Internal`), and writes no sentence that reads "HTTP 502".
 */
function unreached(error: ConnectError): boolean {
  return error.code === Code.Unknown || /^HTTP \d{3}$/.test(error.rawMessage);
}

/**
 * Every protovalidate violation message of a failed call, in the order Go wrote
 * them. A rule the schema cannot say (the banner's "Give the link both a label
 * and an address, or neither.") arrives the same way, as a violation.
 */
export function violations(error: unknown): string[] {
  return ConnectError.from(error)
    .findDetails(ViolationsSchema)
    .flatMap((detail) =>
      detail.violations.map((violation) => violation.message),
    )
    .filter((message) => message !== "");
}

/**
 * The sentence a member reads for a failed call. Go writes the text a caller may
 * see (`Refuse`, protovalidate's violations), so this shows it as written and
 * not as `ConnectError.message`, which is "[invalid_argument] ...". What did not
 * come from Go in words a member can act on (a lost connection, an expired
 * session) is replaced by one that says what to do.
 */
export function errorText(error: unknown): string {
  const failure = ConnectError.from(error);
  const violation = violations(failure)[0];
  if (violation !== undefined) return violation;
  if (failure.code === Code.Unauthenticated) return SESSION_ENDED;
  if (unreached(failure)) return OFFLINE;
  return failure.rawMessage;
}

/** The call may not have reached Go, so sending the same thing again is the fix. */
export function isOffline(error: unknown): boolean {
  const failure = ConnectError.from(error);
  return failure.code === Code.Unavailable || unreached(failure);
}

/** The thing asked for was already done, by this member or by someone else. */
export function isAlreadyDone(error: unknown): boolean {
  return ConnectError.from(error).code === Code.AlreadyExists;
}

/** Someone else saved the thing after it was read here. */
export function isConflict(error: unknown): boolean {
  return ConnectError.from(error).code === Code.Aborted;
}

/**
 * What is on screen may be old after a failed save: someone else saved first, or
 * this save went through and only its answer was lost or timed out.
 */
export function isOutOfDate(error: unknown): boolean {
  return (
    isConflict(error) ||
    isOffline(error) ||
    ConnectError.from(error).code === Code.DeadlineExceeded
  );
}

/** What `error.data?.code === "NOT_FOUND"` was. */
export function isNotFound(error: unknown): boolean {
  return ConnectError.from(error).code === Code.NotFound;
}

/** A call refused for want of a session: the sign-in is gone or never was. */
export function isUnauthenticated(error: unknown): boolean {
  return ConnectError.from(error).code === Code.Unauthenticated;
}

/**
 * Go refused the read: the session is gone, the role was taken away, or the
 * thing no longer exists. What an earlier answer left on screen must go too.
 */
export function isRefused(error: unknown): boolean {
  const { code } = ConnectError.from(error);
  return (
    code === Code.Unauthenticated ||
    code === Code.PermissionDenied ||
    code === Code.NotFound
  );
}

/**
 * Whether asking again could change the answer. It cannot when the thing is not
 * there, the member may not see it, the input is wrong, or the session is gone
 * (sign-in is the answer to that one).
 */
export function isRetryable(error: unknown): boolean {
  const { code } = ConnectError.from(error);
  return (
    code !== Code.NotFound &&
    code !== Code.PermissionDenied &&
    code !== Code.InvalidArgument &&
    code !== Code.Unauthenticated
  );
}
