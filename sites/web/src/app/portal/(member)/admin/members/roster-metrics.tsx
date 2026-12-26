"use client";

import { useQuery } from "@connectrpc/connect-query";

import {
  MemberService,
  type MemberServiceMetricsResponse,
} from "@buzz/contract/gen/buzz/v1/member_pb";

import {
  Figure,
  figureStrip,
  FigureSkeletons,
} from "~/app/portal/_components/figures";
import { panel, sectionTitle } from "~/app/portal/_components/styles";
import { tierFloors, tiers } from "~/data/portal";
import { cn } from "~/lib/utils";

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
    <div className={cn(panel, "mt-10 p-4 sm:p-6")}>
      <h2 className={sectionTitle}>Ranks by all-time points</h2>
      <ul role="list" className="mt-5 grid gap-4">
        {bands.map((band, index) => {
          const percent = share(band.members, data.total);
          return (
            <li key={band.name}>
              <div className="flex items-baseline justify-between gap-4">
                <p className="text-navy-deep font-semibold">
                  <span className="text-ink-muted mr-2 tabular-nums">
                    {index + 1}
                  </span>
                  {band.name}
                  <span className="text-ink-muted text-body-sm ml-2 font-normal tabular-nums">
                    {band.min}+ pts
                  </span>
                </p>
                <p className="text-navy-deep shrink-0 font-semibold tabular-nums">
                  {band.members}
                  <span className="text-ink-muted ml-2 font-normal">
                    {percent}%
                  </span>
                </p>
              </div>
              <div
                className="mt-2 h-2.5 overflow-hidden rounded-sm bg-white"
                aria-hidden="true"
              >
                <div
                  className="bg-navy h-full motion-safe:transition-[width] motion-safe:duration-500"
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
      <div className={figureStrip}>
        <p className="text-navy-deep font-extrabold">No members yet.</p>
      </div>
    );
  }

  return (
    <dl className={cn(figureStrip, "lg:grid lg:grid-cols-4")}>
      <Figure
        label="members"
        value={String(data.total)}
        note={`${data.officers} ${data.officers === 1 ? "officer" : "officers"}`}
      />
      <Figure
        label="active this year"
        value={String(data.activeThisYear)}
        note={
          <>
            <span className="block">{`${share(data.activeThisYear, data.total)}% of the roster`}</span>
            <span className="block">{`${data.activeLast30} in the last 30 days`}</span>
          </>
        }
      />
      <Figure
        label="new this month"
        value={String(data.newLast30)}
        note="first check-in in the last 30 days"
      />
      <Figure
        label="average points"
        value={Number(data.averagePoints).toFixed(1)}
        note={`${data.neverCheckedIn} never checked in`}
      />
    </dl>
  );
}

function MetricsSkeleton() {
  return (
    <>
      <p className="sr-only">Loading roster figures.</p>
      <div aria-hidden="true">
        <FigureSkeletons />
      </div>
    </>
  );
}

/**
 * The roster in figures, around the list: the strip above it and the ranks
 * below. It loads on its own and never holds the list.
 */
export function RosterMetrics({ children }: { children?: React.ReactNode }) {
  const metrics = useQuery(MemberService.method.metrics, {
    tiers: tierFloors,
  });

  return (
    <>
      <section aria-labelledby="roster-metrics-heading" className="mt-5">
        <h2 id="roster-metrics-heading" className="sr-only">
          Roster figures
        </h2>

        <div aria-live="polite" aria-busy={metrics.isPending}>
          {/* Cached figures outrank a failed background refetch. */}
          {metrics.data ? (
            <Figures data={metrics.data} />
          ) : metrics.error ? (
            <p className="text-ink-muted text-body-sm">
              Roster figures could not load.
            </p>
          ) : (
            <MetricsSkeleton />
          )}
        </div>
      </section>

      {children}

      {!!metrics.data?.total && <TierBars data={metrics.data} />}
    </>
  );
}
