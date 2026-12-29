import { describe, expect, it } from "bun:test";

import {
  AUDIT_ACTIONS,
  POINTS_SOURCES,
} from "~/app/portal/(member)/admin/audit/actions";
import {
  actionLabels,
  actionNames,
  dateRange,
  describeChange,
  describeTarget,
  sourceLabels,
  sourceNames,
} from "../../sites/web/src/app/portal/(member)/admin/audit/audit-text";
import { formatEventTime } from "../../sites/web/src/app/portal/_lib/format";

// Read the way the column beside it is: the year shows only when it is not this one.
const at = (iso: string) => formatEventTime(iso);

describe("audit page vocabulary", () => {
  it("labels every action and every source, in the order the schema lists them", () => {
    expect(actionNames).toEqual([...AUDIT_ACTIONS]);
    expect(sourceNames).toEqual([...POINTS_SOURCES]);
    for (const name of actionNames) expect(actionLabels[name]).toBeTruthy();
    for (const name of sourceNames) expect(sourceLabels[name]).toBeTruthy();
  });
});

describe("describeChange", () => {
  it("says what moved for every action", () => {
    const cases: [(typeof AUDIT_ACTIONS)[number], object, object, string][] = [
      [
        "member.set_role",
        { role: "MEMBER" },
        { role: "ADMIN" },
        "Member to Officer",
      ],
      ["member.revoke_sessions", {}, { sessions: 2 }, "2 sessions ended"],
      [
        "member.set_graduation_year",
        { graduationYear: null },
        { graduationYear: 2028 },
        "unset to 2028",
      ],
      ["member.remove", {}, {}, "Personal data deleted"],
      [
        "committee.set_status",
        { status: "submitted", cycle: "fall-2026" },
        { status: "accepted", cycle: "fall-2026" },
        "submitted to accepted, fall-2026",
      ],
      [
        "event.manual_check_in",
        {},
        { event: "GBM 3", points: 10 },
        "GBM 3, +10 points",
      ],
      [
        "event.remove_check_in",
        { event: "GBM 3", points: 10 },
        {},
        "GBM 3, -10 points",
      ],
      [
        "event.create",
        {},
        { startsAt: "2026-11-24T23:00:00.000Z", points: 10 },
        `${at("2026-11-24T23:00:00.000Z")}, 10 points`,
      ],
      [
        "event.create_series",
        {},
        {
          startsAt: "2026-11-24T23:00:00.000Z",
          cadence: "weekly",
          occurrences: 8,
          lastStartsAt: "2027-01-12T23:00:00.000Z",
        },
        `8 weekly events from ${at("2026-11-24T23:00:00.000Z")} to ${at("2027-01-12T23:00:00.000Z")}`,
      ],
      [
        "event.update",
        { location: "Klaus 1116", seats: 40 },
        { location: "CULC 144", seats: 60 },
        "Location Klaus 1116 to CULC 144, seats 40 to 60",
      ],
      [
        "event.update_series",
        { title: "GBM" },
        { title: "Weekly GBM", occurrences: 6 },
        "Title GBM to Weekly GBM, 6 events",
      ],
      ["event.archive", {}, { archived: true }, "Archived"],
      [
        "event.archive_series",
        {},
        { archived: false, occurrences: 5 },
        "Restored, 5 events",
      ],
      ["event.set_check_in", {}, { checkInEnabled: true }, "Opened check-in"],
      ["event.revoke_codes", {}, {}, "Every outstanding code stopped working"],
      [
        "mentorship.award_points",
        { points: 12 },
        { points: 17 },
        "12 to 17 points",
      ],
      [
        "mentorship.award_group_points",
        {},
        { points: 3, members: 6 },
        "+3 points each to 6 members",
      ],
      [
        "kin_group.carry_forward",
        {},
        { from: "spring-2027", to: "fall-2027", created: 3, skipped: 1 },
        "spring-2027 to fall-2027, 3 new, 1 already there",
      ],
      [
        "election.create",
        {},
        {
          positions: 4,
          opensAt: "2027-03-01T14:00:00.000Z",
          closesAt: null,
          minCheckIns: 2,
        },
        `4 positions, opens ${at("2027-03-01T14:00:00.000Z")}, closes unset, 2+ check-ins`,
      ],
      [
        "election.configure",
        { opensAt: null, closesAt: null, minCheckIns: 1 },
        {
          opensAt: "2027-03-01T14:00:00.000Z",
          closesAt: "2027-03-05T14:00:00.000Z",
          minCheckIns: 3,
        },
        `opens unset, closes unset, 1+ check-ins to opens ${at("2027-03-01T14:00:00.000Z")}, closes ${at("2027-03-05T14:00:00.000Z")}, 3+ check-ins`,
      ],
      [
        "election.set_phase",
        { phase: "nominating" },
        { phase: "voting", scheduled: true, voters: 41 },
        "nominating to voting by schedule, 41 voters frozen",
      ],
      [
        "election.edit_positions",
        {},
        { added: "Treasurer" },
        "Added Treasurer",
      ],
      [
        "election.review_candidate",
        { status: "pending" },
        { status: "approved", candidate: "Ada" },
        "Ada: pending to approved",
      ],
      ["election.delete", {}, {}, "Deleted"],
      ["export.election_tally", {}, { rows: 9, truncated: false }, "9 rows"],
      ["board.remove_photo", { photo: true }, {}, "Headshot taken down"],
      ["page.create", {}, { slug: "faq-2" }, "/faq-2"],
      [
        "page.publish",
        { slug: "old" },
        { slug: "new", version: 3 },
        "v3, /old to /new",
      ],
      ["page.unpublish", { slug: "new" }, {}, "/new is a draft again"],
      ["page.restore", {}, { restoredFrom: 2, version: 5 }, "v2 as draft v5"],
      ["page.delete", { slug: "new" }, {}, "/new deleted"],
      [
        "page.upload_image",
        {},
        { width: 1600, height: 900, bytes: 120000 },
        "1600 x 900, 120000 bytes",
      ],
      ["site_content.update", { version: 1 }, { version: 2 }, "v2"],
      [
        "export.roster",
        {},
        { rows: 120, truncated: false, search: "ada" },
        '120 rows, search "ada"',
      ],
      [
        "export.attendance",
        {},
        { rows: 1, truncated: true },
        "1 row, cut off at the limit",
      ],
      ["export.committee", {}, { rows: 0, truncated: false }, "0 rows"],
      ["resume.download", {}, { fileName: "ada.pdf", bytes: 10 }, "ada.pdf"],
    ];

    for (const [action, before, after, expected] of cases) {
      expect(
        describeChange({
          action,
          before: before as Record<string, unknown>,
          after: after as Record<string, unknown>,
        }),
      ).toBe(expected);
    }
    // Every action is covered above.
    expect(cases.map(([action]) => action)).toEqual([...AUDIT_ACTIONS]);
  });

  it("says in words how the number of winners changed", () => {
    const said = (before: object, after: object) =>
      describeChange({
        action: "election.edit_positions",
        before: before as Record<string, unknown>,
        after: after as Record<string, unknown>,
      });
    const director = { renamed: "Events Director" };

    expect(said({ ...director, seats: 1 }, { ...director, seats: 3 })).toBe(
      "Events Director: 1 winner to 3 winners",
    );
    expect(
      said({ renamed: "Events", seats: 3 }, { ...director, seats: 1 }),
    ).toBe("Events to Events Director, 3 winners to 1 winner");
    expect(said({ renamed: "Events" }, director)).toBe(
      "Events to Events Director",
    );
    expect(said({}, { added: "Events Director", seats: 3 })).toBe(
      "Added Events Director, 3 winners",
    );
    expect(said({}, { added: "Treasurer", seats: 1 })).toBe("Added Treasurer");
  });

  it("names an edited field in words, not by the row's key", () => {
    expect(
      describeChange({
        action: "event.update",
        before: {
          pointsValue: 5,
          startsAt: "2026-11-24T23:00:00.000Z",
          location: null,
          seats: "no limit",
          description: null,
        },
        after: {
          pointsValue: 10,
          startsAt: "2026-11-25T23:00:00.000Z",
          location: "CULC 144",
          seats: 40,
          description: "changed",
        },
      }),
    ).toBe(
      `Points 5 to 10, start ${at("2026-11-24T23:00:00.000Z")} to ${at("2026-11-25T23:00:00.000Z")}, location none to CULC 144, seats no limit to 40, description`,
    );
    expect(
      describeChange({
        action: "event.create",
        before: null,
        after: {
          startsAt: "2026-11-24T23:00:00.000Z",
          points: 10,
          seats: "no limit",
        },
      }),
      // Older rows carry seats, which the line no longer says.
    ).toBe(`${at("2026-11-24T23:00:00.000Z")}, 10 points`);
  });

  it("does not throw on a row with no detail", () => {
    for (const action of AUDIT_ACTIONS) {
      expect(() =>
        describeChange({ action, before: null, after: null }),
      ).not.toThrow();
    }
  });
});

describe("describeTarget", () => {
  const row = {
    targetType: "member",
    targetName: null,
    targetEmail: null,
    targetLabel: null,
    targetId: null,
  };

  it("prefers the member as they are named today, then the label kept at the time", () => {
    expect(
      describeTarget({ ...row, targetName: "Ada", targetLabel: "old@x.edu" }),
    ).toBe("Ada");
    expect(
      describeTarget({ ...row, targetEmail: "ada@x.edu", targetLabel: "old" }),
    ).toBe("ada@x.edu");
    expect(describeTarget({ ...row, targetLabel: "gone@x.edu" })).toBe(
      "gone@x.edu",
    );
    expect(describeTarget({ ...row, targetId: "user-1" })).toBe("user-1");
  });

  it("names the roster", () => {
    expect(describeTarget({ ...row, targetType: "roster" })).toBe(
      "Whole roster",
    );
  });
});

describe("dateRange", () => {
  it("is empty when no date is picked", () => {
    expect(dateRange("", "")).toEqual({ from: undefined, to: undefined });
  });

  it("makes one picked day the whole of that day in Atlanta time", () => {
    const { from, to } = dateRange("2026-11-20", "2026-11-20");
    expect(from?.toISOString()).toBe("2026-11-20T05:00:00.000Z");
    expect(to?.toISOString()).toBe("2026-11-21T05:00:00.000Z");
  });

  it("follows the clock change instead of adding 24 hours", () => {
    const { from, to } = dateRange("2026-03-08", "2026-03-08");
    expect(from?.toISOString()).toBe("2026-03-08T05:00:00.000Z");
    expect(to?.toISOString()).toBe("2026-03-09T04:00:00.000Z");
  });

  it("takes either end alone", () => {
    expect(dateRange("2026-11-20", "").to).toBeUndefined();
    expect(dateRange("", "2026-11-20").from).toBeUndefined();
  });
});
