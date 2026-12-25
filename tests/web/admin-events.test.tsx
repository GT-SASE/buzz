import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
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
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      listAll: (request) => {
        listAll(request);
        return { events, total: events.length };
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

describe("the officer's event list", () => {
  it("asks for the most Go allows, and shows the open events soonest first", async () => {
    mount();

    await screen.findAllByText("GBM 4");
    expect(listAll.mock.calls[0]?.[0]).toMatchObject({ limit: 200, offset: 0 });
    // The table and the phone's cards both hold the list; the table is the one with rows.
    const rows = within(screen.getByRole("table")).getAllByRole("row").slice(1);
    expect(rows.map((row) => row.querySelector("td")?.textContent)).toEqual([
      expect.stringContaining("GBM 4"),
      expect.stringContaining("Weekly sync"),
    ]);
    expect(document.body.textContent).toContain("2 of 4 on record");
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

    const row = within(screen.getByRole("table"))
      .getByText("Weekly sync")
      .closest("tr")!;
    const names = within(row)
      .getAllByRole("link")
      .concat(within(row).getAllByRole("button"))
      .map((control) => control.getAttribute("aria-label"));
    expect(names).toEqual([
      "Attendance for Weekly sync",
      "Open check-in for Weekly sync",
      "Edit Weekly sync",
      "Archive Weekly sync",
    ]);
  });

  it("gives a phone card one primary button and keeps the rest behind More", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("Weekly sync");

    const card = within(screen.getAllByRole("list")[0]!);
    // What is behind More is hidden, so it is not in the card's roles. A shut
    // door on an event still to come is the one action that leads.
    expect(card.queryByRole("button", { name: "Edit Weekly sync" })).toBeNull();
    expect(
      card.getByRole("button", { name: "Open check-in for Weekly sync" }),
    ).toBeTruthy();
    expect(
      card.getByRole("link", { name: "Attendance for GBM 4" }),
    ).toBeTruthy();

    const more = card.getByRole("button", { name: "More for Weekly sync" });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    await user.click(more);
    expect(more.getAttribute("aria-expanded")).toBe("true");
    for (const name of ["Edit Weekly sync", "Archive Weekly sync"]) {
      expect(card.getByRole("button", { name })).toBeTruthy();
    }
    expect(
      card.getByRole("link", { name: "Attendance for Weekly sync" }),
    ).toBeTruthy();
  });

  it("keeps Create outside the part of the form that scrolls on a phone", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findAllByText("Weekly sync");

    await user.click(screen.getByRole("button", { name: "+ New event" }));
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
    expect(
      screen.getByText("The other event is under a different filter."),
    ).toBeTruthy();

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

    const [archive] = await screen.findAllByRole("button", {
      name: "Archive GBM 4",
    });
    await user.click(archive!);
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

    const [archive] = await screen.findAllByRole("button", {
      name: "Archive GBM 4",
    });
    await user.click(archive!);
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

describe("creating and editing an event", () => {
  it("creates an event: the start as a time, the seats left unset when unlimited", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: "+ New event" }),
    );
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

    await user.click(
      await screen.findByRole("button", { name: "+ New event" }),
    );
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
    const row = within(screen.getByRole("table"))
      .getByText("Weekly sync")
      .closest("tr")!;
    await user.click(
      within(row).getByRole("button", { name: "Edit Weekly sync" }),
    );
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
    });
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Changes saved on 3 events."),
    );
  });
});
