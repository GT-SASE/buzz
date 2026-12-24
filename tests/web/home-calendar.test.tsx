import { cleanup, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, mock } from "bun:test";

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
// The photos are static imports, which only the Next build gives blur data.
mock.module("next/image", () => ({ default: () => null }));

let upcoming: PublicEvent[] = [];
let past: PublicEvent[] = [];
mock.module("~/data/chapter-events", () => ({
  getChapterEvents: async () => ({ upcoming, past }),
}));
mock.module("~/data/board", () => ({ getBoard: async () => [] }));

fakeSiteContent();
const { default: Home } = await import("~/app/(marketing)/page");
const { eventMonthPath, eventPagePath } =
  await import("~/app/portal/_lib/paths");

afterEach(cleanup);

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

const reminder = event("Career fair", "2026-12-20T05:00:00Z", {
  reminder: true,
});
// 9 pm on January 17 in Atlanta, already January 18 in UTC.
const serc = event("SERC", "2027-01-18T02:00:00Z");

const day = (table: HTMLElement, name: RegExp) =>
  within(table).getByRole("link", { name });

describe("Home page events", () => {
  it("marks a late event on its own day only", async () => {
    past = [];
    // 11 pm on January 19 in Atlanta, so it runs past midnight.
    upcoming = [event("Late social", "2027-01-20T04:00:00Z")];
    render(await Home());

    const table = screen.getByRole("table", { name: "January 2027" });
    expect(day(table, /January 19: Late social/)).toBeTruthy();
    expect(
      within(table).queryByRole("link", { name: /January 20:/ }),
    ).toBeNull();
  });

  it("shows the description on the ticket", async () => {
    past = [];
    upcoming = [
      event("Grocery run", "2027-01-23T20:00:00Z", {
        description: "Time to be confirmed.",
      }),
    ];
    render(await Home());

    expect(screen.getByText("Time to be confirmed.")).toBeTruthy();
  });

  it("shows the month of the next hosted event and marks its days", async () => {
    past = [event("Kickoff", "2027-01-05T23:00:00Z")];
    upcoming = [
      reminder,
      serc,
      event("Mock interviews", "2027-01-19T23:30:00Z"),
      event("Study hall", "2027-01-20T01:00:00Z"),
    ];
    const { container } = render(await Home());

    const table = screen.getByRole("table", { name: "January 2027" });
    expect(day(table, /^January 2027$/).getAttribute("href")).toBe(
      eventMonthPath("2027-01"),
    );
    expect(within(table).getAllByRole("columnheader")).toHaveLength(7);

    const one = day(table, /Sunday, January 17: SERC/);
    expect(one.getAttribute("href")).toBe(eventPagePath("SERC"));
    expect(one.getAttribute("data-tickets")).toBe("1");

    const two = day(table, /January 19: Mock interviews, Study hall/);
    expect(two.getAttribute("href")).toBe(eventMonthPath("2027-01"));
    expect(two.getAttribute("data-tickets")).toBe("2 3");

    // Already held: still marked, with no ticket to pair with.
    const held = day(table, /January 5: Kickoff/);
    expect(held.getAttribute("data-tickets")).toBeNull();

    expect(
      [...container.querySelectorAll("[data-ticket]")].map((ticket) =>
        ticket.getAttribute("href"),
      ),
    ).toEqual(["SERC", "Mock interviews", "Study hall"].map(eventPagePath));
    expect(container.textContent).not.toContain("Career fair");
  });

  it("says nothing else is scheduled when there is one event", async () => {
    past = [];
    upcoming = [serc];
    const { container } = render(await Home());

    expect(container.querySelectorAll("[data-ticket]")).toHaveLength(1);
    expect(screen.getByRole("table")).toBeTruthy();
    expect(screen.getByText(/Nothing else is scheduled yet/)).toBeTruthy();
    expect(screen.queryByText("Every event, past and upcoming")).toBeNull();
  });

  it("drops the calendar when only a reminder is coming", async () => {
    past = [];
    upcoming = [reminder];
    render(await Home());

    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getByText(/No events are scheduled right now/)).toBeTruthy();
  });
});
