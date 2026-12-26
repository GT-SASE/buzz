import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { Leaderboard } from "~/app/portal/_components/leaderboard";
import { PageTitle } from "~/app/portal/_components/page-title";
import { choice, page } from "~/app/portal/_components/styles";
import { firstParam } from "~/app/portal/_lib/paths";
import { requireSession } from "~/app/portal/_lib/session";
import { load } from "~/rpc/server";
import { leaderboardData, leaderboardPeriod } from "~/rpc/shapes-a";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { schoolYear, semester, semesterLabel } from "~/lib/terms";
import PortalLoading from "../loading";

export const metadata: Metadata = { title: "Leaderboard" };

const periods = ["semester", "year", "all"] as const;
type Period = (typeof periods)[number];

function periodOf(value: string | undefined): Period {
  return periods.find((period) => period === value) ?? "semester";
}

export default function LeaderboardPage({
  searchParams,
}: {
  searchParams: Promise<{ period?: string | string[] }>;
}) {
  return (
    <Suspense fallback={<PortalLoading />}>
      <LeaderboardBody searchParams={searchParams} />
    </Suspense>
  );
}

async function LeaderboardBody({
  searchParams,
}: {
  searchParams: Promise<{ period?: string | string[] }>;
}) {
  const period = periodOf(firstParam((await searchParams).period));
  await requireSession(
    period === "semester"
      ? "/portal/leaderboard"
      : `/portal/leaderboard?period=${period}`,
  );

  const board = await load(MemberService.method.leaderboard, {
    period: leaderboardPeriod[period],
    limit: 25,
  })
    .then(leaderboardData)
    .catch((error) => {
      console.error("Leaderboard failed:", error);
      return null;
    });

  const now = new Date();
  const tabs: { period: Period; label: string; note?: string }[] = [
    {
      period: "semester",
      label: "This semester",
      note: semesterLabel(semester(now)),
    },
    { period: "year", label: "This school year", note: schoolYear(now) },
    { period: "all", label: "All time" },
  ];
  const current = tabs.find((tab) => tab.period === period)!;

  return (
    <div className={page}>
      <PageTitle title="Leaderboard" />
      <div className="max-w-3xl">
        <nav aria-label="Leaderboard period" className="mt-5">
          <ul className="flex flex-wrap gap-1">
            {tabs.map((tab) => (
              <li key={tab.period}>
                <Link
                  href={
                    tab.period === "semester"
                      ? "/portal/leaderboard"
                      : `/portal/leaderboard?period=${tab.period}`
                  }
                  aria-current={tab.period === period ? "page" : undefined}
                  className={`${choice} inline-flex items-center`}
                >
                  {tab.label}
                </Link>
              </li>
            ))}
          </ul>
        </nav>
        {current.note && (
          <p className="text-ink-muted mt-2 mb-3 text-sm">{current.note}</p>
        )}

        <Leaderboard
          data={board}
          heading={false}
          tiered={period === "all"}
          emptyMessage="No check-ins yet."
          footer={
            <Link
              href="/portal/settings"
              className="text-navy-deep mt-4 inline-flex min-h-11 items-center font-bold underline underline-offset-4"
            >
              Hide my name
            </Link>
          }
        />
      </div>
    </div>
  );
}
