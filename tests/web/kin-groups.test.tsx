import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, mock, vi } from "bun:test";

import {
  MentorshipRole,
  MentorshipService,
  type KinGroup,
} from "../../packages/contract/src/gen/buzz/v1/mentorship_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const group = (over: Record<string, unknown>) => ({
  id: "g1",
  semester: "fall-2026",
  name: "Honeycomb",
  description: "Thursday boba.",
  capacity: 6,
  isOpen: true,
  memberCount: 2,
  points: 15,
  mentors: ["Mina Mentor"],
  ...over,
});

const state = {
  groups: [] as ReturnType<typeof group>[],
  myGroup: undefined as
    Pick<KinGroup, "id" | "name" | "description" | "members"> | undefined,
  joined: [] as string[],
};

const goes = (router: Parameters<Parameters<typeof renderWithRpc>[1]>[0]) =>
  router.service(MentorshipService, {
    groups: () => ({ groups: state.groups }),
    myGroup: () => ({ group: state.myGroup }),
    joinGroup: ({ groupId }) => {
      state.joined.push(groupId);
      return {};
    },
  });

import { KinGroups } from "../../sites/web/src/app/portal/(member)/mentorship/kin-groups";

afterEach(() => {
  cleanup();
  state.groups = [];
  state.myGroup = undefined;
  state.joined = [];
});

describe("KinGroups", () => {
  it("offers Join only on open groups with room", async () => {
    const user = userEvent.setup();
    state.groups = [
      group({}),
      group({ id: "g2", name: "Full House", capacity: 2 }),
      group({ id: "g3", name: "Roots", isOpen: false }),
    ];
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, goes);

    await user.click(
      await screen.findByRole("button", { name: "Join Honeycomb" }),
    );
    await waitFor(() => expect(state.joined).toEqual(["g1"]));
    expect(screen.queryByRole("button", { name: /Join Full House/ })).toBe(
      null,
    );
    expect(screen.queryByRole("button", { name: /Join Roots/ })).toBe(null);
    expect(screen.getByText("Full")).toBeTruthy();
    expect(screen.getByText("Invite-only")).toBeTruthy();
    expect(screen.getByText("Fall 2026")).toBeTruthy();
  });

  it("lets a long group name wrap on a narrow phone", async () => {
    state.groups = [group({})];
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, goes);

    const join = await screen.findByRole("button", { name: "Join Honeycomb" });
    expect(join.classList.contains("whitespace-normal")).toBe(true);
    expect(join.classList.contains("whitespace-nowrap")).toBe(false);
    expect(
      screen.getByText("Honeycomb").classList.contains("break-words"),
    ).toBe(true);
  });

  it("says a group with no limit has no seats to count", async () => {
    state.groups = [group({ capacity: undefined })];
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, goes);

    expect(await screen.findByText(/2 in group/)).toBeTruthy();
    expect(screen.getByText(/Mentors: Mina Mentor/)).toBeTruthy();
  });

  it("says when officers have not set up groups yet", async () => {
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, goes);

    expect(await screen.findByText("No kin groups yet")).toBeTruthy();
  });

  it("hides Join until the member has signed up", async () => {
    state.groups = [group({})];
    renderWithRpc(<KinGroups signedUp={false} term="Fall 2026" />, goes);

    expect(await screen.findByText(/Sign up above first/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Join/ })).toBe(null);
  });

  it("shows the member's own group with contact emails", async () => {
    state.groups = [group({})];
    state.myGroup = {
      id: "g1",
      name: "Honeycomb",
      description: undefined,
      members: [
        {
          userId: "u1",
          role: MentorshipRole.MENTOR,
          points: 15,
          name: "Mina Mentor",
          email: "mina@example.com",
        },
      ],
    } as NonNullable<typeof state.myGroup>;
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, goes);

    expect(
      (
        await screen.findByRole("link", { name: "mina@example.com" })
      ).getAttribute("href"),
    ).toBe("mailto:mina@example.com");
    expect(screen.getByText("mentor")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Leave group" })).toBeTruthy();
    expect(
      screen.getByText("Leave your group to switch, change role or withdraw."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Join/ })).toBe(null);
  });
});
