import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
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
  MentorshipRole,
  MentorshipService,
  MentorshipStatus,
  type MentorshipServiceAssignGroupRequest,
  type MentorshipServiceAwardPointsRequest,
  type MentorshipServiceCreateGroupRequest,
  type MentorshipServiceExpressInterestRequest,
  type MentorshipServiceSetStatusRequest,
} from "../../packages/contract/src/gen/buzz/v1/mentorship_pb";
import { renderWithRpc } from "../helpers/rpc";

const toast = { success: vi.fn(), error: vi.fn() };
mock.module("sonner", () => ({ toast }));

const { MentorshipSignup } =
  await import("../../sites/web/src/app/portal/(member)/mentorship/mentorship-signup");
const { MentorshipRoster } =
  await import("../../sites/web/src/app/portal/(member)/admin/mentorship/mentorship-roster");
const { KinGroupManager } =
  await import("../../sites/web/src/app/portal/(member)/admin/mentorship/kin-group-manager");
const { toMine, toRoster, toMyGroup } =
  await import("../../sites/web/src/rpc/mentorship");

const AT = timestampFromDate(new Date("2026-11-30T17:00:00Z"));
type Router = Parameters<Parameters<typeof renderWithRpc>[1]>[0];

beforeEach(() => {
  toast.success.mockClear();
  toast.error.mockClear();
});
afterEach(cleanup);

const signup = (over: Record<string, unknown>) => ({
  userId: "u1",
  year: "2026-2027",
  role: MentorshipRole.MENTEE,
  status: MentorshipStatus.INTERESTED,
  points: 0,
  createdAt: AT,
  updatedAt: AT,
  ...over,
});

describe("the member's SASE KIN signup on Go", () => {
  function member(
    mine: Record<string, unknown> | undefined,
    sent: MentorshipServiceExpressInterestRequest[],
    refuse?: ConnectError,
  ) {
    return (router: Router) =>
      router.service(MentorshipService, {
        mine: () => ({ signup: mine }),
        groups: () => ({ groups: [] }),
        myGroup: () => ({}),
        expressInterest: (request) => {
          sent.push(request);
          if (refuse) throw refuse;
          return { signup: signup({}) };
        },
      });
  }

  it("signs a member up as the role they pick, with the note trimmed", async () => {
    const user = userEvent.setup();
    const sent: MentorshipServiceExpressInterestRequest[] = [];
    renderWithRpc(
      <MentorshipSignup name="Ada" term="Fall 2026" />,
      member(undefined, sent),
    );

    await user.click(await screen.findByLabelText(/^Mentor/));
    await user.type(
      screen.getByLabelText("Notes for the board"),
      "  CS, 3rd year ",
    );
    await user.click(screen.getByRole("button", { name: "Sign up" }));

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({
      role: MentorshipRole.MENTOR,
      note: "CS, 3rd year",
    });
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Signed up."),
    );
  });

  it("shows Go's sentence under the form when the signup is refused", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <MentorshipSignup name="Ada" term="Fall 2026" />,
      member(
        undefined,
        [],
        new ConnectError(
          "Leave your kin group first.",
          Code.FailedPrecondition,
        ),
      ),
    );

    await user.click(await screen.findByRole("button", { name: "Sign up" }));

    expect(await screen.findByText("Leave your kin group first.")).toBeTruthy();
  });

  it("locks the form for a member an officer enrolled", async () => {
    renderWithRpc(
      <MentorshipSignup name="Ada" term="Fall 2026" />,
      member(signup({ status: MentorshipStatus.ENROLLED, points: 10 }), []),
    );

    expect(await screen.findByText("An officer can place you.")).toBeTruthy();
    expect(screen.getByText(/Ask an officer to change your role/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Sign up" })).toBeNull();
  });

  const enrolledWith = (group: Record<string, unknown>) => (router: Router) =>
    router.service(MentorshipService, {
      mine: () => ({ signup: signup({ status: MentorshipStatus.ENROLLED }) }),
      groups: () => ({ groups: [{ id: "g1", name: "Honeycomb", ...group }] }),
      myGroup: () => ({}),
    });

  it("tells an enrolled member with no group to pick one that is open", async () => {
    renderWithRpc(
      <MentorshipSignup name="Ada" term="Spring 2027" />,
      enrolledWith({ isOpen: true }),
    );

    expect(
      await screen.findByText(
        "Pick a kin group below, or an officer can place you.",
      ),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Join Honeycomb" })).toBeTruthy();
  });

  it.each([
    ["invite-only", { isOpen: false }],
    ["full", { isOpen: true, capacity: 1, memberCount: 1 }],
  ])("names only the officer when the group is %s", async (_, group) => {
    renderWithRpc(
      <MentorshipSignup name="Ada" term="Spring 2027" />,
      enrolledWith(group),
    );

    expect(await screen.findByText("Honeycomb")).toBeTruthy();
    expect(screen.getByText("An officer can place you.")).toBeTruthy();
  });

  it("keeps what is typed when reading the signup again fails", async () => {
    const user = userEvent.setup();
    let down = false;
    const { queryClient } = renderWithRpc(
      <MentorshipSignup name="Ada" term="Fall 2026" />,
      (router) =>
        router.service(MentorshipService, {
          mine: () => {
            if (down)
              throw new ConnectError("Backend unavailable.", Code.Unavailable);
            return {};
          },
          groups: () => ({ groups: [] }),
          myGroup: () => ({}),
        }),
    );
    const note = await screen.findByLabelText<HTMLTextAreaElement>(
      "Notes for the board",
    );
    await user.type(note, "CS");

    down = true;
    await act(() => queryClient.invalidateQueries());
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(
      screen.getByLabelText<HTMLTextAreaElement>("Notes for the board").value,
    ).toBe("CS");
  });
});

describe("the officer's roster on Go", () => {
  const roster =
    (
      rows: Record<string, unknown>[],
      seen: {
        status: MentorshipServiceSetStatusRequest[];
        award: MentorshipServiceAwardPointsRequest[];
        assign: MentorshipServiceAssignGroupRequest[];
      },
    ) =>
    (router: Router) =>
      router.service(MentorshipService, {
        list: () => ({ rows }),
        groups: () => ({
          groups: [
            {
              id: "g1",
              name: "Honeycomb",
              isOpen: true,
              memberCount: 1,
              mentors: [],
            },
          ],
        }),
        setStatus: (request) => {
          seen.status.push(request);
          return { signup: signup({}) };
        },
        awardPoints: (request) => {
          seen.award.push(request);
          return { signup: signup({ points: 12 }) };
        },
        assignGroup: (request) => {
          seen.assign.push(request);
          return {};
        },
      });
  const row = (over: Record<string, unknown>) => ({
    userId: "u1",
    role: MentorshipRole.MENTEE,
    status: MentorshipStatus.INTERESTED,
    points: 0,
    createdAt: AT,
    email: "ada@example.com",
    ...over,
  });

  it("enrolls a signup and awards points to an enrolled member", async () => {
    const user = userEvent.setup();
    const seen = {
      status: [] as MentorshipServiceSetStatusRequest[],
      award: [] as MentorshipServiceAwardPointsRequest[],
      assign: [] as MentorshipServiceAssignGroupRequest[],
    };
    renderWithRpc(
      <MentorshipRoster semester="fall-2026" readOnly={false} />,
      roster(
        [
          row({ name: "Ada", note: "Hello" }),
          row({
            userId: "u2",
            email: "bo@example.com",
            status: MentorshipStatus.ENROLLED,
            points: 7,
          }),
        ],
        seen,
      ),
    );

    await user.click(
      (await screen.findAllByRole("button", { name: "Enroll" }))[0]!,
    );
    await waitFor(() => expect(seen.status).toHaveLength(1));
    expect(seen.status[0]).toMatchObject({
      userId: "u1",
      status: MentorshipStatus.ENROLLED,
    });

    await user.click(
      (await screen.findAllByRole("button", { name: "+5 pts" }))[0]!,
    );
    await waitFor(() => expect(seen.award).toHaveLength(1));
    expect(seen.award[0]).toMatchObject({ userId: "u2", points: 5 });
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Now 12 KIN points."),
    );
  });

  it("says who is in no group when the semester is past", async () => {
    renderWithRpc(
      <MentorshipRoster semester="fall-2026" readOnly />,
      roster([row({ groupId: "g1" }), row({ userId: "u2", email: "x@y.z" })], {
        status: [],
        award: [],
        assign: [],
      }),
    );

    expect(await screen.findAllByText("Honeycomb")).not.toHaveLength(0);
    expect(screen.getAllByText("No group")).not.toHaveLength(0);
    expect(screen.queryByRole("button", { name: "Enroll" })).toBeNull();
  });
});

describe("the officer's kin groups on Go", () => {
  it("creates a group with no seat limit, left open", async () => {
    const user = userEvent.setup();
    const created: MentorshipServiceCreateGroupRequest[] = [];
    renderWithRpc(
      <KinGroupManager semester="fall-2026" readOnly={false} />,
      (router) =>
        router.service(MentorshipService, {
          groups: () => ({ groups: [] }),
          list: () => ({ rows: [] }),
          createGroup: (request) => {
            created.push(request);
            return { group: { id: "g9", name: request.name } };
          },
        }),
    );

    await user.click(
      await screen.findByRole("button", { name: "New kin group" }),
    );
    await user.type(await screen.findByLabelText("Group name"), "  Roots ");
    await user.click(screen.getByRole("button", { name: "Create group" }));

    await waitFor(() => expect(created).toHaveLength(1));
    expect(created[0]).toMatchObject({ name: "Roots", isOpen: true });
    expect(created[0]?.capacity).toBeUndefined();
    expect(created[0]?.description).toBeUndefined();
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Group created."),
    );
  });

  it("keeps a half-typed group through a press outside the dialog", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <KinGroupManager semester="fall-2026" readOnly={false} />,
      (router) =>
        router.service(MentorshipService, {
          groups: () => ({ groups: [] }),
          list: () => ({ rows: [] }),
        }),
    );
    await user.click(
      await screen.findByRole("button", { name: "New kin group" }),
    );
    const name = await screen.findByLabelText("Group name");
    // The dialog starts listening for outside presses a tick after it opens,
    // and acts on one when its click lands.
    const tick = () =>
      act(() => new Promise((resolve) => setTimeout(resolve, 0)));
    await tick();
    await user.type(name, "Roots");

    fireEvent.pointerDown(document.body);
    fireEvent.click(document.body);
    await tick();

    expect(screen.getByLabelText<HTMLInputElement>("Group name").value).toBe(
      "Roots",
    );
  });

  it("says what the edit was opened from, and keeps the text when refused", async () => {
    const user = userEvent.setup();
    let description = "Mondays";
    const opened: (string | undefined)[] = [];
    renderWithRpc(
      <KinGroupManager semester="fall-2026" readOnly={false} />,
      (router) =>
        router.service(MentorshipService, {
          groups: () => ({
            groups: [{ id: "g1", name: "Roots", description, isOpen: true }],
          }),
          list: () => ({ rows: [] }),
          updateGroup: (request) => {
            opened.push(request.opened?.description);
            throw new ConnectError("Refused.", Code.Aborted);
          },
        }),
    );

    await user.click(
      await screen.findByRole("button", { name: "More for Roots" }),
    );
    await user.click(screen.getByRole("button", { name: "Edit Roots" }));
    const field =
      await screen.findByLabelText<HTMLTextAreaElement>("Description");
    await user.type(field, " at 6");
    description = "Fridays";
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    // The list behind the dialog reads theirs; the form keeps what was typed.
    expect(await screen.findByText("Fridays")).toBeTruthy();
    expect(field.value).toBe("Mondays at 6");
    await user.click(
      await screen.findByRole("button", { name: "Save changes" }),
    );
    await waitFor(() => expect(opened).toEqual(["Mondays", "Mondays"]));
  });

  it("starts the next save from one whose answer was lost", async () => {
    const user = userEvent.setup();
    let description = "Mondays";
    const opened: (string | undefined)[] = [];
    renderWithRpc(
      <KinGroupManager semester="fall-2026" readOnly={false} />,
      (router) =>
        router.service(MentorshipService, {
          groups: () => ({
            groups: [{ id: "g1", name: "Roots", description, isOpen: true }],
          }),
          list: () => ({ rows: [] }),
          updateGroup: (request) => {
            opened.push(request.opened?.description);
            description = request.description ?? "";
            throw new ConnectError("Lost.", Code.Unavailable);
          },
        }),
    );

    await user.click(
      await screen.findByRole("button", { name: "More for Roots" }),
    );
    await user.click(screen.getByRole("button", { name: "Edit Roots" }));
    const field =
      await screen.findByLabelText<HTMLTextAreaElement>("Description");
    await user.type(field, " at 6");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText("Mondays at 6", { selector: "p" }),
    ).toBeTruthy();

    await user.type(field, " pm");
    await user.click(
      await screen.findByRole("button", { name: "Save changes" }),
    );
    await waitFor(() => expect(opened).toEqual(["Mondays", "Mondays at 6"]));
  });

  it("tells the officer how many groups a copy made", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <KinGroupManager semester="fall-2026" readOnly={false} />,
      (router) =>
        router.service(MentorshipService, {
          groups: () => ({ groups: [] }),
          list: () => ({ rows: [] }),
          carryForwardGroups: () => ({
            from: "spring-2026",
            to: "fall-2026",
            created: 2,
            skipped: 1,
          }),
        }),
    );

    await user.click(
      await screen.findByRole("button", { name: /Copy last semester/ }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Copy groups" }),
    );

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        "Copied 2 groups from Spring 2026, 1 already here.",
      ),
    );
  });
});

describe("Go's answers as the SASE KIN pages read them", () => {
  it("reads no signup, and no group, as null", () => {
    expect(
      toMine({ $typeName: "buzz.v1.MentorshipServiceMineResponse" }),
    ).toBeNull();
    expect(
      toMyGroup({ $typeName: "buzz.v1.MentorshipServiceMyGroupResponse" }),
    ).toBeNull();
  });

  it("names a roster row's role and status and leaves what is unset null", () => {
    const [first] = toRoster({
      $typeName: "buzz.v1.MentorshipServiceListResponse",
      rows: [
        {
          $typeName: "buzz.v1.MentorshipRosterRow",
          userId: "u1",
          role: MentorshipRole.MENTOR,
          status: MentorshipStatus.WITHDRAWN,
          points: 3,
          createdAt: AT,
          email: "a@b.c",
        },
      ],
    });
    expect(first).toEqual({
      userId: "u1",
      role: "mentor",
      status: "withdrawn",
      note: null,
      points: 3,
      name: null,
      email: "a@b.c",
      groupId: null,
    });
  });
});
