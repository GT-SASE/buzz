import { readdirSync, readFileSync } from "node:fs";
import { toBinary, create, type DescFile } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { errorFromJsonBytes } from "@connectrpc/connect/protocol-connect";
import { describe, expect, it } from "bun:test";

import {
  file_buf_validate_validate,
  ViolationsSchema,
} from "../../packages/contract/src/gen/buf/validate/validate_pb";
import { errorText, violations } from "../../sites/web/src/rpc/errors";

const root = new URL("../../", import.meta.url);

/**
 * The bodies Go answers with, captured from the service itself: `Invalid` in
 * sites/backend/internal/rpc, and the connectrpc.com/validate interceptor
 * rejecting an empty HeadshotService.Remove request. The transport reads the
 * body with errorFromJsonBytes, so the details here are what the browser and the
 * server components get: a type name and the wire bytes, not a message.
 */
const invalid = `{"code":"invalid_argument","message":"validation errors:\\n - link_label: Keep the link label to 40 characters or fewer.\\n - Give the link both a label and an address, or neither.","details":[{"type":"buf.validate.Violations","value":"CkAaLktlZXAgdGhlIGxpbmsgbGFiZWwgdG8gNDAgY2hhcmFjdGVycyBvciBmZXdlci4qDgoMEgpsaW5rX2xhYmVsCjgaNkdpdmUgdGhlIGxpbmsgYm90aCBhIGxhYmVsIGFuZCBhbiBhZGRyZXNzLCBvciBuZWl0aGVyLg"}]}`;
const protovalidate = `{"code":"invalid_argument","message":"validation error: user_id: must be at least 1 characters","details":[{"type":"buf.validate.Violations","value":"Cl8SDnN0cmluZy5taW5fbGVuGh1tdXN0IGJlIGF0IGxlYXN0IDEgY2hhcmFjdGVycyoPCg0IARIHdXNlcl9pZBgJMh0KDAgOEgZzdHJpbmcYCwoNCAISB21pbl9sZW4YBA"}]}`;

const fromGo = (body: string) =>
  errorFromJsonBytes(
    new TextEncoder().encode(body),
    undefined,
    new ConnectError("unreadable body", Code.Internal),
  );

describe("what a member reads when Go refuses input", () => {
  it("is each message of a rule the schema cannot say, in the order Go wrote", () => {
    const error = fromGo(invalid);
    expect(error.code).toBe(Code.InvalidArgument);
    expect(violations(error)).toEqual([
      "Keep the link label to 40 characters or fewer.",
      "Give the link both a label and an address, or neither.",
    ]);
    expect(errorText(error)).toBe(
      "Keep the link label to 40 characters or fewer.",
    );
  });

  it("is the message of a protovalidate rule, not the code and field in brackets", () => {
    const error = fromGo(protovalidate);
    expect(violations(error)).toEqual(["must be at least 1 characters"]);
    expect(errorText(error)).toBe("must be at least 1 characters");
  });

  // A body as Go writes it: detail bytes are base64 without padding.
  const body = (
    code: string,
    message: string,
    type: string,
    bytes: Uint8Array,
  ) =>
    JSON.stringify({
      code,
      message,
      details: [
        {
          type,
          value: Buffer.from(bytes).toString("base64").replace(/=+$/, ""),
        },
      ],
    });
  const violationsBody = (code: string, text: string, messages: string[]) =>
    body(
      code,
      text,
      ViolationsSchema.typeName,
      toBinary(
        ViolationsSchema,
        create(ViolationsSchema, {
          violations: messages.map((message) => ({ message })),
        }),
      ),
    );

  it("skips a violation with no message, and falls back to Go's own text when none has one", () => {
    const mixed = fromGo(
      violationsBody("invalid_argument", "refused", ["", "Enter a message."]),
    );
    expect(violations(mixed)).toEqual(["Enter a message."]);
    const blank = fromGo(
      violationsBody("permission_denied", "Officer access required.", [""]),
    );
    expect(violations(blank)).toEqual([]);
    expect(errorText(blank)).toBe("Officer access required.");
  });

  it("ignores details of another type", () => {
    const error = fromGo(
      body(
        "permission_denied",
        "Not yours.",
        "google.rpc.ErrorInfo",
        new Uint8Array([10, 1, 120]),
      ),
    );
    expect(violations(error)).toEqual([]);
    expect(errorText(error)).toBe("Not yours.");
  });
});

describe("the contract in the browser", () => {
  const files = async () => {
    const dir = new URL("packages/contract/src/gen/buzz/v1/", root);
    const found: DescFile[] = [];
    for (const name of readdirSync(dir).filter((f) => f.endsWith("_pb.ts"))) {
      const exports = (await import(new URL(name, dir).href)) as Record<
        string,
        unknown
      >;
      for (const [key, value] of Object.entries(exports)) {
        if (key.startsWith("file_")) found.push(value as DescFile);
      }
    }
    return found;
  };

  // protovalidate's rules are options on the schema. Go reads them; the browser
  // never validates, so a descriptor that names validate.proto ships its 71 kB
  // to every portal page.
  it("does not carry the protovalidate rules in any descriptor", async () => {
    const all = await files();
    expect(all.length).toBeGreaterThan(10);
    for (const file of all) {
      expect(file.dependencies.map((dep) => dep.name)).not.toContain(
        "buf/validate/validate",
      );
    }
  });

  it("holds only the violations from protovalidate", () => {
    expect(file_buf_validate_validate.messages.map((m) => m.name)).toEqual([
      "Violations",
      "Violation",
      "FieldPath",
      "FieldPathElement",
    ]);
    expect(file_buf_validate_validate.extensions).toEqual([]);
  });

  // buf.gen.violations.yaml names the protovalidate module by commit, because
  // buf takes a type from an import only through a module input.
  it("generates the violations from the commit buf.lock pins", () => {
    const read = (path: string) => readFileSync(new URL(path, root), "utf8");
    const locked = /commit: (\w+)/.exec(
      read("packages/contract/buf.lock"),
    )?.[1];
    const used = /protovalidate:(\w+)/.exec(
      read("packages/contract/buf.gen.violations.yaml"),
    )?.[1];
    expect(locked).toBeDefined();
    expect(used).toBe(locked);
  });
});
