import { cleanup, render, screen } from "@testing-library/react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "bun:test";

import { eventCalendarPath } from "~/app/portal/_lib/paths";
import { AddToCalendar } from "~/components/site/add-to-calendar";

afterEach(cleanup);

const event = {
  id: "11111111-1111-4111-8111-000000000001",
  title: "GBM 4",
  startsAt: new Date("2026-11-24T23:00:00.000Z"),
  location: "Student Center",
  description: "Bring a dish.",
};

const paramsOf = (href: string) => new URL(href).searchParams;

describe("Add to calendar", () => {
  it("offers a prefilled Google Calendar entry and the event's own .ics file", () => {
    render(<AddToCalendar event={event} />);

    const google = screen.getByRole("link", { name: /Add to Google Calendar/ });
    const url = new URL(google.getAttribute("href")!);
    expect(url.origin + url.pathname).toBe(
      "https://calendar.google.com/calendar/render",
    );
    expect(url.searchParams.get("text")).toBe("GBM 4");
    expect(url.searchParams.get("dates")).toBe(
      "20261124T230000Z/20261125T003000Z",
    );
    expect(google.getAttribute("target")).toBe("_blank");
    expect(google.getAttribute("rel")).toBe("noopener noreferrer");

    const file = screen.getByRole("link", {
      name: /Apple \/ Outlook \(\.ics\)/,
    });
    expect(file.getAttribute("href")).toBe(
      "/events/11111111-1111-4111-8111-000000000001/calendar.ics",
    );
    // A download, in this tab: not a page to route to or prefetch.
    expect(file.hasAttribute("download")).toBe(true);
    expect(file.hasAttribute("target")).toBe(false);
  });

  it("is a whole day for a date-only reminder", () => {
    render(
      <AddToCalendar
        event={{
          ...event,
          reminder: true,
          startsAt: new Date("2026-12-04T15:00:00.000Z"),
        }}
      />,
    );
    const google = screen.getByRole("link", { name: /Add to Google Calendar/ });
    expect(paramsOf(google.getAttribute("href")!).get("dates")).toBe(
      "20261204/20261205",
    );
  });

  it("names each link for its event, so a list of them reads as distinct links", () => {
    const other = { ...event, id: "other-id", title: "Resume Workshop" };
    render(
      <ul>
        <li>
          <AddToCalendar event={event} />
        </li>
        <li>
          <AddToCalendar event={other} />
        </li>
      </ul>,
    );
    const names = screen.getAllByRole("link").map((link) => link.textContent);
    expect(names).toEqual([
      "Add to Google Calendar for GBM 4 (opens in a new tab)",
      "Apple / Outlook (.ics) for GBM 4 (downloads a file)",
      "Add to Google Calendar for Resume Workshop (opens in a new tab)",
      "Apple / Outlook (.ics) for Resume Workshop (downloads a file)",
    ]);
    expect(new Set(names).size).toBe(names.length);
  });

  it("writes the same markup on the server, as a prerendered page does", () => {
    const html = renderToStaticMarkup(<AddToCalendar event={event} />);
    expect(html).toContain(
      'href="/events/11111111-1111-4111-8111-000000000001/calendar.ics"',
    );
    expect(html).toContain("download");
    expect(html).toContain("Add to Google Calendar");
  });
});

describe("an event's calendar path", () => {
  it("is the event page's address and calendar.ics, with the id escaped as one segment", () => {
    expect(eventCalendarPath("abc-123")).toBe("/events/abc-123/calendar.ics");
    expect(eventCalendarPath("a/b?c")).toBe("/events/a%2Fb%3Fc/calendar.ics");
  });
});
