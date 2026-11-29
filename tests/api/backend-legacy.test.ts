import { describe, expect, it } from "bun:test";
import { create, createFileRegistry } from "@bufbuild/protobuf";
import {
  FieldDescriptorProto_Label as Label,
  FieldDescriptorProto_Type as Type,
  FileDescriptorProtoSchema,
  FileDescriptorSetSchema,
  file_google_protobuf_struct,
  file_google_protobuf_timestamp,
  timestampFromDate,
} from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { TRPCError } from "@trpc/server";
import { ZodError } from "zod";

import {
  fromLegacy,
  LOWERCASE_ENUMS,
  toLegacy,
  toLegacyResponse,
  toTRPCError,
} from "../../packages/api/src/backend/legacy";
import { WhoamiResponseSchema } from "../../packages/contract/src/gen/buzz/v1/auth_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";

/**
 * A message with one of every shape the facade maps, built from a descriptor so
 * the test does not wait for a router's .proto to have them all:
 *
 *   message Event {
 *     string title = 1;  optional string note = 2;  Timestamp starts_at = 3;
 *     Phase phase = 4;  repeated Item items = 5;  map<string, int32> counts = 6;
 *     repeated Timestamp reminders = 7;  Struct meta = 8;  NoticeChannel channel = 9;
 *   }
 */
const registry = createFileRegistry(
  create(FileDescriptorSetSchema, {
    file: [
      file_google_protobuf_timestamp.proto,
      file_google_protobuf_struct.proto,
      create(FileDescriptorProtoSchema, {
        name: "t.proto",
        package: "t",
        syntax: "proto3",
        dependency: [
          "google/protobuf/timestamp.proto",
          "google/protobuf/struct.proto",
        ],
        enumType: [
          {
            name: "ElectionPhase",
            value: [
              { name: "ELECTION_PHASE_UNSPECIFIED", number: 0 },
              { name: "ELECTION_PHASE_NOMINATING", number: 1 },
            ],
          },
          {
            name: "NoticeChannel",
            value: [
              { name: "NOTICE_CHANNEL_UNSPECIFIED", number: 0 },
              { name: "NOTICE_CHANNEL_POSTED", number: 1 },
              { name: "NOTICE_CHANNEL_FAILED", number: 2 },
            ],
          },
        ],
        messageType: [
          {
            name: "List",
            field: [
              {
                name: "rows",
                number: 1,
                type: Type.MESSAGE,
                typeName: ".t.Item",
                label: Label.REPEATED,
              },
            ],
          },
          {
            name: "ListWithTotal",
            field: [
              {
                name: "rows",
                number: 1,
                type: Type.MESSAGE,
                typeName: ".t.Item",
                label: Label.REPEATED,
              },
              {
                name: "total",
                number: 2,
                type: Type.INT32,
                label: Label.OPTIONAL,
              },
            ],
          },
          {
            name: "Item",
            field: [
              {
                name: "id",
                number: 1,
                type: Type.STRING,
                label: Label.OPTIONAL,
              },
            ],
          },
          {
            name: "Event",
            field: [
              {
                name: "title",
                number: 1,
                type: Type.STRING,
                label: Label.OPTIONAL,
              },
              {
                name: "note",
                number: 2,
                type: Type.STRING,
                label: Label.OPTIONAL,
                proto3Optional: true,
                oneofIndex: 0,
              },
              {
                name: "starts_at",
                number: 3,
                type: Type.MESSAGE,
                typeName: ".google.protobuf.Timestamp",
                label: Label.OPTIONAL,
              },
              {
                name: "phase",
                number: 4,
                type: Type.ENUM,
                typeName: ".t.ElectionPhase",
                label: Label.OPTIONAL,
              },
              {
                name: "items",
                number: 5,
                type: Type.MESSAGE,
                typeName: ".t.Item",
                label: Label.REPEATED,
              },
              {
                name: "counts",
                number: 6,
                type: Type.MESSAGE,
                typeName: ".t.Event.CountsEntry",
                label: Label.REPEATED,
              },
              {
                name: "reminders",
                number: 7,
                type: Type.MESSAGE,
                typeName: ".google.protobuf.Timestamp",
                label: Label.REPEATED,
              },
              {
                name: "meta",
                number: 8,
                type: Type.MESSAGE,
                typeName: ".google.protobuf.Struct",
                label: Label.OPTIONAL,
              },
              {
                name: "channel",
                number: 9,
                type: Type.ENUM,
                typeName: ".t.NoticeChannel",
                label: Label.OPTIONAL,
              },
            ],
            oneofDecl: [{ name: "_note" }],
            nestedType: [
              {
                name: "CountsEntry",
                field: [
                  {
                    name: "key",
                    number: 1,
                    type: Type.STRING,
                    label: Label.OPTIONAL,
                  },
                  {
                    name: "value",
                    number: 2,
                    type: Type.INT32,
                    label: Label.OPTIONAL,
                  },
                ],
                options: { mapEntry: true },
              },
            ],
          },
        ],
      }),
    ],
  }),
);
const Event = registry.getMessage("t.Event")!;
const List = registry.getMessage("t.List")!;
const ListWithTotal = registry.getMessage("t.ListWithTotal")!;

// NoticeChannel's procedure values are lowercase, as a router's PR registers
// its own such enum; ElectionPhase keeps the bare name.
LOWERCASE_ENUMS.add("t.NoticeChannel");

const startsAt = new Date("2026-12-01T18:30:00.000Z");
const reminder = new Date("2026-11-30T18:30:00.000Z");

describe("toLegacy", () => {
  it("returns a Timestamp as a Date, an enum as its bare name, and a repeated or map field whole", () => {
    const message = create(Event, {
      title: "Kickoff",
      note: "bring a laptop",
      startsAt: timestampFromDate(startsAt),
      phase: 1,
      items: [{ id: "a" }, { id: "b" }],
      counts: { yes: 3, no: 1 },
      reminders: [timestampFromDate(reminder)],
      meta: { source: "web", tags: ["a", "b"] },
      channel: 1,
    });

    expect(toLegacy(Event, message)).toEqual({
      title: "Kickoff",
      note: "bring a laptop",
      startsAt,
      phase: "NOMINATING",
      items: [{ id: "a" }, { id: "b" }],
      counts: { yes: 3, no: 1 },
      reminders: [reminder],
      // A Struct is the JSON object it holds, not a message of `fields`.
      meta: { source: "web", tags: ["a", "b"] },
      // Registered as lowercase; `phase` above is not.
      channel: "posted",
    });
  });

  it("returns what is not set as null, and an empty list as an empty list", () => {
    expect(toLegacy(Event, create(Event, { title: "Kickoff" }))).toEqual({
      title: "Kickoff",
      note: null,
      startsAt: null,
      phase: null,
      items: [],
      counts: {},
      reminders: [],
      meta: null,
      channel: null,
    });
  });

  it("answers a list as the array a procedure returned, only when `rows` is the whole response", () => {
    const rows = [create(registry.getMessage("t.Item")!, { id: "a" })];
    expect(toLegacyResponse(List, create(List, { rows }))).toEqual([
      { id: "a" },
    ]);
    expect(toLegacyResponse(List, create(List, {}))).toEqual([]);
    // With another field beside it, the response is an object.
    expect(
      toLegacyResponse(
        ListWithTotal,
        create(ListWithTotal, { rows, total: 1 }),
      ),
    ).toEqual({ rows: [{ id: "a" }], total: 1 });
    // A nested message is never read this way.
    expect(toLegacy(List, create(List, { rows }))).toEqual({
      rows: [{ id: "a" }],
    });
  });

  it("maps a generated message: the contract's Whoami", () => {
    const named = create(WhoamiResponseSchema, {
      id: "u1",
      email: "ada@example.com",
      name: "Ada",
      role: Role.ADMIN,
    });
    expect(toLegacy(WhoamiResponseSchema, named)).toEqual({
      id: "u1",
      email: "ada@example.com",
      name: "Ada",
      role: "ADMIN",
    });
    const anonymous = create(WhoamiResponseSchema, {
      id: "u2",
      email: "b@example.com",
      role: Role.SUPER_ADMIN,
    });
    expect(toLegacy(WhoamiResponseSchema, anonymous)).toMatchObject({
      name: null,
      role: "SUPER_ADMIN",
    });
  });
});

describe("fromLegacy", () => {
  it("turns a Date into a Timestamp and a literal into its enum value, and skips null and unknown keys", () => {
    const init = fromLegacy(Event, {
      title: "Kickoff",
      note: null,
      startsAt,
      phase: "NOMINATING",
      items: [{ id: "a" }],
      counts: { yes: 3 },
      reminders: [reminder],
      meta: { before: { nested: [1, "two", null] } },
      channel: "failed",
      notAField: "ignored",
    });
    // What goes over the wire is the same event the response maps back to.
    expect(toLegacy(Event, create(Event, init as never))).toEqual({
      title: "Kickoff",
      note: null,
      startsAt,
      phase: "NOMINATING",
      items: [{ id: "a" }],
      counts: { yes: 3 },
      reminders: [reminder],
      meta: { before: { nested: [1, "two", null] } },
      channel: "failed",
    });
    // The literal is uppercased on the way in: it is NOTICE_CHANNEL_FAILED.
    expect((init as { channel: number }).channel).toBe(2);
  });

  it("takes no input as an empty message", () => {
    expect(fromLegacy(Event, undefined)).toEqual({});
  });

  it("refuses a literal the enum does not have as bad input", () => {
    try {
      fromLegacy(Event, { phase: "SOMEDAY" });
    } catch (error) {
      expect((error as TRPCError).code).toBe("BAD_REQUEST");
      return;
    }
    throw new Error("expected a TRPCError");
  });
});

describe("toTRPCError", () => {
  it.each([
    [Code.InvalidArgument, "BAD_REQUEST"],
    [Code.AlreadyExists, "CONFLICT"],
    [Code.Aborted, "CONFLICT"],
    [Code.PermissionDenied, "FORBIDDEN"],
    [Code.NotFound, "NOT_FOUND"],
    [Code.FailedPrecondition, "PRECONDITION_FAILED"],
    [Code.ResourceExhausted, "TOO_MANY_REQUESTS"],
    [Code.Unauthenticated, "UNAUTHORIZED"],
  ] as const)(
    "keeps the code and the message the service wrote for %s",
    (code, trpc) => {
      const error = toTRPCError(
        new ConnectError("Officer access required.", code),
      );
      expect(error.code).toBe(trpc);
      expect(error.message).toBe("Officer access required.");
    },
  );

  it("never passes on the message of a call that failed on the way", () => {
    // What fetch throws names the private host; connect-es writes Internal
    // errors of its own, and the service's Internal says nothing a caller needs.
    for (const cause of [
      new ConnectError("connect ECONNREFUSED 10.1.2.3:3001", Code.Unavailable),
      new ConnectError("ECONNREFUSED 10.1.2.3", Code.Unknown),
      new ConnectError("deadline 10.1.2.3", Code.DeadlineExceeded),
      new ConnectError("unsupported content type 10.1.2.3", Code.Internal),
    ]) {
      const error = toTRPCError(cause);
      expect(error).toBeInstanceOf(TRPCError);
      expect(error.message).not.toContain("10.1.2.3");
    }
    expect(toTRPCError(new ConnectError("x", Code.Unavailable)).code).toBe(
      "SERVICE_UNAVAILABLE",
    );
    // The service never answers Unknown: it is connect-es's word for a fetch
    // that failed, so the service was not reached.
    expect(toTRPCError(new ConnectError("x", Code.Unknown)).code).toBe(
      "SERVICE_UNAVAILABLE",
    );
    expect(toTRPCError(new ConnectError("x", Code.DeadlineExceeded)).code).toBe(
      "TIMEOUT",
    );
    expect(toTRPCError(new ConnectError("x", Code.Internal)).code).toBe(
      "INTERNAL_SERVER_ERROR",
    );
  });

  it("makes a conversion that threw an internal error with a message of its own", () => {
    const error = toTRPCError(new TypeError("date.getTime is not a function"));
    expect(error.code).toBe("INTERNAL_SERVER_ERROR");
    expect(error.message).toBe("Internal server error.");
    // fromLegacy on a wrong type is one such conversion.
    expect(() => fromLegacy(Event, { startsAt: "tomorrow" })).toThrow(
      TypeError,
    );
  });

  it("reads a refused internal secret as the service being unavailable, not as a signed-out member", () => {
    // sites/backend/internal/rpc: Mux.refuseOutsider.
    const error = toTRPCError(
      new ConnectError("Internal secret required.", Code.Unauthenticated),
    );
    expect(error.code).toBe("SERVICE_UNAVAILABLE");
    expect(error.message).toBe("SERVICE_UNAVAILABLE");
    expect(
      toTRPCError(new ConnectError("UNAUTHORIZED", Code.Unauthenticated)).code,
    ).toBe("UNAUTHORIZED");
  });

  it("returns a TRPCError as it is", () => {
    const own = new TRPCError({ code: "NOT_FOUND" });
    expect(toTRPCError(own)).toBe(own);
  });

  it("turns protovalidate's violations into the ZodError zod would have raised", () => {
    // The body connect-go writes for a violation (checked against its output).
    const invalid = new ConnectError("validation error", Code.InvalidArgument);
    (invalid.details as unknown[]).push({
      type: "buf.validate.Violations",
      value: new Uint8Array(),
      debug: {
        violations: [
          {
            field: { elements: [{ fieldName: "user_id" }] },
            message: "value is required",
          },
          {
            field: {
              elements: [{ fieldName: "tag_list", index: "2" }],
            },
            message: "value must be at most 24 characters",
          },
        ],
      },
    });

    const error = toTRPCError(invalid);
    expect(error.code).toBe("BAD_REQUEST");
    expect(error.cause).toBeInstanceOf(ZodError);
    expect((error.cause as ZodError).flatten().fieldErrors).toEqual({
      userId: ["value is required"],
      tagList: ["value must be at most 24 characters"],
    });
  });

  it("keeps an InvalidArgument with no violations a plain BAD_REQUEST", () => {
    const error = toTRPCError(
      new ConnectError("No such code.", Code.InvalidArgument),
    );
    expect(error.code).toBe("BAD_REQUEST");
    expect(error.cause).not.toBeInstanceOf(ZodError);
  });
});
