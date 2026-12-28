import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ViolationsSchema } from "../../packages/contract/src/gen/buf/validate/validate_pb";
import {
  CommitteeId,
  CommitteeService,
  CommitteeStatus,
  type CommitteeServiceOpenCycleRequest,
  type CommitteeServiceSubmitRequest,
} from "../../packages/contract/src/gen/buzz/v1/committee_pb";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  setSystemTime,
  vi,
} from "bun:test";

import { renderWithRpc } from "../helpers/rpc";

const toast = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
mock.module("sonner", () => ({ toast }));
const revalidate = vi.fn(() => Promise.resolve());
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/committees/revalidate-recruiting",
  () => ({ revalidateCommitteeRecruiting: revalidate }),
);

const { CommitteeApplyForm } =
  await import("../../sites/web/src/app/portal/(member)/committees/committee-apply-form");
const { CommitteeAdmin } =
  await import("../../sites/web/src/app/portal/(member)/admin/committees/committee-admin");
const { CommitteeApplication } =
  await import("../../sites/web/src/app/portal/(member)/admin/committees/[id]/committee-application");
const { committeeId, committeeStatus, toCycles, toMine } =
  await import("../../sites/web/src/rpc/committee");

const SEEN = timestampFromDate(new Date("2026-11-30T17:00:00Z"));
const CLOSES = timestampFromDate(new Date("2099-01-01T17:00:00Z"));

const answer = (status: CommitteeStatus) => ({
  id: "a1",
  userId: "u1",
  cycle: "fall-2026",
  wantsEvents: true,
  discordHandle: "ada#0001",
  eventsWhy: "I run socials.",
  status,
  submittedAt: SEEN,
  createdAt: SEEN,
});

const mine = (status: CommitteeStatus) => ({
  application: answer(status),
  cycle: "fall-2026",
  label: "Fall 2026",
  closesAt: CLOSES,
  committees: [CommitteeId.EVENTS, CommitteeId.WEBSITE],
  open: true,
});

function broken(...problems: [field: string, message: string][]) {
  return new ConnectError("validation error", Code.InvalidArgument, undefined, [
    {
      desc: ViolationsSchema,
      value: {
        violations: problems.map(([field, message]) => ({
          field: { elements: [{ fieldName: field }] },
          message,
        })),
      },
    },
  ]);
}

let submitted: CommitteeServiceSubmitRequest[];
let reads: number;
let rejection: ConnectError | undefined;

const goes =
  (status: CommitteeStatus) =>
  (router: Parameters<Parameters<typeof renderWithRpc>[1]>[0]) =>
    router.service(CommitteeService, {
      mine: () => {
        reads += 1;
        return mine(status);
      },
      submit: (request) => {
        submitted.push(request);
        if (rejection) throw rejection;
        return answer(status);
      },
    });

beforeEach(() => {
  submitted = [];
  reads = 0;
  rejection = undefined;
  toast.success.mockClear();
  toast.error.mockClear();
  toast.warning.mockClear();
});
afterEach(cleanup);

describe("the committee application form on Go", () => {
  it("shows the application Go holds, and locks it once an officer has it", async () => {
    renderWithRpc(
      <CommitteeApplyForm discordHref="https://discord.gg/invite" />,
      goes(CommitteeStatus.INTERVIEWING),
    );

    expect(await screen.findByText("Interviewing")).toBeTruthy();
    expect(
      screen.getByRole("heading", { level: 1, name: "Your application" }),
    ).toBeTruthy();
    expect(screen.getByText(/Submitted Nov 30, 2026/)).toBeTruthy();
    expect(screen.getByText(/Closes .*2099/)).toBeTruthy();
    const handle = screen.getByLabelText<HTMLInputElement>("Discord handle");
    expect(handle.value).toBe("ada#0001");
    expect(handle.disabled).toBe(true);
    expect(screen.getByText(/Ask an officer for any changes/)).toBeTruthy();
  });

  it("keeps what is typed when reading the application again fails", async () => {
    const user = userEvent.setup();
    let down = false;
    let code = Code.Unavailable;
    const { queryClient } = renderWithRpc(
      <CommitteeApplyForm discordHref="" />,
      (router) =>
        router.service(CommitteeService, {
          mine: () => {
            if (down) throw new ConnectError("Refused.", code);
            return mine(CommitteeStatus.SUBMITTED);
          },
        }),
    );
    const handle =
      await screen.findByLabelText<HTMLInputElement>("Discord handle");
    await user.type(handle, "x");

    down = true;
    await act(() => queryClient.invalidateQueries());
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(
      screen.getByLabelText<HTMLInputElement>("Discord handle").value,
    ).toBe("ada#0001x");
    expect(screen.queryByRole("alert")).toBeNull();

    // Signed out: it says so, and the text can still be copied.
    code = Code.Unauthenticated;
    await act(() => queryClient.invalidateQueries());
    expect(
      await screen.findByText("Your sign-in expired. Sign in again."),
    ).toBeTruthy();
    expect(
      screen.getByLabelText<HTMLInputElement>("Discord handle").value,
    ).toBe("ada#0001x");
  });

  it("sends the answers as they are typed, then reads the application again", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <CommitteeApplyForm discordHref="https://discord.gg/invite" />,
      goes(CommitteeStatus.SUBMITTED),
    );

    await user.click(
      await screen.findByRole("button", { name: "Update application" }),
    );

    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({
      discordHandle: "ada#0001",
      wantsEvents: true,
      wantsMarketing: false,
      eventsWhy: "I run socials.",
    });
    await waitFor(() => expect(reads).toBe(2));
    expect(toast.success).toHaveBeenCalledWith("Application saved.");
  });

  it("lists every rule the application broke, in the order Go reports them", async () => {
    const user = userEvent.setup();
    rejection = broken(
      ["discord_handle", "Too big: expected string to have <=80 characters"],
      ["events_why", "Tell us why you want Events, and what you would run."],
    );
    renderWithRpc(
      <CommitteeApplyForm discordHref="https://discord.gg/invite" />,
      goes(CommitteeStatus.SUBMITTED),
    );

    await user.click(
      await screen.findByRole("button", { name: "Update application" }),
    );

    const items = await screen.findAllByRole("listitem");
    expect(
      items
        .map((item) => item.textContent)
        .filter(
          (text) => text?.includes("Tell us") || text?.includes("Too big"),
        ),
    ).toEqual([
      "Too big: expected string to have <=80 characters",
      "Tell us why you want Events, and what you would run.",
    ]);
  });

  it("says why submit stays unavailable until a committee is picked", async () => {
    renderWithRpc(
      <CommitteeApplyForm discordHref="https://discord.gg/invite" />,
      (router) =>
        router.service(CommitteeService, {
          mine: () => ({
            cycle: "fall-2026",
            label: "Fall 2026",
            closesAt: CLOSES,
            committees: [CommitteeId.EVENTS, CommitteeId.WEBSITE],
            open: true,
          }),
        }),
    );

    const submit = await screen.findByRole("button", {
      name: "Submit application",
    });
    expect(submit.getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByText("Choose at least one committee.")).toBeTruthy();
    expect(submit.getAttribute("aria-describedby")).toBe(
      "committee-submit-hint",
    );
  });

  it("says a single broken rule in a sentence, not a list", async () => {
    const user = userEvent.setup();
    rejection = broken(["wants_events", "Pick at least one committee."]);
    renderWithRpc(
      <CommitteeApplyForm discordHref="https://discord.gg/invite" />,
      goes(CommitteeStatus.SUBMITTED),
    );

    await user.click(
      await screen.findByRole("button", { name: "Update application" }),
    );

    expect(
      await screen.findByText("Pick at least one committee."),
    ).toBeTruthy();
  });
});

describe("the officer's committee page on Go", () => {
  it("opens a cycle with the close date as an instant and the picked committees as a list", async () => {
    const user = userEvent.setup();
    const opened: CommitteeServiceOpenCycleRequest[] = [];
    let cycles = 0;
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => {
          cycles += 1;
          return {
            current: "fall-2026",
            currentLabel: "Fall 2026",
            openable: [{ id: "fall-2026", label: "Fall 2026" }],
            cycles: [],
          };
        },
        openCycle: (request) => {
          opened.push(request);
          return { id: "fall-2026", closesAt: request.closesAt };
        },
      }),
    );

    await user.click(
      await screen.findByRole("button", {
        name: "Open Fall 2026 applications",
      }),
    );

    await waitFor(() => expect(opened).toHaveLength(1));
    expect(opened[0]?.semester).toBe("fall-2026");
    expect(opened[0]?.committees?.ids).toEqual([
      CommitteeId.EVENTS,
      CommitteeId.MARKETING,
      CommitteeId.TREASURY,
      CommitteeId.WEBSITE,
    ]);
    expect(Number(opened[0]?.closesAt?.seconds)).toBeGreaterThan(
      Date.now() / 1000,
    );
    // The page asks for the cycles again, and the public pages drop their cache.
    await waitFor(() => expect(cycles).toBe(2));
    expect(revalidate).toHaveBeenCalled();
    expect(toast.success).toHaveBeenCalledWith(
      "Fall 2026 applications are open.",
    );
  });
});

describe("the officer's committee page when the cache action throws", () => {
  it("still says the cycle is open and reads the cycles again", async () => {
    const user = userEvent.setup();
    let cycles = 0;
    revalidate.mockRejectedValueOnce(new Error("server action failed"));
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => {
          cycles += 1;
          return {
            current: "fall-2026",
            currentLabel: "Fall 2026",
            openable: [{ id: "fall-2026", label: "Fall 2026" }],
            cycles: [],
          };
        },
        openCycle: (request) => ({
          id: "fall-2026",
          closesAt: request.closesAt,
        }),
      }),
    );

    await user.click(
      await screen.findByRole("button", {
        name: "Open Fall 2026 applications",
      }),
    );

    await waitFor(() => expect(cycles).toBe(2));
    expect(toast.success).toHaveBeenCalledWith(
      "Fall 2026 applications are open.",
    );
    expect(toast.warning).toHaveBeenCalledWith(
      "The public site may take a moment to update.",
    );
    expect(toast.error).not.toHaveBeenCalled();
  });
});

describe("Go's answers as the committee pages read them", () => {
  it("names each committee and status the way the data does, both ways", () => {
    expect(committeeId.name(CommitteeId.WEBSITE)).toBe("website");
    expect(committeeId.value("treasury")).toBe(CommitteeId.TREASURY);
    expect(committeeStatus.name(CommitteeStatus.WITHDRAWN)).toBe("withdrawn");
    expect(() => committeeStatus.name(CommitteeStatus.UNSPECIFIED)).toThrow();
  });

  it("reads a cycle nobody has opened as no cycle", () => {
    const none = toMine({
      $typeName: "buzz.v1.CommitteeServiceMineResponse",
      label: "Spring 2027",
      committees: [],
      open: false,
    });
    expect(none).toEqual({
      application: null,
      cycle: null,
      label: "Spring 2027",
      closesAt: null,
      committees: [],
      open: false,
    });
  });

  it("turns a cycle's instants into dates and its committees into names", () => {
    const cycles = toCycles({
      $typeName: "buzz.v1.CommitteeServiceCyclesResponse",
      current: "fall-2026",
      currentLabel: "Fall 2026",
      openable: [],
      cycles: [
        {
          $typeName: "buzz.v1.CommitteeCycleSummary",
          id: "fall-2026",
          label: "Fall 2026",
          closesAt: CLOSES,
          committees: [CommitteeId.EVENTS],
          open: true,
          applications: 3,
        },
      ],
    });
    expect(cycles.cycles[0]).toEqual({
      id: "fall-2026",
      label: "Fall 2026",
      closesAt: new Date("2099-01-01T17:00:00Z"),
      committees: ["events"],
      open: true,
      applications: 3,
    });
  });
});

describe("a next semester's cycle that has closed", () => {
  it("still takes a new close date", async () => {
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => ({
          current: "fall-2026",
          currentLabel: "Fall 2026",
          cycles: [
            {
              id: "spring-2027",
              label: "Spring 2027",
              closesAt: SEEN,
              open: false,
            },
          ],
        }),
      }),
    );

    expect(
      await screen.findByRole("button", { name: "Save date" }),
    ).toBeTruthy();
    expect(screen.queryByText("Past cycle, read only")).toBeNull();
  });
});

describe("this semester's cycle once a next semester's is current", () => {
  afterEach(() => setSystemTime());

  it("still takes a new close date while nothing is open", async () => {
    setSystemTime(new Date("2026-12-29T17:00:00Z"));
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        // Only fall is listed, so the page selects it.
        cycles: () => ({
          current: "spring-2027",
          currentLabel: "Spring 2027",
          cycles: [
            {
              id: "fall-2026",
              label: "Fall 2026",
              closesAt: SEEN,
              open: false,
            },
          ],
        }),
      }),
    );

    expect(
      await screen.findByRole("button", { name: "Save date" }),
    ).toBeTruthy();
    expect(screen.queryByText("Past cycle, read only")).toBeNull();
  });
});

describe("changing which committees a cycle takes", () => {
  const cycles = (committees: CommitteeId[]) => ({
    current: "fall-2026",
    currentLabel: "Fall 2026",
    cycles: [
      {
        id: "fall-2026",
        label: "Fall 2026",
        closesAt: CLOSES,
        committees,
        open: true,
      },
    ],
  });

  it("says what each change was made from, its own last save included", async () => {
    const user = userEvent.setup();
    const opened: (CommitteeId[] | undefined)[] = [];
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        // The read lags behind what was saved.
        cycles: () => cycles([CommitteeId.EVENTS]),
        list: () => ({ rows: [] }),
        setCycleCommittees: (request) => {
          opened.push(request.opened?.ids);
          return { committees: request.committees?.ids };
        },
      }),
    );

    await user.click(
      await screen.findByRole("checkbox", { name: /Marketing/ }),
    );
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Committees saved."),
    );
    const treasury = screen.getByRole<HTMLInputElement>("checkbox", {
      name: /Treasury/,
    });
    await waitFor(() => expect(treasury.disabled).toBe(false));
    await user.click(treasury);

    await waitFor(() =>
      expect(opened).toEqual([
        [CommitteeId.EVENTS],
        [CommitteeId.EVENTS, CommitteeId.MARKETING],
      ]),
    );
  });

  it("shows the set it had before again when someone puts it back", async () => {
    const user = userEvent.setup();
    let held = [CommitteeId.EVENTS, CommitteeId.WEBSITE];
    const { queryClient } = renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => cycles(held),
        list: () => ({ rows: [] }),
        setCycleCommittees: (request) => {
          held = request.committees?.ids ?? [];
          return { committees: held };
        },
      }),
    );
    const website = () =>
      screen.getByRole<HTMLInputElement>("checkbox", { name: /Website/ });

    await user.click(await screen.findByRole("checkbox", { name: /Website/ }));
    await waitFor(() => expect(website().checked).toBe(false));
    // The save is read back before anyone else changes it.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    await waitFor(() => expect(website().disabled).toBe(false));

    held = [CommitteeId.EVENTS, CommitteeId.WEBSITE];
    await act(() => queryClient.invalidateQueries());

    await waitFor(() => expect(website().checked).toBe(true));
  });

  it("reads theirs when the change is refused", async () => {
    const user = userEvent.setup();
    let held = [CommitteeId.EVENTS];
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => cycles(held),
        list: () => ({ rows: [] }),
        setCycleCommittees: () => {
          held = [CommitteeId.WEBSITE];
          throw new ConnectError("Refused.", Code.Aborted);
        },
      }),
    );

    await user.click(
      await screen.findByRole("checkbox", { name: /Marketing/ }),
    );

    await waitFor(() =>
      expect(
        screen.getByRole<HTMLInputElement>("checkbox", { name: /Website/ })
          .checked,
      ).toBe(true),
    );
    expect(toast.error).toHaveBeenCalledWith("Refused.");
  });
});

describe("interview notes saved by someone else", () => {
  it("keeps the unsaved notes and says they changed", async () => {
    const user = userEvent.setup();
    let officerNotes = "Theirs.";
    const { queryClient } = renderWithRpc(
      <CommitteeApplication applicationId="a1" />,
      (router) =>
        router.service(CommitteeService, {
          byId: () => ({
            ...answer(CommitteeStatus.SUBMITTED),
            email: "ada@gatech.edu",
            officerNotes,
          }),
        }),
    );
    const notes =
      await screen.findByLabelText<HTMLTextAreaElement>("Interview notes");
    await user.type(notes, " Mine.");

    officerNotes = "Theirs, again.";
    await act(() => queryClient.invalidateQueries());

    expect(
      await screen.findByText(/Someone else saved these notes\./),
    ).toBeTruthy();
    expect(notes.value).toBe("Theirs. Mine.");
  });

  it("says which notes it was edited from, so theirs are not replaced", async () => {
    const user = userEvent.setup();
    let officerNotes = "Old.";
    const expected: (string | undefined)[] = [];
    renderWithRpc(<CommitteeApplication applicationId="a1" />, (router) =>
      router.service(CommitteeService, {
        byId: () => ({
          ...answer(CommitteeStatus.SUBMITTED),
          email: "ada@gatech.edu",
          officerNotes,
        }),
        setNotes: ({ expectedNotes }) => {
          expected.push(expectedNotes);
          throw new ConnectError("Refused.", Code.Aborted);
        },
      }),
    );
    const notes =
      await screen.findByLabelText<HTMLTextAreaElement>("Interview notes");
    await user.type(notes, " Mine.");
    officerNotes = "Theirs.";
    await user.click(screen.getByRole("button", { name: "Save notes" }));

    expect(
      await screen.findByText(
        /Someone else saved these notes\. Copy your text/,
      ),
    ).toBeTruthy();
    expect(expected).toEqual(["Old."]);
    expect(notes.value).toBe("Old. Mine.");
  });
});

describe("a status someone else has changed", () => {
  it("says which status it was changed from, and reads theirs when refused", async () => {
    const user = userEvent.setup();
    let status = CommitteeStatus.SUBMITTED;
    const expected: (CommitteeStatus | undefined)[] = [];
    renderWithRpc(<CommitteeApplication applicationId="a1" />, (router) =>
      router.service(CommitteeService, {
        byId: () => ({ ...answer(status), email: "ada@gatech.edu" }),
        setStatus: ({ expectedStatus }) => {
          expected.push(expectedStatus);
          status = CommitteeStatus.DECLINED;
          throw new ConnectError("Refused.", Code.Aborted);
        },
      }),
    );

    await user.click(
      await screen.findByRole("button", { name: "Interviewing" }),
    );

    // The badge and the button.
    await waitFor(() =>
      expect(screen.getAllByText("Declined")).toHaveLength(2),
    );
    expect(expected).toEqual([CommitteeStatus.SUBMITTED]);
    expect(toast.error).toHaveBeenCalledWith("Refused.");
  });
});

describe("a withdrawn application", () => {
  it("offers no status to change to, and still takes notes", async () => {
    renderWithRpc(<CommitteeApplication applicationId="a1" />, (router) =>
      router.service(CommitteeService, {
        byId: () => ({
          ...answer(CommitteeStatus.WITHDRAWN),
          email: "ada@gatech.edu",
        }),
      }),
    );

    expect(
      await screen.findByText("This application was withdrawn."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Interviewing" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Accepted" })).toBeNull();
    expect(screen.getByRole("button", { name: "Save notes" })).toBeTruthy();
  });
});
