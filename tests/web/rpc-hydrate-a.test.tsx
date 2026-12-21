import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";
import * as React from "react";

import { cleanup, render, screen } from "@testing-library/react";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

// React's `cache` memoizes for the length of one server render and is a
// pass-through anywhere else. This stands in for a render: a fresh `memo` is a new one.
let memo = new Map<unknown, unknown>();
mock.module("react", () => ({
  ...React,
  default: React,
  cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A): R => {
      if (!memo.has(fn)) memo.set(fn, fn(...args));
      return memo.get(fn) as R;
    },
}));

mock.module("server-only", () => ({}));
mock.module("~/app/portal/_lib/session", () => ({
  requireOfficer: () => Promise.resolve({}),
}));
mock.module("~/app/portal/_lib/missing", () => ({
  orNotFound: <T,>(answer: Promise<T>) => answer,
}));
mock.module("next/headers", () => ({
  headers: () =>
    Promise.resolve(new Headers({ cookie: "authjs.session-token=tok" })),
}));
mock.module("next/server", () => ({ after: () => undefined }));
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
// Each of these reaches next-auth or a server action; the views take a little from them.
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({ title }: { title: string }) => <p>{title}</p>,
}));
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/announcement/revalidate-announcement",
  () => ({ revalidateAnnouncement: () => Promise.resolve() }),
);
mock.module(
  "../../sites/web/src/app/portal/(member)/settings/refresh-board",
  () => ({ refreshBoard: () => Promise.resolve() }),
);

const { AnnouncementService } =
  await import("../../packages/contract/src/gen/buzz/v1/announcement_pb");
const { AuditService } =
  await import("../../packages/contract/src/gen/buzz/v1/audit_pb");
const { ChapterService } =
  await import("../../packages/contract/src/gen/buzz/v1/chapter_pb");
const { default: PresentPage } =
  await import("../../sites/web/src/app/portal/(member)/admin/events/[id]/present/page");
const { HeadshotService } =
  await import("../../packages/contract/src/gen/buzz/v1/headshot_pb");
const { MemberService } =
  await import("../../packages/contract/src/gen/buzz/v1/member_pb");
const { NotificationService } =
  await import("../../packages/contract/src/gen/buzz/v1/notification_pb");
const { ResumeService } =
  await import("../../packages/contract/src/gen/buzz/v1/resume_pb");
const { HydrateClient } = await import("../../sites/web/src/rpc/hydrate");
const { prefetch } = await import("../../sites/web/src/rpc/server");
const { rosterSort } = await import("../../sites/web/src/rpc/shapes-a");
const { tierFloors } = await import("../../sites/web/src/data/portal");

const { AuditView } =
  await import("../../sites/web/src/app/portal/(member)/admin/audit/audit-view");
const { PAGE_SIZE } =
  await import("../../sites/web/src/app/portal/(member)/admin/audit/audit-text");
const { Attendance } =
  await import("../../sites/web/src/app/portal/(member)/admin/attendance");
const { Overview } =
  await import("../../sites/web/src/app/portal/(member)/admin/overview");
const { MembersTable } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/members-table");
const { RosterMetrics } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/roster-metrics");
const { AnnouncementForm } =
  await import("../../sites/web/src/app/portal/(member)/admin/announcement/announcement-form");
const { ResumeUploadForm } =
  await import("../../sites/web/src/app/portal/(member)/resume/resume-upload-form");
const { HeadshotSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/headshot-settings");
const { LeaderboardSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/leaderboard-settings");
const { NotificationSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/notification-settings");
const { ProfileSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/profile-settings");

/** What Go answers, as protobuf JSON: the shape the transports parse. */
const answers: Record<string, unknown> = {
  "buzz.v1.AnnouncementService/Get": {
    enabled: true,
    message: "Spring kickoff",
    updatedAt: "2026-11-30T12:00:00Z",
  },
  "buzz.v1.AuditService/Log": {
    total: 1,
    rows: [
      {
        id: "a1",
        at: "2026-11-20T15:30:00Z",
        action: "member.set_role",
        actorId: "boss",
        actorName: "Bea Boss",
        targetType: "member",
        targetName: "Ada Lovelace",
        before: { role: "MEMBER" },
        after: { role: "ADMIN" },
      },
    ],
  },
  "buzz.v1.AuditService/Actors": { actors: [{ id: "boss", name: "Bea Boss" }] },
  "buzz.v1.ChapterService/Overview": {
    members: { total: 40, withCheckIns: 30 },
    checkIns: { total: 90, last30Days: 12 },
    events: { total: 5, past: 4, upcoming: 1, averageAttendance: 22.5 },
  },
  "buzz.v1.ChapterService/Attendance": {
    period: "semester",
    events: 1,
    checkIns: 41,
    uniqueMembers: 30,
    averageAttendance: 41,
    series: [
      {
        id: "e1",
        title: "March GBM",
        startsAt: "2026-03-12T22:30:00Z",
        checkIns: 41,
      },
    ],
  },
  "buzz.v1.ChapterService/Turnout": {
    events: [
      {
        id: "e1",
        title: "March GBM",
        startsAt: "2026-03-12T22:30:00Z",
        checkIns: 41,
        firstTimers: 9,
        returning: 32,
      },
    ],
    upcoming: [
      {
        id: "e2",
        title: "April GBM",
        startsAt: "2026-04-09T22:30:00Z",
        rsvps: 17,
      },
    ],
  },
  // An archived event: the wall shows the count and no QR, so no code is asked for.
  "buzz.v1.EventService/GetById": {
    event: {
      id: "e1",
      title: "Fall GBM",
      startsAt: "2026-10-14T18:00:00Z",
      checkInEnabled: true,
      archivedAt: "2026-10-10T18:00:00Z",
    },
    roster: [
      {
        userId: "u150",
        email: "z@gatech.edu",
        checkedInAt: "2026-10-14T18:30:00Z",
      },
    ],
    rosterTotal: 150,
  },
  "buzz.v1.HeadshotService/Mine": { roles: ["President"] },
  "buzz.v1.MemberService/GraduationYears": { years: { m1: 2028 } },
  "buzz.v1.MemberService/LeaderboardPreference": { hideName: false },
  "buzz.v1.MemberService/List": {
    total: 1,
    members: [
      {
        id: "m1",
        name: "Ada Lovelace",
        email: "ada@gatech.edu",
        role: "ROLE_ADMIN",
        totalPoints: 30,
        totalEvents: 3,
        lastCheckInAt: "2026-11-01T00:00:00Z",
      },
    ],
  },
  "buzz.v1.MemberService/Metrics": {
    total: 40,
    officers: 3,
    activeThisYear: 22,
    activeLast30: 12,
    newLast30: 5,
    averagePoints: 20,
    neverCheckedIn: 10,
    tiers: [{ min: 0, members: 40 }],
  },
  "buzz.v1.MemberService/Profile": { graduationYear: 2028 },
  "buzz.v1.NotificationService/Mine": {
    eventEmails: true,
    electionEmails: false,
  },
  "buzz.v1.ResumeService/Mine": {
    resume: {
      fileName: "ada.pdf",
      mimeType: "application/pdf",
      byteSize: 2048,
      uploadedAt: "2026-11-01T16:00:00Z",
    },
  },
};

let urls: string[];
let bodies: string[];
beforeEach(() => {
  memo = new Map();
  urls = [];
  bodies = [];
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", "s".repeat(40));
  spyOn(globalThis, "fetch").mockImplementation(((
    url: string,
    init?: RequestInit,
  ) => {
    urls.push(url);
    bodies.push(
      typeof init?.body === "string"
        ? init.body
        : new TextDecoder().decode(init?.body as Uint8Array),
    );
    const method = /\/rpc\/(.+)$/.exec(url)?.[1] ?? "";
    const body = answers[method];
    return Promise.resolve(
      body === undefined
        ? new Response(JSON.stringify({ code: "unimplemented" }), {
            status: 404,
            headers: { "content-type": "application/json" },
          })
        : new Response(JSON.stringify(body), {
            headers: { "content-type": "application/json" },
          }),
    );
  }) as unknown as typeof fetch);
});
afterEach(() => {
  cleanup();
  unstubAllEnvs();
  spyOn(globalThis, "fetch").mockRestore();
});

/** The calls the browser's own transport made, which reach `/api/rpc`. */
const browserCalls = () =>
  urls
    .filter((url) => url.includes("/api/rpc/"))
    .map((url) => url.split("/api/rpc/buzz.v1.")[1]);

/** What the server's calls to one method asked, as the JSON they sent. */
const askedOf = (method: string) =>
  urls.flatMap((url, at) =>
    url.includes("/api/rpc/") || !url.endsWith(method)
      ? []
      : [JSON.parse(bodies[at]!) as unknown],
  );

describe("a page that prefetches, and the client components that read it", () => {
  it("settings: the four sections read the prefetch with no call of their own", async () => {
    await Promise.all([
      prefetch(NotificationService.method.mine, {}),
      prefetch(MemberService.method.leaderboardPreference, {}),
      prefetch(MemberService.method.profile, {}),
      prefetch(HeadshotService.method.mine, {}),
    ]);

    render(
      <HydrateClient>
        <NotificationSettings />
        <ProfileSettings />
        <LeaderboardSettings />
        <HeadshotSettings name="Ada" />
      </HydrateClient>,
    );

    expect(
      await screen.findByRole("button", { name: "Save email settings" }),
    ).toBeTruthy();
    expect(
      (screen.getByLabelText("Graduation year") as HTMLInputElement).value,
    ).toBe("2028");
    expect(
      screen.getByText(/You hold President on the current board/),
    ).toBeTruthy();
    expect(browserCalls()).toEqual([]);
  });

  it("resume: the card shows the file on record", async () => {
    await prefetch(ResumeService.method.mine, {});

    render(
      <HydrateClient>
        <ResumeUploadForm />
      </HydrateClient>,
    );

    expect(await screen.findByText("ada.pdf")).toBeTruthy();
    expect(screen.getByText(/2 KB/)).toBeTruthy();
    expect(screen.getByText(/uploaded Nov 1, 2026/)).toBeTruthy();
    expect(browserCalls()).toEqual([]);
  });

  it("banner: the form opens on what is saved", async () => {
    await prefetch(AnnouncementService.method.get, {});

    render(
      <HydrateClient>
        <AnnouncementForm />
      </HydrateClient>,
    );

    expect(
      ((await screen.findByLabelText("Message")) as HTMLTextAreaElement).value,
    ).toBe("Spring kickoff");
    expect(browserCalls()).toEqual([]);
  });

  it("audit: the first page of the log and the officers are read, not fetched again", async () => {
    await Promise.all([
      prefetch(AuditService.method.log, { limit: PAGE_SIZE, offset: 0 }),
      prefetch(AuditService.method.actors, {}),
    ]);

    render(
      <HydrateClient>
        <AuditView />
      </HydrateClient>,
    );

    expect(
      (await screen.findAllByText("Changed a role")).length,
    ).toBeGreaterThan(0);
    expect(screen.getByText("Showing 1-1 of 1")).toBeTruthy();
    expect(browserCalls()).toEqual([]);
  });

  it("admin dashboard: the chapter's figures and attendance are read, not fetched again", async () => {
    await Promise.all([
      prefetch(ChapterService.method.overview, {}),
      prefetch(ChapterService.method.attendance, { period: "semester" }),
      prefetch(ChapterService.method.turnout, { period: "semester" }),
    ]);

    render(
      <HydrateClient>
        <Overview />
        <Attendance />
      </HydrateClient>,
    );

    expect(await screen.findByText("22.5")).toBeTruthy();
    expect(
      (await screen.findByRole("link", { name: /April GBM/ })).textContent,
    ).toContain("17");
    expect(browserCalls()).toEqual([]);
  });

  it("projector: the page asks for one door-list row, and the wall reads that answer and the full count from it", async () => {
    render(await PresentPage({ params: Promise.resolve({ id: "e1" }) }));

    expect(await screen.findByText("150 checked in")).toBeTruthy();
    expect(askedOf("EventService/GetById")).toEqual([{ id: "e1", limit: 1 }]);
    expect(browserCalls()).toEqual([]);
  });

  it("roster: the table and the figures are read, and only the years are asked for", async () => {
    await Promise.all([
      prefetch(MemberService.method.list, {
        limit: 25,
        offset: 0,
        sort: rosterSort.points,
      }),
      prefetch(MemberService.method.metrics, { tiers: tierFloors }),
    ]);

    render(
      <HydrateClient>
        <RosterMetrics />
        <MembersTable />
      </HydrateClient>,
    );

    expect((await screen.findAllByText("Ada Lovelace")).length).toBeGreaterThan(
      0,
    );
    expect(screen.getByText("3 officers")).toBeTruthy();
    expect((await screen.findAllByText("2028")).length).toBeGreaterThan(0);
    // The class years are their own read, which the page does not prefetch.
    expect(browserCalls()).toEqual(["MemberService/GraduationYears"]);
  });
});
