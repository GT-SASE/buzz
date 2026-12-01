import { fromJson, type JsonObject } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { callUnaryMethod } from "@connectrpc/connect-query";
import { describe, expect, it, mock } from "bun:test";

import { ViolationsSchema } from "../../packages/contract/src/gen/buf/validate/validate_pb";
import { AnnouncementService } from "../../packages/contract/src/gen/buzz/v1/announcement_pb";
import {
  AuditServiceActorsResponseSchema,
  AuditServiceLedgerResponseSchema,
  AuditServiceLogResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/audit_pb";
import {
  ChapterServiceOverviewResponseSchema,
  ChapterServiceTurnoutResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/chapter_pb";
import {
  MemberServiceByIdResponseSchema,
  MemberServiceLeaderboardResponseSchema,
  MemberServiceListResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { ResumeServiceMineResponseSchema } from "../../packages/contract/src/gen/buzz/v1/resume_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";

mock.module("next/navigation", () => ({
  notFound: () => {
    throw new Error("NEXT_NOT_FOUND");
  },
}));

const {
  errorText,
  isNotFound,
  violations: violationMessages,
} = await import("../../sites/web/src/rpc/errors");
const {
  chapterOverview,
  leaderboardData,
  memberDetail,
  resumeView,
  roleName,
  roleValue,
  roster,
  turnout,
} = await import("../../sites/web/src/rpc/shapes-a");
const { actors, ledgerPage, logPage } =
  await import("../../sites/web/src/app/portal/(member)/admin/audit/rows");
const { orNotFound } =
  await import("../../sites/web/src/app/portal/_lib/missing");

// What Go answers is protobuf JSON, so each answer here is parsed from it, as the
// transport parses a response: an unset field is absent, an enum is its name, an
// instant is RFC 3339.

describe("roles", () => {
  it("is the name the portal has always used, and back", () => {
    expect(roleName(Role.MEMBER)).toBe("MEMBER");
    expect(roleName(Role.ADMIN)).toBe("ADMIN");
    expect(roleName(Role.SUPER_ADMIN)).toBe("SUPER_ADMIN");
    for (const role of ["MEMBER", "ADMIN", "SUPER_ADMIN"] as const) {
      expect(roleName(roleValue(role))).toBe(role);
    }
  });

  it("reads the unspecified role as the least access", () => {
    expect(roleName(Role.UNSPECIFIED)).toBe("MEMBER");
  });
});

describe("the roster", () => {
  it("gives each member a role name, a Date and a null for what is not set", () => {
    const message = fromJson(MemberServiceListResponseSchema, {
      total: 2,
      members: [
        {
          id: "m1",
          name: "Ada",
          email: "ada@gatech.edu",
          role: "ROLE_SUPER_ADMIN",
          totalPoints: 30,
          totalEvents: 3,
          lastCheckInAt: "2026-11-01T16:00:00Z",
        },
        { id: "m2", email: "bo@gatech.edu", role: "ROLE_MEMBER" },
      ],
    });

    const { members, total } = roster(message);

    expect(total).toBe(2);
    expect(members[0]).toEqual({
      id: "m1",
      name: "Ada",
      email: "ada@gatech.edu",
      role: "SUPER_ADMIN",
      totalPoints: 30,
      totalEvents: 3,
      lastCheckInAt: new Date("2026-11-01T16:00:00Z"),
    });
    expect(members[1]).toMatchObject({
      name: null,
      role: "MEMBER",
      totalPoints: 0,
      lastCheckInAt: null,
    });
  });
});

describe("a member's card", () => {
  it("has no resume, no first check-in and no location when Go sends none", () => {
    const detail = memberDetail(
      fromJson(MemberServiceByIdResponseSchema, {
        member: { id: "m1", email: "ada@gatech.edu", role: "ROLE_ADMIN" },
        history: [
          {
            eventId: "e1",
            title: "GBM",
            startsAt: "2026-03-12T22:30:00Z",
            pointsEarned: 10,
            method: "manual",
            checkedInAt: "2026-03-13T01:00:00Z",
          },
        ],
      }),
    );

    expect(detail.member).toEqual({
      id: "m1",
      name: null,
      email: "ada@gatech.edu",
      role: "ADMIN",
      image: null,
    });
    expect(detail.memberSince).toBeNull();
    expect(detail.resume).toBeNull();
    expect(detail.history).toEqual([
      {
        eventId: "e1",
        title: "GBM",
        startsAt: new Date("2026-03-12T22:30:00Z"),
        location: null,
        pointsEarned: 10,
        method: "manual",
        checkedInAt: new Date("2026-03-13T01:00:00Z"),
      },
    ]);
  });

  it("carries the resume as a Date when there is one", () => {
    const detail = memberDetail(
      fromJson(MemberServiceByIdResponseSchema, {
        member: { id: "m1", email: "a@b.c" },
        memberSince: "2025-09-01T00:00:00Z",
        resume: {
          fileName: "ada.pdf",
          byteSize: 2048,
          uploadedAt: "2026-11-01T16:00:00Z",
        },
      }),
    );

    expect(detail.memberSince).toEqual(new Date("2025-09-01T00:00:00Z"));
    expect(detail.resume).toEqual({
      fileName: "ada.pdf",
      byteSize: 2048,
      uploadedAt: new Date("2026-11-01T16:00:00Z"),
    });
  });
});

describe("the caller's resume", () => {
  it("is null when they have none", () => {
    const { resume } = fromJson(ResumeServiceMineResponseSchema, {});
    expect(resumeView(resume)).toBeNull();
  });
});

describe("the leaderboard", () => {
  it("keeps a hidden name null and the caller's own standing null when off the board", () => {
    const board = leaderboardData(
      fromJson(MemberServiceLeaderboardResponseSchema, {
        top: [
          { rank: 1, name: "Ada", totalPoints: 40, totalEvents: 4 },
          { rank: 1, anonymous: true, totalPoints: 40, totalEvents: 4 },
          { rank: 3, name: "Bo", totalPoints: 10, isYou: true },
        ],
      }),
    );

    expect(board.top.map((row) => row.name)).toEqual(["Ada", null, "Bo"]);
    expect(board.top[1]?.anonymous).toBe(true);
    expect(board.top[2]?.isYou).toBe(true);
    expect(board.you).toBeNull();
  });

  it("carries the caller's standing when they rank lower", () => {
    const board = leaderboardData(
      fromJson(MemberServiceLeaderboardResponseSchema, {
        you: { rank: 31, totalPoints: 5, totalEvents: 1 },
      }),
    );
    expect(board).toEqual({
      top: [],
      you: { rank: 31, totalPoints: 5, totalEvents: 1 },
    });
  });
});

describe("the chapter's figures", () => {
  it("fills a count Go left out with zero", () => {
    const overview = chapterOverview(
      fromJson(ChapterServiceOverviewResponseSchema, {
        members: { total: 40 },
        events: { total: 5, averageAttendance: 22.5 },
      }),
    );
    expect(overview).toEqual({
      members: { total: 40, withCheckIns: 0 },
      checkIns: { total: 0, last30Days: 0 },
      events: { total: 5, past: 0, upcoming: 0, averageAttendance: 22.5 },
    });
  });

  it("turns each event's start into a Date", () => {
    const view = turnout(
      fromJson(ChapterServiceTurnoutResponseSchema, {
        events: [
          {
            id: "e1",
            title: "GBM",
            startsAt: "2026-03-12T22:30:00Z",
            checkIns: 41,
            firstTimers: 9,
            returning: 32,
          },
        ],
        upcoming: [
          { id: "e2", title: "April", startsAt: "2026-04-09T22:30:00Z" },
        ],
      }),
    );
    expect(view.events[0]?.startsAt).toEqual(new Date("2026-03-12T22:30:00Z"));
    expect(view.upcoming).toEqual([
      {
        id: "e2",
        title: "April",
        startsAt: new Date("2026-04-09T22:30:00Z"),
        rsvps: 0,
      },
    ]);
  });
});

describe("the audit page's rows", () => {
  it("reads a log row's JSON diff, and a missing name or diff as null", () => {
    const { rows, total } = logPage(
      fromJson(AuditServiceLogResponseSchema, {
        total: 2,
        rows: [
          {
            id: "a1",
            at: "2026-11-20T15:30:00Z",
            action: "member.set_role",
            actorId: "boss",
            actorName: "Bea",
            targetType: "member",
            targetName: "Ada",
            before: { role: "MEMBER" },
            after: { role: "ADMIN" },
          },
          {
            id: "a2",
            at: "2026-11-20T15:31:00Z",
            action: "export.roster",
            actorId: "gone",
            targetType: "roster",
            after: { rows: 40, truncated: false },
          },
        ],
      }),
    );

    expect(total).toBe(2);
    expect(rows[0]).toMatchObject({
      at: new Date("2026-11-20T15:30:00Z"),
      action: "member.set_role",
      actorName: "Bea",
      actorEmail: null,
      targetId: null,
      before: { role: "MEMBER" },
      after: { role: "ADMIN" },
    });
    expect(rows[1]).toMatchObject({
      actorName: null,
      targetName: null,
      before: null,
      after: { rows: 40, truncated: false },
    });
  });

  it("refuses an action or a source the page has no label for", () => {
    const row = {
      id: "a1",
      at: "2026-11-20T15:30:00Z",
      actorId: "boss",
      targetType: "member",
    };
    expect(() =>
      logPage(
        fromJson(AuditServiceLogResponseSchema, {
          rows: [{ ...row, action: "member.teleport" }],
        }),
      ),
    ).toThrow('Unknown audit action "member.teleport".');
    expect(() =>
      ledgerPage(
        fromJson(AuditServiceLedgerResponseSchema, {
          rows: [
            {
              id: "l1",
              at: row.at,
              userId: "m1",
              email: "a@b.c",
              source: "bribe",
            },
          ],
        }),
      ),
    ).toThrow('Unknown points source "bribe".');
  });

  it("reads a ledger row's signed points and the one who gave them", () => {
    const { rows, net } = ledgerPage(
      fromJson(AuditServiceLedgerResponseSchema, {
        total: 1,
        net: -4,
        rows: [
          {
            id: "l2",
            at: "2026-11-20T15:30:00Z",
            delta: -4,
            reason: "Check-in removed",
            source: "check_in_removed",
            userId: "m2",
            email: "bo@gatech.edu",
            actorName: "Bea",
          },
        ],
      }),
    );
    expect(net).toBe(-4);
    expect(rows[0]).toMatchObject({
      delta: -4,
      source: "check_in_removed",
      name: null,
      eventId: null,
      actorName: "Bea",
      actorEmail: null,
    });
  });

  it("lists the officers by whatever name is known", () => {
    expect(
      actors(
        fromJson(AuditServiceActorsResponseSchema, {
          actors: [
            { id: "boss", name: "Bea", email: "bea@gatech.edu" },
            { id: "off", email: "off@gatech.edu" },
            { id: "x" },
          ],
        }),
      ),
    ).toEqual([
      { id: "boss", name: "Bea", email: "bea@gatech.edu" },
      { id: "off", name: null, email: "off@gatech.edu" },
      { id: "x", name: null, email: null },
    ]);
  });
});

/** A call to Go that is refused the way Go refuses it, read back as the page reads it. */
async function failure(error: ConnectError) {
  const transport = createRouterTransport(({ service }) => {
    service(AnnouncementService, {
      set: () => {
        throw error;
      },
    });
  });
  return callUnaryMethod(transport, AnnouncementService.method.set, {
    enabled: true,
    message: "x",
  }).then(
    () => {
      throw new Error("the call should have failed");
    },
    (caught: unknown) => caught,
  );
}

describe("the sentence a member reads for a failed call", () => {
  const violations = (...items: JsonObject[]) =>
    new ConnectError("validation error", Code.InvalidArgument, undefined, [
      {
        desc: ViolationsSchema,
        value: fromJson(ViolationsSchema, { violations: items }),
      },
    ]);

  it("is the message Go wrote, not the code in brackets", async () => {
    const caught = await failure(
      new ConnectError("Officer access required.", Code.PermissionDenied),
    );
    expect(errorText(caught)).toBe("Officer access required.");
  });

  it("is the first violation Go wrote, and violations lists them all in order", async () => {
    const caught = await failure(
      violations(
        {
          field: { elements: [{ fieldName: "link_label" }] },
          message: "Keep the link label to 40 characters or fewer.",
        },
        { message: "Give the link both a label and an address, or neither." },
      ),
    );
    expect(errorText(caught)).toBe(
      "Keep the link label to 40 characters or fewer.",
    );
    expect(violationMessages(caught)).toEqual([
      "Keep the link label to 40 characters or fewer.",
      "Give the link both a label and an address, or neither.",
    ]);
    expect(
      violationMessages(await failure(new ConnectError("no", Code.NotFound))),
    ).toEqual([]);
  });

  it("is the first violation when every one names a field", async () => {
    const caught = await failure(
      violations({
        field: { elements: [{ fieldName: "message" }] },
        message: "Enter a message.",
      }),
    );
    expect(errorText(caught)).toBe("Enter a message.");
  });

  it("is the text of an error that is not a Connect error", () => {
    expect(errorText(new Error("Network down"))).toBe("Network down");
  });

  it("knows a missing member by its code", async () => {
    expect(
      isNotFound(
        await failure(new ConnectError("No such member.", Code.NotFound)),
      ),
    ).toBe(true);
    expect(
      isNotFound(await failure(new ConnectError("no", Code.PermissionDenied))),
    ).toBe(false);
  });
});

describe("orNotFound", () => {
  it("sends a Connect NotFound to the portal's 404, as it did a tRPC one", async () => {
    await expect(
      orNotFound(
        Promise.reject(new ConnectError("No such member.", Code.NotFound)),
      ),
    ).rejects.toThrow("NEXT_NOT_FOUND");
    await expect(
      orNotFound(
        Promise.reject(Object.assign(new Error("x"), { code: "NOT_FOUND" })),
      ),
    ).rejects.toThrow("NEXT_NOT_FOUND");
  });

  it("lets any other failure through", async () => {
    const refused = new ConnectError(
      "Officer access required.",
      Code.PermissionDenied,
    );
    await expect(orNotFound(Promise.reject(refused))).rejects.toBe(refused);
  });
});
