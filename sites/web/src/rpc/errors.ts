import { Code, ConnectError } from "@connectrpc/connect";

import { ViolationsSchema } from "@buzz/contract/gen/buf/validate/validate_pb";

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
 * not as `ConnectError.message`, which is "[invalid_argument] ...".
 */
export function errorText(error: unknown): string {
  return violations(error)[0] ?? ConnectError.from(error).rawMessage;
}

/** What `error.data?.code === "NOT_FOUND"` was. */
export function isNotFound(error: unknown): boolean {
  return ConnectError.from(error).code === Code.NotFound;
}

/** A call refused for want of a session: the sign-in is gone or never was. */
export function isUnauthenticated(error: unknown): boolean {
  return ConnectError.from(error).code === Code.Unauthenticated;
}
