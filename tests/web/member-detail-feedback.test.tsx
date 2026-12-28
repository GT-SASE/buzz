import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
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
import { createContext, useContext } from "react";

import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";
import { renderWithRpc } from "../helpers/rpc";

const toasts: { success: string[]; error: string[] } = {
  success: [],
  error: [],
};
mock.module("sonner", () => ({
  toast: {
    success: (message: string) => toasts.success.push(message),
    error: (message: string) => toasts.error.push(message),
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

// The removal section reads the router and drops the public board's cache.
mock.module("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/admin/members/m1",
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
}));
mock.module("~/app/portal/(member)/admin/elections/revalidate-board", () => ({
  revalidateBoard: async () => undefined,
}));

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

const { MemberDetail } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/[id]/member-detail");

beforeEach(() => {
  toasts.success = [];
  toasts.error = [];
});
afterEach(cleanup);

describe("reading a member again", () => {
  it.each([
    ["the officer lost access", Code.PermissionDenied, "Refused."],
    ["the member was removed", Code.NotFound, "Member not found"],
  ])("takes the details off the screen when %s", async (_, code, text) => {
    let refused = false;
    const { queryClient } = renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) =>
        router.service(MemberService, {
          byId: () => {
            if (refused) throw new ConnectError("Refused.", code);
            return {
              member: { id: "m1", name: "Ada", email: "ada@gatech.edu" },
            };
          },
          graduationYears: () => ({ years: {} }),
        }),
    );
    expect((await screen.findAllByText("ada@gatech.edu")).length).not.toBe(0);

    refused = true;
    await act(() => queryClient.invalidateQueries());

    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByText("ada@gatech.edu")).toBeNull();
  });
});

describe("an officer's changes to a member", () => {
  it("closes the role dialog and says why when the change is refused", async () => {
    const user = userEvent.setup();
    renderWithRpc(<MemberDetail memberId="m1" canManageRoles />, (router) => {
      router.service(MemberService, {
        byId: () => ({
          member: {
            id: "m1",
            name: "Ada",
            email: "ada@gatech.edu",
            role: Role.MEMBER,
          },
          totalPoints: 10,
          totalEvents: 1,
        }),
        graduationYears: () => ({ years: {} }),
        setRole: () => {
          throw new ConnectError(
            "Only a super admin can change a role.",
            Code.PermissionDenied,
          );
        },
      });
    });

    await user.click(await screen.findByRole("button", { name: "Officer" }));
    await user.click(
      await screen.findByRole("button", { name: "Change role" }),
    );

    await waitFor(() =>
      expect(toasts.error).toEqual(["Only a super admin can change a role."]),
    );
    // The refusal is reported with the dialog gone, not behind it.
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Change role" })).toBeNull(),
    );
    expect(toasts.success).toEqual([]);
  });

  it("confirms a role change with the role the member now has", async () => {
    let role = Role.MEMBER;
    const user = userEvent.setup();
    renderWithRpc(<MemberDetail memberId="m1" canManageRoles />, (router) => {
      router.service(MemberService, {
        byId: () => ({
          member: { id: "m1", name: "Ada", email: "ada@gatech.edu", role },
          totalPoints: 10,
          totalEvents: 1,
        }),
        graduationYears: () => ({ years: {} }),
        setRole: (request) => {
          role = request.role;
          return {};
        },
      });
    });

    await user.click(await screen.findByRole("button", { name: "Officer" }));
    await user.click(
      await screen.findByRole("button", { name: "Change role" }),
    );

    await waitFor(() =>
      expect(toasts.success).toEqual(["Ada is now Officer."]),
    );
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Change role" })).toBeNull(),
    );
  });

  it("says how many sessions were ended, and why a revoke failed", async () => {
    let revoked = 2;
    let refuse = false;
    const user = userEvent.setup();
    renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) => {
        router.service(MemberService, {
          byId: () => ({
            member: {
              id: "m1",
              name: "Ada",
              email: "ada@gatech.edu",
              role: Role.MEMBER,
            },
            totalPoints: 10,
            totalEvents: 1,
          }),
          graduationYears: () => ({ years: {} }),
          revokeSessions: () => {
            if (refuse) {
              throw new ConnectError(
                "Too many requests.",
                Code.ResourceExhausted,
              );
            }
            return { revoked };
          },
        });
      },
    );

    const revoke = async () => {
      await user.click(
        await screen.findByRole("button", { name: "Sign out everywhere" }),
      );
      // The confirm's content is a lazy chunk the first time it opens.
      const dialog = await screen.findByRole(
        "alertdialog",
        {},
        { timeout: 10_000 },
      );
      await user.click(
        within(dialog).getByRole("button", { name: "Sign out everywhere" }),
      );
    };

    await revoke();
    await waitFor(() =>
      expect(toasts.success).toEqual(["Signed them out of 2 sessions."]),
    );

    revoked = 0;
    await revoke();
    await waitFor(() =>
      expect(toasts.success).toEqual([
        "Signed them out of 2 sessions.",
        "They had no active sessions to sign out.",
      ]),
    );

    refuse = true;
    await revoke();
    await waitFor(() => expect(toasts.error).toEqual(["Too many requests."]));
    // The button is still the same plain action, ready for another try.
    expect(
      await screen.findByRole("button", { name: "Sign out everywhere" }),
    ).toBeTruthy();
  });

  it("says when a graduation year is saved or cleared", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) => {
        router.service(MemberService, {
          byId: () => ({
            member: {
              id: "m1",
              name: "Ada",
              email: "ada@gatech.edu",
              role: Role.MEMBER,
            },
            totalPoints: 10,
            totalEvents: 1,
          }),
          graduationYears: () => ({ years: { m1: 2028 } }),
          setGraduationYear: () => ({}),
        });
      },
    );

    const field = (await screen.findByLabelText(
      /Class of, for Ada/,
    )) as HTMLInputElement;
    await waitFor(() => expect(field.value).toBe("2028"));
    await user.clear(field);
    await user.type(field, "2030");
    await user.click(screen.getByRole("button", { name: "Save year" }));
    await waitFor(() =>
      expect(toasts.success).toEqual(["Graduation year saved for Ada."]),
    );

    await user.clear(field);
    await user.click(screen.getByRole("button", { name: "Save year" }));
    await waitFor(() =>
      expect(toasts.success).toEqual([
        "Graduation year saved for Ada.",
        "Graduation year cleared for Ada.",
      ]),
    );
  });

  it("ties a bad graduation year to its message", async () => {
    const user = userEvent.setup();
    renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) => {
        router.service(MemberService, {
          byId: () => ({
            member: {
              id: "m1",
              name: "Ada",
              email: "ada@gatech.edu",
              role: Role.MEMBER,
            },
            totalPoints: 10,
            totalEvents: 1,
          }),
          graduationYears: () => ({ years: {} }),
        });
      },
    );

    const field = await screen.findByLabelText(/Class of, for Ada/);
    await user.type(field, "1999");

    const problem = await screen.findByRole("alert");
    expect(problem.textContent).toBe("Enter a year from 2000 to 2100.");
    expect(field.getAttribute("aria-describedby")).toBe(problem.id);
  });
});

describe("a member's resume", () => {
  it("breaks a long file name anywhere, so it stays on the screen", async () => {
    renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) =>
        router.service(MemberService, {
          byId: () => ({
            member: { id: "m1", name: "Ada", email: "ada@gatech.edu" },
            resume: {
              fileName: "ada_lovelace_resume_final_final.pdf",
              byteSize: 1024,
              uploadedAt: timestampFromDate(new Date("2026-11-20T15:00:00Z")),
            },
          }),
          graduationYears: () => ({ years: {} }),
        }),
    );

    const line = await screen.findByText(/Resume on file/);
    expect(line.classList.contains("wrap-anywhere")).toBe(true);
  });
});
