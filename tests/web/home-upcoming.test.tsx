import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  vi,
} from "bun:test";

import {
  EventService,
  type EventUpcomingSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/rpc";

mock.module("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));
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

const { HomeUpcoming } = await import("~/app/portal/(member)/home-upcoming");

const at = timestampFromDate(new Date(Date.now() + 3 * 24 * 60 * 60 * 1000));

type Row = MessageInitShape<typeof EventUpcomingSchema>;
const row = (id: string, fields: Row = {}): Row => ({
  id,
  title: `Event ${id}`,
  startsAt: at,
  pointsValue: 5,
  rsvpOpen: true,
  ...fields,
});

let events: Row[];
const rsvped = vi.fn();
const cancelled = vi.fn();
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

beforeEach(() => {
  rsvped.mockClear();
  cancelled.mockClear();
  events = [row("e1")];
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      upcoming: () => ({ events }),
      rsvp: ({ eventId }) => {
        rsvped(eventId);
        events = [row(eventId, { rsvpedAt: at })];
        return { eventId, rsvped: true, invited: false };
      },
      cancelRsvp: ({ eventId }) => {
        cancelled(eventId);
        events = [row(eventId)];
        return { eventId };
      },
      home: () => ({}),
    });
  }));
});
afterEach(cleanup);

const mount = () => render(<HomeUpcoming />, { wrapper });
const rows = async () =>
  within(await screen.findByRole("list", { name: "Upcoming events" }))
    .getAllByRole("listitem")
    .map((item) => within(item));

describe("the home's upcoming list", () => {
  it("gives each state its own button, or none", async () => {
    events = [
      row("open"),
      row("going", { rsvpedAt: at }),
      row("full", { full: true }),
      row("queued", { full: true, waitlistPosition: 2 }),
      row("closed", { full: true, rsvpOpen: false }),
    ];
    mount();

    const [open, going, full, queued, closed] = await rows();
    const label = (item: typeof open) =>
      item!.getByRole("button").getAttribute("aria-label");
    expect(label(open)).toBe("RSVP to Event open");
    // A label, so no one tap on the home gives up a seat.
    expect(going!.getByText("Going")).toBeTruthy();
    expect(going!.queryByRole("button")).toBeNull();
    expect(label(full)).toBe("Join waitlist for Event full");
    expect(label(queued)).toBe("Leave waitlist for Event queued");
    expect(queued!.getByText("Waitlist #2")).toBeTruthy();
    expect(closed!.queryByRole("button")).toBeNull();
    expect(closed!.getByText("Full")).toBeTruthy();
  });

  it("gives a listing a date, no RSVP, and lets its waitlist be left", async () => {
    const listing = {
      startsAt: timestampFromDate(new Date("2030-12-04T15:00:00.000Z")),
      reminder: true,
      rsvpOpen: false,
    };
    events = [
      row("fair", listing),
      row("queued", { ...listing, full: true, waitlistPosition: 2 }),
    ];
    mount();

    const [fair, queued] = await rows();
    expect(fair!.getByText("Wed, Dec 4, 2030")).toBeTruthy();
    expect(fair!.queryByRole("button")).toBeNull();
    expect(queued!.getByRole("button").getAttribute("aria-label")).toBe(
      "Leave waitlist for Event queued",
    );
  });

  it("shows five at most, leaves out what is open, and links to the rest", async () => {
    events = [
      row("now", { checkInOpen: true }),
      ...[1, 2, 3, 4, 5, 6].map((n) => row(`n${n}`)),
    ];
    mount();

    expect(await rows()).toHaveLength(5);
    expect(screen.queryByText("Event now")).toBeNull();
    expect(screen.queryByText("Event n6")).toBeNull();
    expect(
      screen.getByRole("link", { name: "All events" }).getAttribute("href"),
    ).toBe("/portal/events");
  });

  it("says so when all that is upcoming is open above the tabs", async () => {
    events = [row("now", { checkInOpen: true })];
    mount();

    expect(await screen.findByText("No upcoming events.")).toBeTruthy();
  });

  it("RSVPs, then says Going and offers the calendar when no invite went", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: "RSVP to Event e1" }),
    );
    expect(await screen.findByText("Going")).toBeTruthy();
    expect(rsvped).toHaveBeenCalledWith("e1");
    expect(screen.queryByRole("button")).toBeNull();
    expect(
      screen.getByRole("link", { name: /Add to Google Calendar/ }),
    ).toBeTruthy();
    expect(cancelled).not.toHaveBeenCalled();
  });

  it("leaves the waitlist from its own button", async () => {
    events = [row("e1", { full: true, waitlistPosition: 2 })];
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", {
        name: "Leave waitlist for Event e1",
      }),
    );
    expect(
      await screen.findByRole("button", { name: "RSVP to Event e1" }),
    ).toBeTruthy();
    expect(cancelled).toHaveBeenCalledWith("e1");
  });
});
