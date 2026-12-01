import { Code, ConnectError } from "@connectrpc/connect";

import { ViolationsSchema } from "@buzz/contract/gen/buf/validate/validate_pb";

/**
 * The sentence a member reads for a failed call. Go writes the text a caller may
 * see (`Refuse`, protovalidate's violations), so this shows it as written and
 * not as `ConnectError.message`, which is "[invalid_argument] ...". A violation
 * that names no field, such as "Give the link both a label and an address, or
 * neither.", reads first, as `zodError.formErrors[0]` did.
 */
export function errorText(error: unknown): string {
  const failure = ConnectError.from(error);
  const violations = failure
    .findDetails(ViolationsSchema)
    .flatMap((detail) => detail.violations);
  const wholeForm = violations.find(
    (violation) => !violation.field?.elements.length,
  );
  const message = (wholeForm ?? violations[0])?.message;
  if (message) return message;
  return failure.rawMessage;
}

/** What `error.data?.code === "NOT_FOUND"` was. */
export function isNotFound(error: unknown): boolean {
  return ConnectError.from(error).code === Code.NotFound;
}
