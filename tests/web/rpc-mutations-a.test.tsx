import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, screen, waitFor } from "@testing-library/react";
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

import { fromJson } from "@bufbuild/protobuf";
import { ViolationsSchema } from "../../packages/contract/src/gen/buf/validate/validate_pb";
import { AnnouncementService } from "../../packages/contract/src/gen/buzz/v1/announcement_pb";
import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { NotificationService } from "../../packages/contract/src/gen/buzz/v1/notification_pb";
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

const downloads: { name: string; csv: string }[] = [];
mock.module("~/app/portal/_lib/csv", () => ({
  toCsv: (rows: unknown[][]) => rows.map((row) => row.join("|")).join("\n"),
  downloadCsv: (name: string, csv: string) => downloads.push({ name, csv }),
}));

// The banner's save also drops the public pages' cache, a server action.
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/announcement/revalidate-announcement",
  () => ({ revalidateAnnouncement: () => Promise.resolve() }),
);
// The member page's removal section drops the public board's cache and leaves.
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/elections/revalidate-board",
  () => ({ revalidateBoard: () => Promise.resolve() }),
);
mock.module("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/admin/members",
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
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
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({
    title,
    children,
  }: {
    title: string;
    children?: React.ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      {children}
    </div>
  ),
}));

const { NotificationSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/notification-settings");
const { ProfileSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/profile-settings");
const { AnnouncementForm } =
  await import("../../sites/web/src/app/portal/(member)/admin/announcement/announcement-form");
const { MembersTable } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/members-table");
const { MemberDetail } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/[id]/member-detail");

beforeEach(() => {
  toasts.success = [];
  toasts.error = [];
  downloads.length = 0;
});
afterEach(cleanup);

describe("the email switches", () => {
  it("send both switches, say so, and read the saved answer again", async () => {
    const saved: unknown[] = [];
    let reads = 0;
    let eventEmails = true;
    const user = userEvent.setup();
    renderWithRpc(<NotificationSettings />, (router) => {
      router.service(NotificationService, {
        mine: () => {
          reads++;
          return { eventEmails, electionEmails: true };
        },
        save: (request) => {
          saved.push({ ...request });
          eventEmails = request.eventEmails ?? true;
          return { eventEmails, electionEmails: true };
        },
      });
    });

    await user.click(
      await screen.findByRole("checkbox", { name: /Event changes/ }),
    );
    await user.click(
      screen.getByRole("button", { name: "Save email settings" }),
    );

    await waitFor(() => expect(toasts.success).toEqual(["Settings saved."]));
    expect(saved).toEqual([
      {
        $typeName: "buzz.v1.NotificationServiceSaveRequest",
        eventEmails: false,
        electionEmails: true,
      },
    ]);
    await waitFor(() => expect(reads).toBe(2));
  });

  it("shows the sentence Go refused with", async () => {
    const user = userEvent.setup();
    renderWithRpc(<NotificationSettings />, (router) => {
      router.service(NotificationService, {
        mine: () => ({ eventEmails: true, electionEmails: true }),
        save: () => {
          throw new ConnectError("Too many requests.", Code.ResourceExhausted);
        },
      });
    });

    await user.click(
      await screen.findByRole("checkbox", { name: /Elections/ }),
    );
    await user.click(
      screen.getByRole("button", { name: "Save email settings" }),
    );

    await waitFor(() => expect(toasts.error).toEqual(["Too many requests."]));
  });
});

describe("the graduation year", () => {
  it("clears the year when the field is emptied, as an unset field", async () => {
    const saved: (number | undefined)[] = [];
    const user = userEvent.setup();
    renderWithRpc(<ProfileSettings />, (router) => {
      router.service(MemberService, {
        profile: () => ({ graduationYear: 2028 }),
        setProfile: (request) => {
          saved.push(request.graduationYear);
          return {};
        },
      });
    });

    const field = (await screen.findByLabelText(
      "Graduation year",
    )) as HTMLInputElement;
    await user.clear(field);
    await user.click(screen.getByRole("button", { name: "Save about you" }));

    await waitFor(() => expect(toasts.success).toEqual(["Profile saved."]));
    expect(saved).toEqual([undefined]);
    await waitFor(() => expect(field.value).toBe(""));
  });

  it("sends a year as a number", async () => {
    const saved: (number | undefined)[] = [];
    const user = userEvent.setup();
    renderWithRpc(<ProfileSettings />, (router) => {
      router.service(MemberService, {
        profile: () => ({}),
        setProfile: (request) => {
          saved.push(request.graduationYear);
          return { graduationYear: request.graduationYear };
        },
      });
    });

    await user.type(await screen.findByLabelText("Graduation year"), "2029");
    await user.click(screen.getByRole("button", { name: "Save about you" }));

    await waitFor(() => expect(saved).toEqual([2029]));
  });
});

describe("the site banner", () => {
  const violation = (message: string, field?: string) =>
    fromJson(ViolationsSchema, {
      violations: [
        {
          message,
          ...(field ? { field: { elements: [{ fieldName: field }] } } : {}),
        },
      ],
    });

  it("saves what the officer wrote, and says whether it is live", async () => {
    const saved: unknown[] = [];
    const user = userEvent.setup();
    renderWithRpc(<AnnouncementForm />, (router) => {
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message: "Old" }),
        set: (request) => {
          saved.push({
            enabled: request.enabled,
            message: request.message,
            linkLabel: request.linkLabel,
            linkHref: request.linkHref,
          });
          return { updatedAt: timestampFromDate(new Date()) };
        },
      });
    });

    const message = await screen.findByLabelText("Message");
    await user.clear(message);
    await user.type(message, "  New  ");
    await user.click(screen.getByRole("button", { name: "Save banner" }));

    await waitFor(() => expect(toasts.success).toEqual(["Banner is live."]));
    expect(saved).toEqual([
      { enabled: true, message: "New", linkLabel: "", linkHref: "" },
    ]);
  });

  it("shows the sentence about the whole form, as the first zod error was", async () => {
    const user = userEvent.setup();
    renderWithRpc(<AnnouncementForm />, (router) => {
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message: "Hello" }),
        set: () => {
          throw new ConnectError(
            "validation error",
            Code.InvalidArgument,
            undefined,
            [
              {
                desc: ViolationsSchema,
                value: violation(
                  "Give the link both a label and an address, or neither.",
                ),
              },
            ],
          );
        },
      });
    });

    await screen.findByLabelText("Message");
    await user.click(screen.getByRole("button", { name: "Save banner" }));

    await waitFor(() =>
      expect(toasts.error).toEqual([
        "Give the link both a label and an address, or neither.",
      ]),
    );
  });

  it("asks for the other half of a link before it will save", async () => {
    const saved: string[] = [];
    const user = userEvent.setup();
    renderWithRpc(<AnnouncementForm />, (router) => {
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message: "Hello" }),
        set: (request) => {
          saved.push(`${request.linkLabel} -> ${request.linkHref}`);
          return { updatedAt: timestampFromDate(new Date()) };
        },
      });
    });

    await user.type(await screen.findByLabelText("Link label"), "Read more");
    expect(
      screen.getByText("Add the link address, or clear the label."),
    ).toBeTruthy();
    expect(
      screen.getByLabelText("Link address").getAttribute("aria-invalid"),
    ).toBe("true");
    const save = screen.getByRole("button", { name: "Save banner" });
    expect(save.hasAttribute("disabled")).toBe(true);

    await user.type(screen.getByLabelText("Link address"), "/events");
    expect(screen.queryByText(/Add the link/)).toBeNull();
    await user.click(save);
    await waitFor(() => expect(saved).toEqual(["Read more -> /events"]));
  });

  it("says so while the form holds changes the banner does not", async () => {
    const user = userEvent.setup();
    renderWithRpc(<AnnouncementForm />, (router) => {
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message: "Hello" }),
      });
    });

    const message = await screen.findByLabelText("Message");
    expect(screen.queryByText("You have unsaved changes.")).toBeNull();

    await user.type(message, "!");
    expect(screen.getByText("You have unsaved changes.")).toBeTruthy();

    await user.keyboard("{Backspace}");
    expect(screen.queryByText("You have unsaved changes.")).toBeNull();
  });
});

describe("the roster's export", () => {
  it("asks for the whole matching roster, once per click, and writes what came back", async () => {
    let exports = 0;
    const user = userEvent.setup();
    renderWithRpc(<MembersTable />, (router) => {
      router.service(MemberService, {
        list: () => ({
          total: 1,
          members: [
            {
              id: "m1",
              name: "Ada",
              email: "ada@gatech.edu",
              role: Role.ADMIN,
            },
          ],
        }),
        graduationYears: () => ({ years: {} }),
        exportRoster: () => {
          exports++;
          return {
            truncated: false,
            members: [
              {
                name: "Ada",
                email: "ada@gatech.edu",
                role: Role.ADMIN,
                totalPoints: 30,
                totalEvents: 3,
                lastCheckInAt: timestampFromDate(
                  new Date("2026-11-01T16:00:00Z"),
                ),
              },
              { email: "bo@gatech.edu", role: Role.MEMBER },
            ],
          };
        },
      });
    });

    await screen.findAllByText("Ada");
    expect(screen.getByRole("list", { name: "Members" })).toBeTruthy();
    const [button] = screen.getAllByRole("button", { name: "Export CSV" });
    await user.click(button!);
    await waitFor(() => expect(downloads).toHaveLength(1));
    await user.click(button!);
    await waitFor(() => expect(downloads).toHaveLength(2));

    expect(exports).toBe(2);
    expect(downloads[0]).toEqual({
      name: "chapter-roster.csv",
      csv: [
        "Name|Email|Role|Points|Events|Last check-in (Atlanta time)",
        "Ada|ada@gatech.edu|Officer|30|3|2026-11-01 11:00",
        "|bo@gatech.edu|Member|0|0|",
      ].join("\n"),
    });
    expect(await screen.findAllByText(/Exported 2 members\./)).toBeTruthy();
  });

  it("says why when the export is refused", async () => {
    const user = userEvent.setup();
    renderWithRpc(<MembersTable />, (router) => {
      router.service(MemberService, {
        list: () => ({
          total: 1,
          members: [{ id: "m1", email: "ada@gatech.edu", role: Role.MEMBER }],
        }),
        graduationYears: () => ({ years: {} }),
        exportRoster: () => {
          throw new ConnectError(
            "Too many exports. Try again later.",
            Code.ResourceExhausted,
          );
        },
      });
    });

    await screen.findAllByText("ada@gatech.edu");
    await user.click(screen.getAllByRole("button", { name: "Export CSV" })[0]!);

    expect(
      await screen.findByText(
        /Export failed\. Too many exports\. Try again later\./,
      ),
    ).toBeTruthy();
  });
});

describe("a member's page", () => {
  it("says the member is gone, and asks once", async () => {
    let asks = 0;
    renderWithRpc(
      <MemberDetail memberId="nobody" canManageRoles={false} />,
      (router) => {
        router.service(MemberService, {
          byId: () => {
            asks++;
            throw new ConnectError("No such member.", Code.NotFound);
          },
        });
      },
    );

    expect(await screen.findByText("Member not found")).toBeTruthy();
    expect(asks).toBe(1);
  });

  it("shows another failure's own sentence", async () => {
    renderWithRpc(
      <MemberDetail memberId="m1" canManageRoles={false} />,
      (router) => {
        router.service(MemberService, {
          byId: () => {
            throw new ConnectError(
              "Officer access required.",
              Code.PermissionDenied,
            );
          },
        });
      },
    );

    expect(await screen.findByText("Officer access required.")).toBeTruthy();
  });

  it("saves a corrected year for that member, and clears it with an empty field", async () => {
    const saved: { userId: string; graduationYear?: number }[] = [];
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
          setGraduationYear: (request) => {
            saved.push({
              userId: request.userId,
              graduationYear: request.graduationYear,
            });
            return {};
          },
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
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toEqual({ userId: "m1", graduationYear: 2030 });
  });
});
