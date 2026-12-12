import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { notifyManager, onlineManager } from "@tanstack/react-query";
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
import { checkInQrKey, checkInQrUrl } from "~/app/portal/_lib/check-in-qr";
import { site } from "~/data/site";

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

const codeAnswer = () => ({ code: "ABCD2345EFGH6789" });

const presentCode = vi.fn((request: { id: string }) => {
  void request;
  return codeAnswer();
});

const getById = vi.fn((request: { id: string; limit?: number }) => {
  void request;
});
// What Go answers `getById` with when it is down.
let detailDown = false;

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
  detailDown = false;
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      getById: (request) => {
        getById(request);
        if (detailDown) {
          throw new ConnectError("Backend unavailable.", Code.Unavailable);
        }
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

  it("draws a new QR when an officer revokes the code, though the first one came with the page", async () => {
    let current = "ABCD2345EFGH6789";
    const served = rpcWrapper(({ service }) => {
      service(EventService, { presentCode: () => ({ code: current }) });
    });
    // What the page's server render hands over: the QR for the code it sent.
    served.queryClient.setQueryData(
      checkInQrKey(checkInQrUrl(site.url, current)),
      "<svg>from the server</svg>",
    );
    render(<RotatingCheckInQr eventId="e1" showCode />, {
      wrapper: served.wrapper,
    });
    const src = () =>
      decodeURIComponent(
        screen.getByAltText("Check-in QR code").getAttribute("src") ?? "",
      );

    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(src()).toContain("from the server");

    // The revoke handler's refresh: ask for the code again.
    current = "WXYZ6789ABCD2345";
    act(() => {
      void served.queryClient.invalidateQueries();
    });

    expect(await screen.findByText("WXYZ 6789 ABCD 2345")).toBeTruthy();
    await waitFor(() => expect(src()).not.toContain("from the server"));
    expect(src()).toContain("<svg");
  });

  it("does not ask again on a timer: the code is static", async () => {
    render(<RotatingCheckInQr eventId="e1" showCode />, { wrapper });

    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(presentCode).toHaveBeenCalledTimes(1);
  });
});

/** A call the test finishes by hand, so a state can be looked at while it lasts. */
const hold = () => {
  const { promise, resolve } = Promise.withResolvers<void>();
  return { released: promise, release: resolve };
};

describe("a check-in code that is slow or cannot be loaded", () => {
  const unavailable = () =>
    new ConnectError("Backend unavailable.", Code.Unavailable);

  // The test transport has no back-off between tries, so no clock is needed:
  // the third call waits on `hold` for as long as the test wants to look.
  const mountWith = (
    answer: (call: number) => Promise<ReturnType<typeof codeAnswer>>,
  ) => {
    let calls = 0;
    const served = rpcWrapper(({ service }) => {
      service(EventService, { presentCode: () => answer(++calls) });
    });
    render(<RotatingCheckInQr eventId="e1" showCode />, {
      wrapper: served.wrapper,
    });
    return { calls: () => calls, queryClient: served.queryClient };
  };

  it("labels the placeholder while the code loads, so it is not a silent grey square", async () => {
    const slow = hold();
    mountWith(async () => {
      await slow.released;
      return codeAnswer();
    });

    const placeholder = within(screen.getByRole("status")).getByLabelText(
      "Loading the check-in code",
    );
    expect(placeholder.getAttribute("data-slot")).toBe("skeleton");

    slow.release();
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("says it cannot load after three failed tries, keeps trying, and shows the QR when the code arrives", async () => {
    const slow = hold();
    const view = mountWith(async (call) => {
      if (call <= 3) throw unavailable();
      await slow.released;
      return codeAnswer();
    });

    // The one region the placeholder sat in: a status that arrives with its
    // text already inside is often not read out, one whose text changes is.
    const region = screen.getByRole("status");
    const notice = await screen.findByText(
      "Could not load the check-in code. Retrying…",
    );
    expect(screen.getByRole("status")).toBe(region);
    expect(region.contains(notice)).toBe(true);
    expect(
      within(region).queryByLabelText("Loading the check-in code"),
    ).toBeNull();
    expect(screen.queryByText("ABCD 2345 EFGH 6789")).toBeNull();

    slow.release();
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(view.calls()).toBe(4);
    expect(screen.queryByRole("status")).toBeNull();
    expect(await screen.findByAltText("Check-in QR code")).toBeTruthy();
  });

  it("does not raise the alarm for one or two dropped tries", async () => {
    const slow = hold();
    const view = mountWith(async (call) => {
      if (call <= 2) throw unavailable();
      await slow.released;
      return codeAnswer();
    });

    await waitFor(() => expect(view.calls()).toBe(3));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(
      within(screen.getByRole("status")).getByLabelText(
        "Loading the check-in code",
      ),
    ).toBeTruthy();
    expect(document.body.textContent).not.toContain("Could not load");

    slow.release();
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
  });

  describe("with the browser offline", () => {
    afterEach(() => {
      onlineManager.setOnline(true);
    });

    it("says there is no connection, in the same region, instead of loading forever, and loads the code when the connection returns", async () => {
      onlineManager.setOnline(false);
      const view = mountWith(async () => codeAnswer());

      // React Query does not make the first try offline, so no try has failed.
      const region = screen.getByRole("status");
      const notice = await screen.findByText("No connection. Retrying…");
      expect(screen.getByRole("status")).toBe(region);
      expect(region.contains(notice)).toBe(true);
      expect(view.calls()).toBe(0);

      act(() => {
        onlineManager.setOnline(true);
      });
      expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();
      expect(view.calls()).toBe(1);
      expect(screen.queryByRole("status")).toBeNull();
    });

    it("keeps the code on screen when the connection drops after it loaded", async () => {
      const view = mountWith(async () => codeAnswer());
      expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();

      onlineManager.setOnline(false);
      act(() => {
        void view.queryClient.invalidateQueries();
      });
      await new Promise((resolve) => setTimeout(resolve, 50));

      expect(screen.getByText("ABCD 2345 EFGH 6789")).toBeTruthy();
      expect(screen.queryByText("No connection. Retrying…")).toBeNull();
      expect(screen.queryByRole("status")).toBeNull();
    });
  });

  it("keeps the code on screen when a later refresh fails: it stays valid until an officer revokes it", async () => {
    const slow = hold();
    let refreshing = false;
    let refreshCalls = 0;
    const view = mountWith(async () => {
      if (!refreshing) return codeAnswer();
      if (++refreshCalls <= 3) throw unavailable();
      await slow.released;
      return codeAnswer();
    });
    expect(await screen.findByText("ABCD 2345 EFGH 6789")).toBeTruthy();

    // The refresh the page asks for on focus, or after a revoke: three tries
    // fail, and the fourth is still out when the screen is looked at.
    refreshing = true;
    act(() => {
      void view.queryClient.invalidateQueries();
    });
    await waitFor(() => expect(refreshCalls).toBe(4));
    await new Promise((resolve) => setTimeout(resolve, 50));

    expect(screen.getByText("ABCD 2345 EFGH 6789")).toBeTruthy();
    expect(screen.queryByRole("status")).toBeNull();
    slow.release();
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

  describe("once the door is shut", () => {
    const SHUT_POLL_MS = 60_000;
    const shutDoors: [string, Partial<Detail>][] = [
      [
        "an archived event",
        {
          event: {
            id: "e1",
            title: "Fall GBM",
            startsAt: at("2026-10-14T18:00:00Z"),
            checkInEnabled: true,
            archivedAt: at("2026-10-10T18:00:00Z"),
          },
        },
      ],
      [
        "an event with check-in switched off",
        {
          event: {
            id: "e1",
            title: "Fall GBM",
            startsAt: at("2026-10-14T18:00:00Z"),
            checkInEnabled: false,
          },
        },
      ],
      ["a past event", { isPast: true }],
    ];

    it.each(shutDoors)(
      "asks once a minute, not every ten seconds, for %s",
      async (_name, more) => {
        detail = open(more);
        vi.useFakeTimers();
        render(<PresentScreen eventId="e1" />, { wrapper });
        await tick(0);
        expect(document.body.textContent).toContain("Check-in is closed.");
        expect(getById).toHaveBeenCalledTimes(1);

        await tick(SHUT_POLL_MS - 1);
        expect(getById).toHaveBeenCalledTimes(1);
        await tick(1);
        expect(getById).toHaveBeenCalledTimes(2);
        await tick(SHUT_POLL_MS);
        expect(getById).toHaveBeenCalledTimes(3);
        expect(presentCode).not.toHaveBeenCalled();
      },
    );

    it("shows the QR within a minute of an officer reopening the door from another device, then asks every ten seconds again", async () => {
      detail = open({ isPast: true });
      vi.useFakeTimers();
      render(<PresentScreen eventId="e1" />, { wrapper });
      await tick(0);
      expect(document.body.textContent).toContain("Check-in is closed.");

      detail = open();
      await tick(SHUT_POLL_MS);
      expect(getById).toHaveBeenCalledTimes(2);
      await tick(0);
      expect(document.body.textContent).not.toContain("Check-in is closed.");
      expect(document.body.textContent).toContain("ABCD 2345 EFGH 6789");

      await tick(POLL_MS);
      expect(getById).toHaveBeenCalledTimes(3);
    });

    it("keeps asking every ten seconds before the door opens, so the QR is up when it does", async () => {
      detail = open({
        notYetOpen: true,
        opensAt: at("2026-10-14T16:00:00Z"),
      });
      vi.useFakeTimers();
      render(<PresentScreen eventId="e1" />, { wrapper });
      await tick(0);
      expect(document.body.textContent).toContain("Check-in opens soon.");

      detail = open();
      await tick(POLL_MS);
      expect(getById).toHaveBeenCalledTimes(2);
      await tick(0);
      expect(document.body.textContent).toContain("ABCD 2345 EFGH 6789");
    });
  });

  it("keeps asking every ten seconds while the first answer has not come, so a wall that loaded while Go was down heals", async () => {
    detailDown = true;
    vi.useFakeTimers();
    render(<PresentScreen eventId="e1" />, { wrapper });
    await tick(0);
    expect(getById).toHaveBeenCalledTimes(1);
    expect(document.body.textContent).not.toContain("Fall GBM");

    detailDown = false;
    await tick(POLL_MS);
    expect(getById).toHaveBeenCalledTimes(2);
    expect(document.body.textContent).toContain("Fall GBM");
  });
});
