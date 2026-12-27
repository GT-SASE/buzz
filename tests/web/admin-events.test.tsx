import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
  EventCadence,
  EventScope,
  EventService,
  type EventListedSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/rpc";

const toastSuccess = vi.fn();
const toastWarning = vi.fn();
const toastError = vi.fn();
mock.module("sonner", () => ({
  toast: {
    success: (...args: unknown[]) => toastSuccess(...args),
    warning: (...args: unknown[]) => toastWarning(...args),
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
const revalidatePublicCalendar = vi.fn(async () => undefined);
mock.module("~/app/portal/(member)/admin/revalidate-calendar", () => ({
  revalidatePublicCalendar,
}));

const { AdminEvents } =
  await import("~/app/portal/(member)/admin/admin-events");

const DAY = 24 * 60 * 60 * 1000;
const at = (offsetDays: number) =>
  timestampFromDate(new Date(Date.now() + offsetDays * DAY));

type Listed = MessageInitShape<typeof EventListedSchema>;

let events: Listed[];
const listAll = vi.fn();
const create = vi.fn();
const update = vi.fn();
const setCheckInEnabled = vi.fn();
const setArchived = vi.fn();
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];
let queryClient: ReturnType<typeof rpcWrapper>["queryClient"];

beforeEach(() => {
  toastSuccess.mockReset();
  toastWarning.mockReset();
  toastError.mockReset();
  revalidatePublicCalendar.mockClear();
  for (const handler of [
    listAll,
    create,
    update,
    setCheckInEnabled,
    setArchived,
  ]) {
    handler.mockReset();
  }
  events = [
    {
      id: "e1",
      title: "GBM 4",
      location: "Klaus 1443",
      startsAt: at(2),
      pointsValue: 10,
      checkInEnabled: true,
      maxCheckIns: 5,
      attendees: 5,
      opensAt: at(2),
    },
    {
      id: "e2",
      title: "Old social",
      startsAt: at(-30),
      pointsValue: 5,
      attendees: 12,
      isPast: true,
    },
    {
      id: "e3",
      title: "Cancelled talk",
      startsAt: at(5),
      pointsValue: 5,
      archivedAt: at(-1),
    },
    {
      id: "e4",
      title: "Weekly sync",
      startsAt: at(7),
      pointsValue: 2,
      series: { seriesId: "s", cadence: EventCadence.WEEKLY, position: 1 },
    },
  ];
  create.mockReturnValue({ id: "e9", occurrences: 1 });
  update.mockReturnValue({ id: "e4", occurrences: 3 });
  setCheckInEnabled.mockImplementation((request: { enabled: boolean }) => ({
    id: "e1",
    checkInEnabled: request.enabled,
  }));
  setArchived.mockReturnValue({
    id: "e1",
    archivedAt: at(0),
    occurrences: 1,
    invites: { sent: 2 },
  });
  ({ wrapper, queryClient } = rpcWrapper(({ service }) => {
    service(EventService, {
      listAll: (request) => {
        return listAll(request) ?? { events, total: events.length };
      },
      create: (request) => create(request),
      update: (request) => update(request),
      setCheckInEnabled: (request) => setCheckInEnabled(request),
      setArchived: (request) => setArchived(request),
    });
  }));
});
afterEach(cleanup);

const mount = () => render(<AdminEvents />, { wrapper });

/** The row of an event in the Upcoming or Past list. */
const rowOf = (title: string) =>
  within(screen.getByRole("heading", { name: title }).closest("li")!);
/** The block of an event whose check-in is open. */
const blockOf = (title: string) =>
  within(screen.getByRole("region", { name: title }));
/** The names of the controls that show, links first. */
const controls = (scope: ReturnType<typeof rowOf>) =>
  [...scope.queryAllByRole("link"), ...scope.queryAllByRole("button")].map(
    (control) => control.getAttribute("aria-label"),
  );

describe("the officer's event list", () => {
  it("asks for the most Go allows, and leads with what is open, then what is next", async () => {
    events.push({
      id: "e5",
      title: "Study hall",
      startsAt: at(3),
      pointsValue: 1,
    });
    mount();

    await screen.findAllByText("GBM 4");
    expect(listAll.mock.calls[0]?.[0]).toMatchObject({ limit: 200, offset: 0 });
    expect(
      screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
    ).toEqual(["GBM 4", "Upcoming"]);
    expect(
      within(screen.getByRole("list", { name: "Upcoming" }))
        .getAllByRole("heading")
        .map((h) => h.textContent),
    ).toEqual(["Study hall", "Weekly sync"]);
    expect(document.body.textContent).toContain("3 of 5 on record");
  });

  it("keeps the past and archived events behind their filters", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("GBM 4");

    await user.click(screen.getByRole("button", { name: "Past" }));
    expect((await screen.findAllByText("Old social")).length).toBeGreaterThan(
      0,
    );
    expect(screen.queryByText("GBM 4")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Archived" }));
    expect(
      (await screen.findAllByText("Cancelled talk")).length,
    ).toBeGreaterThan(0);
    expect(screen.getAllByText("Hidden from members").length).toBeGreaterThan(
      0,
    );
  });

  it("names the event on every row's buttons, so a screen reader can tell the rows apart", async () => {
    mount();
    await screen.findAllByText("GBM 4");

    const user = userEvent.setup();
    const row = rowOf("Weekly sync");
    await user.click(row.getByRole("button", { name: "More for Weekly sync" }));
    expect(controls(row)).toEqual([
      "Attendance for Weekly sync",
      "Open check-in for Weekly sync",
      "More for Weekly sync",
      "Edit Weekly sync",
      "Archive Weekly sync",
    ]);
  });

  // [state, event, what shows, what is behind "..."]
  it.each([
    [
      "shut and still to come",
      "Weekly sync",
      ["Open check-in for Weekly sync"],
      ["Attendance for Weekly sync", "Edit Weekly sync", "Archive Weekly sync"],
    ],
    [
      "set to open later",
      "Board night",
      ["Attendance for Board night"],
      [
        "Close check-in for Board night",
        "Edit Board night",
        "Archive Board night",
      ],
    ],
    [
      "past",
      "Old social",
      ["Attendance for Old social"],
      ["Edit Old social", "Archive Old social"],
    ],
    [
      "archived",
      "Cancelled talk",
      ["Attendance for Cancelled talk"],
      ["Edit Cancelled talk", "Restore Cancelled talk"],
    ],
  ])(
    "leads a row that is %s with one button",
    async (_state, title, lead, rest) => {
      const user = userEvent.setup();
      events.push({
        id: "e6",
        title: "Board night",
        startsAt: at(4),
        pointsValue: 1,
        checkInEnabled: true,
        notYetOpen: true,
        opensAt: at(4),
      });
      mount();
      await screen.findAllByText("GBM 4");
      await user.click(screen.getByRole("button", { name: "All" }));

      const row = rowOf(title);
      const more = `More for ${title}`;
      expect(controls(row).sort()).toEqual([...lead, more].sort());

      await user.click(row.getByRole("button", { name: more }));
      expect(controls(row).sort()).toEqual([...lead, more, ...rest].sort());
    },
  );

  it("gives an open event both its buttons, with the rest behind ...", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("GBM 4");

    const block = blockOf("GBM 4");
    expect(controls(block)).toEqual([
      "Attendance for GBM 4",
      "Close check-in for GBM 4",
      "More for GBM 4",
    ]);
    await user.click(block.getByRole("button", { name: "More for GBM 4" }));
    expect(controls(block)).toEqual([
      "Attendance for GBM 4",
      "Close check-in for GBM 4",
      "More for GBM 4",
      "Edit GBM 4",
      "Archive GBM 4",
    ]);
  });

  it("shows the figures it is given, and attendance only under Turnout", async () => {
    const user = userEvent.setup();
    render(
      <AdminEvents
        figures={<p>148 members</p>}
        turnout={<button type="button">Last 30 days</button>}
      />,
      { wrapper },
    );
    await screen.findAllByText("GBM 4");

    expect(screen.getByText("148 members")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Last 30 days" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "Turnout" }));
    expect(screen.getByRole("button", { name: "Last 30 days" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "GBM 4" })).toBeNull();
    expect(screen.queryByRole("group", { name: "Filter events" })).toBeNull();
  });

  it("keeps Create outside the part of the form that scrolls on a phone", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("Weekly sync");

    await user.click(screen.getByRole("button", { name: "New event" }));
    const dialog = within(await screen.findByRole("dialog"));
    const create = dialog.getByRole("button", { name: "Create event" });
    const title = dialog.getByLabelText("Event title");

    // styles/portal.css pins one and scrolls the other by these names.
    expect(create.closest(".portal-sheet-foot")).not.toBeNull();
    expect(create.closest(".portal-sheet-body")).toBeNull();
    expect(title.closest(".portal-sheet-body")).not.toBeNull();
    expect(create.closest("form")).toBe(title.closest("form"));
  });

  it("points an empty filter at the events that are under another one", async () => {
    const user = userEvent.setup();
    events = events.filter((event) => event.id === "e2");
    mount();

    await user.click(await screen.findByRole("button", { name: "Open" }));
    expect(await screen.findByText("No open events.")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Show all events" }));
    expect((await screen.findAllByText("Old social")).length).toBeGreaterThan(
      0,
    );
  });

  it("marks an event at capacity, and a series by its cadence", async () => {
    mount();
    await screen.findAllByText("GBM 4");

    expect(screen.getAllByText("At capacity").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Repeats every week").length).toBeGreaterThan(0);
  });

  it("closes the door, says so, and drops the public calendar", async () => {
    const user = userEvent.setup();
    mount();

    const [close] = await screen.findAllByRole("button", {
      name: "Close check-in for GBM 4",
    });
    await user.click(close!);

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Check-in is closed."),
    );
    expect(setCheckInEnabled.mock.calls[0]?.[0]).toMatchObject({
      id: "e1",
      enabled: false,
    });
    await waitFor(() => expect(revalidatePublicCalendar).toHaveBeenCalled());
    await waitFor(() => expect(listAll.mock.calls.length).toBeGreaterThan(1));
  });

  it("still says check-in is closed and reads the list again when the calendar's cache action throws", async () => {
    const user = userEvent.setup();
    revalidatePublicCalendar.mockRejectedValueOnce(
      new Error("server action failed"),
    );
    mount();

    const [close] = await screen.findAllByRole("button", {
      name: "Close check-in for GBM 4",
    });
    await user.click(close!);

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Check-in is closed."),
    );
    await waitFor(() => expect(listAll.mock.calls.length).toBeGreaterThan(1));
    await waitFor(() =>
      expect(toastWarning).toHaveBeenCalledWith(
        "The public calendar may take a moment to update.",
      ),
    );
    expect(toastError).not.toHaveBeenCalled();
  });

  it("archives one event after a confirm, and says how many calendar updates went out", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: "More for GBM 4" }),
    );
    await user.click(screen.getByRole("button", { name: "Archive GBM 4" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Yes, archive" }),
    );

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Event archived. 2 calendar updates sent to RSVPs.",
      ),
    );
    expect(setArchived.mock.calls[0]?.[0]).toMatchObject({
      id: "e1",
      archived: true,
      scope: EventScope.ONE,
    });
  });

  it("warns, not errors, when the calendar updates did not all go out", async () => {
    const user = userEvent.setup();
    setArchived.mockReturnValue({
      id: "e1",
      archivedAt: at(0),
      occurrences: 1,
      invites: { sent: 1, failed: 1 },
    });
    mount();

    await user.click(
      await screen.findByRole("button", { name: "More for GBM 4" }),
    );
    await user.click(screen.getByRole("button", { name: "Archive GBM 4" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Yes, archive" }),
    );

    await waitFor(() => expect(toastWarning).toHaveBeenCalledTimes(1));
    expect(toastWarning.mock.calls[0]?.[0]).toContain(
      "1 of 2 calendar updates did not send. Tell those members it is cancelled.",
    );
    expect(toastError).not.toHaveBeenCalled();
  });
});

describe("more events than one read gives", () => {
  it("counts them all and loads the older ones when asked", async () => {
    const user = userEvent.setup();
    listAll.mockImplementation((request: { offset?: number }) => ({
      events: request.offset
        ? [
            {
              id: "old",
              title: "First ever GBM",
              startsAt: at(-900),
              isPast: true,
            },
          ]
        : events,
      total: 201,
    }));
    mount();
    await screen.findAllByText("GBM 4");

    expect(document.body.textContent).toContain("of 201 on record");
    await user.click(screen.getByRole("button", { name: "Past" }));
    expect(screen.queryByText("First ever GBM")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Show older events" }));

    expect(await screen.findByText("First ever GBM")).toBeTruthy();
    expect(listAll.mock.calls.at(-1)?.[0]).toMatchObject({
      limit: 200,
      offset: 200,
    });
    expect(
      screen.queryByRole("button", { name: "Show older events" }),
    ).toBeNull();
  });
});

describe("an event that changes group", () => {
  const change = (id: string, to: Partial<Listed>) => {
    events = events.map((event) =>
      event.id === id ? { ...event, ...to } : event,
    );
  };

  it("keeps what was typed in an open edit, then sends focus to its heading", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("Weekly sync");
    const row = rowOf("Weekly sync");
    await user.click(row.getByRole("button", { name: "More for Weekly sync" }));
    await user.click(row.getByRole("button", { name: "Edit Weekly sync" }));
    const title = await screen.findByLabelText("Event title");
    await user.clear(title);
    await user.type(title, "Half typed");

    // Its check-in opens, so it leaves Upcoming for the open block.
    change("e4", { checkInEnabled: true });
    await queryClient.invalidateQueries();
    await waitFor(() =>
      expect(document.getElementById("admin-event-e4")?.tagName).toBe("H2"),
    );

    expect(
      (screen.getByLabelText("Event title") as HTMLInputElement).value,
    ).toBe("Half typed");

    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(document.activeElement?.id).toBe("admin-event-e4"),
    );
  });

  it("moves focus to the heading once its check-in closes", async () => {
    const user = userEvent.setup();
    setCheckInEnabled.mockImplementation((request: { enabled: boolean }) => {
      change("e1", { checkInEnabled: request.enabled });
      return { id: "e1", checkInEnabled: request.enabled };
    });
    mount();
    const [close] = await screen.findAllByRole("button", {
      name: "Close check-in for GBM 4",
    });
    expect(document.activeElement).toBe(document.body);

    await user.click(close!);

    await waitFor(() =>
      expect(document.activeElement?.id).toBe("admin-event-e1"),
    );
  });

  it("follows an event out of the Upcoming filter when its check-in opens", async () => {
    const user = userEvent.setup();
    setCheckInEnabled.mockImplementation((request: { enabled: boolean }) => {
      change("e4", { checkInEnabled: request.enabled });
      return { id: "e4", checkInEnabled: request.enabled };
    });
    mount();
    await screen.findAllByText("Weekly sync");
    await user.click(screen.getByRole("button", { name: "Upcoming" }));

    await user.click(
      rowOf("Weekly sync").getByRole("button", {
        name: "Open check-in for Weekly sync",
      }),
    );

    await waitFor(() =>
      expect(document.activeElement?.id).toBe("admin-event-e4"),
    );
    expect(
      screen.getByRole("button", { name: "Open" }).getAttribute("aria-pressed"),
    ).toBe("true");
  });
});

describe("creating and editing an event", () => {
  it("keeps the typed text and reads the list again when someone else saved first", async () => {
    const user = userEvent.setup();
    update.mockImplementation(() => {
      throw new ConnectError("Someone else changed the title.", Code.Aborted);
    });
    mount();

    await user.click(
      await screen.findByRole("button", { name: "More for GBM 4" }),
    );
    await user.click(screen.getByRole("button", { name: "Edit GBM 4" }));
    const title = await screen.findByLabelText("Event title");
    await user.clear(title);
    await user.type(title, "GBM 5");
    const reads = listAll.mock.calls.length;
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() =>
      expect(toastError).toHaveBeenCalledWith(
        "Someone else changed the title.",
      ),
    );
    await waitFor(() =>
      expect(listAll.mock.calls.length).toBeGreaterThan(reads),
    );
    expect(update.mock.calls[0]?.[0].opened).toMatchObject({
      title: "GBM 4",
      location: "Klaus 1443",
      maxCheckIns: 5,
    });
    expect((title as HTMLInputElement).value).toBe("GBM 5");
  });

  it("names a save the same when it is sent again, and anew once it changes", async () => {
    const user = userEvent.setup();
    update.mockImplementation(() => {
      throw new ConnectError("Timed out.", Code.DeadlineExceeded);
    });
    mount();

    await user.click(
      await screen.findByRole("button", { name: "More for GBM 4" }),
    );
    await user.click(screen.getByRole("button", { name: "Edit GBM 4" }));
    const title = await screen.findByLabelText("Event title");
    const sendAgain = async (times: number) => {
      await user.click(
        await screen.findByRole("button", { name: "Save changes" }),
      );
      await waitFor(() => expect(update).toHaveBeenCalledTimes(times));
    };
    const reads = listAll.mock.calls.length;
    await sendAgain(1);
    // The save may have landed, so the list is read again, under the open form.
    await waitFor(() =>
      expect(listAll.mock.calls.length).toBeGreaterThan(reads),
    );
    await sendAgain(2);
    await user.type(title, " again");
    await sendAgain(3);
    await sendAgain(4);

    const earlier = update.mock.calls.map(([request]) => request.earlierSaves);
    expect(earlier[0]).toEqual([]);
    expect(earlier[1]).toEqual([]);
    expect(earlier[2]).toHaveLength(1);
    expect(earlier[3]).toEqual(earlier[2]);

    const ids = update.mock.calls.map(([request]) => request.saveId);
    expect(ids[0]).toBeTruthy();
    expect(ids[1]).toBe(ids[0]);
    expect(ids[2]).not.toBe(ids[0]);
    expect(ids[3]).toBe(ids[2]);
    expect(earlier[2][0]).toMatchObject({
      saveId: ids[0],
      sent: { title: "GBM 4" },
    });

    // A refused save did not land, so later ones do not name it.
    update.mockImplementation(() => {
      throw new ConnectError("Someone changed the title.", Code.Aborted);
    });
    await user.type(title, "!");
    await sendAgain(5);
    await user.type(title, "!");
    await sendAgain(6);
    expect(
      update.mock.calls[5]?.[0].earlierSaves.map(
        ({ saveId }: { saveId: string }) => saveId,
      ),
    ).toEqual([ids[0], ids[2]]);
  });

  it("creates an event: the start as a time, the seats left unset when unlimited", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "New event" }));
    await user.type(await screen.findByLabelText("Event title"), "Kickoff");
    // 18:00 in Atlanta in November is 23:00 UTC.
    fireEvent.change(screen.getByLabelText("Starts (Atlanta time)"), {
      target: { value: "2026-11-20T18:00" },
    });
    await user.click(screen.getByRole("button", { name: "Create event" }));

    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    const request = create.mock.calls[0]?.[0];
    expect(request).toMatchObject({ title: "Kickoff", pointsValue: 10 });
    expect(request.startsAt.seconds).toBe(
      BigInt(Date.parse("2026-11-20T23:00:00Z") / 1000),
    );
    expect(request.maxCheckIns).toBeUndefined();
    expect(request.repeat).toBeUndefined();
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Event created."),
    );
    expect(revalidatePublicCalendar).toHaveBeenCalled();
  });

  it("closes the form after a create even when the calendar's cache action throws", async () => {
    const user = userEvent.setup();
    revalidatePublicCalendar.mockRejectedValueOnce(
      new Error("server action failed"),
    );
    mount();

    await user.click(await screen.findByRole("button", { name: "New event" }));
    await user.type(await screen.findByLabelText("Event title"), "Kickoff");
    fireEvent.change(screen.getByLabelText("Starts (Atlanta time)"), {
      target: { value: "2026-11-20T18:00" },
    });
    await user.click(screen.getByRole("button", { name: "Create event" }));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Event created."),
    );
    await waitFor(() =>
      expect(screen.queryByLabelText("Event title")).toBe(null),
    );
    expect(toastWarning).toHaveBeenCalledWith(
      "The public calendar may take a moment to update.",
    );
    expect(toastError).not.toHaveBeenCalled();
  });

  it("asks whether an edit of a repeating event reaches the later ones, then sends the choice", async () => {
    const user = userEvent.setup();
    mount();

    await screen.findAllByText("Weekly sync");
    const row = rowOf("Weekly sync");
    await user.click(row.getByRole("button", { name: "More for Weekly sync" }));
    await user.click(row.getByRole("button", { name: "Edit Weekly sync" }));
    const title = await screen.findByLabelText("Event title");
    await user.clear(title);
    await user.type(title, "Weekly sync, new room");
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await user.click(
      await screen.findByRole("button", { name: "This and all later events" }),
    );

    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0]?.[0]).toMatchObject({
      id: "e4",
      title: "Weekly sync, new room",
      scope: EventScope.FUTURE,
      opened: { title: "Weekly sync", pointsValue: 2 },
    });
    // A time left alone is sent as it was read.
    const sent = update.mock.calls[0]?.[0];
    expect(sent.startsAt).toEqual(sent.opened.startsAt);
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Changes saved on 3 events."),
    );
  });
});
