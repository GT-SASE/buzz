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
import type { DescEnum, DescField, DescMessage } from "@bufbuild/protobuf";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { TRPCError } from "@trpc/server";
import { ZodRealError, type ZodError } from "zod";

const TIMESTAMP = "google.protobuf.Timestamp";

// protobuf-es holds these as plain JSON already, which is what a jsonb column
// or a free-form procedure field was.
const JSON_VALUES = new Set([
  "google.protobuf.Struct",
  "google.protobuf.Value",
  "google.protobuf.ListValue",
]);

type Fields = Record<string, unknown>;

/**
 * The enums whose procedure values are lowercase (`"submitted"`, `"nominating"`)
 * where the rest are as the proto names them (`"ADMIN"`). A router's PR adds
 * the type name here, `"buzz.v1.CommitteeStatus"`; the bare value name is then
 * lowercased on the way out and uppercased on the way in.
 */
export const LOWERCASE_ENUMS = new Set<string>();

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

function enumToLegacy(e: DescEnum, number: number): string | null {
  const value = e.values.find((v) => v.number === number);
  if (!value) throw new Error(`${e.typeName} has no value ${number}`);
  if (number === 0 && value.name.endsWith("_UNSPECIFIED")) return null;
  const bare = value.name.startsWith(prefix(e))
    ? value.name.slice(prefix(e).length)
    : value.name;
  return LOWERCASE_ENUMS.has(e.typeName) ? bare.toLowerCase() : bare;
}

function enumFromLegacy(e: DescEnum, name: unknown): number {
  const bare = LOWERCASE_ENUMS.has(e.typeName)
    ? String(name).toUpperCase()
    : String(name);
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
  if (JSON_VALUES.has(desc.typeName)) return msg;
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
 * A procedure's response. A message cannot be a list, so a procedure that
 * returned an array has a response whose one field is a repeated `rows`, and
 * that array is the answer. Only the response itself is read this way.
 */
export function toLegacyResponse(desc: DescMessage, msg: Fields): unknown {
  const answer = toLegacy(desc, msg);
  const [only] = desc.fields;
  return desc.fields.length === 1 &&
    only?.name === "rows" &&
    only.fieldKind === "list"
    ? (answer as Fields).rows
    : answer;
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

/** A procedure's input as the request message's init object. */
export function fromLegacy(desc: DescMessage, value: unknown): unknown {
  if (desc.typeName === TIMESTAMP) return timestampFromDate(value as Date);
  if (JSON_VALUES.has(desc.typeName)) return value;
  const src = (value ?? {}) as Fields;
  const init: Fields = {};
  for (const f of desc.fields) {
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
const SECRET_REFUSED = "Internal secret required.";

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
