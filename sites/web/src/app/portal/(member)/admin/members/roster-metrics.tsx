"use client";

import { useQuery } from "@connectrpc/connect-query";

import {
  MemberService,
  type MemberServiceMetricsResponse,
} from "@buzz/contract/gen/buzz/v1/member_pb";

import {
  Figure,
  figureGrid,
  FigureSkeletons,
} from "~/app/portal/_components/figures";
import { Skeleton } from "~/components/ui/skeleton";
import { tierFloors, tiers } from "~/data/portal";

type Metrics = MemberServiceMetricsResponse;

function share(part: number, whole: number) {
  return whole === 0 ? 0 : Math.round((part / whole) * 100);
}

function TierBars({ data }: { data: Metrics }) {
  // Matched on the floor rather than on position: the server sorts what it was
  // sent, and a name against the wrong band is worse than no band at all.
  const bands = tiers.map((tier) => ({
    name: tier.name,
    min: tier.min,
    members: data.tiers.find((row) => row.min === tier.min)?.members ?? 0,
  }));

  return (
    <div className="border-hairline bg-paper/60 mt-8 rounded-xl border p-6 shadow-xs">
      <div className="border-hairline border-b pb-4">
        <h3 className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase">
          Chapter ranks
        </h3>
        <p className="text-ink-muted text-body-sm mt-0.5">
          Climb by showing up. Consecutive check-ins pay extra.
        </p>
      </div>
      <ul role="list" className="mt-6 grid gap-4">
        {bands.map((band, index) => {
          const percent = share(band.members, data.total);
          return (
            <li key={band.name}>
              <div className="flex items-baseline justify-between gap-4">
                <p className="text-navy font-semibold">
                  <span className="text-gold-ink mr-2 tabular-nums">
                    {index + 1}
                  </span>
                  {band.name}
                  <span className="text-ink-muted text-body-sm ml-2 font-normal tabular-nums">
                    {band.min}+ pts
                  </span>
                </p>
                <p className="text-navy shrink-0 font-semibold tabular-nums">
                  {band.members}
                  <span className="text-ink-muted ml-2 font-normal">
                    {percent}%
                  </span>
                </p>
              </div>
              <div
                className="bg-sand/60 mt-2 h-2.5 overflow-hidden rounded-full"
                aria-hidden="true"
              >
                <div
                  className="bg-gold-bright h-full rounded-full transition-[width] duration-500"
                  style={{ width: `${percent}%` }}
                />
              </div>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Figures({ data }: { data: Metrics }) {
  if (data.total === 0) {
    return (
      <div className="border-hairline bg-paper rounded-xl border p-6">
        <p className="font-display text-navy text-h3 font-bold">
          Nobody has signed in yet.
        </p>
        <p className="text-ink-muted text-body max-w-measure mt-3">
          Members appear here the first time they sign in to the portal, whether
          or not they have been to an event.
        </p>
      </div>
    );
  }

  return (
    <>
      <dl className={figureGrid}>
        <Figure
          label="Members"
          value={String(data.total)}
          note={`${data.officers} ${data.officers === 1 ? "officer" : "officers"}`}
        />
        <Figure
          label="Active this year"
          value={String(data.activeThisYear)}
          note={
            <>
              <span className="block">{`${share(data.activeThisYear, data.total)}% of the roster`}</span>
              <span className="block">{`${data.activeLast30} in the last 30 days`}</span>
            </>
          }
        />
        <Figure
          label="New this month"
          value={String(data.newLast30)}
          note="first check-in in the last 30 days"
        />
        <Figure
          label="Average points"
          value={Number(data.averagePoints).toFixed(1)}
          note={`${data.neverCheckedIn} never checked in`}
        />
      </dl>

      <TierBars data={data} />
    </>
  );
}

function MetricsSkeleton() {
  return (
    <>
      <p className="sr-only">Loading roster figures.</p>
      <div aria-hidden="true">
        <FigureSkeletons />
        <div className="border-hairline bg-paper/50 mt-8 rounded-xl border p-6">
          <Skeleton className="h-4 w-40" />
          <div className="mt-6 grid gap-4">
            {[0, 1, 2, 3, 4, 5, 6, 7].map((band) => (
              <div key={band}>
                <Skeleton className="h-4 w-32" />
                <Skeleton className="mt-2 h-2.5 w-full" />
              </div>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

/** The roster, in figures. Sits above the table and never blocks it. */
export function RosterMetrics() {
  const metrics = useQuery(MemberService.method.metrics, {
    tiers: tierFloors,
  });

  return (
    <section
      aria-labelledby="roster-metrics-heading"
      className="border-hairline bg-cream/30 border-b"
    >
      <div className="max-w-content mx-auto px-5 py-8 sm:px-6 sm:py-10">
        <div className="mb-6 flex items-center justify-between">
          <h2
            id="roster-metrics-heading"
            className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase"
          >
            Roster at a glance
          </h2>
        </div>

        <div aria-live="polite" aria-busy={metrics.isPending}>
          {/* Cached figures outrank a failed background refetch. */}
          {metrics.data ? (
            <Figures data={metrics.data} />
          ) : metrics.error ? (
            <p className="text-ink-muted text-body-sm">
              Roster figures are unavailable right now. The table below is
              unaffected.
            </p>
          ) : (
            <MetricsSkeleton />
          )}
        </div>
      </div>
    </section>
  );
}
