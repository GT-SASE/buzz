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
import userEvent from "@testing-library/user-event";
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
  EventCadence,
  EventCheckInMethod,
  EventService,
  type EventServiceFeedbackResponseSchema,
  type EventServiceGetByIdResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { retryTransient } from "../../sites/web/src/rpc/query-client";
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
    children: React.ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));
// portal-ui reaches the sign-out server action, which needs next-auth and a
// Next runtime; the empty state is all this screen takes from it.
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({ title }: { title: string }) => <p>{title}</p>,
}));
const revalidatePublicCalendar = vi.fn(async () => undefined);
mock.module("~/app/portal/(member)/admin/revalidate-calendar", () => ({
  revalidatePublicCalendar,
}));
const downloadCsv = vi.fn();
const csv = await import("~/app/portal/_lib/csv");
mock.module("~/app/portal/_lib/csv", () => ({ ...csv, downloadCsv }));

const { EventAttendance } =
  await import("~/app/portal/(member)/admin/events/[id]/event-attendance");

const at = (iso: string) => timestampFromDate(new Date(iso));

type Detail = MessageInitShape<typeof EventServiceGetByIdResponseSchema>;

const detail = (more: Partial<Detail> = {}): Detail => ({
  event: {
    id: "e1",
    title: "GBM 4",
    location: "Klaus 1443",
    startsAt: at("2026-10-14T18:00:00Z"),
    pointsValue: 10,
    checkInEnabled: true,
    maxCheckIns: 5,
    currentCheckIns: 1,
  },
  roster: [
    {
      userId: "u1",
      name: "Ada Lovelace",
      email: "ada@gatech.edu",
      method: EventCheckInMethod.MANUAL,
      pointsEarned: 10,
      checkedInAt: at("2026-10-14T18:05:00Z"),
    },
  ],
  rosterTotal: 1,
  rsvps: [{ userId: "u2", email: "bo@gatech.edu" }],
  waitlist: [{ userId: "u3", name: "Cy", email: "cy@gatech.edu" }],
  ...more,
});

let answer: () => Detail;
let said: MessageInitShape<typeof EventServiceFeedbackResponseSchema>;
let queryClient: ReturnType<typeof rpcWrapper>["queryClient"];
const getById = vi.fn();
const manualCheckIn = vi.fn();
const removeCheckIn = vi.fn();
const exportAttendance = vi.fn();
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

beforeEach(() => {
  toastSuccess.mockReset();
  toastError.mockReset();
  downloadCsv.mockReset();
  revalidatePublicCalendar.mockClear();
  for (const handler of [
    getById,
    manualCheckIn,
    removeCheckIn,
    exportAttendance,
  ]) {
    handler.mockReset();
  }
  answer = detail;
  said = { count: 0 };
  manualCheckIn.mockReturnValue({ name: "Bo Diaz", email: "bo@gatech.edu" });
  removeCheckIn.mockReturnValue({ success: true });
  exportAttendance.mockReturnValue({
    rows: [
      {
        userId: "u1",
        name: "Ada Lovelace",
        email: "ada@gatech.edu",
        method: EventCheckInMethod.CODE,
        pointsEarned: 10,
        checkedInAt: at("2026-10-14T18:05:00Z"),
      },
    ],
    truncated: false,
  });
  ({ wrapper, queryClient } = rpcWrapper(
    ({ service }) => {
      service(EventService, {
        getById: (request) => {
          getById(request);
          return answer();
        },
        presentCode: () => ({ code: "ABCD2345EFGH6789" }),
        feedback: () => said,
        manualCheckIn: (request) => manualCheckIn(request),
        removeCheckIn: (request) => removeCheckIn(request),
        exportAttendance: (request) => exportAttendance(request),
      });
    },
    // The screen sets no `retry` of its own: it gets the app's.
    { retry: retryTransient },
  ));
});
afterEach(cleanup);

const mount = () => render(<EventAttendance eventId="e1" />, { wrapper });

describe("an event's attendance screen", () => {
  it("shows the door, the seats, the RSVPs, the waitlist and the roster", async () => {
    mount();

    expect(await screen.findByRole("heading", { name: "GBM 4" })).toBeTruthy();
    expect(screen.getByText("Check-in open")).toBeTruthy();
    expect(document.body.textContent).toContain("of 5 seats");
    expect(screen.getByText("bo@gatech.edu")).toBeTruthy();
    expect(screen.getByText("Waitlist")).toBeTruthy();
    expect(screen.getByText("Cy")).toBeTruthy();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Manual").length).toBeGreaterThan(0);
    expect(
      screen.getByRole("link", { name: "Open projector view" }),
    ).toBeTruthy();
  });

  it("asks for the longest roster the contract allows, and says when it is cut off", async () => {
    answer = () => detail({ rosterTotal: 620 });
    mount();

    expect(
      await screen.findByText("Showing the newest 1 of 620."),
    ).toBeTruthy();
    expect(getById.mock.calls[0]?.[0]).toMatchObject({ limit: 500 });
  });

  it("names a repeating event's cadence", async () => {
    answer = () =>
      detail({
        series: { seriesId: "s", cadence: EventCadence.BIWEEKLY, position: 1 },
      });
    mount();
    expect(await screen.findByText("Repeats every two weeks")).toBeTruthy();
  });

  it("closes the door on an archived event and says why instead of showing a QR", async () => {
    answer = () =>
      detail({
        event: {
          id: "e1",
          title: "GBM 4",
          startsAt: at("2026-10-14T18:00:00Z"),
          checkInEnabled: true,
          archivedAt: at("2026-10-10T18:00:00Z"),
        },
      });
    mount();

    expect(await screen.findByText("Archived")).toBeTruthy();
    expect(screen.getByText(/The QR admits no one/)).toBeTruthy();
    expect(
      screen.queryByRole("link", { name: "Open projector view" }),
    ).toBeNull();
  });

  it("adds a member by email, names them, and asks for the screen again", async () => {
    const user = userEvent.setup();
    mount();

    await user.type(
      await screen.findByLabelText("Member email"),
      "bo@gatech.edu",
    );
    await user.click(screen.getByRole("button", { name: "Add to roster" }));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Bo Diaz added to the roster."),
    );
    expect(manualCheckIn.mock.calls[0]?.[0]).toMatchObject({
      eventId: "e1",
      email: "bo@gatech.edu",
    });
    await waitFor(() => expect(getById).toHaveBeenCalledTimes(2));
    expect(revalidatePublicCalendar).not.toHaveBeenCalled();
  });

  it("refreshes the public calendar when a check-in can end a campus listing", async () => {
    const user = userEvent.setup();
    answer = () =>
      detail({
        event: { ...detail().event!, pointsValue: 0, checkInEnabled: false },
      });
    mount();

    await user.type(
      await screen.findByLabelText("Member email"),
      "bo@gatech.edu",
    );
    await user.click(screen.getByRole("button", { name: "Add to roster" }));

    await waitFor(() =>
      expect(revalidatePublicCalendar).toHaveBeenCalledTimes(1),
    );
  });

  it("shows why a manual check-in was refused, in the server's words", async () => {
    const user = userEvent.setup();
    manualCheckIn.mockImplementation(() => {
      throw new ConnectError("No member has that email.", Code.NotFound);
    });
    mount();

    await user.type(
      await screen.findByLabelText("Member email"),
      "x@gatech.edu",
    );
    await user.click(screen.getByRole("button", { name: "Add to roster" }));

    expect(await screen.findByText("No member has that email.")).toBeTruthy();
  });

  it("removes a check-in after a confirm, by event and member", async () => {
    const user = userEvent.setup();
    mount();

    const [remove] = await screen.findAllByRole("button", {
      name: "Remove Ada Lovelace's check-in",
    });
    await user.click(remove!);
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Yes, remove" }),
    );

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Check-in removed."),
    );
    expect(removeCheckIn.mock.calls[0]?.[0]).toMatchObject({
      eventId: "e1",
      userId: "u1",
    });
  });

  it("exports the roster as a CSV with Atlanta times, and says how many rows", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "Export CSV" }));

    await waitFor(() => expect(downloadCsv).toHaveBeenCalledTimes(1));
    const [filename, body] = downloadCsv.mock.calls[0] as [string, string];
    expect(filename).toBe("GBM-4-attendance.csv");
    expect(body.split("\r\n")).toEqual([
      '"Name","Email","Method","Points","Checked in (Atlanta time)"',
      '"Ada Lovelace","ada@gatech.edu","code","10","2026-10-14 14:05"',
    ]);
    expect(toastSuccess).toHaveBeenCalledWith("Exported 1 check-in.");
    expect(exportAttendance.mock.calls[0]?.[0]).toMatchObject({ id: "e1" });
  });

  it("takes one press while an export is out, then offers it again", async () => {
    const user = userEvent.setup();
    let finish!: () => void;
    exportAttendance.mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = () => resolve({ rows: [] });
        }),
    );
    mount();

    await user.click(await screen.findByRole("button", { name: "Export CSV" }));
    const busy = await screen.findByRole("button", { name: "Exporting..." });
    expect(busy.hasAttribute("disabled")).toBe(true);
    await user.click(busy);
    await waitFor(() => expect(exportAttendance).toHaveBeenCalledTimes(1));

    finish();
    expect(
      await screen.findByRole("button", { name: "Export CSV" }),
    ).toBeTruthy();
    expect(exportAttendance).toHaveBeenCalledTimes(1);
  });

  it("says why an export failed, in the server's words", async () => {
    const user = userEvent.setup();
    exportAttendance.mockImplementation(() => {
      throw new ConnectError(
        "Too many exports. Try again in a minute.",
        Code.ResourceExhausted,
      );
    });
    mount();

    await user.click(await screen.findByRole("button", { name: "Export CSV" }));

    await waitFor(() =>
      expect(toastError).toHaveBeenCalledWith(
        "Too many exports. Try again in a minute.",
      ),
    );
    expect(downloadCsv).not.toHaveBeenCalled();
  });

  it("shows a missing event once, with no retries", async () => {
    answer = () => {
      throw new ConnectError("Event not found.", Code.NotFound);
    };
    mount();

    expect(await screen.findByText("Event not found.")).toBeTruthy();
    // A failure that can pass is asked again at once here (the helper has no
    // back-off), so a wait this long would show it.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(getById).toHaveBeenCalledTimes(1);
  });
});

describe("an event's feedback", () => {
  const section = async () =>
    within(await screen.findByRole("region", { name: "Feedback" }));

  it("is not there while nobody has answered", async () => {
    mount();

    await screen.findByRole("heading", { name: "GBM 4" });
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(screen.queryByRole("heading", { name: "Feedback" })).toBeNull();
  });

  it("shows only the count under three answers", async () => {
    said = { count: 2 };
    mount();

    expect((await section()).getByText(/Shown after 3/).textContent).toBe(
      "2 answers. Shown after 3 answers",
    );
  });

  it("shows the average, the count of each rating and the comments", async () => {
    said = {
      count: 3,
      average: 13 / 3,
      ratings: [0, 0, 0, 2, 1],
      comments: ["Loved it", "Too long"],
    };
    mount();

    const feedback = await section();
    const items = (name: string) =>
      within(feedback.getByRole("list", { name }))
        .getAllByRole("listitem")
        .map((item) => item.textContent);
    expect(feedback.getByText("4.3")).toBeTruthy();
    expect(feedback.getByText("average of 3")).toBeTruthy();
    expect(items("Answers by rating")).toEqual([
      "1: 0",
      "2: 0",
      "3: 0",
      "4: 2",
      "5: 1",
    ]);
    expect(items("Comments")).toEqual(["Loved it", "Too long"]);
  });
});

describe("an open door's roster", () => {
  const DOOR_POLL_MS = 15_000;
  const grace = {
    userId: "u9",
    name: "Grace Hopper",
    email: "grace@gatech.edu",
    method: EventCheckInMethod.CODE,
    pointsEarned: 10,
    checkedInAt: at("2026-10-14T18:09:00Z"),
  };
  const withGrace = (more: Partial<Detail> = {}) => {
    const base = detail(more);
    return { ...base, roster: [grace, ...(base.roster ?? [])], rosterTotal: 2 };
  };
  const event = (more: Partial<NonNullable<Detail["event"]>> = {}) => ({
    id: "e1",
    title: "GBM 4",
    startsAt: at("2026-10-14T18:00:00Z"),
    pointsValue: 10,
    checkInEnabled: true,
    ...more,
  });

  // Mounted under fake clocks, so a minute of polling takes no time. The load
  // itself needs no clock, so the first answer is flushed before the test goes on.
  const mountOnClock = async () => {
    vi.useFakeTimers();
    mount();
    await tick(0);
  };
  // Bun's fake clock moves in one synchronous step, and the answer then travels
  // by promises, which a run of awaits lets through. React Query hands it to the
  // screen on a zero-delay timer, which this clock would never fire between two
  // steps, so it is told to use a microtask here.
  beforeAll(() => {
    notifyManager.setScheduler((notify) => queueMicrotask(notify));
  });
  // The default hand-off, so the next suite in this process sees React Query
  // as it ships.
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

  it("shows a member who checks in after the page loaded, without a reload", async () => {
    await mountOnClock();
    expect(screen.queryByText("Grace Hopper")).toBeNull();
    expect(getById).toHaveBeenCalledTimes(1);

    answer = withGrace;
    await tick(DOOR_POLL_MS);

    expect(getById).toHaveBeenCalledTimes(2);
    expect(screen.getAllByText("Grace Hopper").length).toBeGreaterThan(0);
    expect(document.body.textContent).toContain("2 checked in");
  });

  it("asks once every interval, not sooner", async () => {
    await mountOnClock();

    await tick(DOOR_POLL_MS - 1);
    expect(getById).toHaveBeenCalledTimes(1);
    await tick(1);
    expect(getById).toHaveBeenCalledTimes(2);
    await tick(DOOR_POLL_MS);
    expect(getById).toHaveBeenCalledTimes(3);
  });

  it.each([
    ["an archived event", { archivedAt: at("2026-10-10T18:00:00Z") }, {}],
    ["an event with check-in switched off", { checkInEnabled: false }, {}],
    ["a past event", {}, { isPast: true }],
  ])("does not ask again for %s", async (_name, eventFields, more) => {
    answer = () => detail({ event: event(eventFields), ...more });
    await mountOnClock();

    await tick(DOOR_POLL_MS * 4);

    expect(getById).toHaveBeenCalledTimes(1);
  });

  it("stops asking once the door closes, and keeps the last roster", async () => {
    await mountOnClock();

    answer = () => detail({ isPast: true });
    await tick(DOOR_POLL_MS);
    expect(getById).toHaveBeenCalledTimes(2);
    expect(screen.getByText("Check-in closed")).toBeTruthy();

    await tick(DOOR_POLL_MS * 4);
    expect(getById).toHaveBeenCalledTimes(2);
  });

  it("keeps the roster on screen when one poll fails, and recovers on the next", async () => {
    await mountOnClock();

    answer = () => {
      throw new ConnectError("Backend unavailable.", Code.Unavailable);
    };
    // The failed poll is retried after one second, and once more after two,
    // and only then is it a failure.
    await tick(DOOR_POLL_MS);
    await tick(1_000);
    await tick(2_000);
    expect(getById).toHaveBeenCalledTimes(4);
    expect(screen.queryByText("Backend unavailable.")).toBeNull();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);

    answer = withGrace;
    await tick(DOOR_POLL_MS);
    expect(screen.getAllByText("Grace Hopper").length).toBeGreaterThan(0);
  });

  it("takes the roster off the screen when a poll is refused", async () => {
    await mountOnClock();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);

    answer = () => {
      throw new ConnectError("Officers only.", Code.PermissionDenied);
    };
    await tick(DOOR_POLL_MS);

    expect(screen.queryByText("Ada Lovelace")).toBeNull();
  });

  it("says the roster is stale when a poll fails, and clears it on the next good one", async () => {
    await mountOnClock();
    expect(screen.queryByRole("status")).toBeNull();

    answer = () => {
      throw new ConnectError("Backend unavailable.", Code.Unavailable);
    };
    await tick(DOOR_POLL_MS);
    await tick(1_000);
    await tick(2_000);

    const note = screen.getByRole("status");
    expect(note.textContent).toMatch(
      /^Couldn.t refresh\. Showing the roster as of \d{1,2}:\d{2} [AP]M\.$/,
    );
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);

    answer = withGrace;
    await tick(DOOR_POLL_MS);
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getAllByText("Grace Hopper").length).toBeGreaterThan(0);
  });

  describe("before check-in opens", () => {
    const opensIn = (ms: number) =>
      timestampFromDate(new Date(Date.now() + ms));
    const scheduled = (ms: number) => () =>
      detail({ notYetOpen: true, opensAt: opensIn(ms) });

    it("asks next when the door opens, not every interval", async () => {
      answer = scheduled(2 * 60_000);
      await mountOnClock();
      expect(screen.getByText(/^Opens /)).toBeTruthy();

      await tick(2 * 60_000 - 2_000);
      expect(getById).toHaveBeenCalledTimes(1);

      answer = () => detail();
      await tick(3_000);
      expect(getById).toHaveBeenCalledTimes(2);
      expect(screen.getByText("Check-in open")).toBeTruthy();

      await tick(DOOR_POLL_MS);
      expect(getById).toHaveBeenCalledTimes(3);
    });

    it("still looks again within five minutes when the door opens much later", async () => {
      answer = scheduled(3 * 60 * 60_000);
      await mountOnClock();

      await tick(5 * 60_000 - 1_000);
      expect(getById).toHaveBeenCalledTimes(1);
      await tick(1_000);
      expect(getById).toHaveBeenCalledTimes(2);
    });

    it("does not go faster than the interval when it opens any second now", async () => {
      answer = scheduled(1_000);
      await mountOnClock();

      await tick(DOOR_POLL_MS - 1_000);
      expect(getById).toHaveBeenCalledTimes(1);
      await tick(1_000);
      expect(getById).toHaveBeenCalledTimes(2);
    });
  });
});
