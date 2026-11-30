import { describe, expect, it } from "bun:test";

import {
  addLocalDays,
  occurrenceStarts,
  shiftLike,
} from "../../packages/api/src/series";

/**
 * The same table as sites/backend/internal/series/series_test.go. The Go service
 * makes the dates of a recurring event too, so a series made by one backend has
 * the dates the other would have made. A change to the date arithmetic fails
 * here and there together, never in one place.
 */
const iso = (date: Date) => date.toISOString();
const d = (value: string) => new Date(value);

const FIRST_EVENING = "2026-10-28T23:00:00.000Z";

const STARTS: [string, "weekly" | "biweekly", number | string, string[]][] = [
  [
    FIRST_EVENING,
    "weekly",
    4,
    [
      "2026-10-28T23:00:00.000Z",
      "2026-11-05T00:00:00.000Z",
      "2026-11-12T00:00:00.000Z",
      "2026-11-19T00:00:00.000Z",
    ],
  ],
  [
    FIRST_EVENING,
    "biweekly",
    3,
    [
      "2026-10-28T23:00:00.000Z",
      "2026-11-12T00:00:00.000Z",
      "2026-11-26T00:00:00.000Z",
    ],
  ],
  // 7:30 pm EST, the clocks go forward on 14 Mar 2027.
  [
    "2027-03-04T00:30:00.000Z",
    "weekly",
    4,
    [
      "2027-03-04T00:30:00.000Z",
      "2027-03-11T00:30:00.000Z",
      "2027-03-17T23:30:00.000Z",
      "2027-03-24T23:30:00.000Z",
    ],
  ],
  // 2:30 am on 14 Mar 2027 does not exist.
  [
    "2027-03-07T07:30:00.000Z",
    "weekly",
    3,
    [
      "2027-03-07T07:30:00.000Z",
      "2027-03-14T06:30:00.000Z",
      "2027-03-21T06:30:00.000Z",
    ],
  ],
  // 1:30 am on 1 Nov 2026 happens twice.
  [
    "2026-10-25T05:30:00.000Z",
    "weekly",
    3,
    [
      "2026-10-25T05:30:00.000Z",
      "2026-11-01T05:30:00.000Z",
      "2026-11-08T06:30:00.000Z",
    ],
  ],
  // The first keeps its millisecond; a derived start has none.
  [
    "2026-11-29T18:00:00.456Z",
    "weekly",
    3,
    [
      "2026-11-29T18:00:00.456Z",
      "2026-12-06T18:00:00.000Z",
      "2026-12-13T18:00:00.000Z",
    ],
  ],
  [
    "2026-12-24T01:00:00.000Z",
    "weekly",
    3,
    [
      "2026-12-24T01:00:00.000Z",
      "2026-12-31T01:00:00.000Z",
      "2027-01-07T01:00:00.000Z",
    ],
  ],
  [
    FIRST_EVENING,
    "weekly",
    "2026-11-18T23:00:00.000Z",
    [
      "2026-10-28T23:00:00.000Z",
      "2026-11-05T00:00:00.000Z",
      "2026-11-12T00:00:00.000Z",
    ],
  ],
  [
    FIRST_EVENING,
    "weekly",
    "2026-11-19T01:00:00.000Z",
    [
      "2026-10-28T23:00:00.000Z",
      "2026-11-05T00:00:00.000Z",
      "2026-11-12T00:00:00.000Z",
      "2026-11-19T00:00:00.000Z",
    ],
  ],
  [
    "2026-11-04T04:30:00.000Z",
    "biweekly",
    3,
    [
      "2026-11-04T04:30:00.000Z",
      "2026-11-18T04:30:00.000Z",
      "2026-12-02T04:30:00.000Z",
    ],
  ],
];

const ADD_DAYS: [string, number, string][] = [
  ["2026-11-04T04:30:00.000Z", 7, "2026-11-11T04:30:00.000Z"],
  ["2026-11-04T04:30:00.000Z", -7, "2026-10-28T03:30:00.000Z"],
  ["2027-03-07T07:30:00.000Z", 7, "2027-03-14T06:30:00.000Z"],
  ["2026-10-25T05:30:00.000Z", 7, "2026-11-01T05:30:00.000Z"],
  ["2026-12-31T04:59:59.999Z", 1, "2027-01-01T04:59:59.000Z"],
];

const SHIFT: [string, string, string, string][] = [
  [
    "2026-11-12T00:00:00.000Z",
    "2026-10-28T23:00:00.000Z",
    "2026-10-29T22:30:00.000Z",
    "2026-11-12T23:30:00.000Z",
  ],
  [
    "2027-03-14T11:00:00.000Z",
    "2027-03-07T12:00:00.000Z",
    "2027-03-07T07:30:00.000Z",
    "2027-03-14T06:30:00.000Z",
  ],
  [
    "2026-11-08T05:00:00.000Z",
    "2026-11-01T12:00:00.000Z",
    "2026-11-01T06:30:00.000Z",
    "2026-11-08T06:30:00.000Z",
  ],
  [
    "2026-11-12T00:00:00.000Z",
    "2026-10-29T22:30:00.000Z",
    "2026-10-28T23:00:00.000Z",
    "2026-11-11T00:00:00.000Z",
  ],
  [
    "2026-03-04T00:00:00.000Z",
    "2026-01-31T17:00:00.000Z",
    "2026-02-01T17:00:00.000Z",
    "2026-03-04T17:00:00.000Z",
  ],
  [
    "2026-11-29T18:00:00.456Z",
    "2026-11-29T18:00:00.000Z",
    "2026-11-29T20:00:00.000Z",
    "2026-11-29T20:00:00.000Z",
  ],
];

describe("recurring event vectors shared with Go", () => {
  it("are the start times the TypeScript makes", () => {
    for (const [first, cadence, limit, want] of STARTS) {
      const got = occurrenceStarts(
        d(first),
        cadence,
        typeof limit === "number" ? { count: limit } : { until: d(limit) },
      );
      expect(got.map(iso)).toEqual(want);
    }
  });

  it("are the days the TypeScript adds", () => {
    for (const [from, days, want] of ADD_DAYS) {
      expect(iso(addLocalDays(d(from), days))).toBe(want);
    }
  });

  it("are the shifts the TypeScript makes", () => {
    for (const [target, before, after, want] of SHIFT) {
      expect(iso(shiftLike(d(target), d(before), d(after)))).toBe(want);
    }
  });
});
