import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, mock, vi } from "bun:test";

import {
  CommitteeService,
  CommitteeStatus,
} from "../../packages/contract/src/gen/buzz/v1/committee_pb";
import { EventService } from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import {
  MentorshipRole,
  MentorshipService,
  MentorshipStatus,
} from "../../packages/contract/src/gen/buzz/v1/mentorship_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));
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
mock.module("next/navigation", () => ({
  usePathname: () => "/portal",
  useRouter: () => ({ replace: vi.fn(), push: vi.fn(), refresh: vi.fn() }),
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
}));
mock.module("~/app/portal/(member)/admin/revalidate-calendar", () => ({
  revalidatePublicCalendar: async () => undefined,
}));
mock.module("~/app/portal/(member)/admin/elections/revalidate-board", () => ({
  revalidateBoard: async () => undefined,
}));

const { AdminEvents } =
  await import("~/app/portal/(member)/admin/admin-events");
const { CommitteeInbox } =
  await import("~/app/portal/(member)/admin/committees/committee-inbox");
const { MentorshipRoster } =
  await import("~/app/portal/(member)/admin/mentorship/mentorship-roster");
const { MemberDetail } =
  await import("~/app/portal/(member)/admin/members/[id]/member-detail");
const { TurnoutTable } =
  await import("~/app/portal/(member)/admin/turnout-charts");
const { PortalSidebar } =
  await import("~/app/portal/_components/portal-sidebar");

afterEach(cleanup);

const AT = timestampFromDate(new Date("2026-11-30T17:00:00Z"));

describe("officer data tables name themselves for a screen reader", () => {
  it("names the events table after the heading above it", async () => {
    renderWithRpc(<AdminEvents />, (router) => {
      router.service(EventService, {
        listAll: () => ({
          events: [
            {
              id: "e1",
              title: "GBM 4",
              startsAt: timestampFromDate(new Date(Date.now() + 86_400_000)),
              pointsValue: 10,
            },
          ],
          total: 1,
        }),
      });
    });
    const table = await screen.findByRole("table", { name: "Open events" });
    const heading = screen.getByRole("heading", { name: "Open events" });
    expect(table.getAttribute("aria-labelledby")).toBe(heading.id);
    expect(heading.id).not.toBe("");
  });

  it("names the committee applications table", async () => {
    renderWithRpc(<CommitteeInbox cycle="fall-2026" />, (router) => {
      router.service(CommitteeService, {
        list: () => ({
          rows: [
            {
              id: "a1",
              userId: "u1",
              cycle: "fall-2026",
              status: CommitteeStatus.SUBMITTED,
              submittedAt: AT,
              createdAt: AT,
              email: "ada@gatech.edu",
              name: "Ada",
            },
          ],
        }),
      });
    });
    expect(
      await screen.findByRole("table", { name: "Committee applications" }),
    ).toBeTruthy();
  });

  it("names the SASE KIN roster table", async () => {
    renderWithRpc(
      <MentorshipRoster semester="fall-2026" readOnly={false} />,
      (router) => {
        router.service(MentorshipService, {
          list: () => ({
            rows: [
              {
                userId: "u1",
                role: MentorshipRole.MENTEE,
                status: MentorshipStatus.INTERESTED,
                points: 0,
                createdAt: AT,
                email: "ada@example.com",
              },
            ],
          }),
          groups: () => ({ groups: [] }),
        });
      },
    );
    expect(
      await screen.findByRole("table", { name: "SASE KIN roster" }),
    ).toBeTruthy();
  });

  it("names a member's check-in history table", async () => {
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
            history: [
              {
                eventId: "e1",
                title: "GBM 4",
                startsAt: AT,
                pointsEarned: 10,
                method: "code",
                checkedInAt: AT,
              },
            ],
          }),
        });
      },
    );
    expect(
      await screen.findByRole("table", { name: "Check-in history" }),
    ).toBeTruthy();
  });

  it("names the turnout table", () => {
    render(
      <TurnoutTable
        events={[
          {
            id: "e1",
            title: "GBM 4",
            startsAt: new Date("2026-11-30T17:00:00Z"),
            checkIns: 5,
            firstTimers: 2,
            returning: 3,
          },
        ]}
      />,
    );
    expect(
      screen.getByRole("table", { name: "Turnout by event" }),
    ).toBeTruthy();
  });
});

describe("the portal menu drawer", () => {
  it("drops its slide and fade for a visitor who asks for reduced motion", () => {
    const { container } = render(
      <PortalSidebar
        isOfficer={false}
        name="Ada"
        email="ada@example.com"
        signOut={<button type="button">Sign out</button>}
      />,
    );
    const classes = container.querySelector("dialog")?.className.split(" ");
    expect(classes).toContain("motion-reduce:transition-none");
    expect(classes).toContain("motion-reduce:backdrop:transition-none");
  });
});
