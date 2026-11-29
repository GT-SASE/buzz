import { describe, expect, it } from "bun:test";
import { TRPCError } from "@trpc/server";
import { ZodRealError } from "zod";

import {
  compare,
  diffPaths,
  type Outcome,
} from "../../packages/api/src/backend/diff";

const ok = (data: unknown): Outcome => ({ ok: true, data });
const failed = (
  code: TRPCError["code"],
  message: string = code,
  cause?: unknown,
): Outcome => ({
  ok: false,
  error: new TRPCError({ code, message, cause }),
});
const invalid = (...fields: string[]) =>
  new ZodRealError(
    fields.map((field) => ({
      code: "custom" as const,
      path: [field],
      message: field,
    })),
  );

describe("diffPaths", () => {
  it("names the paths that differ, with array positions as []", () => {
    expect(
      diffPaths(
        {
          id: "a",
          items: [
            { n: 1, s: "x" },
            { n: 2, s: "y" },
          ],
        },
        {
          id: "a",
          items: [
            { n: 1, s: "x" },
            { n: 3, s: "z" },
          ],
        },
      ),
    ).toEqual(["items[].n", "items[].s"]);
  });

  it("finds nothing between equal values, dates by instant, undefined as missing", () => {
    expect(
      diffPaths(
        { at: new Date(5), list: [1, null], gone: undefined, nan: NaN },
        { at: new Date(5), list: [1, null], nan: NaN },
      ),
    ).toEqual([]);
  });

  it("tells null from undefined, a number from a string, and a length from a length", () => {
    expect(diffPaths({ a: null }, { a: undefined })).toEqual(["a"]);
    expect(diffPaths({ a: 1 }, { a: "1" })).toEqual(["a"]);
    expect(diffPaths({ a: [1] }, { a: [1, 2] })).toEqual(["a[]"]);
    expect(diffPaths(1, 2)).toEqual(["$"]);
  });

  it("never writes a key that may be data, or a value", () => {
    const paths = diffPaths(
      { byEmail: { "ada@example.com": 1 }, secret: "hunter2" },
      { byEmail: { "ada@example.com": 2 }, secret: "hunter3" },
    );
    expect(paths).toEqual(["byEmail.{}", "secret"]);
    expect(JSON.stringify(paths)).not.toMatch(/ada|hunter/);
  });

  it("stops at 20 paths", () => {
    const a = Object.fromEntries(
      Array.from({ length: 50 }, (_, i) => [`k${i}`, 1]),
    );
    const b = Object.fromEntries(
      Array.from({ length: 50 }, (_, i) => [`k${i}`, 2]),
    );
    expect(diffPaths(a, b)).toHaveLength(20);
  });
});

describe("compare", () => {
  it("finds nothing when both answer the same", () => {
    expect(compare(ok({ a: 1 }), ok({ a: 1 }))).toBeNull();
    expect(
      compare(
        failed("NOT_FOUND", "No such event."),
        failed("NOT_FOUND", "No such event."),
      ),
    ).toBeNull();
  });

  it("reports the fields of a different answer", () => {
    expect(compare(ok({ a: 1, b: 1 }), ok({ a: 2, b: 1 }))).toEqual({
      kind: "output",
      fields: ["a"],
    });
  });

  it("reports one side failing, a different code, and a different message", () => {
    expect(compare(ok(1), failed("NOT_FOUND"))).toEqual({
      kind: "error",
      fields: ["outcome"],
    });
    expect(compare(failed("NOT_FOUND"), ok(1))).toEqual({
      kind: "error",
      fields: ["outcome"],
    });
    expect(compare(failed("NOT_FOUND"), failed("FORBIDDEN"))).toEqual({
      kind: "error",
      fields: ["code"],
    });
    expect(compare(failed("NOT_FOUND", "a"), failed("NOT_FOUND", "b"))).toEqual(
      {
        kind: "error",
        fields: ["message"],
      },
    );
  });

  it("compares validation errors by the fields they name, not their wording", () => {
    const ts = failed("BAD_REQUEST", "zod says", invalid("title", "starts"));
    expect(
      compare(
        ts,
        failed("BAD_REQUEST", "protovalidate says", invalid("starts", "title")),
      ),
    ).toBeNull();
    expect(
      compare(
        ts,
        failed("BAD_REQUEST", "protovalidate says", invalid("title")),
      ),
    ).toEqual({
      kind: "error",
      fields: ["zod"],
    });
    expect(compare(ts, failed("BAD_REQUEST", "plain"))).toEqual({
      kind: "error",
      fields: ["zod"],
    });
  });
});
