import { ArrowRight } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { EventRows } from "~/app/portal/_components/event-rows";
import { KinCard } from "~/app/portal/_components/kin-card";
import { semester, semesterLabel } from "~/lib/terms";
import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { Leaderboard } from "~/app/portal/_components/leaderboard";
import { MemberCard } from "~/app/portal/_components/member-card";
import { SignOutButton } from "~/app/portal/_components/portal-ui";
import { formatMonth } from "~/app/portal/_lib/format";
import { requireSession } from "~/app/portal/_lib/session";
import { raised, sectionTitle } from "~/app/portal/_components/styles";
import { Separator } from "~/components/ui/separator";
import { getCommitteeRecruiting, listNames } from "~/data/committee-recruiting";
import { logLoadError } from "~/lib/log-error";
import { cn } from "~/lib/utils";
import { toMine as toApplication } from "~/rpc/committee";
import { homeEvents } from "~/rpc/events";
import { toMine as toSeat, toMyGroup } from "~/rpc/mentorship";
import { load } from "~/rpc/server";
import { leaderboardData, leaderboardPeriod } from "~/rpc/shapes-a";
import PortalLoading from "./loading";

export const metadata: Metadata = {
  title: "My card",
};

const shortcut =
  "hover:bg-dino-pale active:bg-dino-pale flex min-h-[3.25rem] items-center justify-between gap-4 px-1 py-3";

/**
 * The whole member portal, on one screen: the card is the heading, the check-in
 * is the one loud control, everything else is rows.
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
    ],
  );
  const hasApplication = !!committee?.application;
  const { stats, attended, upcoming } = home;

  const open = upcoming.filter((event) => event.checkInOpen);
  const toCheckIn = open.some((event) => event.attendedAt === null);

  const checkInCard = (
    <Link
      href="/portal/check-in"
      className={cn(
        raised,
        "bg-gold-bright border-navy-deep text-navy-deep group flex min-h-11 items-center justify-between gap-4 rounded-[1.125rem] border-2 px-5 py-7 sm:px-7",
      )}
    >
      <span className="min-w-0">
        <span className="block text-4xl leading-none font-black tracking-tight">
          Check in
        </span>
        {open.length === 1 ? (
          <span className="mt-3 flex flex-wrap items-baseline gap-x-3 font-bold">
            <span className="min-w-0 break-words">{open[0]!.title}</span>
            <span className="font-poster text-2xl whitespace-nowrap tabular-nums">
              +{open[0]!.pointsValue}
            </span>
          </span>
        ) : (
          <span className="mt-3 block font-semibold">
            Scan the QR on the screen
          </span>
        )}
      </span>
      <ArrowRight
        aria-hidden="true"
        className="size-9 shrink-0 motion-safe:transition-transform motion-safe:duration-150 motion-safe:group-hover:translate-x-1"
      />
    </Link>
  );

  // Below xl the two columns are one, and a check-in still to do leads it.
  const stackedCheckIn = <div className="xl:hidden">{checkInCard}</div>;

  return (
    <div className="max-w-content mx-auto px-5 pt-5 pb-10 sm:px-6 sm:py-10">
      <h1 className="sr-only">My card</h1>
      <div className="grid gap-10 xl:grid-cols-[26rem_minmax(0,1fr)] xl:items-start xl:gap-14">
        <div className="grid gap-6 lg:gap-8">
          {toCheckIn && stackedCheckIn}
          <MemberCard
            name={session.user.name ?? session.user.email ?? "Member"}
            memberSince={
              stats.memberSince ? formatMonth(stats.memberSince) : null
            }
            totalPoints={stats.semester.totalPoints}
            totalEvents={stats.semester.totalEvents}
            tierPoints={stats.totalPoints}
            term={semesterLabel(semester(new Date()))}
          />
          {!toCheckIn && stackedCheckIn}
          {kin && kin.status !== "withdrawn" && (
            <KinCard
              name={session.user.name ?? session.user.email ?? "Member"}
              role={kin.role}
              points={kin.points}
              groupName={kinGroup?.name}
            />
          )}
        </div>

        <div>
          <div className="hidden xl:block">{checkInCard}</div>

          <nav aria-label="Portal shortcuts" className="xl:mt-10">
            <h2
              className={cn(
                sectionTitle,
                "border-navy-deep border-b-[3px] pb-2",
              )}
            >
              Around the portal
            </h2>
            <ul className="divide-navy-deep border-navy-deep divide-y-2 border-b-2">
              {(
                [
                  {
                    href: "/portal/events",
                    title: "Upcoming events",
                  },
                  {
                    href: "/portal/mentorship",
                    title: "SASE KIN",
                  },
                  {
                    href: "/portal/elections",
                    title: "Elections",
                  },
                  {
                    href: "/portal/resume",
                    title: "Resume",
                  },
                  {
                    href: "/portal/settings",
                    title: "Settings",
                  },
                ] as const
              ).map((item) => (
                <li key={item.href}>
                  <Link href={item.href} className={shortcut}>
                    <span className="text-navy-deep min-w-0 text-lg font-extrabold">
                      {item.title}
                    </span>
                    <ArrowRight
                      aria-hidden="true"
                      className="text-navy-deep size-5 shrink-0"
                    />
                  </Link>
                </li>
              ))}
              {(!!recruiting?.open || hasApplication) && (
                <li>
                  <Link href="/portal/committees" className={shortcut}>
                    <span className="min-w-0">
                      <span className="text-navy-deep block text-lg font-extrabold">
                        Committees
                      </span>
                      <span className="text-ink-muted mt-1 block text-sm">
                        {recruiting?.open
                          ? `Apply to ${listNames(recruiting.names).replace(/,? and /, " or ")}. Closes ${recruiting.closesLabel}.`
                          : "Check the status of your application."}
                      </span>
                    </span>
                    <ArrowRight
                      aria-hidden="true"
                      className="text-navy-deep size-5 shrink-0"
                    />
                  </Link>
                </li>
              )}
            </ul>
          </nav>

          {open.length !== 1 && (
            <EventRows
              title="Open now"
              empty={
                <p className="text-ink-muted text-body-sm text-center">
                  Check-in opens when an officer starts an event.
                </p>
              }
              rows={open.map((event) => ({
                key: event.id,
                title: event.title,
                at: event.startsAt,
                location: event.location,
                points: event.pointsValue,
                done: event.attendedAt !== null,
                href: "/portal/check-in",
              }))}
            />
          )}

          <EventRows
            title="Your check-ins"
            count={
              stats.totalEvents > 0
                ? `${stats.totalEvents} · ${stats.totalPoints} pts`
                : undefined
            }
            empty={
              <div className="text-center">
                <p className="text-navy-deep text-h3 font-extrabold">
                  No check-ins yet.
                </p>
                {open.length > 0 && (
                  <p className="text-ink-muted text-body max-w-measure mx-auto mt-3">
                    {`${open.length} ${open.length === 1 ? "event is" : "events are"} open right now.`}
                  </p>
                )}
              </div>
            }
            totalCount={stats.totalEvents}
            rows={attended.map((event) => ({
              key: event.id,
              title: event.title,
              at: event.startsAt,
              location: event.location,
              points: event.pointsEarned,
              note: event.method === "manual" ? "Added by an officer" : null,
            }))}
          />

          <Leaderboard
            data={board}
            label={`Leaderboard, ${semesterLabel(semester(new Date()))}`}
            footer={
              <Link
                href="/portal/leaderboard"
                className="text-navy-deep mt-4 inline-flex min-h-11 items-center font-bold underline underline-offset-4"
              >
                School year and all time
              </Link>
            }
          />

          <Separator className="bg-navy-deep mt-10 data-[orientation=horizontal]:h-0.5" />
          <div className="flex flex-wrap items-center justify-between gap-4 pt-6">
            <p className="text-ink-muted text-body-sm">{session.user.email}</p>
            <SignOutButton />
          </div>
        </div>
      </div>
    </div>
  );
}
