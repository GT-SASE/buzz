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
import { fakeSiteContent } from "../helpers/site-content";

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
mock.module("~/data/chapter-events", () => ({
  getChapterEvents: async () => ({ upcoming, past }),
}));

fakeSiteContent();
const { default: EventsPage } = await import("~/app/(marketing)/events/page");
const { default: EventsMonthPage } =
  await import("~/app/(marketing)/events/month/[month]/page");
const { eventMonthPath, eventPagePath } =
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
    expect(note.textContent).toContain("Check another month above");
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

describe("Events page archive", () => {
  it("lists every past event by year, newest first, at #past", async () => {
    past = [
      event("December GBM", "2026-12-08T23:30:00Z", {
        description: "Exam destress.",
      }),
      event("Movie night", "2026-11-06T23:00:00Z", { location: null }),
      ...Array.from({ length: 5 }, (_, i) =>
        event(`Social ${5 - i}`, `2025-10-0${5 - i}T22:00:00Z`),
      ),
    ];
    const { container } = render(await EventsPage());

    const archive = within(container.querySelector<HTMLElement>("#past")!);
    expect(
      archive.getAllByRole("heading", { level: 3 }).map((h) => h.textContent),
    ).toEqual(["2026", "2025"]);
    expect(archive.getByText("2 events")).toBeTruthy();
    expect(archive.getByText("5 events")).toBeTruthy();
    expect(
      archive.getAllByRole("link").map((link) => link.getAttribute("href")),
    ).toEqual(past.map((item) => eventPagePath(item.id)));
    const first = archive.getAllByRole("listitem")[0]!;
    expect(first.textContent).toBe("Dec 8December GBMIC 209Exam destress.");
  });

  it("keeps the anchor when nothing has happened yet", async () => {
    const { container } = render(await EventsPage());

    expect(container.querySelector("#past")!.textContent).toContain(
      "No past events yet.",
    );
    expect(screen.getByText(/Dates go up here as soon as/)).toBeTruthy();
  });
});
