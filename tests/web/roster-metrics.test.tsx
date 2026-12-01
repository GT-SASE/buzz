import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { renderWithRpc } from "../helpers/rpc-render";

import { RosterMetrics } from "../../sites/web/src/app/portal/(member)/admin/members/roster-metrics";

type Metrics = {
  total: number;
  officers: number;
  withCheckIns: number;
  neverCheckedIn: number;
  activeLast30: number;
  activeThisYear: number;
  newLast30: number;
  totalPoints: number;
  averagePoints: number;
  tiers: { min: number; members: number }[];
};

const answer: { data: Metrics | null; sent: number[] } = {
  data: null,
  sent: [],
};

const FULL: Metrics = {
  total: 40,
  officers: 3,
  withCheckIns: 30,
  neverCheckedIn: 10,
  activeLast30: 12,
  activeThisYear: 22,
  newLast30: 5,
  totalPoints: 800,
  averagePoints: 20,
  tiers: [
    { min: 0, members: 18 },
    { min: 15, members: 8 },
    { min: 30, members: 6 },
    { min: 50, members: 4 },
    { min: 80, members: 2 },
    { min: 120, members: 1 },
    { min: 170, members: 1 },
    { min: 230, members: 0 },
  ],
};

/** Go answers the roster's figures; the card asks for them and reads them back. */
function renderMetrics() {
  return renderWithRpc(<RosterMetrics />, (router) => {
    router.service(MemberService, {
      metrics: (request) => {
        answer.sent = request.tiers;
        return {
          ...answer.data,
          since: {
            last30: timestampFromDate(new Date("2026-08-03T00:00:00.000Z")),
            schoolYear: timestampFromDate(new Date("2026-08-01T04:00:00.000Z")),
          },
        };
      },
    });
  });
}

afterEach(() => {
  cleanup();
  answer.data = null;
  answer.sent = [];
});

describe("RosterMetrics", () => {
  it("reports the roster in figures", async () => {
    answer.data = FULL;
    renderMetrics();

    expect(
      await screen.findByRole("heading", { name: "Roster at a glance" }),
    ).toBeTruthy();
    expect(await screen.findByText("40")).toBeTruthy();
    expect(screen.getByText("3 officers")).toBeTruthy();
    expect(screen.getByText("22")).toBeTruthy();
    expect(screen.getByText("55% of the roster")).toBeTruthy();
    expect(screen.getByText("12 in the last 30 days")).toBeTruthy();
    expect(screen.getByText("first check-in in the last 30 days")).toBeTruthy();
    // One decimal, so the figure does not change shape week to week.
    expect(screen.getByText("20.0")).toBeTruthy();
    expect(screen.getByText("10 never checked in")).toBeTruthy();
  });

  /** The floors are the contract between the card and the server's banding. */
  it("asks for the bands the tier table is built from", async () => {
    answer.data = FULL;
    renderMetrics();

    await screen.findByText("40");
    expect(answer.sent).toEqual([0, 15, 30, 50, 80, 120, 170, 230]);
  });

  it("names each band and gives its share of the roster", async () => {
    answer.data = FULL;
    renderMetrics();

    expect(await screen.findByText("Distinguished")).toBeTruthy();
    expect(screen.getByText("230+ pts")).toBeTruthy();
    // 18 of 40 in the bottom band, 0 of 40 in the top.
    expect(screen.getByText("45%")).toBeTruthy();
    expect(screen.getByText("0%")).toBeTruthy();
  });

  /**
   * Bands are matched on their floor, not on their position in the response.
   * A count under the wrong name reads as fact and is worse than a zero.
   */
  it("shows a band the server did not answer for as empty", async () => {
    answer.data = {
      ...FULL,
      tiers: [{ min: 0, members: 40 }],
    };
    renderMetrics();

    const distinguished = (await screen.findByText("Distinguished")).closest(
      "li",
    );
    expect(distinguished?.textContent).toContain("0");
    expect(distinguished?.textContent).not.toContain("40");
  });

  it("says nobody has signed in rather than showing four zeroes", async () => {
    answer.data = {
      ...FULL,
      total: 0,
      officers: 0,
      withCheckIns: 0,
      neverCheckedIn: 0,
      activeLast30: 0,
      activeThisYear: 0,
      newLast30: 0,
      totalPoints: 0,
      averagePoints: 0,
      tiers: FULL.tiers.map((band) => ({ ...band, members: 0 })),
    };
    renderMetrics();

    expect(await screen.findByText("Nobody has signed in yet.")).toBeTruthy();
    expect(screen.queryByText("Distinguished")).toBeNull();
  });
});
