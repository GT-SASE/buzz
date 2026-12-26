import { describe, expect, it } from "bun:test";

import {
  groupEvents,
  isCheckInOpen,
  visibleEvents,
} from "../../sites/web/src/app/portal/(member)/admin/visible-events";

/** Still to come, and set to open two hours before it starts. */
const later = {
  archivedAt: null,
  isPast: false,
  checkInEnabled: true,
  notYetOpen: true,
};

const december = {
  ...later,
  id: "dec",
  title: "December GBM + exam destress",
  startsAt: new Date("2026-12-08T23:00:00.000Z"),
};

const orgFair = {
  ...later,
  id: "sep",
  title: "Fall Org Fair",
  startsAt: new Date("2026-09-01T15:00:00.000Z"),
};

const lastGbm = {
  ...later,
  id: "past",
  title: "April GBM",
  startsAt: new Date("2026-04-07T22:00:00.000Z"),
  isPast: true,
  checkInEnabled: false,
  notYetOpen: false,
};

const tonight = {
  ...later,
  id: "now",
  title: "Mock interviews",
  startsAt: new Date("2026-08-20T22:00:00.000Z"),
  notYetOpen: false,
};

const olderGbm = {
  ...lastGbm,
  id: "older",
  title: "January GBM",
  startsAt: new Date("2026-01-16T23:00:00.000Z"),
};

const titles = (events: { title: string }[]) => events.map((e) => e.title);

describe("visibleEvents", () => {
  it("puts the next open event first, not the furthest one", () => {
    const ranked = visibleEvents([december, orgFair], "Open");

    expect(titles(ranked)).toEqual([
      "Fall Org Fair",
      "December GBM + exam destress",
    ]);
  });

  it("keeps the newest past event at the top", () => {
    const ranked = visibleEvents([olderGbm, lastGbm], "Past");

    expect(titles(ranked)).toEqual(["April GBM", "January GBM"]);
  });

  it("leaves what is open now out of Upcoming, and in Open", () => {
    const events = [december, tonight, lastGbm];

    expect(titles(visibleEvents(events, "Upcoming"))).toEqual([
      "December GBM + exam destress",
    ]);
    expect(titles(visibleEvents(events, "Open"))).toEqual([
      "Mock interviews",
      "December GBM + exam destress",
    ]);
  });
});

describe("isCheckInOpen", () => {
  it("needs check-in on, its window begun, and an event not over or archived", () => {
    expect(isCheckInOpen(tonight)).toBe(true);
    for (const shut of [
      { checkInEnabled: false },
      { notYetOpen: true },
      { isPast: true },
      { archivedAt: new Date() },
    ]) {
      expect(isCheckInOpen({ ...tonight, ...shut })).toBe(false);
    }
  });
});

describe("groupEvents", () => {
  it("splits into open, ahead soonest first, and past latest first", () => {
    const groups = groupEvents([olderGbm, december, tonight, lastGbm, orgFair]);

    expect(titles(groups.open)).toEqual(["Mock interviews"]);
    expect(titles(groups.upcoming)).toEqual([
      "Fall Org Fair",
      "December GBM + exam destress",
    ]);
    expect(titles(groups.past)).toEqual(["April GBM", "January GBM"]);
  });
});
