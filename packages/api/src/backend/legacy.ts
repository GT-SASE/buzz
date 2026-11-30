/**
 * The two-way map between the contract's messages and what the tRPC procedures
 * take and return today, so a call served by Go looks to its caller exactly
 * like one served by TypeScript:
 *
 * - `Timestamp` is a `Date`;
 * - an enum is its name without the enum's prefix (`ROLE_ADMIN` is "ADMIN"),
 *   and the zero value `*_UNSPECIFIED` is `null`;
 * - a field that is not set is `null`;
 * - a Connect error is the `TRPCError` the same refusal was, and a protovalidate
 *   violation is a `ZodError`, so `error.data.zodError` keeps working.
 *
 * It walks the message descriptors, so a new service needs nothing here. The
 * facade is short-lived: it goes when the web calls Connect directly.
 */
import {
  getOption,
  hasOption,
  ScalarType,
  toJson,
  type DescEnum,
  type DescField,
  type DescMessage,
} from "@bufbuild/protobuf";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { TRPCError } from "@trpc/server";
import { ZodRealError, type ZodError } from "zod";

import {
  legacy_lowercase,
  legacy_null_clears,
  legacy_result,
} from "@buzz/contract/gen/buzz/v1/options_pb";

const TIMESTAMP = "google.protobuf.Timestamp";

// What a jsonb column or a free-form procedure field was: plain JSON. A field of
// one of these types is a message when it comes off the wire (a `ListValue` of
// `Value`s, each with its `kind`), and its JSON mapping is the plain value.
const JSON_VALUES = new Set([
  "google.protobuf.Struct",
  "google.protobuf.Value",
  "google.protobuf.ListValue",
]);

type Fields = Record<string, unknown>;

/** `ElectionPhase` is `ELECTION_PHASE_`, the prefix its values carry. */
function prefix(e: DescEnum): string {
  return `${e.name.replace(/(?<=[a-z0-9])(?=[A-Z])/g, "_").toUpperCase()}_`;
}

/** The message or enum a field's value is built from, whatever its shape. */
function kindOf(f: DescField) {
  if (f.fieldKind === "list") return f.listKind;
  if (f.fieldKind === "map") return f.mapKind;
  return f.fieldKind;
}

/**
 * Whether the enum is marked `legacy_lowercase`: its procedure values are
 * lowercase (`"submitted"`) where the proto names are not. The facade
 * lowercases its bare value names on the way out and uppercases them on the way
 * in.
 */
function lowercase(e: DescEnum): boolean {
  return hasOption(e, legacy_lowercase) && getOption(e, legacy_lowercase);
}

function enumToLegacy(e: DescEnum, number: number): string | null {
  const value = e.values.find((v) => v.number === number);
  if (!value) throw new Error(`${e.typeName} has no value ${number}`);
  if (number === 0 && value.name.endsWith("_UNSPECIFIED")) return null;
  const bare = value.name.startsWith(prefix(e))
    ? value.name.slice(prefix(e).length)
    : value.name;
  return lowercase(e) ? bare.toLowerCase() : bare;
}

function enumFromLegacy(e: DescEnum, name: unknown): number {
  const bare = lowercase(e) ? String(name).toUpperCase() : String(name);
  const value = e.values.find((v) => v.name === `${prefix(e)}${bare}`);
  if (!value) {
    throw new TRPCError({ code: "BAD_REQUEST", message: "Invalid input." });
  }
  return value.number;
}

function valueToLegacy(f: DescField, v: unknown): unknown {
  switch (kindOf(f)) {
    case "enum":
      return enumToLegacy(f.enum!, v as number);
    case "message":
      return toLegacy(f.message!, v as Fields);
    default:
      return v;
  }
}

/** A response message in the shape the procedure returned. */
export function toLegacy(desc: DescMessage, msg: Fields): unknown {
  if (desc.typeName === TIMESTAMP) {
    return timestampDate(msg as Parameters<typeof timestampDate>[0]);
  }
  if (JSON_VALUES.has(desc.typeName)) {
    return "$typeName" in msg ? toJson(desc, msg as never) : msg;
  }
  const out: Fields = {};
  for (const f of desc.fields) {
    if (f.oneof) throw new Error(`${f.parent.typeName}: oneof is not mapped`);
    const v = msg[f.localName];
    if (v === undefined) out[f.localName] = null;
    else if (f.fieldKind === "list") {
      out[f.localName] = (v as unknown[]).map((x) => valueToLegacy(f, x));
    } else if (f.fieldKind === "map") {
      out[f.localName] = Object.fromEntries(
        Object.entries(v as Fields).map(([k, x]) => [k, valueToLegacy(f, x)]),
      );
    } else out[f.localName] = valueToLegacy(f, v);
  }
  return out;
}

/**
 * The field a message names with `legacy_result`, if it does. The option names
 * a field of the message itself, so a name that is not one is a mistake in the
 * .proto, and it throws rather than answer something else.
 */
export function legacyResultField(desc: DescMessage): DescField | undefined {
  if (!hasOption(desc, legacy_result)) return undefined;
  const name = getOption(desc, legacy_result);
  const field = desc.fields.find((f) => f.name === name);
  if (!field) {
    throw new Error(
      `${desc.typeName}: legacy_result names "${name}", which is not a field of it`,
    );
  }
  return field;
}

/**
 * A procedure's response. A message cannot be null or a list, so a procedure
 * that returned `row | null` or an array has a response whose `legacy_result`
 * option names the field that is the whole answer: a repeated field is the
 * array, a message or optional field that is not set is `null`. Only the
 * response itself is read this way, never a message nested in it.
 */
export function toLegacyResponse(desc: DescMessage, msg: Fields): unknown {
  const answer = toLegacy(desc, msg) as Fields;
  const field = legacyResultField(desc);
  return field ? answer[field.localName] : answer;
}

/**
 * The field a bool names with `legacy_null_clears`, if it does: the field whose
 * null in the tRPC input the bool stands for. The option names a field of the
 * message itself, so a name that is not one (or a field that is not a bool) is a
 * mistake in the .proto, and it throws rather than skip a clear.
 */
export function nullClearsTarget(f: DescField): DescField | undefined {
  if (!hasOption(f, legacy_null_clears)) return undefined;
  const name = getOption(f, legacy_null_clears);
  const target = f.parent.fields.find((t) => t.name === name);
  if (!target || target === f) {
    throw new Error(
      `${f.parent.typeName}.${f.name}: legacy_null_clears names "${name}", which is not another field of the message`,
    );
  }
  if (f.fieldKind !== "scalar" || f.scalar !== ScalarType.BOOL) {
    throw new Error(
      `${f.parent.typeName}.${f.name}: legacy_null_clears is for a bool`,
    );
  }
  return target;
}

function valueFromLegacy(f: DescField, v: unknown): unknown {
  switch (kindOf(f)) {
    case "enum":
      return enumFromLegacy(f.enum!, v);
    case "message":
      return fromLegacy(f.message!, v);
    default:
      return v;
  }
}

/**
 * A procedure's input as the request message's init object. A message whose
 * only field is a list is what an array is in a request (`CommitteeIdList`):
 * a list that is sent and empty then differs from one left out, which only a
 * message can say.
 */
export function fromLegacy(desc: DescMessage, value: unknown): unknown {
  if (desc.typeName === TIMESTAMP) return timestampFromDate(value as Date);
  if (JSON_VALUES.has(desc.typeName)) return value;
  const [only, ...rest] = desc.fields;
  if (Array.isArray(value) && only?.fieldKind === "list" && rest.length === 0) {
    return { [only.localName]: value.map((x) => valueFromLegacy(only, x)) };
  }
  const src = (value ?? {}) as Fields;
  const init: Fields = {};
  for (const f of desc.fields) {
    // A switch is not an input key: it is set when its target is null.
    const target = nullClearsTarget(f);
    if (target) {
      if (src[target.localName] === null) init[f.localName] = true;
      continue;
    }
    const v = src[f.localName];
    if (v === undefined || v === null) continue;
    if (f.fieldKind === "list") {
      init[f.localName] = (v as unknown[]).map((x) => valueFromLegacy(f, x));
    } else if (f.fieldKind === "map") {
      init[f.localName] = Object.fromEntries(
        Object.entries(v as Fields).map(([k, x]) => [k, valueFromLegacy(f, x)]),
      );
    } else init[f.localName] = valueFromLegacy(f, v);
  }
  return init;
}

type TRPCCode = ConstructorParameters<typeof TRPCError>[0]["code"];

// The reverse of `expected` in sites/backend/internal/rpc/errors.go, which maps
// the other way, plus the codes only a failed call to Go can produce. The
// service never answers Unknown (it says Internal), so Unknown here is what
// connect-es makes of a fetch that failed: the service was not reached.
const CODES: Partial<Record<Code, TRPCCode>> = {
  [Code.Unknown]: "SERVICE_UNAVAILABLE",
  [Code.InvalidArgument]: "BAD_REQUEST",
  [Code.AlreadyExists]: "CONFLICT",
  [Code.Aborted]: "CONFLICT",
  [Code.PermissionDenied]: "FORBIDDEN",
  [Code.NotFound]: "NOT_FOUND",
  [Code.FailedPrecondition]: "PRECONDITION_FAILED",
  [Code.ResourceExhausted]: "TOO_MANY_REQUESTS",
  [Code.Unauthenticated]: "UNAUTHORIZED",
  [Code.Canceled]: "CLIENT_CLOSED_REQUEST",
  [Code.DeadlineExceeded]: "TIMEOUT",
  [Code.Unimplemented]: "NOT_IMPLEMENTED",
  [Code.Unavailable]: "SERVICE_UNAVAILABLE",
};

// What the service writes for a caller to read. The message of any other
// failure may carry a host name or a driver error, and connect-es writes
// Internal errors of its own (an unreadable response echoes a header), so it is
// never passed on.
const MESSAGE_FOR_CALLER = new Set<Code>([
  Code.InvalidArgument,
  Code.AlreadyExists,
  Code.Aborted,
  Code.PermissionDenied,
  Code.NotFound,
  Code.FailedPrecondition,
  Code.ResourceExhausted,
  Code.Unauthenticated,
]);

// `Mux.refuseOutsider` in sites/backend/internal/rpc. It means this app and the
// service disagree about BACKEND_INTERNAL_SECRET, which is a fault here and not
// something the signed-in member did.
export const SECRET_REFUSED = "Internal secret required.";

type Violation = {
  field?: {
    elements?: {
      fieldName?: string;
      index?: string | number;
      stringKey?: string;
    }[];
  };
  message?: string;
};

const camel = (name: string) =>
  name.replace(/_([a-z0-9])/g, (_, c: string) => c.toUpperCase());

/**
 * protovalidate's violations as the ZodError the same bad input was. They
 * arrive as a `buf.validate.Violations` detail, which connect-go also writes
 * as JSON under `debug`; that is read here, so this needs no copy of
 * protovalidate's schema.
 */
function zodErrorOf(error: ConnectError): ZodError | undefined {
  const detail = error.details.find(
    (d) => "type" in d && d.type === "buf.validate.Violations",
  ) as { debug?: { violations?: Violation[] } } | undefined;
  const violations = detail?.debug?.violations;
  if (!violations?.length) return undefined;
  return new ZodRealError(
    violations.map((v) => ({
      code: "custom" as const,
      path: (v.field?.elements ?? []).flatMap((e) => [
        ...(e.fieldName ? [camel(e.fieldName)] : []),
        ...(e.index === undefined ? [] : [Number(e.index)]),
        ...(e.stringKey === undefined ? [] : [e.stringKey]),
      ]),
      message: v.message ?? "Invalid input.",
    })),
  );
}

/**
 * The `TRPCError` a failed call to Go stands for. What is not a Connect error
 * (a conversion that threw) is an internal error with a message of its own, not
 * the exception's.
 */
export function toTRPCError(cause: unknown): TRPCError {
  if (cause instanceof TRPCError) return cause;
  if (!(cause instanceof ConnectError)) {
    return new TRPCError({
      code: "INTERNAL_SERVER_ERROR",
      message: "Internal server error.",
      cause,
    });
  }
  const zod =
    cause.code === Code.InvalidArgument ? zodErrorOf(cause) : undefined;
  if (zod)
    return new TRPCError({
      code: "BAD_REQUEST",
      message: zod.message,
      cause: zod,
    });
  const badSecret =
    cause.code === Code.Unauthenticated && cause.rawMessage === SECRET_REFUSED;
  const code = badSecret
    ? "SERVICE_UNAVAILABLE"
    : (CODES[cause.code] ?? "INTERNAL_SERVER_ERROR");
  return new TRPCError({
    code,
    // Without a message, TRPCError would take the cause's.
    message:
      MESSAGE_FOR_CALLER.has(cause.code) && !badSecret
        ? cause.rawMessage
        : code,
    cause,
  });
}
