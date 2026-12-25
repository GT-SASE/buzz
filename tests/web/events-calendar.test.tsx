import { cleanup, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  setSystemTime,
} from "bun:test";

import type { PublicEvent } from "../../sites/web/src/data/chapter-events";
import { schoolYear } from "../../sites/web/src/lib/terms";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));
// The calendar shares its ticket with the home page, whose photos need Next.
mock.module("next/image", () => ({ default: () => null }));

let upcoming: PublicEvent[] = [];
let past: PublicEvent[] = [];
/** Both lists, soonest first, as the year loader reads them. */
const all = () => [...past].reverse().concat(upcoming);
mock.module("~/data/chapter-events", () => ({
  getChapterEvents: async () => ({ upcoming, past }),
  getEventDays: async () => all(),
  getSchoolYearEvents: async (year: string) =>
    all().filter((e) => schoolYear(e.startsAt) === year),
}));
// What next/navigation throws: Next turns this error into the 404 response.
const NOT_FOUND = "NEXT_HTTP_ERROR_FALLBACK;404";
mock.module("next/navigation", () => ({
  notFound: () => {
    throw new Error(NOT_FOUND);
  },
}));

const { default: EventsPage } = await import("~/app/(marketing)/events/page");
const { default: EventsMonthPage } =
  await import("~/app/(marketing)/events/month/[month]/page");
const {
  default: EventsArchivePage,
  generateMetadata: archiveMetadata,
  generateStaticParams: archiveParams,
} = await import("~/app/(marketing)/events/archive/[year]/page");
const { eventArchivePath, eventMonthPath, eventPagePath } =
  await import("~/app/portal/_lib/paths");

beforeEach(() => {
  setSystemTime(new Date("2027-01-10T17:00:00Z"));
  upcoming = [];
  past = [];
});
afterEach(() => {
  cleanup();
  setSystemTime();
});

const event = (
  id: string,
  iso: string,
  over: Partial<PublicEvent> = {},
): PublicEvent => ({
  id,
  title: id,
  description: null,
  location: "IC 209",
  startsAt: new Date(iso),
  displayDate: "",
  reminder: false,
  modifiedAt: new Date(iso),
  ...over,
});

const month = async (key: string) =>
  render(await EventsMonthPage({ params: Promise.resolve({ month: key }) }));

/** The phone month's day links, with what each one jumps to. */
const dayLinks = (container: HTMLElement) =>
  [...container.querySelectorAll('a[href^="#"]')].map((link) => ({
    name: link.querySelector(".sr-only")!.textContent,
    target: container.querySelector(
      `[id="${link.getAttribute("href")!.slice(1)}"]`,
    ),
  }));

const ticketTitles = (target: Element | null) =>
  [...(target?.querySelectorAll("h3") ?? [])].map((h) => h.textContent);

describe("Events calendar", () => {
  it("gives every event of a busy month a ticket its day can jump to", async () => {
    upcoming = [
      event("SERC", "2027-01-17T20:00:00Z"),
      event("Office hours", "2027-01-19T22:00:00Z"),
      event("Mock interviews", "2027-01-19T23:30:00Z"),
      event("Grocery run", "2027-01-23T20:00:00Z"),
      event("GBM", "2027-01-27T23:30:00Z"),
      event("Study hall", "2027-01-28T23:00:00Z"),
    ];
    const { container } = await month("2027-01");

    const links = dayLinks(container);
    expect(links.map((link) => link.name)).toEqual([
      "Sunday, January 17: SERC",
      "Tuesday, January 19: Office hours, Mock interviews",
      "Saturday, January 23: Grocery run",
      "Wednesday, January 27: GBM",
      "Thursday, January 28: Study hall",
    ]);
    expect(links.map((link) => ticketTitles(link.target))).toEqual([
      ["SERC"],
      ["Office hours", "Mock interviews"],
      ["Grocery run"],
      ["GBM"],
      ["Study hall"],
    ]);

    const [full, small] = screen.getAllByRole("table", {
      name: "Events in January 2027",
    });
    for (const table of [full!, small!]) {
      expect(within(table).getAllByRole("columnheader")).toHaveLength(7);
    }
    expect(
      within(full!)
        .getAllByRole("link")
        .map((link) => link.getAttribute("href")),
    ).toEqual(upcoming.map((item) => eventPagePath(item.id)));
  });

  it("says All day for a reminder and follows an event past midnight", async () => {
    upcoming = [
      event("Career fair", "2027-01-21T05:00:00Z", {
        reminder: true,
        location: "McCamish",
      }),
      // 11 pm on January 29 in Atlanta.
      event("Late social", "2027-01-30T04:00:00Z", { location: null }),
    ];
    const { container } = await month("2027-01");

    const [full] = screen.getAllByRole("table");
    const printed = within(full!)
      .getAllByRole("link")
      .map((link) => link.textContent);
    expect(printed).toEqual([
      "Career fairAll day",
      "Late social11:00 PM, runs past midnight",
      "Late socialUntil 12:30 AM",
    ]);

    const tickets = dayLinks(container).map(
      (link) => link.target!.querySelector("a")!.textContent,
    );
    expect(tickets[0]).toContain("All day, McCamish");
    expect(tickets[1]).toContain("11:00 PM, runs past midnight");
    expect(tickets[2]).toContain("Saturday, January 30");
    expect(tickets[2]).toContain("Until 12:30 AM");
  });

  it("says when a month is empty", async () => {
    upcoming = [event("SERC", "2027-02-17T20:00:00Z")];
    const { container } = await month("2027-01");

    const note = screen.getByRole("note");
    expect(note.textContent).toContain("Nothing scheduled in January 2027.");
    expect(
      within(note)
        .getByRole("link", { name: "See past events" })
        .getAttribute("href"),
    ).toBe("/events#past");
    expect(dayLinks(container)).toEqual([]);
    expect(container.querySelector('[id^="day-"]')).toBeNull();
    expect(screen.getByText("All times Eastern (ET)")).toBeTruthy();
  });

  it("names the neighbouring months in full and leads back to this one", async () => {
    past = [event("Kickoff", "2026-12-05T23:00:00Z")];
    upcoming = [event("Banquet", "2027-03-05T23:00:00Z")];
    await month("2027-02");

    expect(
      screen
        .getByRole("link", { name: "Previous month, January 2027" })
        .getAttribute("href"),
    ).toBe(eventMonthPath("2027-01"));
    expect(
      screen
        .getByRole("link", { name: "Next month, March 2027" })
        .getAttribute("href"),
    ).toBe(eventMonthPath("2027-03"));
    expect(
      screen
        .getByRole("link", { name: "Jump to January 2027" })
        .getAttribute("href"),
    ).toBe(eventMonthPath("2027-01"));
  });

  it("marks today in both months", async () => {
    upcoming = [event("SERC", "2027-01-17T20:00:00Z")];
    const { container } = await month("2027-01");

    const today = [...container.querySelectorAll('td[aria-current="date"]')];
    expect(today).toHaveLength(2);
    for (const cell of today) expect(cell.textContent).toContain("today");
  });
});

/** The /events page's past section, and what its rows and year links say. */
async function pastSection() {
  const { container } = render(await EventsPage());
  const section = container.querySelector<HTMLElement>("#past")!;
  const scope = within(section);
  const rows = scope.queryAllByRole("heading", { level: 4 });
  const nav = scope.queryByRole("navigation", { name: "Earlier school years" });
  return {
    section,
    years: scope
      .queryAllByRole("heading", { level: 3 })
      .map((h) => h.textContent),
    titles: rows.map((row) => row.textContent),
    hrefs: rows.map((row) => row.querySelector("a")!.getAttribute("href")),
    earlier: nav
      ? within(nav)
          .getAllByRole("link")
          .map((link) => [link.textContent, link.getAttribute("href")])
      : [],
  };
}

const earlierLinks = (...years: string[]) =>
  years.map((year) => [year, eventArchivePath(year)]);

describe("Events page past events", () => {
  it("lists this school year's, newest first, and links the older years", async () => {
    past = [
      event("December GBM", "2026-12-08T23:30:00Z", {
        description: "Exam destress.",
      }),
      event("Movie night", "2026-11-06T23:00:00Z", { location: null }),
      event("Old social", "2025-10-05T22:00:00Z"),
      event("Older social", "2024-10-05T22:00:00Z"),
    ];
    const view = await pastSection();

    expect(view.years).toEqual(["2026-2027"]);
    expect(within(view.section).getByText("2 events")).toBeTruthy();
    expect(view.titles).toEqual(["December GBM", "Movie night"]);
    expect(view.hrefs).toEqual(
      ["December GBM", "Movie night"].map(eventPagePath),
    );
    expect(view.earlier).toEqual(earlierLinks("2025-2026", "2024-2025"));
    expect(view.section.textContent).toContain(
      "Dec 8December GBMIC 209Exam destress.",
    );
  });

  it("shows last year's until this school year has one behind it", async () => {
    // Noon on July 25, the first day of 2027-2028. Neither the 11 pm send-off
    // the night before nor today's welcome is a day old yet.
    setSystemTime(new Date("2027-07-25T16:00:00Z"));
    upcoming = [
      event("Send-off", "2027-07-25T03:00:00Z"),
      event("Welcome", "2027-07-25T22:00:00Z"),
    ];
    past = [
      event("Banquet", "2027-04-20T23:00:00Z"),
      event("Old social", "2025-10-05T22:00:00Z"),
    ];
    const before = await pastSection();
    expect(before.years).toEqual(["2026-2027"]);
    expect(before.titles).toEqual(["Banquet"]);
    expect(before.earlier).toEqual(earlierLinks("2025-2026"));
    cleanup();

    // Two days on, both have happened, each in its own school year.
    setSystemTime(new Date("2027-07-27T16:00:00Z"));
    past = [...[...upcoming].reverse(), ...past];
    upcoming = [];
    const after = await pastSection();
    expect(after.years).toEqual(["2027-2028"]);
    expect(after.titles).toEqual(["Welcome"]);
    expect(after.earlier).toEqual(earlierLinks("2026-2027", "2025-2026"));
  });

  it("keeps one school year together across January 1", async () => {
    past = [
      // 12:30 am and 11:30 pm Atlanta time, either side of the new year.
      event("After midnight", "2027-01-01T05:30:00Z"),
      event("New Year's Eve", "2027-01-01T04:30:00Z"),
    ];
    const view = await pastSection();

    expect(view.years).toEqual(["2026-2027"]);
    expect(
      [...view.section.querySelectorAll("time")].map((t) => t.textContent),
    ).toEqual(["Jan 1", "Dec 31"]);
    expect(view.earlier).toEqual([]);
  });

  it("takes last month's final night as soon as the month turns", async () => {
    // Noon on February 1. Neither is a day old, and February's grid shows only
    // the one that runs past midnight into it.
    setSystemTime(new Date("2027-02-01T17:00:00Z"));
    upcoming = [
      event("Dinner", "2027-01-31T23:00:00Z"),
      event("Late jam", "2027-02-01T04:30:00Z"),
    ];
    const view = await pastSection();

    expect(view.titles).toEqual(["Dinner"]);
  });

  it("turns to a new school year for its first event just the same", async () => {
    // Noon on September 1. The year's first event was the evening before.
    setSystemTime(new Date("2026-09-01T16:00:00Z"));
    upcoming = [event("Welcome", "2026-08-31T22:00:00Z")];
    past = [event("Banquet", "2026-04-20T23:00:00Z")];
    const view = await pastSection();

    expect(view.years).toEqual(["2026-2027"]);
    expect(view.titles).toEqual(["Welcome"]);
    expect(view.earlier).toEqual(earlierLinks("2025-2026"));
  });

  it("keeps the anchor when nothing has happened yet", async () => {
    const view = await pastSection();

    expect(view.section.textContent).toContain("No past events yet.");
    expect(screen.getByText(/Nothing scheduled in/)).toBeTruthy();
  });
});

describe("The month /events opens on", () => {
  const monthHeading = (container: HTMLElement) =>
    container.querySelector('nav[aria-label="Month"] h2')!.textContent;

  it("is the next event's once this month has none left", async () => {
    past = [event("Kickoff", "2027-01-05T23:00:00Z")];
    upcoming = [
      event("Banquet", "2027-03-05T23:00:00Z"),
      event("Social", "2027-04-09T23:00:00Z"),
    ];
    const { container } = render(await EventsPage());

    expect(monthHeading(container)).toBe("March 2027");
    expect(container.querySelector('[aria-current="date"]')).toBeNull();
    for (const [name, month] of [
      ["Previous month, February 2027", "2027-02"],
      ["Next month, April 2027", "2027-04"],
      ["Jump to January 2027", "2027-01"],
    ] as const) {
      expect(screen.getByRole("link", { name }).getAttribute("href")).toBe(
        eventMonthPath(month),
      );
    }
  });

  it("is this one while it has an event left, with today marked", async () => {
    upcoming = [
      event("SERC", "2027-01-17T20:00:00Z"),
      event("Banquet", "2027-03-05T23:00:00Z"),
    ];
    const { container } = render(await EventsPage());

    expect(monthHeading(container)).toBe("January 2027");
    expect(container.querySelectorAll('td[aria-current="date"]')).toHaveLength(
      2,
    );
  });

  it("is this one when nothing at all is coming", async () => {
    past = [event("Kickoff", "2026-11-05T23:00:00Z")];
    const { container } = render(await EventsPage());

    expect(monthHeading(container)).toBe("January 2027");
    expect(
      screen
        .getByRole("link", { name: "Previous month, December 2026" })
        .getAttribute("href"),
    ).toBe(eventMonthPath("2026-12"));
  });
});

describe("A month from a past year", () => {
  it("shows both school years that July has days in", async () => {
    past = [
      event("Welcome", "2025-07-28T22:00:00Z"),
      event("Summer social", "2025-07-10T22:00:00Z"),
    ];
    await month("2025-07");

    const [full] = screen.getAllByRole("table");
    expect(
      within(full!)
        .getAllByRole("link")
        .map((link) => link.getAttribute("href")),
    ).toEqual(["Summer social", "Welcome"].map(eventPagePath));
  });

  it("is a 404 outside the months with events", async () => {
    past = [event("Kickoff", "2026-11-05T23:00:00Z")];
    await expect(month("2026-10")).rejects.toThrow(NOT_FOUND);
    await expect(month("2027-02")).rejects.toThrow(NOT_FOUND);
  });
});

const archive = (year: string) => ({ params: Promise.resolve({ year }) });

describe("Past school year page", () => {
  beforeEach(() => {
    upcoming = [event("Banquet", "2027-03-05T23:00:00Z")];
    past = [
      event("GBM", "2025-11-06T23:00:00Z"),
      event("Welcome", "2025-09-01T22:00:00Z"),
      event("Older social", "2023-10-05T22:00:00Z"),
    ];
  });

  it("lists that year's events, newest first", async () => {
    render(await EventsArchivePage(archive("2025-2026")));

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "2025-2026 events",
    );
    expect(
      screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
    ).toEqual(["GBM", "Welcome"]);
    expect(screen.getByText("2 past events.")).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "All events" }).getAttribute("href"),
    ).toBe("/events#past");
  });

  it("names the year in its metadata and builds the years with events", async () => {
    const metadata = await archiveMetadata(archive("2025-2026"));
    expect(metadata.title).toEqual({
      absolute: "2025-2026 events | SASE at Georgia Tech",
    });
    expect(metadata.alternates?.canonical).toEndWith(
      "/events/archive/2025-2026",
    );
    expect(await archiveParams()).toEqual([
      { year: "2025-2026" },
      { year: "2023-2024" },
    ]);
  });

  it("is a 404 for a year that is empty, unfinished or not a year", async () => {
    // 2024-2025 is a gap, 2026-2027 has only an event still to come.
    for (const year of ["2024-2025", "2026-2027", "2025-2027", "2025", "x"]) {
      await expect(EventsArchivePage(archive(year))).rejects.toThrow(NOT_FOUND);
      expect(await archiveMetadata(archive(year))).toEqual({});
    }
  });
});
