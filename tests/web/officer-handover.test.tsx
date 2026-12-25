import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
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

import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";
import { renderWithRpc } from "../helpers/rpc";

const toasts: string[] = [];
mock.module("sonner", () => ({
  toast: {
    success: (message: string) => toasts.push(message),
    error: (message: string) => toasts.push(message),
    warning: (message: string) => toasts.push(message),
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
const replace = vi.fn();
mock.module("next/navigation", () => ({
  useRouter: () => ({ replace, push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/admin/handover",
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
}));
const revalidateBoard = vi.fn(async () => undefined);
mock.module("~/app/portal/(member)/admin/elections/revalidate-board", () => ({
  revalidateBoard,
}));
mock.module("~/app/portal/(member)/settings/remove-own-account", () => ({
  removeOwnAccount: async () => null,
}));

const { HandoverList } =
  await import("~/app/portal/(member)/admin/handover/handover-list");
const { MemberDetail } =
  await import("~/app/portal/(member)/admin/members/[id]/member-detail");
const { RemoveAccountSettings } =
  await import("~/app/portal/(member)/settings/remove-account-settings");

beforeEach(() => {
  toasts.length = 0;
  replace.mockClear();
  revalidateBoard.mockClear();
});
afterEach(cleanup);

const person = (id: string, name: string, role: Role, extra = {}) => ({
  id,
  name,
  email: `${id}@example.com`,
  role,
  ...extra,
});

/** The row of the person with this name. */
const row = async (name: string) =>
  within(
    (await screen.findByRole("link", { name })).closest("li") as HTMLElement,
  );

describe("the handover list", () => {
  it("flags who to review and gives nothing to do on your own row", async () => {
    renderWithRpc(<HandoverList viewerId="me" />, (router) => {
      router.service(MemberService, {
        handover: () => ({
          resultsPublished: true,
          people: [
            person("me", "Sam Super", Role.SUPER_ADMIN, {
              seats: ["President"],
            }),
            person("old", "Olga Old", Role.ADMIN, {
              graduationYear: 2025,
              graduationPassed: true,
              lastCheckInAt: timestampFromDate(
                new Date("2025-03-01T18:00:00Z"),
              ),
            }),
          ],
        }),
      });
    });

    const old = await row("Olga Old");
    expect(old.getByText("Review: Graduation year has passed")).toBeTruthy();
    expect(old.getByText("Review: No seat in these results")).toBeTruthy();
    expect(old.getByText("2025")).toBeTruthy();

    const me = await row("Sam Super");
    expect(me.queryByRole("button")).toBeNull();
    expect(me.queryByText(/^Review:/)).toBeNull();
    expect(screen.getByRole("alert").textContent).toContain(
      "There is only one super admin.",
    );
    expect(
      screen.getByText("Every winner in these results has officer access."),
    ).toBeTruthy();
  });

  it("changes a role through SetRole, after the confirm step", async () => {
    const asked: [string, Role][] = [];
    const roles: Record<string, Role> = {
      me: Role.SUPER_ADMIN,
      two: Role.SUPER_ADMIN,
      won: Role.MEMBER,
    };
    const user = userEvent.setup();
    renderWithRpc(<HandoverList viewerId="me" />, (router) => {
      router.service(MemberService, {
        handover: () => ({
          resultsPublished: true,
          people: [
            person("me", "Sam Super", roles.me!),
            person("two", "Tia Two", roles.two!),
            person("won", "Wen Winner", roles.won!, { seats: ["Treasurer"] }),
          ],
        }),
        setRole: (request) => {
          asked.push([request.userId, request.role]);
          roles[request.userId] = request.role;
          return {};
        },
      });
    });

    await user.click(
      await screen.findByRole("button", {
        name: "Give officer access: Wen Winner",
      }),
    );
    expect(asked).toEqual([]);
    await user.click(
      await screen.findByRole("button", { name: "Change role" }),
    );
    await waitFor(() => expect(asked).toEqual([["won", Role.ADMIN]]));
    // Officer access can change who the public board lists.
    await waitFor(() => expect(revalidateBoard).toHaveBeenCalledTimes(1));
    // The list is read again: they are an officer now, and the dialog is gone.
    await waitFor(() =>
      expect(
        screen.queryByRole("button", {
          name: "Give officer access: Wen Winner",
        }),
      ).toBeNull(),
    );
    expect(screen.queryByText("There is only one super admin.")).toBeNull();
    // The row that opened the dialog is gone, so focus goes to its section.
    await waitFor(() =>
      expect(document.activeElement?.textContent).toBe(
        "Winners without officer access",
      ),
    );

    await user.click(
      await screen.findByRole("button", { name: "Remove access: Tia Two" }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Change role" }),
    );
    await waitFor(() => expect(asked[1]).toEqual(["two", Role.MEMBER]));
    await waitFor(() => expect(revalidateBoard).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(document.activeElement?.textContent).toBe(
        "Officers and super admins",
      ),
    );
  });

  it("names the results it uses, ties, empty seats and this year's graduates", async () => {
    renderWithRpc(<HandoverList viewerId="me" />, (router) => {
      router.service(MemberService, {
        handover: () => ({
          resultsPublished: true,
          elections: [
            "Treasurer by-election (2027-2028)",
            "Spring election (2026-2027)",
          ],
          openSeats: ["Secretary", "Webmaster"],
          people: [
            person("me", "Sam Super", Role.SUPER_ADMIN),
            person("tie", "Tia Tie", Role.ADMIN, {
              tiedSeats: ["President"],
              graduationYear: 2027,
              graduatesThisYear: true,
            }),
          ],
        }),
      });
    });

    const tie = await row("Tia Tie");
    expect(tie.getByText("Tied for President")).toBeTruthy();
    expect(tie.getByText("Review: Graduates this year")).toBeTruthy();
    expect(tie.queryByText(/No seat/)).toBeNull();
    expect(
      screen.getByText(
        "Results used: Treasurer by-election (2027-2028), Spring election (2026-2027). A special election covers only its own seats.",
      ),
    ).toBeTruthy();
    expect(screen.getByText("No winner: Secretary, Webmaster.")).toBeTruthy();
  });
});

describe("removing an account", () => {
  const member = (role: Role) => ({
    member: { id: "m1", name: "Ada", email: "ada@example.com", role },
    totalPoints: 0,
    totalEvents: 0,
  });

  it("waits for the typed word, then removes and leaves the page", async () => {
    const asked: string[] = [];
    const user = userEvent.setup();
    renderWithRpc(<MemberDetail memberId="m1" canManageRoles />, (router) => {
      router.service(MemberService, {
        byId: () => member(Role.MEMBER),
        graduationYears: () => ({ years: {} }),
        remove: (request) => {
          asked.push(`${request.userId} ${request.confirm}`);
          return { success: true };
        },
      });
    });

    const button = await screen.findByRole("button", {
      name: "Remove account",
    });
    const field = screen.getByLabelText("Type REMOVE to confirm");
    await user.type(field, "remove{Enter}");
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(asked).toEqual([]);

    await user.clear(field);
    await user.type(field, "REMOVE");
    await user.click(button);
    await waitFor(() => expect(asked).toEqual(["m1 REMOVE"]));
    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/members"),
    );
    expect(toasts).toContain("Removed Ada's account.");
    await waitFor(() => expect(revalidateBoard).toHaveBeenCalledTimes(1));
  });

  it("asks for an officer to be made a member first", async () => {
    renderWithRpc(<MemberDetail memberId="m1" canManageRoles />, (router) => {
      router.service(MemberService, {
        byId: () => member(Role.ADMIN),
        graduationYears: () => ({ years: {} }),
      });
    });

    expect(
      await screen.findByText(/Change their role to Member first/),
    ).toBeTruthy();
    expect(screen.queryByLabelText("Type REMOVE to confirm")).toBeNull();
  });

  it("tells a former officer to ask, before they type anything", async () => {
    renderWithRpc(<RemoveAccountSettings officer={false} />, (router) => {
      router.service(MemberService, {
        profile: () => ({ officerHistory: true }),
      });
    });

    expect(
      await screen.findByText(
        "You have officer history. Ask a super admin to remove your account.",
      ),
    ).toBeTruthy();
    expect(screen.queryByLabelText("Type REMOVE to confirm")).toBeNull();
  });

  it("offers Settings the form to members alone", () => {
    renderWithRpc(<RemoveAccountSettings officer />, () => undefined);
    expect(screen.queryByLabelText("Type REMOVE to confirm")).toBeNull();
    cleanup();

    renderWithRpc(<RemoveAccountSettings officer={false} />, () => undefined);
    expect(screen.getByLabelText("Type REMOVE to confirm")).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "Remove my account" })
        .getAttribute("aria-disabled"),
    ).toBe("true");
  });
});
