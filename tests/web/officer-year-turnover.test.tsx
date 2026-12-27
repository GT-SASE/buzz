import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  describe,
  expect,
  it,
  mock,
  setSystemTime,
  vi,
} from "bun:test";
import { createContext, useContext } from "react";

import { CommitteeService } from "../../packages/contract/src/gen/buzz/v1/committee_pb";
import {
  ElectionPhase,
  ElectionService,
} from "../../packages/contract/src/gen/buzz/v1/election_pb";
import { HeadshotService } from "../../packages/contract/src/gen/buzz/v1/headshot_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));
mock.module("~/app/portal/(member)/admin/elections/revalidate-board", () => ({
  revalidateBoard: async () => undefined,
}));
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/committees/revalidate-recruiting",
  () => ({ revalidateCommitteeRecruiting: async () => undefined }),
);

// Radix Select needs pointer capture and scrolling that happy-dom does not
// have, so the options stand in as buttons that report the chosen value.
mock.module("~/components/ui/select", () => {
  const Choose = createContext<(value: string) => void>(() => undefined);
  return {
    Select: ({
      onValueChange,
      children,
    }: {
      onValueChange: (value: string) => void;
      children: React.ReactNode;
    }) => <Choose.Provider value={onValueChange}>{children}</Choose.Provider>,
    SelectTrigger: ({ children }: { children: React.ReactNode }) => (
      <div>{children}</div>
    ),
    SelectValue: () => null,
    SelectContent: ({ children }: { children: React.ReactNode }) => (
      <div>{children}</div>
    ),
    SelectItem: ({
      value,
      children,
    }: {
      value: string;
      children: React.ReactNode;
    }) => {
      const choose = useContext(Choose);
      return (
        <button type="button" onClick={() => choose(value)}>
          {children}
        </button>
      );
    },
  };
});

const { CommitteeAdmin } =
  await import("~/app/portal/(member)/admin/committees/committee-admin");
const { ElectionAdmin } =
  await import("~/app/portal/(member)/admin/elections/election-admin");

afterEach(() => {
  cleanup();
  setSystemTime();
});

describe("opening recruiting in late December", () => {
  it("starts on the term the close date falls in, and keeps the officer's own pick", async () => {
    setSystemTime(new Date("2026-12-28T17:00:00Z"));
    const user = userEvent.setup();
    renderWithRpc(<CommitteeAdmin />, (router) =>
      router.service(CommitteeService, {
        cycles: () => ({
          current: "fall-2026",
          currentLabel: "Fall 2026",
          openable: [
            { id: "fall-2026", label: "Fall 2026" },
            { id: "spring-2027", label: "Spring 2027" },
          ],
          cycles: [],
        }),
      }),
    );

    expect(
      await screen.findByRole("button", {
        name: "Open Spring 2027 applications",
      }),
    ).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Fall 2026" }));
    const closes = screen.getByLabelText("Fall 2026 applications close", {
      exact: false,
    });
    fireEvent.change(closes, { target: { value: "2027-02-01T17:00" } });

    expect(
      screen.getByRole("button", { name: "Open Fall 2026 applications" }),
    ).toBeTruthy();
  });
});

describe("an earlier school year's election", () => {
  const mount = (phase: ElectionPhase, sent: ElectionPhase[] = []) =>
    renderWithRpc(<ElectionAdmin currentYear="2027-2028" />, (router) => {
      router.service(ElectionService, {
        years: () => ({ years: ["2027-2028", "2026-2027"] }),
        list: ({ year }) => ({
          elections:
            year === "2026-2027"
              ? [
                  {
                    id: "el1",
                    year,
                    title: "Board election",
                    phase,
                    positions: [{ id: "p1", title: "President" }],
                  },
                ]
              : [],
        }),
        setPhase: (request) => {
          sent.push(request.phase);
          return { id: "el1", phase: request.phase };
        },
      });
      router.service(HeadshotService, { seats: () => ({ seats: [] }) });
    });

  const pickLastYear = async () => {
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "2026-2027" }));
    expect(await screen.findByText("Board election")).toBeTruthy();
    return user;
  };

  it("can still be published, though no new one can be created", async () => {
    const sent: ElectionPhase[] = [];
    mount(ElectionPhase.CLOSED, sent);
    const user = await pickLastYear();

    expect(screen.queryByText("Read only")).toBeNull();
    expect(screen.queryByRole("button", { name: "New election" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Publish results" }));
    // The confirm's content is a lazy chunk the first time it opens.
    const dialog = await screen.findByRole(
      "alertdialog",
      {},
      { timeout: 10_000 },
    );
    expect(dialog.textContent).toContain("Members do not see the counts.");
    await user.click(
      within(dialog).getByRole("button", { name: "Publish results" }),
    );

    await waitFor(() => expect(sent).toEqual([ElectionPhase.PUBLISHED]));
  });

  it("offers no step that members could not see while it still takes nominations", async () => {
    mount(ElectionPhase.NOMINATING);
    await pickLastYear();

    expect(screen.getByRole("button", { name: "Delete" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Open voting" })).toBeNull();
    expect(screen.queryByRole("button", { name: /positions/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /schedule/i })).toBeNull();
  });

  it("is read only once published", async () => {
    mount(ElectionPhase.PUBLISHED);
    await pickLastYear();

    expect(screen.getByText("Read only")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
  });
});
