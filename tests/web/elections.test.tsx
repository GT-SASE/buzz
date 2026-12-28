import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  act,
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
  setSystemTime,
  vi,
} from "bun:test";

import {
  CandidateOutcome,
  CandidateStatus,
  ElectionPhase,
  ElectionService,
  type ElectionServiceCurrentResponseSchema,
  type ElectionServiceListResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/election_pb";
import { HeadshotService } from "../../packages/contract/src/gen/buzz/v1/headshot_pb";
import { NoticeChannel } from "../../packages/contract/src/gen/buzz/v1/notice_pb";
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
const revalidateBoard = vi.fn(async () => undefined);
mock.module("~/app/portal/(member)/admin/elections/revalidate-board", () => ({
  revalidateBoard,
}));

const { ElectionsView } =
  await import("~/app/portal/(member)/elections/elections-view");
const { ElectionAdmin } =
  await import("~/app/portal/(member)/admin/elections/election-admin");

type Current = MessageInitShape<typeof ElectionServiceCurrentResponseSchema>;
type Listed = MessageInitShape<typeof ElectionServiceListResponseSchema>;

const at = (iso: string) => timestampFromDate(new Date(iso));

let current: Current;
let listed: Listed;
let seats: { userId: string; name: string; role: string; hasPhoto: boolean }[];
const handlers = {
  current: vi.fn(),
  nominate: vi.fn(),
  setPhase: vi.fn(),
  configure: vi.fn(),
  setCandidateStatus: vi.fn(),
  list: vi.fn(),
  exportTally: vi.fn(),
  vote: vi.fn(),
  renamePosition: vi.fn(),
  addPosition: vi.fn(),
};
let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];

beforeEach(() => {
  toastSuccess.mockReset();
  toastWarning.mockReset();
  toastError.mockReset();
  revalidateBoard.mockClear();
  seats = [];
  for (const handler of Object.values(handlers)) handler.mockReset();
  handlers.nominate.mockReturnValue({ id: "c9" });
  handlers.setPhase.mockImplementation((request: { phase: ElectionPhase }) => ({
    id: "el1",
    phase: request.phase,
    notice: { sent: 5, channel: NoticeChannel.POSTED },
  }));
  handlers.configure.mockReturnValue({ id: "el1" });
  handlers.vote.mockReturnValue({ positionId: "p1" });
  handlers.renamePosition.mockReturnValue({ id: "p1" });
  handlers.addPosition.mockReturnValue({ id: "p2" });
  handlers.setCandidateStatus.mockImplementation(
    (request: { candidateId: string; status: CandidateStatus }) => ({
      id: request.candidateId,
      status: request.status,
    }),
  );
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(ElectionService, {
      current: () => {
        handlers.current();
        return current;
      },
      nominate: (request) => handlers.nominate(request),
      vote: (request) => handlers.vote(request),
      renamePosition: (request) => handlers.renamePosition(request),
      addPosition: (request) => handlers.addPosition(request),
      setPhase: (request) => handlers.setPhase(request),
      configure: (request) => handlers.configure(request),
      setCandidateStatus: (request) => handlers.setCandidateStatus(request),
      list: (request) => {
        handlers.list(request);
        return listed;
      },
      years: () => ({ years: ["2026-2027", "2025-2026"] }),
    });
    service(HeadshotService, {
      seats: () => ({ seats }),
      // Go deletes the photo; the next read of the seats shows none.
      remove: (request) => {
        seats = seats.map((seat) =>
          seat.userId === request.userId ? { ...seat, hasPhoto: false } : seat,
        );
        return { userId: request.userId };
      },
    });
  }));
});
afterEach(cleanup);

describe("the member's elections page", () => {
  it("shows what Go says: the phase, the schedule and who is running", async () => {
    current = {
      year: "2026-2027",
      checkIns: 2,
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.NOMINATING,
          opensAt: at("2026-11-05T19:00:00Z"),
          minCheckIns: 2,
          eligible: true,
          positions: [
            {
              id: "p1",
              title: "President",
              candidates: [{ id: "c1", name: "Ada", statement: "Hi" }],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    expect(await screen.findByText("Board election")).toBeTruthy();
    expect(screen.getByText("Taking nominations")).toBeTruthy();
    expect(document.body.textContent).toContain("Voting opens Thu, Nov 5");
    expect(document.body.textContent).toContain("Running: Ada");
    expect(document.body.textContent).toContain(
      "You have enough check-ins to vote.",
    );
  });

  it("sends a nomination, says so, and asks for the page again", async () => {
    const user = userEvent.setup();
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.NOMINATING,
          positions: [{ id: "p1", title: "President" }],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Run for President" }),
    );
    await user.type(
      screen.getByLabelText("Why you, in a few sentences"),
      "I can run a meeting",
    );
    await user.click(screen.getByRole("button", { name: "Submit nomination" }));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Nomination sent to the officers.",
      ),
    );
    expect(handlers.nominate).toHaveBeenCalledWith(
      expect.objectContaining({
        positionId: "p1",
        statement: "I can run a meeting",
      }),
    );
    await waitFor(() => expect(handlers.current).toHaveBeenCalledTimes(2));
  });

  it("asks for a candidate before a vote can be cast", async () => {
    current = {
      year: "2026-2027",
      checkIns: 2,
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.VOTING,
          eligible: true,
          positions: [
            {
              id: "p1",
              title: "President",
              candidates: [{ id: "c1", name: "Ada", statement: "Hi" }],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    const vote = await screen.findByRole("button", {
      name: "Cast vote for President",
    });
    expect(vote.getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByText("Choose a candidate.")).toBeTruthy();
  });

  it("shows that voting closed when a vote is refused for it", async () => {
    const user = userEvent.setup();
    const election = (phase: ElectionPhase): Current => ({
      year: "2026-2027",
      checkIns: 2,
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase,
          eligible: true,
          positions: [
            {
              id: "p1",
              title: "President",
              candidates: [{ id: "c1", name: "Ada", statement: "Hi" }],
            },
          ],
        },
      ],
    });
    current = election(ElectionPhase.VOTING);
    handlers.vote.mockImplementation(() => {
      current = election(ElectionPhase.CLOSED);
      throw new ConnectError(
        "Voting is not open for this election.",
        Code.FailedPrecondition,
      );
    });
    render(<ElectionsView />, { wrapper });

    await user.click(await screen.findByRole("radio"));
    await user.click(
      screen.getByRole("button", { name: "Cast vote for President" }),
    );
    await user.click(await confirmButton("Cast vote"));

    expect(await screen.findByText("Counting votes")).toBeTruthy();
    expect(toastError).toHaveBeenCalledWith(
      "Voting is not open for this election.",
    );
  });

  it("shows the member's own candidacy by its status", async () => {
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.NOMINATING,
          positions: [
            {
              id: "p1",
              title: "President",
              mine: {
                id: "c1",
                status: CandidateStatus.PENDING,
                statement: "Pick me",
              },
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    expect(await screen.findByText("Waiting for officer review")).toBeTruthy();
    expect(screen.getByText("Pick me")).toBeTruthy();
  });

  it("ranks the results by votes once they are published, and marks a tie", async () => {
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.PUBLISHED,
          positions: [
            {
              id: "p1",
              title: "President",
              candidates: [
                { id: "a", name: "Ada", votes: 4 },
                {
                  id: "b",
                  name: "Bo",
                  votes: 9,
                  outcome: CandidateOutcome.TIED,
                },
                {
                  id: "c",
                  name: "Cy",
                  votes: 9,
                  outcome: CandidateOutcome.TIED,
                },
              ],
            },
            {
              id: "p2",
              title: "Treasurer",
              candidates: [
                {
                  id: "d",
                  name: "Di",
                  votes: 3,
                  outcome: CandidateOutcome.WON,
                },
                { id: "e", name: "Ed", votes: 1 },
              ],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    await screen.findByText("Results");
    expect(screen.getAllByText("Tied")).toHaveLength(2);
    expect(screen.getAllByText("Elected")).toHaveLength(1);
  });

  it("shows points and a tie for the last seat where several win", async () => {
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.PUBLISHED,
          positions: [
            {
              id: "p1",
              title: "Events Director",
              seats: 2,
              candidates: [
                {
                  id: "a",
                  name: "Ada",
                  votes: 9,
                  outcome: CandidateOutcome.WON,
                },
                {
                  id: "b",
                  name: "Bo",
                  votes: 4,
                  outcome: CandidateOutcome.TIED,
                },
                {
                  id: "c",
                  name: "Cy",
                  votes: 4,
                  outcome: CandidateOutcome.TIED,
                },
                { id: "d", name: "Di", votes: 1 },
              ],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    await screen.findByText("Results");
    expect(screen.getByText("2 seats, counted by points.")).toBeTruthy();
    expect(screen.getAllByText("Tied for the last seat")).toHaveLength(2);
    expect(screen.getAllByText("Elected")).toHaveLength(1);
    expect(document.body.textContent).toContain("9 points");
    expect(document.body.textContent).toContain("1 point");
  });

  it("ranks candidates by tapping them, and sends them in that order", async () => {
    const user = userEvent.setup();
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.VOTING,
          eligible: true,
          positions: [
            {
              id: "p1",
              title: "Events Director",
              seats: 2,
              candidates: [
                { id: "a", name: "Ada" },
                { id: "b", name: "Bo" },
                { id: "c", name: "Cy" },
              ],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });
    const hint = await screen.findByText(
      "Rank up to 2. Your first choice counts most.",
    );
    const group = screen.getByRole("group", {
      name: "Rank candidates for Events Director",
    });
    expect(group.getAttribute("aria-describedby")).toBe(hint.id);
    expect(screen.getByRole("status").textContent).toBe("");
    const person = (name: string) =>
      screen.getByRole("button", { name: new RegExp(`${name}$`) });
    const cast = () =>
      screen.getByRole("button", { name: "Cast vote for Events Director" });
    expect(cast().getAttribute("aria-disabled")).toBe("true");

    await user.click(person("Ada"));
    await user.click(person("Bo"));
    const full = "Tap one again to remove it.";
    expect(screen.getByRole("status").textContent).toBe(
      `2 of 2 ranked: 1st Ada, 2nd Bo. ${full}`,
    );
    // Both places are taken, so a third tap changes nothing.
    await user.click(person("Cy"));
    expect(person("Cy").getAttribute("aria-pressed")).toBe("false");
    expect(person("Cy").getAttribute("aria-disabled")).toBe("true");

    // Taking the first away moves the second up, by keyboard too.
    person("Ada").focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("status").textContent).toBe(
      "1 of 2 ranked: 1st Bo.",
    );
    // Removing the last choice is said too.
    await user.click(person("Bo"));
    expect(screen.getByRole("status").textContent).toBe("No one ranked.");
    await user.click(person("Bo"));
    await user.click(person("Cy"));
    expect(screen.getByRole("status").textContent).toBe(
      `2 of 2 ranked: 1st Bo, 2nd Cy. ${full}`,
    );

    await user.click(cast());
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog.textContent).toContain("1st: Bo2nd: Cy");
    await user.click(await confirmButton("Cast vote"));
    await waitFor(() => expect(handlers.vote).toHaveBeenCalledTimes(1));
    expect(handlers.vote.mock.calls[0]?.[0]).toMatchObject({
      positionId: "p1",
      candidateId: "",
      candidateIds: ["b", "c"],
    });
  });

  it("gives no ranking instruction to a member who cannot vote", async () => {
    current = {
      year: "2026-2027",
      elections: [
        {
          id: "el1",
          title: "Board election",
          phase: ElectionPhase.VOTING,
          eligible: false,
          positions: [
            {
              id: "p1",
              title: "Events Director",
              seats: 2,
              candidates: [{ id: "a", name: "Ada" }],
            },
          ],
        },
      ],
    };
    render(<ElectionsView />, { wrapper });

    const group = await screen.findByRole("group", {
      name: "Rank candidates for Events Director",
    });
    expect(group.getAttribute("aria-describedby")).toBeNull();
    expect(screen.queryByText(/^Rank up to/)).toBeNull();
  });

  it("says why the page could not load, in the server's words", async () => {
    handlers.current.mockImplementation(() => {
      throw new Error("never reached");
    });
    ({ wrapper } = rpcWrapper(({ service }) => {
      service(ElectionService, {
        current: () => {
          throw new ConnectError("Elections are down.", Code.Unavailable);
        },
      });
    }));
    render(<ElectionsView />, { wrapper });

    expect(await screen.findByText("Elections are down.")).toBeTruthy();
  });
});

/** The confirm step of a ConfirmDialog, which loads after the first click. */
const confirmButton = async (name: string) =>
  within(await screen.findByRole("alertdialog")).getByRole("button", { name });

describe("the officer's elections page", () => {
  const election = (
    phase: ElectionPhase,
    more: Listed["elections"] extends (infer E)[] | undefined ? E : never = {},
  ): Listed => ({
    elections: [
      {
        id: "el1",
        year: "2026-2027",
        title: "Board election",
        phase,
        minCheckIns: 1,
        positions: [
          {
            id: "p1",
            title: "President",
            candidates: [
              {
                id: "c1",
                name: "Ada",
                email: "ada@gatech.edu",
                statement: "Hi",
                status: CandidateStatus.APPROVED,
              },
            ],
          },
        ],
        ...more,
      },
    ],
  });

  it("lists an election with its schedule, and marks a flip that is stuck", async () => {
    listed = election(ElectionPhase.NOMINATING, {
      stuck: "Nobody is on the ballot.",
      opensAt: at("2026-11-05T19:00:00Z"),
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    expect(await screen.findByText("Board election")).toBeTruthy();
    expect(screen.getByText("Nominations open")).toBeTruthy();
    expect(document.body.textContent).toContain(
      "Voting opens: Thu, Nov 5, 2026",
    );
    expect(document.body.textContent).toContain("Voting closes: by hand");
    expect(
      screen.getByText(
        "Voting should have opened already. Nobody is on the ballot.",
      ),
    ).toBeTruthy();
    expect(document.body.textContent).toContain(
      "Voters: 1+ check-in this school year, list frozen when voting opens",
    );
  });

  it("asks before an approval that would open voting at once", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      stuck: "Approve at least one candidate before opening voting.",
      opensAt: at("2026-11-05T19:00:00Z"),
      positions: [
        {
          id: "p1",
          title: "President",
          candidates: [
            {
              id: "c1",
              name: "Ada",
              email: "ada@gatech.edu",
              statement: "Hi",
              status: CandidateStatus.PENDING,
            },
          ],
        },
      ],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    expect(
      await screen.findByText(
        "Voting should have opened already. Approving anyone opens voting now. To review everyone first, move the opening time.",
      ),
    ).toBeTruthy();
    await user.click(
      screen.getByRole("button", { name: "Approve Ada for President" }),
    );
    const confirm = await confirmButton("Approve and open voting");
    expect(handlers.setCandidateStatus).not.toHaveBeenCalled();
    await user.click(confirm);
    await waitFor(() =>
      expect(handlers.setCandidateStatus).toHaveBeenCalledTimes(1),
    );
    expect(handlers.setCandidateStatus.mock.calls[0]?.[0]).toMatchObject({
      candidateId: "c1",
      status: CandidateStatus.APPROVED,
    });
  });

  it("asks when the opening time passed while the page was open", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      opensAt: at("2099-11-05T19:00:00Z"),
      positions: [
        {
          id: "p1",
          title: "President",
          candidates: [
            {
              id: "c1",
              name: "Ada",
              email: "ada@gatech.edu",
              statement: "Hi",
              status: CandidateStatus.PENDING,
            },
          ],
        },
      ],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });
    const approve = await screen.findByRole("button", {
      name: "Approve Ada for President",
    });

    expect(approve.hasAttribute("aria-haspopup")).toBe(false);

    setSystemTime(new Date("2099-11-06T00:00:00Z"));
    try {
      await user.click(approve);
      await confirmButton("Approve and open voting");
      expect(handlers.setCandidateStatus).not.toHaveBeenCalled();
    } finally {
      setSystemTime();
    }
  });

  it("counts votes only for who was on the ballot", async () => {
    const nominee = (name: string, status: CandidateStatus, votes: number) => ({
      id: name,
      name,
      email: `${name}@gatech.edu`,
      statement: "Hi",
      status,
      votes,
    });
    listed = election(ElectionPhase.CLOSED, {
      positions: [
        {
          id: "p1",
          title: "President",
          candidates: [
            nominee("Ada", CandidateStatus.APPROVED, 3),
            nominee("Bo", CandidateStatus.REJECTED, 0),
            nominee("Cy", CandidateStatus.PENDING, 0),
          ],
        },
      ],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    expect(await screen.findByText("3 votes")).toBeTruthy();
    expect(screen.queryByText("0 votes")).toBeNull();
    expect(screen.getByText("rejected")).toBeTruthy();
    expect(screen.getByText("pending")).toBeTruthy();
  });

  it("names the nominee on each review button, and says what the review did", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      positions: [
        {
          id: "p1",
          title: "President",
          candidates: [
            {
              id: "c1",
              name: "Ada",
              email: "ada@gatech.edu",
              statement: "Hi",
              status: CandidateStatus.PENDING,
            },
          ],
        },
        {
          id: "p2",
          title: "Treasurer",
          candidates: [
            {
              id: "c2",
              email: "bo@gatech.edu",
              statement: "Hello",
              status: CandidateStatus.PENDING,
            },
          ],
        },
      ],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Approve Ada for President" }),
    );
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Candidate approved. They are on the ballot.",
      ),
    );
    expect(handlers.setCandidateStatus.mock.calls[0]?.[0]).toMatchObject({
      candidateId: "c1",
      status: CandidateStatus.APPROVED,
    });

    // Someone with no name is told apart by the address.
    await user.click(
      screen.getByRole("button", {
        name: "Reject bo@gatech.edu for Treasurer",
      }),
    );
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Candidate rejected. They are off the ballot.",
      ),
    );
    expect(handlers.setCandidateStatus.mock.calls[1]?.[0]).toMatchObject({
      candidateId: "c2",
      status: CandidateStatus.REJECTED,
    });
  });

  it("sets how many people win a position, on a new one and an old one", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING);
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });
    await user.click(
      await screen.findByRole("button", { name: "Edit positions" }),
    );
    // Taller than a small screen with many positions, so it scrolls.
    expect((await screen.findByRole("dialog")).className).toContain(
      "overflow-y-auto",
    );
    const dialog = within(screen.getByRole("dialog"));
    const [existing, added] = dialog.getAllByLabelText("How many people win?");

    await user.clear(existing!);
    await user.type(existing!, "3");
    await user.click(dialog.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(handlers.renamePosition).toHaveBeenCalledTimes(1),
    );
    expect(handlers.renamePosition.mock.calls[0]?.[0]).toMatchObject({
      positionId: "p1",
      title: "President",
      seats: 3,
    });

    expect((added as HTMLInputElement).value).toBe("1");
    await user.type(dialog.getByLabelText("New position"), "Events Director");
    await user.clear(added!);
    await user.type(added!, "2");
    await user.click(dialog.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(handlers.addPosition).toHaveBeenCalledTimes(1));
    expect(handlers.addPosition.mock.calls[0]?.[0]).toMatchObject({
      title: "Events Director",
      seats: 2,
    });
  });

  it.each(["New election", "Edit positions", "Schedule and eligibility"])(
    "keeps the %s dialog open through a press outside it",
    async (name) => {
      const user = userEvent.setup();
      listed = election(ElectionPhase.NOMINATING);
      render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });
      await user.click(await screen.findByRole("button", { name }));
      await screen.findByRole("dialog");
      // The dialog starts listening for outside presses a tick after it opens,
      // and acts on one when its click lands.
      const tick = () =>
        act(() => new Promise((resolve) => setTimeout(resolve, 0)));
      await tick();

      fireEvent.pointerDown(document.body);
      fireEvent.click(document.body);
      await tick();

      expect(screen.queryByRole("dialog")).not.toBeNull();
    },
  );

  it("lists who wins more than one seat before voting opens", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      positions: [
        { id: "p1", title: "President" },
        { id: "p2", title: "Events Director", seats: 3 },
      ],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Open voting" }),
    );
    const step = within(await screen.findByRole("alertdialog"));
    expect(step.getByText("Events Director: 3 winners")).toBeTruthy();
    expect(step.queryByText(/President/)).toBeNull();
    expect(step.queryByText("Every position has one winner.")).toBeNull();
  });

  it("lists who wins more than one seat in the schedule dialog too", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      positions: [{ id: "p2", title: "Events Director", seats: 3 }],
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Schedule and eligibility" }),
    );
    const dialog = within(await screen.findByRole("dialog"));
    expect(dialog.getByText("Events Director: 3 winners")).toBeTruthy();
  });

  it("opens voting after a confirm, and says how many emails went and that Discord was posted", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING);
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Open voting" }),
    );
    // An officer who forgot to set a count sees that nothing has two winners.
    const step = within(await screen.findByRole("alertdialog"));
    expect(step.getByText("Every position has one winner.")).toBeTruthy();
    await user.click(await confirmButton("Open voting"));

    await waitFor(() => expect(handlers.setPhase).toHaveBeenCalledTimes(1));
    expect(handlers.setPhase.mock.calls[0]?.[0]).toMatchObject({
      electionId: "el1",
      phase: ElectionPhase.VOTING,
    });
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Election updated. 5 emails sent to eligible members. Posted to Discord.",
      ),
    );
    expect(revalidateBoard).not.toHaveBeenCalled();
  });

  it("drops the public board's cache when results are published", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.CLOSED, {});
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Publish results" }),
    );
    await user.click(await confirmButton("Publish results"));

    await waitFor(() => expect(revalidateBoard).toHaveBeenCalledTimes(1));
    expect(handlers.setPhase.mock.calls[0]?.[0]).toMatchObject({
      phase: ElectionPhase.PUBLISHED,
    });
  });

  it("still says the results are published and drops the Publish button when the board's cache action throws", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.CLOSED, {});
    // Go moves the phase; the next list shows it.
    handlers.setPhase.mockImplementation(
      (request: { phase: ElectionPhase }) => {
        listed = election(request.phase, {});
        return { id: "el1", phase: request.phase };
      },
    );
    revalidateBoard.mockRejectedValueOnce(new Error("server action failed"));
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Publish results" }),
    );
    await user.click(await confirmButton("Publish results"));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Election updated."),
    );
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Publish results" })).toBe(
        null,
      ),
    );
    expect(toastWarning).toHaveBeenCalledWith(
      "Results published. The public board may take a moment to update.",
    );
    expect(toastError).not.toHaveBeenCalled();
    expect(handlers.setPhase).toHaveBeenCalledTimes(1);
  });

  it("still says the photo is gone and reads the seats again when the board's cache action throws", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.PUBLISHED, {});
    seats = [{ userId: "u1", name: "Ada", role: "President", hasPhoto: true }];
    revalidateBoard.mockRejectedValueOnce(new Error("server action failed"));
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Remove photo" }),
    );
    await user.click(await confirmButton("Remove photo"));

    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith(
        "Photo removed. The board shows their initials.",
      ),
    );
    expect(await screen.findByText(/, no photo/)).toBeTruthy();
    expect(toastWarning).toHaveBeenCalledWith(
      "The public board may take a moment to update.",
    );
    expect(toastError).not.toHaveBeenCalled();
  });

  it("points to the officer handover once results are published, with a link for a super admin", async () => {
    listed = election(ElectionPhase.PUBLISHED, {});
    render(<ElectionAdmin currentYear="2026-2027" superAdmin />, { wrapper });
    const link = await screen.findByRole("link", {
      name: "Run the officer handover.",
    });
    expect(link.getAttribute("href")).toBe("/portal/admin/handover");
    cleanup();

    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });
    expect(
      await screen.findByText(/Ask a super admin to run the officer handover/),
    ).toBeTruthy();
    expect(
      screen.queryByRole("link", { name: "Run the officer handover." }),
    ).toBeNull();
  });

  it("clears a time the officer blanks with its switch, and sends one they set", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      opensAt: at("2026-11-05T19:00:00Z"),
      closesAt: at("2026-11-12T19:00:00Z"),
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Schedule and eligibility" }),
    );
    const opens = await screen.findByLabelText(
      "Voting opens (Atlanta time, optional)",
    );
    const closes = screen.getByLabelText(
      "Voting closes (Atlanta time, optional)",
    );
    expect((opens as HTMLInputElement).value).toBe("2026-11-05T14:00");
    fireEvent.change(opens, { target: { value: "" } });
    fireEvent.change(closes, { target: { value: "2026-11-20T09:30" } });
    await user.click(screen.getByRole("button", { name: "Save schedule" }));

    await waitFor(() => expect(handlers.configure).toHaveBeenCalledTimes(1));
    const request = handlers.configure.mock.calls[0]?.[0];
    expect(request).toMatchObject({
      electionId: "el1",
      clearOpensAt: true,
    });
    expect(request.opensAt).toBeUndefined();
    expect(request.minCheckIns).toBeUndefined();
    // 09:30 in Atlanta in November is 14:30 UTC.
    expect(request.closesAt.seconds).toBe(
      BigInt(Date.parse("2026-11-20T14:30:00Z") / 1000),
    );
    expect(request.clearClosesAt).toBe(false);
    await waitFor(() =>
      expect(toastSuccess).toHaveBeenCalledWith("Schedule saved."),
    );
  });

  it("changes only the closing time while voting is open", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.VOTING, {
      closesAt: at("2026-11-12T19:00:00Z"),
      rollSize: 12,
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Change closing time" }),
    );
    expect(
      screen.queryByLabelText("Voting opens (Atlanta time, optional)"),
    ).toBeNull();
    fireEvent.change(
      screen.getByLabelText("Voting closes (Atlanta time, optional)"),
      { target: { value: "2026-11-13T14:00" } },
    );
    await user.click(screen.getByRole("button", { name: "Save schedule" }));

    await waitFor(() => expect(handlers.configure).toHaveBeenCalledTimes(1));
    const request = handlers.configure.mock.calls[0]?.[0];
    expect(request.closesAt).toBeDefined();
    expect(request.clearOpensAt).toBe(false);
    expect(request.opensAt).toBeUndefined();
    expect(request.minCheckIns).toBeUndefined();
    expect(document.body.textContent).toContain(
      "12 eligible voters, list frozen",
    );
  });

  it("sends only the schedule fields the officer changed", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING, {
      opensAt: at("2026-11-05T19:00:00Z"),
      closesAt: at("2026-11-12T19:00:00Z"),
    });
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Schedule and eligibility" }),
    );
    fireEvent.change(
      await screen.findByLabelText("Voting closes (Atlanta time, optional)"),
      { target: { value: "2026-11-20T09:30" } },
    );
    await user.click(screen.getByRole("button", { name: "Save schedule" }));

    await waitFor(() => expect(handlers.configure).toHaveBeenCalledTimes(1));
    const request = handlers.configure.mock.calls[0]?.[0];
    expect(request.closesAt).toBeDefined();
    expect(request.opensAt).toBeUndefined();
    expect(request.clearOpensAt).toBe(false);
    expect(request.minCheckIns).toBeUndefined();
  });

  it("closes without a request when the schedule is saved unchanged", async () => {
    const user = userEvent.setup();
    listed = election(ElectionPhase.NOMINATING);
    render(<ElectionAdmin currentYear="2026-2027" />, { wrapper });

    await user.click(
      await screen.findByRole("button", { name: "Schedule and eligibility" }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Save schedule" }),
    );

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(handlers.configure).not.toHaveBeenCalled();
  });
});
