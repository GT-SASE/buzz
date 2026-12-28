import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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
  type EventServiceCancelRsvpResponseSchema,
  type EventServiceRsvpResponseSchema,
  type EventUpcomingSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/rpc";

const toastSuccess = vi.fn();
const toastError = vi.fn();
mock.module("sonner", () => ({
  toast: {
    success: (...args: unknown[]) => toastSuccess(...args),
    error: (...args: unknown[]) => toastError(...args),
  },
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
    <a href={href} data-next-link="" {...props}>
      {children}
    </a>
  ),
}));

const { UpcomingEvents } =
  await import("~/app/portal/(member)/events/upcoming-events");

const soon = timestampFromDate(new Date(Date.now() + 3 * 24 * 60 * 60 * 1000));

type Row = MessageInitShape<typeof EventUpcomingSchema>;

let events: Row[];
const rsvp = vi.fn(
  (request: {
    eventId: string;
  }): MessageInitShape<typeof EventServiceRsvpResponseSchema> => ({
    eventId: request.eventId,
    rsvped: true,
    invited: true,
  }),
);
const cancelRsvp = vi.fn(
  (request: {
    eventId: string;
  }): MessageInitShape<typeof EventServiceCancelRsvpResponseSchema> => ({
    eventId: request.eventId,
    uninvited: true,
  }),
);
const listed = vi.fn();
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

beforeEach(() => {
  toastSuccess.mockReset();
  toastError.mockReset();
  rsvp.mockClear();
  cancelRsvp.mockClear();
  listed.mockClear();
  events = [
    {
      id: "e1",
      title: "GBM 4",
      location: "Klaus 1443",
      startsAt: soon,
      pointsValue: 10,
      rsvpOpen: true,
    },
  ];
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      upcoming: () => {
        listed();
        return { events };
      },
      rsvp: (request) => rsvp(request),
      cancelRsvp: (request) => cancelRsvp(request),
      home: () => ({}),
    });
  }));
});
afterEach(cleanup);

const mount = () => render(<UpcomingEvents />, { wrapper });

describe("the member's upcoming events", () => {
  it("lists what Go says is open, with the place and the RSVP button", async () => {
    mount();
    expect(await screen.findByText("GBM 4")).toBeTruthy();
    expect(screen.getByText("Klaus 1443")).toBeTruthy();
    expect(screen.getByRole("button", { name: "RSVP" })).toBeTruthy();
  });

  it("offers no RSVP to a member who is already checked in", async () => {
    events = [{ ...events[0], attendedAt: soon, checkInOpen: true }];
    mount();
    expect(await screen.findByText("Checked in")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "RSVP" })).toBeNull();
  });

  it("gives a listing a date, no RSVP, and a cancel for one made before", async () => {
    const startsAt = timestampFromDate(new Date("2030-12-04T15:00:00.000Z"));
    const listing = { startsAt, reminder: true, rsvpOpen: false };
    events = [
      { id: "fair", title: "Career Fair", ...listing },
      { id: "expo", title: "Expo", ...listing, rsvpedAt: soon },
    ];
    mount();

    expect(await screen.findAllByText("Wed, Dec 4, 2030")).toHaveLength(2);
    expect(screen.queryByRole("button", { name: "RSVP" })).toBeNull();
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Cancel RSVP" })).toBeTruthy();
    expect(screen.queryByText("Check-in is closed.")).toBeNull();
  });

  it("says there is nothing yet for an empty list", async () => {
    events = [];
    mount();
    expect(await screen.findByText("No upcoming events")).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "Go to check-in" }).getAttribute("href"),
    ).toBe("/portal/check-in");
  });

  it("shows the badge for a seat, a place in line and a full event, from fields Go leaves unset", async () => {
    events = [
      {
        id: "going",
        title: "Seat held",
        startsAt: soon,
        rsvpedAt: soon,
        rsvpOpen: true,
        seatsLeft: 1,
        maxCheckIns: 5,
      },
      {
        id: "line",
        title: "Waiting",
        startsAt: soon,
        waitlistPosition: 2,
        full: true,
        rsvpOpen: true,
        seatsLeft: 0,
        maxCheckIns: 5,
      },
      {
        id: "full",
        title: "Sold out",
        startsAt: soon,
        full: true,
        rsvpOpen: true,
      },
    ];
    mount();
    expect(await screen.findByText("Seat held")).toBeTruthy();
    expect(screen.getByText("Going")).toBeTruthy();
    expect(screen.getByText("Waitlist #2")).toBeTruthy();
    expect(screen.getByText("Full")).toBeTruthy();
    expect(screen.getByText("Full. You are on the waitlist.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Leave waitlist" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Cancel RSVP" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Join waitlist" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "RSVP" })).toBeNull();
  });

  it("RSVPs, says a calendar invite went, and asks for the list again", async () => {
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "RSVP" }));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "RSVP saved. Calendar invite sent.",
      ),
    );
    expect(rsvp).toHaveBeenCalledWith(
      expect.objectContaining({ eventId: "e1" }),
    );
    await waitFor(() => expect(listed).toHaveBeenCalledTimes(2));
  });

  it("puts the event on the member's calendar links once they are going, with no reload", async () => {
    const user = userEvent.setup();
    rsvp.mockImplementationOnce((request) => {
      events = [{ ...events[0]!, rsvpedAt: soon }];
      return { eventId: request.eventId, rsvped: true, invited: false };
    });
    mount();
    await user.click(await screen.findByRole("button", { name: "RSVP" }));

    const file = await screen.findByRole("link", {
      name: /Add to Apple Calendar or Outlook \(\.ics\) for GBM 4/,
    });
    expect(file.getAttribute("href")).toBe("/events/e1/calendar.ics");
    expect(file.hasAttribute("download")).toBe(false);
    // A bare anchor: a Next Link would route to it and prefetch it.
    expect(file.hasAttribute("data-next-link")).toBe(false);
    const google = screen.getByRole("link", {
      name: /Add to Google Calendar for GBM 4/,
    });
    const href = new URL(google.getAttribute("href")!);
    expect(href.searchParams.get("text")).toBe("GBM 4");
    expect(href.searchParams.get("location")).toBe("Klaus 1443");
    // Not invited by email, so the toast sends the member to the links.
    expect(toastSuccess).toHaveBeenCalledWith(
      "RSVP saved. Add it to your calendar below.",
    );
  });

  it("offers no calendar links to a member who has not RSVPed or is on the waitlist", async () => {
    events = [
      { id: "open", title: "Open", startsAt: soon, rsvpOpen: true },
      {
        id: "line",
        title: "Waiting",
        startsAt: soon,
        full: true,
        rsvpOpen: true,
        waitlistPosition: 2,
        seatsLeft: 0,
        maxCheckIns: 5,
      },
    ];
    mount();
    await screen.findByText("Open");
    expect(screen.queryAllByRole("link", { name: /calendar|\.ics/i })).toEqual(
      [],
    );
  });

  it("reads a date-only listing as a whole day for Google", async () => {
    events = [
      {
        id: "fair",
        title: "Career Fair",
        startsAt: timestampFromDate(new Date("2026-12-04T15:00:00.000Z")),
        rsvpedAt: soon,
        rsvpOpen: true,
        pointsValue: 0,
        checkInEnabled: false,
        reminder: true,
      },
      {
        id: "gbm",
        title: "Timed",
        startsAt: timestampFromDate(new Date("2026-12-04T15:00:00.000Z")),
        rsvpedAt: soon,
        rsvpOpen: true,
        pointsValue: 10,
        checkInEnabled: true,
      },
    ];
    mount();
    const dates = async (title: string) =>
      new URL(
        (
          await screen.findByRole("link", {
            name: new RegExp(`Add to Google Calendar for ${title}`),
          })
        ).getAttribute("href")!,
      ).searchParams.get("dates");
    expect(await dates("Career Fair")).toBe("20261204/20261205");
    expect(await dates("Timed")).toBe("20261204T150000Z/20261204T163000Z");
  });

  it("keeps the member's place on the button through the RSVP, which then reads Cancel RSVP", async () => {
    const user = userEvent.setup();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => (release = resolve));
    rsvp.mockImplementationOnce(async (request) => {
      await gate;
      events = [{ ...events[0]!, rsvpedAt: soon }];
      return { eventId: request.eventId, rsvped: true, invited: true };
    });
    mount();
    const button = await screen.findByRole("button", { name: "RSVP" });
    button.focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("button", { name: "Saving..." });
    expect(document.activeElement).toBe(button);
    await user.keyboard("{Enter}");
    expect(rsvp).toHaveBeenCalledTimes(1);

    release();
    const cancel = await screen.findByRole("button", { name: "Cancel RSVP" });
    expect(document.activeElement).toBe(cancel);
  });

  it("tells a member who landed on the waitlist their number", async () => {
    const user = userEvent.setup();
    events = [
      {
        id: "e1",
        title: "GBM 4",
        startsAt: soon,
        full: true,
        rsvpOpen: true,
        seatsLeft: 0,
        maxCheckIns: 5,
      },
    ];
    rsvp.mockReturnValueOnce({
      eventId: "e1",
      waitlisted: true,
      waitlistPosition: 3,
    });
    mount();
    await user.click(
      await screen.findByRole("button", { name: "Join waitlist" }),
    );

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "You're on the waitlist, number 3. Open seats go in order.",
      ),
    );
  });

  it("cancels, and says the entry came off the calendar", async () => {
    const user = userEvent.setup();
    events = [
      {
        id: "e1",
        title: "GBM 4",
        startsAt: soon,
        rsvpedAt: soon,
        rsvpOpen: true,
      },
    ];
    mount();
    await user.click(
      await screen.findByRole("button", { name: "Cancel RSVP" }),
    );

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "RSVP cancelled and taken off your calendar.",
      ),
    );
  });

  it("shows the server's sentence when it refuses, without Connect's code prefix", async () => {
    const user = userEvent.setup();
    rsvp.mockImplementationOnce(() => {
      throw new ConnectError(
        "This event has already started.",
        Code.FailedPrecondition,
      );
    });
    mount();
    await user.click(await screen.findByRole("button", { name: "RSVP" }));

    await waitFor(() =>
      expect(toastError).toHaveBeenCalledWith(
        "This event has already started.",
      ),
    );
  });
});
