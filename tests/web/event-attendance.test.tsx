import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  cleanup,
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
  EventCheckInMethod,
  EventService,
  type EventServiceGetByIdResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/event-rpc";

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
const getById = vi.fn();
const manualCheckIn = vi.fn();
const removeCheckIn = vi.fn();
const exportAttendance = vi.fn();
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

beforeEach(() => {
  toastSuccess.mockReset();
  toastError.mockReset();
  downloadCsv.mockReset();
  for (const handler of [
    getById,
    manualCheckIn,
    removeCheckIn,
    exportAttendance,
  ]) {
    handler.mockReset();
  }
  answer = detail;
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
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(EventService, {
      getById: () => {
        getById();
        return answer();
      },
      presentCode: () => ({
        code: "ABCD2345EFGH6789",
        windowEndsAt: Date.now() + 30_000,
        windowMs: 30_000,
        serverNow: Date.now(),
      }),
      manualCheckIn: (request) => manualCheckIn(request),
      removeCheckIn: (request) => removeCheckIn(request),
      exportAttendance: (request) => exportAttendance(request),
    });
  }));
});
afterEach(cleanup);

const mount = () => render(<EventAttendance eventId="e1" />, { wrapper });

describe("an event's attendance screen", () => {
  it("shows the door, the seats, the RSVPs, the waitlist and the roster", async () => {
    mount();

    expect(await screen.findByRole("heading", { name: "GBM 4" })).toBeTruthy();
    expect(screen.getByText("Check-in open")).toBeTruthy();
    expect(document.body.textContent).toContain("of 5 seats filled");
    expect(screen.getByText("bo@gatech.edu")).toBeTruthy();
    expect(screen.getByText("Waitlist")).toBeTruthy();
    expect(screen.getByText("Cy")).toBeTruthy();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Officer").length).toBeGreaterThan(0);
    expect(
      screen.getByRole("link", { name: "Open projector view" }),
    ).toBeTruthy();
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
    expect(
      screen.getByText(/This event is archived\. The QR will not admit anyone/),
    ).toBeTruthy();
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

    const [remove] = await screen.findAllByRole("button", { name: "Remove" });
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

  it("exports the roster as a CSV with ISO times, and says how many rows", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "Export CSV" }));

    await waitFor(() => expect(downloadCsv).toHaveBeenCalledTimes(1));
    const [filename, body] = downloadCsv.mock.calls[0] as [string, string];
    expect(filename).toBe("GBM-4-attendance.csv");
    expect(body.split("\r\n")).toEqual([
      '"Name","Email","Method","Points","Checked in"',
      '"Ada Lovelace","ada@gatech.edu","code","10","2026-10-14T18:05:00.000Z"',
    ]);
    expect(toastSuccess).toHaveBeenCalledWith("Exported 1 check-in.");
    expect(exportAttendance.mock.calls[0]?.[0]).toMatchObject({ id: "e1" });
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
    // A failure that is not a missing event is retried after a second.
    await new Promise((resolve) => setTimeout(resolve, 1_100));
    expect(getById).toHaveBeenCalledTimes(1);
  });
});
