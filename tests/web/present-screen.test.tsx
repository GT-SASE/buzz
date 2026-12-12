import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { act, cleanup, render, screen } from "@testing-library/react";
import { notifyManager } from "@tanstack/react-query";
import {
  afterAll,
  afterEach,
  beforeAll,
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
import { rpcWrapper } from "../helpers/rpc";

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

const getById = vi.fn((request: { id: string; limit?: number }) => {
  void request;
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
  getById.mockClear();
  detail = open();
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      getById: (request) => {
        getById(request);
        return detail;
      },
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
  });

  it("does not ask again on a timer: the code is static", async () => {
    render(<RotatingCheckInQr eventId="e1" showCode />, { wrapper });

    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(presentCode).toHaveBeenCalledTimes(1);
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

describe("the projector's poll", () => {
  const POLL_MS = 10_000;

  // See the roster test in event-attendance.test.tsx: Bun's fake clock is one
  // synchronous step, and React Query's zero-delay hand-off to the screen is
  // moved onto a microtask so a run of awaits settles it.
  beforeAll(() => {
    notifyManager.setScheduler((notify) => queueMicrotask(notify));
  });
  afterAll(() => {
    notifyManager.setScheduler((notify) => setTimeout(notify, 0));
  });
  const tick = (ms: number) =>
    act(async () => {
      vi.advanceTimersByTime(ms);
      for (let turn = 0; turn < 50; turn++) await Promise.resolve();
    });
  afterEach(() => {
    vi.useRealTimers();
  });

  // 150 check-ins, of which the answer carries the newest one: the screen
  // cannot have counted them from the rows.
  const crowd = (checkedIn: number) =>
    open({
      roster: [
        {
          userId: "u1",
          email: "a@gatech.edu",
          checkedInAt: at("2026-10-14T18:01:00Z"),
        },
      ],
      rosterTotal: checkedIn,
    });

  it("asks for one door-list row, the fewest the contract allows, and shows the count of every check-in", async () => {
    detail = crowd(150);
    render(<PresentScreen eventId="e1" />, { wrapper });

    expect(await screen.findByText("150 checked in")).toBeTruthy();
    expect(getById).toHaveBeenCalledTimes(1);
    expect(getById.mock.calls[0]?.[0]).toMatchObject({ id: "e1", limit: 1 });
  });

  it("keeps asking for that one row on every poll, and the count follows the door", async () => {
    detail = crowd(150);
    vi.useFakeTimers();
    render(<PresentScreen eventId="e1" />, { wrapper });
    await tick(0);
    expect(document.body.textContent).toContain("150 checked in");

    detail = crowd(151);
    await tick(POLL_MS - 1);
    expect(getById).toHaveBeenCalledTimes(1);
    await tick(1);
    expect(getById).toHaveBeenCalledTimes(2);
    expect(document.body.textContent).toContain("151 checked in");

    await tick(POLL_MS);
    expect(getById).toHaveBeenCalledTimes(3);
    expect(getById.mock.calls.map(([request]) => request.limit)).toEqual([
      1, 1, 1,
    ]);
  });
});
