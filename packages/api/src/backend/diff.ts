/**
 * Compares what TypeScript and Go answered, for shadow mode and for the parity
 * harness. A difference is named by paths and codes only, never by a value, so
 * nothing a member wrote can reach `buzz_parity_diff`.
 */
import { TRPCError } from "@trpc/server";
import { ZodError } from "zod";

import type { ParityKind } from "@buzz/db";

/** What one implementation did: returned `data`, or threw `error`. */
export type Outcome =
  { ok: true; data: unknown } | { ok: false; error: TRPCError };

export type Diff = { kind: ParityKind; fields: string[] };

/** An outcome from a call that returns or throws. */
export async function outcomeOf(run: () => Promise<unknown>): Promise<Outcome> {
  try {
    return { ok: true, data: await run() };
  } catch (cause) {
    if (cause instanceof TRPCError) return { ok: false, error: cause };
    throw cause;
  }
}

const MAX_FIELDS = 20;
const IDENTIFIER = /^[A-Za-z_][A-Za-z0-9_]*$/;

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" &&
  v !== null &&
  !Array.isArray(v) &&
  !(v instanceof Date);

function walk(a: unknown, b: unknown, path: string, out: Set<string>) {
  if (a instanceof Date && b instanceof Date) {
    if (a.getTime() !== b.getTime()) out.add(path || "$");
  } else if (Array.isArray(a) && Array.isArray(b)) {
    if (a.length !== b.length) out.add(`${path}[]`);
    for (let i = 0; i < Math.min(a.length, b.length); i++) {
      walk(a[i], b[i], `${path}[]`, out);
    }
  } else if (isRecord(a) && isRecord(b)) {
    // A key that is not a plain identifier may be data (a record keyed by
    // something a member typed), so it is never written down.
    for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
      const name = IDENTIFIER.test(key) ? key : "{}";
      walk(a[key], b[key], path ? `${path}.${name}` : name, out);
    }
  } else if (!Object.is(a, b)) {
    out.add(path || "$");
  }
}

/**
 * The sorted paths at which two values differ, with array positions written
 * `[]`. A key missing on one side equals `undefined`, so `{a: undefined}` and
 * `{}` match, and `null` is not `undefined`.
 */
export function diffPaths(a: unknown, b: unknown): string[] {
  const out = new Set<string>();
  walk(a, b, "", out);
  return [...out].sort().slice(0, MAX_FIELDS);
}

/** The field names a validation error names, or null when it is not one. */
function zodFields(error: TRPCError): string | null {
  return error.cause instanceof ZodError
    ? Object.keys(error.cause.flatten().fieldErrors).sort().join(",")
    : null;
}

/** How `go` differs from `ts`, or null when it does not. */
export function compare(ts: Outcome, go: Outcome): Diff | null {
  if (ts.ok && go.ok) {
    const fields = diffPaths(ts.data, go.data);
    return fields.length ? { kind: "output", fields } : null;
  }
  if (ts.ok || go.ok) return { kind: "error", fields: ["outcome"] };
  const fields: string[] = [];
  if (ts.error.code !== go.error.code) fields.push("code");
  else if (zodFields(ts.error) !== zodFields(go.error)) fields.push("zod");
  // Validation messages are worded by two different libraries, so only the
  // fields they name are compared.
  else if (
    zodFields(ts.error) === null &&
    ts.error.message !== go.error.message
  ) {
    fields.push("message");
  }
  return fields.length ? { kind: "error", fields } : null;
}
