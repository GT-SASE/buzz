import { describe, expect, it } from "bun:test";

import { currentCommitteeCycle } from "~/lib/committee-cycle";
import {
  listedSchoolYears,
  pastSchoolYears,
  previousSchoolYear,
  previousSemester,
  schoolYear,
  schoolYearDays,
  schoolYearsOfMonth,
  semester,
  semesterLabel,
} from "~/lib/terms";

describe("semester and school year", () => {
  it("rolls the school year over at midnight on July 25th, Atlanta time", () => {
    // Midnight Jul 25 is UTC-4 (EDT).
    expect(schoolYear(new Date("2026-07-25T03:59:00Z"))).toBe("2025-2026");
    expect(schoolYear(new Date("2026-07-25T04:00:00Z"))).toBe("2026-2027");
    // January 1st changes the semester, not the school year.
    expect(schoolYear(new Date("2027-01-01T04:59:00Z"))).toBe("2026-2027");
    expect(schoolYear(new Date("2027-01-01T05:00:00Z"))).toBe("2026-2027");
    expect(schoolYear(new Date("2027-03-01T12:00:00Z"))).toBe("2026-2027");
  });

  it("names a year's days, the one before it and a month's years", () => {
    expect(previousSchoolYear("2026-2027")).toBe("2025-2026");
    expect(schoolYearDays("2026-2027")).toEqual(["2026-07-25", "2027-07-25"]);
    expect(schoolYearsOfMonth("2027-07")).toEqual(["2026-2027", "2027-2028"]);
    expect(schoolYearsOfMonth("2027-06")).toEqual(["2026-2027"]);
    expect(schoolYearsOfMonth("2027-08")).toEqual(["2027-2028"]);
    expect(schoolYearsOfMonth("2026-12")).toEqual(["2026-2027"]);
    expect(schoolYearsOfMonth("2027-01")).toEqual(["2026-2027"]);
  });

  it("lists the years with something a day old, newest first", () => {
    const events = [
      "2024-10-05T22:00:00Z",
      "2027-07-25T03:00:00Z",
      "2027-07-25T04:00:00Z",
    ].map((iso) => ({ startsAt: new Date(iso) }));
    const years = (now: string) => pastSchoolYears(events, new Date(now));

    expect(years("2027-07-26T03:30:00Z")).toEqual(["2026-2027", "2024-2025"]);
    expect(years("2027-07-26T04:30:00Z")).toEqual([
      "2027-2028",
      "2026-2027",
      "2024-2025",
    ]);
  });

  it("is fall from July 25th and spring from January, summer included", () => {
    expect(semester(new Date("2026-11-23T12:00:00Z"))).toBe("fall-2026");
    expect(semester(new Date("2026-07-25T04:00:00Z"))).toBe("fall-2026");
    // 23:59 on December 31st in Atlanta is already January 1st in UTC.
    expect(semester(new Date("2027-01-01T04:59:00Z"))).toBe("fall-2026");
    expect(semester(new Date("2027-01-01T05:00:00Z"))).toBe("spring-2027");
    expect(semester(new Date("2027-06-15T12:00:00Z"))).toBe("spring-2027");
    expect(semester(new Date("2027-07-25T03:59:00Z"))).toBe("spring-2027");
  });

  it("walks back one semester and labels it", () => {
    expect(previousSemester("spring-2027")).toBe("fall-2026");
    expect(previousSemester("fall-2027")).toBe("spring-2027");
    expect(semesterLabel("fall-2026")).toBe("Fall 2026");
    expect(semesterLabel("spring-2027")).toBe("Spring 2027");
  });
});

describe("the school years /events lists", () => {
  // Noon on September 1, with September on the grid. Nothing from the evening
  // before is a day old.
  const now = new Date("2026-09-01T16:00:00Z");
  const event = (iso: string, reminder = false) => ({
    startsAt: new Date(iso),
    reminder,
  });
  const banquet = event("2026-04-20T23:00:00Z");
  const years = (...upcoming: ReturnType<typeof event>[]) =>
    listedSchoolYears(upcoming, [banquet, ...upcoming], "2026-09", now);
  const both = ["2026-2027", "2025-2026"];

  it("counts a new year's first event once it is over before the month", () => {
    // 6 pm on August 31.
    expect(years(event("2026-08-31T22:00:00Z"))).toEqual(both);
  });

  it("counts a date-only reminder late on the month's last day", () => {
    // Stored at 11:30 pm on August 31.
    expect(years(event("2026-09-01T03:30:00Z", true))).toEqual(both);
  });

  it("reads each event's own last day on a shared night", () => {
    // Both at 11:30 pm on August 31. The timed one runs into September.
    const jam = event("2026-09-01T03:30:00Z");
    const fair = event("2026-09-01T03:30:00Z", true);

    expect(years(jam)).toEqual(["2025-2026"]);
    expect(years(fair, jam)).toEqual(both);
  });

  it("names a year once when it also has a settled event", () => {
    const earlier = event("2026-08-28T22:00:00Z");
    const welcome = event("2026-08-31T22:00:00Z");

    expect(
      listedSchoolYears([welcome], [banquet, earlier, welcome], "2026-09", now),
    ).toEqual(both);
  });
});

describe("currentCommitteeCycle", () => {
  const fall = {
    id: "fall-2026",
    createdAt: new Date("2026-08-15T16:00:00.000Z"),
    closesAt: new Date("2026-09-10T04:00:00.000Z"),
  };
  // Opened on December 20 for spring: the id is spring even though the clock
  // still reads fall that day.
  const spring = {
    id: "spring-2027",
    createdAt: new Date("2026-12-20T17:00:00.000Z"),
    closesAt: new Date("2027-01-31T05:00:00.000Z"),
  };

  it("finds a spring cycle opened in December on both sides of January 1", () => {
    expect(
      currentCommitteeCycle([fall, spring], new Date("2026-12-21T17:00:00Z")),
    ).toBe(spring);
    expect(
      currentCommitteeCycle([fall, spring], new Date("2027-01-02T17:00:00Z")),
    ).toBe(spring);
  });

  it("prefers the newest cycle when two are open", () => {
    const lateFall = { ...fall, closesAt: new Date("2027-01-15T05:00:00Z") };
    expect(
      currentCommitteeCycle(
        [lateFall, spring],
        new Date("2026-12-21T17:00:00Z"),
      ),
    ).toBe(spring);
  });

  it("keeps a next semester's cycle that closed before the semester started", () => {
    const early = { ...spring, closesAt: new Date("2026-12-28T05:00:00Z") };
    expect(
      currentCommitteeCycle([fall, early], new Date("2026-12-29T17:00:00Z")),
    ).toBe(early);
  });

  it("falls back to this semester's closed cycle, then to none", () => {
    expect(
      currentCommitteeCycle([fall, spring], new Date("2026-10-01T12:00:00Z")),
    ).toBe(fall);
    expect(
      currentCommitteeCycle([fall], new Date("2027-02-01T12:00:00Z")),
    ).toBeNull();
  });
});
