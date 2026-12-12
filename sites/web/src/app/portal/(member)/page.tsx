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
import { Card } from "~/components/ui/card";
import { Separator } from "~/components/ui/separator";
import { getCommitteeRecruiting, listNames } from "~/data/committee-recruiting";
import { logLoadError } from "~/lib/log-error";
import { toMine as toApplication } from "~/rpc/committee";
import { homeEvents } from "~/rpc/events";
import { toMine as toSeat, toMyGroup } from "~/rpc/mentorship";
import { load } from "~/rpc/server";
import { leaderboardData, leaderboardPeriod } from "~/rpc/shapes-a";
import PortalLoading from "./loading";

export const metadata: Metadata = {
  title: "My card",
};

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

  const checkInCard = (
    <Card className="bg-navy hover:bg-navy-deep group gap-0 rounded-lg border-0 py-0 transition-colors duration-300">
      <Link
        href="/portal/check-in"
        className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7 sm:py-6"
      >
        <span className="min-w-0">
          <span className="font-display block text-xl font-bold text-white">
            Check in
          </span>
          {open.length === 1 ? (
            <span className="mt-1 flex flex-wrap items-baseline gap-x-2 text-white/70">
              <span>{open[0]!.title}</span>
              <span className="text-gold-bright font-semibold whitespace-nowrap">
                +{open[0]!.pointsValue}
              </span>
            </span>
          ) : (
            <span className="mt-1 block text-white/70">
              Scan the QR on the screen
            </span>
          )}
        </span>
        <ArrowRight
          aria-hidden="true"
          className="text-gold-bright size-6 shrink-0 transition-transform duration-300 group-hover:translate-x-1"
        />
      </Link>
    </Card>
  );

  return (
    <div className="max-w-content mx-auto px-5 pt-5 pb-10 sm:px-6 sm:py-14">
      <h1 className="sr-only">My card</h1>
      <div className="grid gap-10 xl:grid-cols-[26rem_minmax(0,1fr)] xl:items-start xl:gap-14">
        <div className="grid gap-5 lg:gap-8">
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
          <div className="xl:hidden">{checkInCard}</div>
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

          <div className="hidden xl:block">
            <Card className="border-hairline mt-3 gap-0 rounded-lg py-0 shadow-none">
              <Link
                href="/portal/events"
                className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7"
              >
                <span className="min-w-0">
                  <span className="font-display text-navy block text-lg font-bold">
                    Upcoming events
                  </span>
                  <span className="text-ink-muted mt-1 block text-sm">
                    RSVP for what is coming up.
                  </span>
                </span>
                <ArrowRight
                  aria-hidden="true"
                  className="text-gold-ink size-5 shrink-0"
                />
              </Link>
            </Card>

            <Card className="border-hairline mt-3 gap-0 rounded-lg py-0 shadow-none">
              <Link
                href="/portal/mentorship"
                className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7"
              >
                <span className="min-w-0">
                  <span className="font-display text-navy block text-lg font-bold">
                    SASE KIN
                  </span>
                  <span className="text-ink-muted mt-1 block text-sm">
                    Sign up and join a kin group this semester.
                  </span>
                </span>
                <ArrowRight
                  aria-hidden="true"
                  className="text-gold-ink size-5 shrink-0"
                />
              </Link>
            </Card>

            <Card className="border-hairline mt-3 gap-0 rounded-lg py-0 shadow-none">
              <Link
                href="/portal/elections"
                className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7"
              >
                <span className="min-w-0">
                  <span className="font-display text-navy block text-lg font-bold">
                    Elections
                  </span>
                  <span className="text-ink-muted mt-1 block text-sm">
                    Run for the board or vote for next year&apos;s officers.
                  </span>
                </span>
                <ArrowRight
                  aria-hidden="true"
                  className="text-gold-ink size-5 shrink-0"
                />
              </Link>
            </Card>

            <Card className="border-hairline mt-3 gap-0 rounded-lg py-0 shadow-none">
              <Link
                href="/portal/resume"
                className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7"
              >
                <span className="min-w-0">
                  <span className="font-display text-navy block text-lg font-bold">
                    Resume
                  </span>
                  <span className="text-ink-muted mt-1 block text-sm">
                    Upload a PDF for the member resume book.
                  </span>
                </span>
                <ArrowRight
                  aria-hidden="true"
                  className="text-gold-ink size-5 shrink-0"
                />
              </Link>
            </Card>
          </div>

          {(!!recruiting?.open || hasApplication) && (
            <Card className="border-hairline mt-3 gap-0 rounded-lg py-0 shadow-none">
              <Link
                href="/portal/committees"
                className="flex min-h-11 items-center justify-between gap-4 px-5 py-5 sm:gap-6 sm:px-7"
              >
                <span className="min-w-0">
                  <span className="font-display text-navy block text-lg font-bold">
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
                  className="text-gold-ink size-5 shrink-0"
                />
              </Link>
            </Card>
          )}

          {open.length !== 1 && (
            <EventRows
              title="Open now"
              empty={
                <p className="text-ink-muted text-body-sm text-center">
                  Nothing is open at the moment. Check-in opens when an officer
                  starts an event.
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
            title="Where you have been"
            count={
              stats.totalEvents > 0
                ? `${stats.totalEvents} · ${stats.totalPoints} pts`
                : undefined
            }
            empty={
              <div className="text-center">
                <p className="font-display text-navy text-h3 font-bold">
                  No check-ins yet.
                </p>
                <p className="text-ink-muted text-body max-w-measure mx-auto mt-3">
                  Your first one takes about ten seconds.{" "}
                  {open.length > 0
                    ? `${open.length} ${open.length === 1 ? "event is" : "events are"} open right now. Check into one and it lands here.`
                    : "Check-in opens when an officer starts an event."}
                </p>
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
                className="text-navy mt-4 inline-flex min-h-11 items-center font-semibold underline underline-offset-4"
              >
                School year and all time
              </Link>
            }
          />

          <Separator className="mt-12" />
          <div className="flex flex-wrap items-center justify-between gap-4 pt-6">
            <p className="text-ink-muted text-body-sm">{session.user.email}</p>
            <SignOutButton />
          </div>
        </div>
      </div>
    </div>
  );
}
