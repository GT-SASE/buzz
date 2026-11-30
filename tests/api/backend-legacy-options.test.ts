import { describe, expect, it } from "bun:test";
import { create, createFileRegistry, setExtension } from "@bufbuild/protobuf";
import type { DescFile, DescMessage } from "@bufbuild/protobuf";
import {
  EnumOptionsSchema,
  FieldOptionsSchema,
  FieldDescriptorProto_Label as Label,
  FieldDescriptorProto_Type as Type,
  FileDescriptorProtoSchema,
  FileDescriptorSetSchema,
  MessageOptionsSchema,
  timestampFromDate,
} from "@bufbuild/protobuf/wkt";
import { TRPCError } from "@trpc/server";

import {
  fromLegacy,
  legacyResultField,
  nullClearsTarget,
  toLegacy,
  toLegacyResponse,
} from "../../packages/api/src/backend/legacy";
import {
  legacy_lowercase,
  legacy_null_clears,
  legacy_result,
} from "../../packages/contract/src/gen/buzz/v1/options_pb";
import {
  ResumeServiceMineResponseSchema,
  ResumeServiceRemoveResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/resume_pb";

/**
 * The options a router's .proto uses to keep a procedure's old shape:
 * `legacy_result` on a response message, `legacy_lowercase` on an enum and
 * `legacy_null_clears` on a request's bool. They are set on descriptors built
 * here, so the test does not wait for a router to have one of each.
 */
const clearsNull = (target: string) => {
  const options = create(FieldOptionsSchema);
  setExtension(options, legacy_null_clears, target);
  return options;
};
const resultOf = (field: string) => {
  const options = create(MessageOptionsSchema);
  setExtension(options, legacy_result, field);
  return options;
};
const lowercased = () => {
  const options = create(EnumOptionsSchema);
  setExtension(options, legacy_lowercase, true);
  return options;
};

const field = (
  name: string,
  number: number,
  type: Type,
  extra: Record<string, unknown> = {},
) => ({ name, number, type, label: Label.OPTIONAL, ...extra });
const item = (name: string, number = 1) =>
  field(name, number, Type.MESSAGE, { typeName: ".t.Item" });

const registry = createFileRegistry(
  create(FileDescriptorSetSchema, {
    file: [
      create(FileDescriptorProtoSchema, {
        name: "t.proto",
        package: "t",
        syntax: "proto3",
        enumType: [
          {
            name: "Channel",
            value: [
              { name: "CHANNEL_UNSPECIFIED", number: 0 },
              { name: "CHANNEL_POSTED", number: 1 },
              { name: "CHANNEL_FAILED", number: 2 },
            ],
            options: lowercased(),
          },
          {
            name: "Phase",
            value: [
              { name: "PHASE_UNSPECIFIED", number: 0 },
              { name: "PHASE_NOMINATING", number: 1 },
            ],
          },
        ],
        messageType: [
          { name: "Item", field: [field("id", 1, Type.STRING)] },
          {
            name: "Rows",
            field: [
              field("rows", 1, Type.MESSAGE, {
                typeName: ".t.Item",
                label: Label.REPEATED,
              }),
            ],
            options: resultOf("rows"),
          },
          {
            name: "Maybe",
            field: [item("item")],
            options: resultOf("item"),
          },
          {
            name: "Count",
            field: [
              field("count", 1, Type.INT32, {
                proto3Optional: true,
                oneofIndex: 0,
              }),
            ],
            oneofDecl: [{ name: "_count" }],
            options: resultOf("count"),
          },
          { name: "Plain", field: [item("item")] },
          {
            name: "Typo",
            field: [item("item")],
            options: resultOf("itme"),
          },
          {
            name: "Wrapper",
            field: [field("inner", 1, Type.MESSAGE, { typeName: ".t.Maybe" })],
          },
          {
            name: "Tagged",
            field: [
              field("channel", 1, Type.ENUM, { typeName: ".t.Channel" }),
              field("phase", 2, Type.ENUM, { typeName: ".t.Phase" }),
            ],
          },
          {
            name: "Clearing",
            field: [
              field("note", 1, Type.STRING),
              field("clear_note", 2, Type.BOOL, {
                options: clearsNull("note"),
              }),
              field("count", 3, Type.INT32),
              field("clear_count", 4, Type.BOOL, {
                options: clearsNull("count"),
              }),
            ],
          },
          {
            name: "Misspelled",
            field: [
              field("note", 1, Type.STRING),
              field("clear_note", 2, Type.BOOL, {
                options: clearsNull("nope"),
              }),
            ],
          },
          {
            name: "NotABool",
            field: [
              field("note", 1, Type.STRING),
              field("clear_note", 2, Type.STRING, {
                options: clearsNull("note"),
              }),
            ],
          },
          {
            name: "Itself",
            field: [
              field("flag", 1, Type.BOOL, { options: clearsNull("flag") }),
            ],
          },
        ],
      }),
    ],
  }),
);
const message = (name: string) => registry.getMessage(`t.${name}`)!;

describe("legacy_result", () => {
  it("answers a repeated field as the array, empty when there are no rows", () => {
    const Rows = message("Rows");
    expect(
      toLegacyResponse(
        Rows,
        create(Rows, { rows: [{ id: "a" }, { id: "b" }] }),
      ),
    ).toEqual([{ id: "a" }, { id: "b" }]);
    expect(toLegacyResponse(Rows, create(Rows, {}))).toEqual([]);
  });

  it("answers an unset message as null and a set one as its value", () => {
    const Maybe = message("Maybe");
    expect(toLegacyResponse(Maybe, create(Maybe, {}))).toBeNull();
    expect(
      toLegacyResponse(Maybe, create(Maybe, { item: { id: "a" } })),
    ).toEqual({ id: "a" });
  });

  it("answers an unset optional field as null, and a set zero as zero", () => {
    const Count = message("Count");
    expect(toLegacyResponse(Count, create(Count, {}))).toBeNull();
    expect(toLegacyResponse(Count, create(Count, { count: 0 }))).toBe(0);
    expect(toLegacyResponse(Count, create(Count, { count: 3 }))).toBe(3);
  });

  it("leaves a message without the option as the object it is", () => {
    const Plain = message("Plain");
    expect(toLegacyResponse(Plain, create(Plain, {}))).toEqual({ item: null });
    expect(
      toLegacyResponse(Plain, create(Plain, { item: { id: "a" } })),
    ).toEqual({ item: { id: "a" } });
  });

  it("reads only the response itself, never a message nested in it", () => {
    const Wrapper = message("Wrapper");
    expect(
      toLegacyResponse(
        Wrapper,
        create(Wrapper, { inner: { item: { id: "a" } } }),
      ),
    ).toEqual({ inner: { item: { id: "a" } } });
    expect(toLegacy(Wrapper, create(Wrapper, {}))).toEqual({ inner: null });
  });

  it("fails on an option that names a field the message does not have", () => {
    const Typo = message("Typo");
    expect(() => legacyResultField(Typo)).toThrow(/legacy_result names "itme"/);
    expect(() => toLegacyResponse(Typo, create(Typo, {}))).toThrow(/itme/);
  });

  it("is set on the resume responses of the contract", () => {
    const at = new Date("2026-09-06T12:00:00.000Z");
    const resume = {
      fileName: "resume.pdf",
      mimeType: "application/pdf",
      byteSize: 1200,
      uploadedAt: timestampFromDate(at),
    };
    for (const schema of [
      ResumeServiceMineResponseSchema,
      ResumeServiceRemoveResponseSchema,
    ]) {
      expect(legacyResultField(schema)?.name).toBe("resume");
      expect(toLegacyResponse(schema, create(schema, { resume }))).toEqual({
        fileName: "resume.pdf",
        mimeType: "application/pdf",
        byteSize: 1200,
        uploadedAt: at,
      });
    }
    expect(
      toLegacyResponse(
        ResumeServiceMineResponseSchema,
        create(ResumeServiceMineResponseSchema, {}),
      ),
    ).toBeNull();
  });

  // The rule that keeps a typo in a .proto from shipping: every message of the
  // contract that names a result field names one of its own.
  it("names a field of its own on every message of the contract", async () => {
    const dir = "packages/contract/src/gen/buzz/v1";
    const files: DescFile[] = [];
    for (const name of new Bun.Glob("*_pb.ts").scanSync(dir)) {
      const exports = (await import(`../../${dir}/${name}`)) as Record<
        string,
        unknown
      >;
      for (const value of Object.values(exports)) {
        if ((value as DescFile | undefined)?.kind === "file") {
          files.push(value as DescFile);
        }
      }
    }
    expect(files.length).toBeGreaterThan(3);

    const all = (messages: readonly DescMessage[]): DescMessage[] =>
      messages.flatMap((m) => [m, ...all(m.nestedMessages)]);
    const named = all(files.flatMap((f) => f.messages)).filter(
      (m) => legacyResultField(m) !== undefined,
    );
    expect(named.map((m) => m.typeName)).toContain(
      "buzz.v1.ResumeServiceMineResponse",
    );
  });
});

describe("legacy_lowercase", () => {
  it("lowercases the bare value name out, and only for a marked enum", () => {
    const Tagged = message("Tagged");
    expect(toLegacy(Tagged, create(Tagged, { channel: 1, phase: 1 }))).toEqual({
      channel: "posted",
      phase: "NOMINATING",
    });
    // The zero value is still null.
    expect(toLegacy(Tagged, create(Tagged, {}))).toEqual({
      channel: null,
      phase: null,
    });
  });

  it("uppercases the literal on the way in, and refuses one that is not a value", () => {
    const Tagged = message("Tagged");
    expect(
      fromLegacy(Tagged, { channel: "failed", phase: "NOMINATING" }),
    ).toEqual({ channel: 2, phase: 1 });
    expect(fromLegacy(Tagged, { channel: "FAILED" })).toEqual({ channel: 2 });
    // A marked enum is lowercase both ways; an unmarked one is not folded.
    expect(() => fromLegacy(Tagged, { phase: "nominating" })).toThrow(
      TRPCError,
    );
    expect(() => fromLegacy(Tagged, { channel: "nope" })).toThrow(TRPCError);
  });
});

describe("legacy_null_clears", () => {
  const Clearing = () => message("Clearing");

  it("sets the switch for a key that is null, and only then", () => {
    expect(fromLegacy(Clearing(), { note: null })).toEqual({
      clearNote: true,
    });
    expect(fromLegacy(Clearing(), { note: null, count: null })).toEqual({
      clearNote: true,
      clearCount: true,
    });
    // Left out keeps it, and a value is the value: no switch either way.
    expect(fromLegacy(Clearing(), {})).toEqual({});
    expect(fromLegacy(Clearing(), { note: undefined })).toEqual({});
    expect(fromLegacy(Clearing(), { note: "hi", count: 0 })).toEqual({
      note: "hi",
      count: 0,
    });
    expect(fromLegacy(Clearing(), { note: "hi", count: null })).toEqual({
      note: "hi",
      clearCount: true,
    });
  });

  it("is not an input key: the switch is never read from the input", () => {
    expect(
      fromLegacy(Clearing(), { clearNote: true, clear_note: true }),
    ).toEqual({});
  });

  it("skips a null that has no switch, as before", () => {
    const Plain = message("Plain");
    expect(fromLegacy(Plain, { item: null })).toEqual({});
  });

  it("fails on an option that names a field the message does not have, or is not a bool", () => {
    const [, misspelled] = message("Misspelled").fields;
    expect(() => nullClearsTarget(misspelled!)).toThrow(
      /legacy_null_clears names "nope"/,
    );
    expect(() => fromLegacy(message("Misspelled"), {})).toThrow(/nope/);
    const [, notABool] = message("NotABool").fields;
    expect(() => nullClearsTarget(notABool!)).toThrow(/is for a bool/);
    // A switch that names itself clears nothing.
    expect(() => nullClearsTarget(message("Itself").fields[0]!)).toThrow(
      /another field/,
    );
  });

  // The rule that keeps a typo in a .proto from shipping: every switch in the
  // contract names a field of its own message.
  it("names a field of its own on every switch of the contract", async () => {
    const dir = "packages/contract/src/gen/buzz/v1";
    const files: DescFile[] = [];
    for (const name of new Bun.Glob("*_pb.ts").scanSync(dir)) {
      const exports = (await import(`../../${dir}/${name}`)) as Record<
        string,
        unknown
      >;
      for (const value of Object.values(exports)) {
        if ((value as DescFile | undefined)?.kind === "file") {
          files.push(value as DescFile);
        }
      }
    }
    const all = (messages: readonly DescMessage[]): DescMessage[] =>
      messages.flatMap((m) => [m, ...all(m.nestedMessages)]);
    const switches = all(files.flatMap((f) => f.messages))
      .flatMap((m) => m.fields)
      .filter((f) => nullClearsTarget(f) !== undefined)
      .map((f) => `${f.parent.typeName}.${f.name}`);
    expect(switches.toSorted()).toEqual([
      "buzz.v1.ElectionServiceConfigureRequest.clear_closes_at",
      "buzz.v1.ElectionServiceConfigureRequest.clear_opens_at",
    ]);
  });
});
