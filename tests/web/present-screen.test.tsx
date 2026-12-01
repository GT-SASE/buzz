import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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
  type EventServiceGetByIdResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/event-rpc";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: React.ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));

const { RotatingCheckInQr } =
  await import("~/app/portal/_components/rotating-check-in-qr");
const { PresentScreen } =
  await import("~/app/portal/(member)/admin/events/[id]/present/present-screen");

const at = (iso: string) => timestampFromDate(new Date(iso));

const presentCode = vi.fn((request: { id: string }) => {
  void request;
  return {
    code: "ABCD2345EFGH6789",
    windowEndsAt: Date.now() + 30_000,
    windowMs: 30_000,
    serverNow: Date.now(),
  };
});

type Detail = MessageInitShape<typeof EventServiceGetByIdResponseSchema>;
let detail: Detail;
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

const open = (more: Partial<Detail> = {}): Detail => ({
  event: {
    id: "e1",
    title: "Fall GBM",
    startsAt: at("2026-10-14T18:00:00Z"),
    pointsValue: 10,
    checkInEnabled: true,
  },
  roster: [
    {
      userId: "u1",
      email: "a@gatech.edu",
      checkedInAt: at("2026-10-14T18:01:00Z"),
    },
    {
      userId: "u2",
      email: "b@gatech.edu",
      checkedInAt: at("2026-10-14T18:02:00Z"),
    },
  ],
  rosterTotal: 2,
  ...more,
});

beforeEach(() => {
  presentCode.mockClear();
  detail = open();
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      getById: () => detail,
      presentCode: (request) => presentCode(request),
    });
  }));
});
afterEach(cleanup);

describe("the rotating check-in QR", () => {
  it("asks Go for the event's code, and prints it in groups for a member who cannot scan", async () => {
    render(<RotatingCheckInQr eventId="e1" showCode />, { wrapper });

    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(presentCode).toHaveBeenCalledTimes(1);
    expect(presentCode.mock.calls[0]?.[0]).toMatchObject({ id: "e1" });
    expect(screen.getByTestId("qr-timer")).toBeTruthy();
  });

  it("counts the window down on the server's clock, not the laptop's", async () => {
    // The laptop is a minute behind the server, so a window the server says ends
    // in 30 s ends at a time this clock has not reached for 90 s.
    presentCode.mockImplementation(() => {
      const serverNow = Date.now() + 60_000;
      return {
        code: "ABCD2345EFGH6789",
        windowEndsAt: serverNow + 30_000,
        windowMs: 30_000,
        serverNow,
      };
    });
    render(<RotatingCheckInQr eventId="e1" showCode />, { wrapper });

    const timer = await screen.findByTestId("qr-timer");
    await waitFor(() => {
      const ms = Number.parseInt(timer.style.transitionDuration, 10);
      expect(ms).toBeGreaterThan(29_000);
      expect(ms).toBeLessThanOrEqual(30_000);
    });
    expect(presentCode).toHaveBeenCalledTimes(1);
  });

  it("asks again just after the window ends, and shows the new code", async () => {
    presentCode.mockImplementationOnce(() => ({
      code: "AAAABBBBCCCCDDDD",
      windowEndsAt: Date.now() + 100,
      windowMs: 30_000,
      serverNow: Date.now(),
    }));
    render(<RotatingCheckInQr eventId="e1" showCode />, { wrapper });

    expect(await screen.findByText("AAAA BBBB CCCC DDDD")).toBeTruthy();
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(presentCode).toHaveBeenCalledTimes(2);
  });
});

describe("the projector view", () => {
  it("shows the title, how many checked in, and the QR while the door is open", async () => {
    render(<PresentScreen eventId="e1" />, { wrapper });

    expect(await screen.findByText("Fall GBM")).toBeTruthy();
    expect(screen.getByText("2 checked in")).toBeTruthy();
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(screen.getByText("Scan to check in")).toBeTruthy();
    expect(screen.queryByText("Check-in is closed.")).toBeNull();
  });

  it("shows no QR for an archived event, and says why", async () => {
    detail = open({
      event: {
        id: "e1",
        title: "Fall GBM",
        startsAt: at("2026-10-14T18:00:00Z"),
        checkInEnabled: true,
        archivedAt: at("2026-10-10T18:00:00Z"),
      },
    });
    render(<PresentScreen eventId="e1" />, { wrapper });

    expect(await screen.findByText("Check-in is closed.")).toBeTruthy();
    expect(
      screen.getByText(
        "This event is archived. This QR will not admit anyone.",
      ),
    ).toBeTruthy();
    expect(presentCode).not.toHaveBeenCalled();
  });

  it("says when check-in opens, from the time Go gives, for an event that has not opened yet", async () => {
    detail = open({
      notYetOpen: true,
      opensAt: at("2026-10-14T16:00:00Z"),
    });
    render(<PresentScreen eventId="e1" />, { wrapper });

    expect(await screen.findByText("Check-in opens soon.")).toBeTruthy();
    expect(document.body.textContent).toContain("The QR appears here at");
    expect(document.body.textContent).toContain("12:00 PM");
    expect(presentCode).not.toHaveBeenCalled();
  });

  it("says check-in closed on its own for a past event", async () => {
    detail = open({ isPast: true });
    render(<PresentScreen eventId="e1" />, { wrapper });

    expect(
      await screen.findByText(
        "Check-in closed automatically 24 hours after this event started.",
      ),
    ).toBeTruthy();
  });
});
