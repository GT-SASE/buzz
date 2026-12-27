import { createConnectQueryKey } from "@connectrpc/connect-query";
import { matchQuery, type Query } from "@tanstack/react-query";
import { ArrowRight, QrCode } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { EventRows } from "~/app/portal/_components/event-rows";
import { HomeScreenTip } from "~/app/portal/_components/home-screen-tip";
import { KinBand } from "~/app/portal/_components/kin-card";
import { semester, semesterLabel } from "~/lib/terms";
import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { Leaderboard } from "~/app/portal/_components/leaderboard";
import { MemberCard } from "~/app/portal/_components/member-card";
import {
  formatClock,
  formatDay,
  formatEventTime,
  formatShortMonth,
} from "~/app/portal/_lib/format";
import { requireSession } from "~/app/portal/_lib/session";
import { checkInAction } from "~/app/portal/_components/styles";
import { Toaster } from "~/components/ui/sonner";
import { getCommitteeRecruiting, listNames } from "~/data/committee-recruiting";
import { logLoadError } from "~/lib/log-error";
import { cn } from "~/lib/utils";
import { toMine as toApplication } from "~/rpc/committee";
import { homeEvents } from "~/rpc/events";
import { HydrateClient } from "~/rpc/hydrate";
import { toMine as toSeat, toMyGroup } from "~/rpc/mentorship";
import { load, prefetch } from "~/rpc/server";
import { leaderboardData, leaderboardPeriod } from "~/rpc/shapes-a";
import { HomeFeedback } from "./home-feedback";
import { HomeTabs } from "./home-tabs";
import { HomeUpcoming } from "./home-upcoming";
import PortalLoading from "./loading";

export const metadata: Metadata = {
  title: "My card",
};

const upcomingKey = createConnectQueryKey({
  schema: EventService.method.upcoming,
  cardinality: "finite",
});
const feedbackKey = createConnectQueryKey({
  schema: EventService.method.pendingFeedback,
  cardinality: "finite",
});

/**
 * The HTML carries two reads, each for a client `useQuery`: the Upcoming tab's
 * and the feedback card's. The others are drawn here and stay on the server: a
 * kin group holds its members' emails, and an application everything its member
 * wrote.
 */
const sendsUpcoming = (query: Query) =>
  query.state.status === "success" &&
  matchQuery({ queryKey: upcomingKey }, query);
const sendsFeedback = (query: Query) =>
  query.state.status === "success" &&
  matchQuery({ queryKey: feedbackKey }, query);

/**
 * The member's home: the points card, the check-in, KIN, then one list at a
 * time behind tabs.
 */
export default function PortalDashboard() {
  return (
    <Suspense fallback={<PortalLoading />}>
      <DashboardBody />
    </Suspense>
  );
}

async function DashboardBody() {
  const session = await requireSession("/portal");

  const [home, board, kin, kinGroup, recruiting, committee] = await Promise.all(
    [
      load(EventService.method.home).then(homeEvents),
      load(MemberService.method.leaderboard, {
        period: leaderboardPeriod.semester,
        limit: 10,
      })
        .then(leaderboardData)
        .catch((error) => {
          console.error("Leaderboard failed:", error);
          return null;
        }),
      load(MentorshipService.method.mine)
        .then(toSeat)
        .catch((error) => {
          console.error("KIN prefetch failed:", error);
          return null;
        }),
      load(MentorshipService.method.myGroup)
        .then(toMyGroup)
        .catch(() => null),
      getCommitteeRecruiting().catch((error) => {
        logLoadError("committee.recruiting", error);
        return null;
      }),
      load(CommitteeService.method.mine)
        .then(toApplication)
        .catch(() => null),
      // For the Upcoming tab's `useQuery`. It never throws.
      prefetch(EventService.method.upcoming, {}),
      // For the feedback card's. It never throws either.
      prefetch(EventService.method.pendingFeedback, {}),
    ],
  );
  const { stats, attended, upcoming } = home;
  const applied =
    !!committee?.application && committee.application.status !== "withdrawn";

  const open = upcoming.filter((event) => event.checkInOpen);
  // With nothing open the button stays, for an event opened since this render.
  const toCheckIn =
    open.length === 0 || open.some((event) => event.attendedAt === null);
  const earned = new Map(
    attended.map((event) => [event.id, event.pointsEarned]),
  );
  const today = formatDay(new Date());
  const term = semesterLabel(semester(new Date()));

  return (
    <div className="max-w-content mx-auto px-4 pt-1 pb-10 sm:px-6 lg:py-8">
      <h1 className="sr-only">My card</h1>
      <div className="mx-auto grid max-w-xl gap-6 lg:max-w-none lg:grid-cols-[22rem_minmax(0,1fr)] lg:items-start lg:gap-10 xl:grid-cols-[26rem_minmax(0,1fr)] xl:gap-12">
        <div className="grid gap-5">
          <MemberCard
            name={session.user.name ?? session.user.email ?? "Member"}
            memberSince={
              stats.memberSince ? formatShortMonth(stats.memberSince) : null
            }
            totalPoints={stats.semester.totalPoints}
            totalEvents={stats.semester.totalEvents}
            tierPoints={stats.totalPoints}
            term={term}
          />

          <div className="grid gap-4">
            {open.map((event) => (
              <div key={event.id}>
                <h2 className="text-navy-deep text-[1.3125rem] leading-tight font-extrabold break-words">
                  {event.title}
                </h2>
                <p className="text-ink-muted mt-1">
                  {[
                    formatDay(event.startsAt) === today
                      ? formatClock(event.startsAt)
                      : formatEventTime(event.startsAt),
                    event.location,
                    `+${event.pointsValue} ${event.pointsValue === 1 ? "point" : "points"}`,
                  ]
                    .filter(Boolean)
                    .join(", ")}
                </p>
                {event.attendedAt !== null && (
                  <p className="bg-dino-pale text-navy mt-3 flex min-h-14 items-center justify-center rounded text-lg font-extrabold">
                    Checked in +{earned.get(event.id) ?? event.pointsValue}
                  </p>
                )}
              </div>
            ))}
            {toCheckIn && (
              <Link
                href="/portal/check-in"
                className={cn(
                  checkInAction,
                  "mb-1 flex w-[calc(100%-4px)] items-center justify-center gap-2.5 text-[1.1875rem]",
                )}
              >
                <QrCode aria-hidden="true" className="size-[1.375rem]" />
                Check in
              </Link>
            )}
          </div>

          {/* Under the check-in, so it never pushes the button down. */}
          <HydrateClient shouldDehydrateQuery={sendsFeedback}>
            <HomeFeedback />
          </HydrateClient>

          {kin && kin.status !== "withdrawn" && (
            <KinBand
              role={kin.role}
              points={kin.points}
              groupName={kinGroup?.name}
            />
          )}

          {(!!recruiting?.open || !!committee?.application) && (
            <Link
              href="/portal/committees"
              className="border-sand hover:bg-cream flex min-h-14 items-center justify-between gap-4 border-y px-1 py-3"
            >
              <span className="min-w-0">
                <span className="text-navy-deep block font-extrabold">
                  Committees
                </span>
                <span className="text-ink-muted block text-sm">
                  {recruiting?.open && !applied
                    ? `Apply to ${listNames(recruiting.names).replace(/,? and /, " or ")}. Closes ${recruiting.closesLabel}.`
                    : "Your application"}
                </span>
              </span>
              <ArrowRight
                aria-hidden="true"
                className="text-navy-deep size-5 shrink-0"
              />
            </Link>
          )}
        </div>

        <HydrateClient shouldDehydrateQuery={sendsUpcoming}>
          <div className="min-w-0">
            <HomeTabs
              upcoming={<HomeUpcoming />}
              checkIns={
                <>
                  <EventRows
                    label="Your check-ins"
                    empty="No check-ins yet."
                    totalCount={stats.totalEvents}
                    rows={attended.map((event) => ({
                      key: event.id,
                      title: event.title,
                      at: event.startsAt,
                      points: event.pointsEarned,
                      note:
                        event.method === "manual"
                          ? "Added by an officer"
                          : null,
                    }))}
                  />
                  {stats.totalEvents > 0 && (
                    <p className="text-ink-muted mt-3 text-sm tabular-nums">
                      All time: {stats.totalEvents}{" "}
                      {stats.totalEvents === 1 ? "event" : "events"},{" "}
                      {stats.totalPoints} points
                    </p>
                  )}
                </>
              }
              leaderboard={
                <Leaderboard
                  data={board}
                  heading={false}
                  compact
                  label={`Leaderboard, ${term}`}
                  emptyMessage="No check-ins yet."
                  footer={
                    <Link
                      href="/portal/leaderboard"
                      className="text-navy mt-2 inline-flex min-h-11 items-center gap-2 font-extrabold"
                    >
                      Full leaderboard
                      <ArrowRight aria-hidden="true" className="size-5" />
                    </Link>
                  }
                />
              }
            />
            <Toaster position="bottom-center" />
          </div>
        </HydrateClient>
        <HomeScreenTip />
      </div>
    </div>
  );
}
